package geneva

import (
	"context"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

func TestParallelBudgetsAndDeduplication(t *testing.T) {
	now := time.Now()
	b := budget{parallel: true}
	for i := range 5 {
		if !b.check(now) || b.start(keyOf(i), now, time.Second, false) != time.Second {
			t.Fatal("three-process profile rejected start", i)
		}
	}
	if b.check(now) || b.start(keyOf(5), now, time.Second, false) != 0 {
		t.Fatal("allowed extra starts")
	}
	m := New(nil, nil)
	m.Activate(Policy{Workers: 2, Check: func(Key) SkipReason { return Eligible }})
	defer m.Fence()
	a, alias := keyOf(1), keyOf(2)
	alias.Host = a.Host
	m.Decide(a, false)
	m.Decide(alias, false)
	if s := m.Status(); s.Queued != 1 || s.Processes != 2 || s.Capacity != 1 || s.Effective != 1 {
		t.Fatal(s)
	}
}
func TestConcurrentReservations(t *testing.T) {
	now := time.Now()
	var b budget
	for i := range 2 {
		if got := b.start(keyOf(i), now, time.Minute, false); got != time.Minute {
			t.Fatal(got)
		}
	}
	if b.start(keyOf(2), now, time.Minute, false) != 0 {
		t.Fatal("double spent active reservations")
	}
	b.finish(keyOf(1), now.Add(15*time.Second), time.Minute, true)
	b.finish(keyOf(0), now.Add(35*time.Second), time.Minute, true)
	if b.searches[0].duration != 35*time.Second || b.searches[1].duration != 15*time.Second {
		t.Fatal(b.searches)
	}
	if b.start(keyOf(2), now.Add(time.Minute), time.Minute, false) != time.Minute || b.start(keyOf(3), now.Add(time.Minute), time.Minute, false) != 10*time.Second {
		t.Fatal("wrong aggregate budget")
	}
}

func TestParallelLanePorts(t *testing.T) {
	for lane := range 3 {
		ctx, cancel := context.WithCancel(t.Context())
		received := make(chan int, 2)
		e := evaluation{lane: lane, workers: 2, remaining: 2, seen: map[int]bool{}, test: func(_ context.Context, base int) bool { received <- base; return false }}
		zero := 0
		for worker := range 6 {
			base := 30000 + 64*worker
			r := event{ID: worker + 1, Run: &zero, Lports: fmt.Sprintf("%d-%d", base, base+63), Strategy: `[TCP:flags:PA]-drop-| \/`}
			if err := e.request(ctx, cancel, r, io.Discard); (err == nil) != (worker/2 == lane) {
				t.Fatalf("lane %d port %d: %v", lane, base, err)
			}
		}
		e.group.Wait()
		cancel()
		close(received)
		seen := map[int]bool{}
		for base := range received {
			seen[base] = true
		}
		if !seen[30000+128*lane] || !seen[30064+128*lane] {
			t.Fatal(seen)
		}
	}
}

func TestParallelPauseAndPressure(t *testing.T) {
	m := New(nil, nil)
	m.Activate(Policy{Processes: 3, Workers: 2, Check: func(Key) SkipReason { return Eligible }, VPN: func(context.Context, Key) (net.Conn, error) { panic("unexpected dial") }})
	m.load.last.Available = 128 << 20
	var live []context.Context
	for i := range 3 {
		ctx, cancel := context.WithCancel(t.Context())
		live = append(live, ctx)
		m.jobs[i] = &searchJob{key: keyOf(i), cancel: cancel, workers: 2}
	}
	if s := m.Status(); s.Searches != 3 || s.Capacity != 3 || len(s.Jobs) != 3 {
		t.Fatal(s)
	}
	m.load.cpu = 70
	if m.Status().Capacity != 1 {
		t.Fatal("parallel admission under load")
	}
	if err := m.Pause(true); err != nil {
		t.Fatal(err)
	}
	for _, ctx := range live {
		if ctx.Err() == nil {
			t.Fatal("uncanceled job")
		}
	}
	m.Fence()
	m.Activate(Policy{Processes: 3, Workers: 2})
	m.load.last.Available = 128 << 20
	if s := m.capacity(); s != 1 {
		t.Fatal("parallel admission without VPN")
	}
}
