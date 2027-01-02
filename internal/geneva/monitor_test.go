package geneva

import (
	"context"
	"net"
	"slices"
	"testing"
	"time"
)

func TestDNSWindowExpiresWithoutTraffic(t *testing.T) {
	var w dnsWindow
	now := time.Now()
	w.observe(now, MissingDNS)
	w.observe(now, Protected)
	w.observe(now.Add(time.Second), Eligible)
	if got := w.counts(now.Add(299 * time.Second)); got != (DNSCounts{Checked: 2, Missing: 1}) {
		t.Fatal(got)
	}
	now = now.Add(5 * time.Minute)
	if got := w.counts(now); got != (DNSCounts{Checked: 1}) {
		t.Fatal(got)
	}
	w.observe(now, Eligible)
	if got := w.counts(now); got != (DNSCounts{Checked: 2}) {
		t.Fatal(got)
	}
	if got := w.counts(now.Add(time.Hour)); got != (DNSCounts{}) {
		t.Fatal(got)
	}
}

func TestMonitorShowsOnlyLiveRestrictions(t *testing.T) {
	m := New(nil, nil)
	m.Activate(Policy{Check: func(Key) SkipReason { return MissingDNS }})
	defer m.Fence()
	now := time.Now()
	for i, state := range []string{confirmed, probable, suspected, reachable, inconclusive, confirmed} {
		m.entries[keyOf(i)] = &record{state: state, blocked: i < 2, slot: -1, expires: now.Add(time.Minute)}
	}
	m.entries[keyOf(5)].expires = now
	m.Decide(keyOf(1), true)
	m.Skip(HiddenName)
	st := m.Status()
	want := []RouteStatus{{"host0.test", 443, confirmed, ""}, {"host1.test", 443, probable, "block"}}
	if !slices.Equal(st.Routes, want) || st.DNSWindow != (DNSCounts{Checked: 1, Missing: 1}) {
		t.Fatal(st)
	}
	m.Fence()
	m.Activate(Policy{Check: func(Key) SkipReason { return Eligible }})
	if st := m.Status(); len(st.Routes) != 0 || st.DNSWindow.Checked != 0 {
		t.Fatal(st)
	}
}

func TestMonitorSeparatesSlotSelectionFromClientUse(t *testing.T) {
	m := New(nil, nil)
	m.Activate(Policy{Check: func(Key) SkipReason { return Eligible }, VPN: func(context.Context, Key) (net.Conn, error) {
		t.Fatal("monitoring must not dial the VPN")
		return nil, net.ErrClosed
	}})
	defer m.Fence()
	k := keyOf(1)
	r := &record{state: confirmed, blocked: true, expires: time.Now().Add(time.Minute)}
	s := &slot{ctx: t.Context(), flows: make(map[*markedConn]struct{})}
	m.entries[k], m.slots[0], m.ready = r, s, true
	d := m.Decide(k, true)
	if st := m.Status(); st.Decisions.Geneva != 1 || st.Connected != 0 || st.Routes[0].Path != "" {
		t.Fatal(st)
	}
	m.ready = false
	if _, err := m.DialContext(t.Context(), k, d); err == nil {
		t.Fatal("retired slot accepted a client")
	}
	if st := m.Status(); st.Routes[0].Path != "vpn" || st.Connected != 0 {
		t.Fatal(st)
	}
	m.ready = true
	m.Decide(k, true)
	client, peer := net.Pipe()
	defer peer.Close()
	m.mu.Lock()
	flow := m.attachClient(k, r, s, client)
	m.mu.Unlock()
	flow.Close()
	if st := m.Status(); st.Connected != 1 || st.Routes[0].Path != "geneva" || st.Decisions.Geneva != 2 {
		t.Fatal(st)
	}
}
