package geneva

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type outcome uint8

const (
	unknown outcome = iota
	success
	failed
	restricted
)

func statusCode(code int) outcome {
	if code >= 200 && code < 400 {
		return success
	}
	if code == 451 {
		return restricted
	}
	return unknown
}
func transportError(err error) outcome {
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) || errors.Is(err, context.Canceled) {
		return unknown
	}
	var n net.Error
	if isReset(err) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || (errors.As(err, &n) && n.Timeout()) {
		return failed
	}
	return unknown
}

// detector samples only the first response on eligible direct connections.
// A single periodic sweep replaces a timer per client.
type detector struct {
	mu      sync.Mutex
	pending map[*observed]time.Time
	signal  func(Key, uint64, outcome)
}
type observed struct {
	net.Conn
	d      *detector
	ctx    context.Context
	k      Key
	gen    uint64
	done   atomic.Bool
	prefix [16]byte
	n      int
}

func (d *detector) Observe(ctx context.Context, k Key, gen uint64, c net.Conn, err error) net.Conn {
	if err != nil {
		if ctx.Err() == nil && transportError(err) == failed {
			d.signal(k, gen, failed)
		}
		return c
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.pending) >= 128 {
		return c
	}
	if d.pending == nil {
		d.pending = make(map[*observed]time.Time)
	}
	o := &observed{Conn: c, d: d, ctx: ctx, k: k, gen: gen}
	d.pending[o] = time.Time{}
	return o
}
func (d *detector) sweep(now time.Time) {
	d.mu.Lock()
	var late []*observed
	for o, at := range d.pending {
		if !at.IsZero() && now.Sub(at) >= 5*time.Second {
			late = append(late, o)
		}
	}
	d.mu.Unlock()
	for _, o := range late {
		o.finish(failed)
	}
}
func (o *observed) finish(result outcome) {
	if o.done.Swap(true) {
		return
	}
	o.d.mu.Lock()
	at := o.d.pending[o]
	delete(o.d.pending, o)
	o.d.mu.Unlock()
	if result != unknown && o.ctx.Err() == nil && (result != failed || !at.IsZero()) {
		o.d.signal(o.k, o.gen, result)
	}
}
func (o *observed) Close() error { o.finish(unknown); return o.Conn.Close() }
func (o *observed) Write(b []byte) (int, error) {
	if !o.done.Load() {
		o.d.mu.Lock()
		if t, exists := o.d.pending[o]; exists && t.IsZero() {
			o.d.pending[o] = time.Now()
		}
		o.d.mu.Unlock()
	}
	n, err := o.Conn.Write(b)
	if err != nil {
		o.finish(transportError(err))
	}
	return n, err
}
func (o *observed) Read(b []byte) (int, error) {
	n, err := o.Conn.Read(b)
	if !o.done.Load() {
		o.d.mu.Lock()
		o.n += copy(o.prefix[o.n:], b[:n])
		result, complete := firstResponse(o.k.Addr.Port(), o.prefix[:o.n])
		o.d.mu.Unlock()
		if complete {
			o.finish(result)
		} else if err != nil {
			o.finish(transportError(err))
		}
	}
	return n, err
}
func firstResponse(port uint16, b []byte) (outcome, bool) {
	if port == 443 {
		if len(b) < 6 {
			return unknown, false
		}
		if b[0] == 22 && b[1] == 3 && b[5] == 2 {
			return success, true
		}
		return unknown, true
	}
	if len(b) < 12 {
		return unknown, false
	}
	if !bytes.HasPrefix(b, []byte("HTTP/1.")) || b[8] != ' ' {
		return unknown, true
	}
	n, _ := strconv.Atoi(string(b[9:12]))
	return statusCode(n), true
}

// A VPN transport error alone says nothing about reachability of the VPN.
// Require a second independent endpoint, not a hard-coded canary.
type healthSample struct {
	key Key
	at  time.Time
}
type health [16]healthSample

func (h *health) add(k Key, now time.Time) {
	end := len(h) - 1
	for i, v := range h {
		if v.key.Host == k.Host || v.key.Addr.Addr() == k.Addr.Addr() {
			end = i
			break
		}
	}
	copy(h[1:end+1], h[:end])
	h[0] = healthSample{k, now}
}
func (h health) controls(target Key, now time.Time, valid func(Key) bool) (Key, bool) {
	var control Key
	var first netip.Prefix
	two := false
	subnet := netip.PrefixFrom(target.Addr.Addr(), 24)
	for _, s := range h {
		k := s.key
		if now.Sub(s.at) > time.Minute || k.Host == target.Host || subnet.Contains(k.Addr.Addr()) || !valid(k) {
			continue
		}
		if k.Addr.Port() == 443 && control.Host == "" {
			control = k
		}
		if !first.IsValid() {
			first = netip.PrefixFrom(k.Addr.Addr(), 24)
		} else if !first.Contains(k.Addr.Addr()) {
			two = true
		}
	}
	return control, two
}

const (
	suspected    = "suspected"
	reachable    = "reachable"
	confirmed    = "confirmed"
	probable     = "probable"
	inconclusive = "inconclusive"
)

type probeFunc func(context.Context, Key, bool) outcome

func diagnose(ctx context.Context, k Key, vpn bool, control Key, healthy bool, probe probeFunc, interval time.Duration) string {
	for i := 0; i < 2; i++ {
		if i != 0 {
			select {
			case <-ctx.Done():
				return inconclusive
			case <-time.After(interval):
			}
		}
		switch probe(ctx, k, false) {
		case success:
			return reachable
		case failed, restricted:
		default:
			return inconclusive
		}
	}
	if vpn {
		switch probe(ctx, k, true) {
		case success:
			return confirmed
		case failed:
			if control.Host == "" || probe(ctx, control, true) != failed {
				return inconclusive
			}
		default:
			return inconclusive
		}
	}
	if healthy && ctx.Err() == nil {
		return probable
	}
	return inconclusive
}
