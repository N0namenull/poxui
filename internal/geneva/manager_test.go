package geneva

import (
	"bytes"
	"context"
	"fmt"
	"github.com/n0namenull/poxui/internal/stats"
	"io"
	"net"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestQueueIsolation(t *testing.T) {
	m := New(nil, nil)
	valid := true
	m.Activate(Policy{Workers: 2, Check: func(Key) SkipReason {
		if valid {
			return Eligible
		}
		return MissingDNS
	}})
	k := keyOf(1)
	if d := m.Decide(k, true); !d.Observe || d.Path != "direct" || m.Status().Queued != 0 {
		t.Fatal(d)
	}
	gen := m.generation
	for i := 0; i < 1000; i++ {
		m.recordResult(k, gen, failed)
	}
	if m.Status().Queued != 1 {
		t.Fatal(m.Status())
	}
	m.recordResult(k, gen, success)
	if m.Status().Queued != 0 {
		t.Fatal("stale suspicion")
	}
	for i := 0; i < 1000; i++ {
		m.Decide(keyOf(i), false)
	}
	if m.Status().Queued != 32 || m.Status().Rejected != 968 || len(m.entries) > 128 {
		t.Fatal(m.Status())
	}
	if err := m.Pause(true); err != nil {
		t.Fatal(err)
	}
	if m.Status().Queued != 0 || m.Decide(k, false).Path != "block" {
		t.Fatal(m.Status())
	}
	m.Pause(false)
	if m.Status().Queued != 0 {
		t.Fatal("timer retry")
	}
	m.Fence()
	m.Activate(Policy{Workers: 1, Check: func(Key) SkipReason { return Eligible }})
	m.recordResult(k, gen, failed)
	if m.Status().Queued != 0 {
		t.Fatal("stale generation")
	}
	m.policy.Check = func(Key) SkipReason { return MissingDNS }
	m.entries[k] = &record{state: confirmed, blocked: true, slot: 1, expires: time.Now().Add(time.Hour)}
	if m.Decide(k, true).Path != "block" || m.entries[k].slot != -1 {
		t.Fatal("stale DNS retained a runtime assignment")
	}
	m.entries[k].expires = time.Now().Add(-time.Second)
	if d := m.Decide(k, true); d.Path != "direct" || d.Observe {
		t.Fatal("expired DNS fallback did not return to ordinary Split", d)
	}
	m.policy.Check = func(Key) SkipReason { return Eligible }
	m.entries[k] = &record{state: confirmed, blocked: true, slot: -1, expires: time.Now().Add(time.Hour)}
	if d := m.Decide(k, true); d.Path != "block" {
		t.Fatal(d)
	}
	m.Fence()
}
func TestBudgets(t *testing.T) {
	now := time.Now()
	var b budget
	for i := range 24 {
		if !b.check(now.Add(time.Duration(i/4) * time.Minute)) {
			t.Fatal(i)
		}
	}
	if b.check(now.Add(10 * time.Minute)) {
		t.Fatal("hourly diagnostics")
	}
	if !b.check(now.Add(time.Hour)) {
		t.Fatal("hour not reopened")
	}
	b = budget{}
	for range 4 {
		b.check(now)
	}
	if b.check(now) {
		t.Fatal("diagnostic burst")
	}
	if !b.nextCheck(now).Equal(now.Add(time.Minute)) {
		t.Fatal("incorrect diagnostic retry time")
	}
	for i := range 4 {
		k := keyOf(i)
		if b.start(k, now, 30*time.Second, false) != 30*time.Second {
			t.Fatal(i)
		}
		now = now.Add(30 * time.Second)
		b.finish(k, now, time.Hour, false)
	}
	if b.start(keyOf(5), now, time.Minute, false) != 0 {
		t.Fatal("hourly limit")
	}
	k := keyOf(0)
	now = now.Add(2 * time.Hour)
	if b.start(k, now, time.Minute, false) == 0 {
		t.Fatal("second attempt")
	}
	b.finish(k, now, time.Minute, false)
	k.Addr = keyOf(77).Addr
	if !b.blocked(k, now.Add(time.Hour)) {
		t.Fatal("IP rotation bypassed daily cap")
	}
	k = keyOf(8)
	if b.start(k, now, time.Minute, true) != 10*time.Second || !b.blocked(k, now.Add(23*time.Hour)) {
		t.Fatal("probable budget")
	}
}
func TestPressureLimits(t *testing.T) {
	var p pressure
	data := stats.Pressure{Available: 100 << 20, Total: 10, Idle: 1}
	p.sample(data, true)
	for i := 1; i <= 3; i++ {
		data.Total += 100
		data.Idle += 10
		reason := p.sample(data, true)
		if (i == 3) != (reason == "cpu") || p.admission() != "cpu" {
			t.Fatal(i, reason)
		}
	}
	data.Available = 47 << 20
	if p.sample(data, true) != "memory" {
		t.Fatal("low memory")
	}
	data.Available = 100 << 20
	data.Children = 96 << 20
	if p.sample(data, true) != "memory" {
		t.Fatal("child RSS")
	}
}
func TestExternalWorkers(t *testing.T) {
	for _, workers := range []int{1, 2} {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var buf bytes.Buffer
		gate := make(chan struct{})
		first := make(chan struct{})
		e := evaluation{workers: workers, remaining: 15, seen: map[int]bool{}, test: func(ctx context.Context, base int) bool {
			if base == 30000 {
				close(first)
				<-gate
			}
			return true
		}}
		zero := 0
		r := event{ID: 1, Run: &zero, Lports: "30000-30063", Strategy: `[TCP:flags:PA]-drop-| \/`}
		if err := e.request(ctx, cancel, r, &buf); err != nil {
			t.Fatal(err)
		}
		<-first
		if err := e.request(ctx, cancel, r, &buf); err == nil {
			t.Fatal("duplicate id")
		}
		r.ID = 2
		r.Lports = "29999-30062"
		if err := e.request(ctx, cancel, r, &buf); err == nil {
			t.Fatal("bad port")
		}
		r.Lports = "30064-30127"
		var w sync.WaitGroup
		w.Add(1)
		out := &notifyWriter{Writer: &buf, done: w.Done}
		err := e.request(ctx, cancel, r, out)
		if workers == 2 {
			if err != nil {
				t.Fatal(err)
			}
			w.Wait()
			e.mu.Lock()
			e.verified = true
			e.mu.Unlock()
		} else if err == nil {
			t.Fatal("second worker")
		}
		close(gate)
		e.group.Wait()
		if buf.String() != fmt.Sprintf("{\"id\":%d,\"ok\":true}\n", workers) {
			t.Fatal(buf.String())
		}
	}
}

type notifyWriter struct {
	io.Writer
	done func()
}

func (w *notifyWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.done()
	return n, err
}
func TestTimeoutDoesNotCloseClient(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	calls := 0
	d := detector{signal: func(k Key, g uint64, r outcome) {
		if r != failed {
			t.Fatal(r)
		}
		calls++
	}}
	c := d.Observe(t.Context(), keyOf(1), 1, a, nil)
	defer c.Close()
	go io.Copy(io.Discard, b)
	c.Write([]byte("x"))
	d.sweep(time.Now().Add(6 * time.Second))
	d.sweep(time.Now().Add(8 * time.Second))
	if _, err := c.Write([]byte("y")); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	d.Observe(ctx, keyOf(1), 1, nil, syscall.ECONNRESET)
	if calls != 1 {
		t.Fatal("context cancellation")
	}
}
