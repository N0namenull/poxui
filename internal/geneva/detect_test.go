package geneva

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"syscall"
	"testing"
	"time"
)

func keyOf(n int) Key {
	return Key{fmt.Sprintf("host%d.test", n), netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 0, byte(n), 1}), 443)}
}
func TestDetection(t *testing.T) {
	for _, tc := range []struct {
		vpn, healthy bool
		results      []outcome
		want         string
	}{{true, true, []outcome{failed, failed, success}, confirmed}, {true, true, []outcome{failed, success}, reachable}, {true, true, []outcome{failed, failed, failed, success}, inconclusive}, {true, true, []outcome{failed, failed, failed, failed}, probable}, {true, true, []outcome{unknown}, inconclusive}, {false, true, []outcome{failed, restricted}, probable}, {false, false, []outcome{failed, failed}, inconclusive}} {
		i := 0
		got := diagnose(t.Context(), keyOf(1), tc.vpn, keyOf(2), tc.healthy, func(_ context.Context, k Key, v bool) outcome {
			if v != (i >= 2) || k != keyOf(1) && i != 3 {
				t.Fatal(i, k, v)
			}
			i++
			return tc.results[i-1]
		}, 0)
		if got != tc.want || i != len(tc.results) {
			t.Fatal(got, tc)
		}
	}
	for _, err := range []error{syscall.ECONNRESET, syscall.ECONNREFUSED, io.EOF, context.DeadlineExceeded} {
		if transportError(err) != failed {
			t.Error(err)
		}
	}
	for _, err := range []error{context.Canceled, &tls.CertificateVerificationError{Err: errors.New("bad certificate")}} {
		if transportError(err) != unknown {
			t.Error(err)
		}
	}
	for _, code := range []int{401, 403, 404, 429, 500, 503} {
		if statusCode(code) != unknown {
			t.Error(code)
		}
	}
}
func TestProbeHTTPAndTLS(t *testing.T) {
	for _, code := range []int{200, 302, 403, 429, 451, 503} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != "host1.test" || r.URL.Path != "/" || r.Header.Get("Range") != "bytes=0-65535" {
				t.Errorf("unexpected probe: %s %s", r.Host, r.URL)
			}
			w.Header().Set("Location", "/other")
			w.WriteHeader(code)
		}))
		k := keyOf(1)
		k.Addr = netip.AddrPortFrom(k.Addr.Addr(), 80)
		got := probe(t.Context(), k, func(Key) bool { return true }, func(ctx context.Context, key Key) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", s.Listener.Addr().String())
		}, 0, 0)
		s.Close()
		if got != statusCode(code) {
			t.Errorf("HTTP %d: %v", code, got)
		}
	}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("untrusted endpoint received a request")
	}))
	defer s.Close()
	got := probe(t.Context(), keyOf(1), func(Key) bool { return true }, func(ctx context.Context, key Key) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", s.Listener.Addr().String())
	}, 0, 0)
	if got != unknown {
		t.Fatal("invalid TLS is not a blocking signal", got)
	}
}

func TestPassive(t *testing.T) {
	for _, tc := range []struct {
		line string
		want outcome
	}{{"HTTP/1.1 451", restricted}, {"HTTP/1.1 200", success}, {"HTTP/1.1 403", unknown}, {"", failed}} {
		k := keyOf(1)
		k.Addr = netip.AddrPortFrom(k.Addr.Addr(), 80)
		var signals []outcome
		d := detector{signal: func(_ Key, _ uint64, v outcome) { signals = append(signals, v) }}
		a, b := net.Pipe()
		c := d.Observe(t.Context(), k, 1, a, nil)
		go func() {
			defer b.Close()
			buf := make([]byte, 1)
			b.Read(buf)
			for i := range tc.line {
				b.Write([]byte{tc.line[i]})
			}
		}()
		c.Write([]byte("x"))
		io.Copy(io.Discard, c)
		c.Close()
		d.sweep(time.Now().Add(time.Minute))
		if tc.want == unknown && len(signals) != 0 || tc.want != unknown && (len(signals) != 1 || signals[0] != tc.want) {
			t.Fatal(tc, signals)
		}
	}
}
func TestConnectivityEvidence(t *testing.T) {
	var h health
	now := time.Now()
	valid := func(Key) bool { return true }
	h.add(keyOf(1), now)
	h.add(keyOf(257), now)
	if _, ok := h.controls(keyOf(2), now, valid); ok {
		t.Fatal("same subnet")
	}
	h.add(keyOf(3), now)
	if _, ok := h.controls(keyOf(2), now, valid); !ok {
		t.Fatal("healthy")
	}
	if _, ok := h.controls(keyOf(2), now.Add(61*time.Second), valid); ok {
		t.Fatal("stale")
	}
}
