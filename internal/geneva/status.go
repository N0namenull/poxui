package geneva

import "time"

type Decisions struct {
	VPN    uint64 `json:"vpn"`
	Direct uint64 `json:"direct"`
	Block  uint64 `json:"block"`
	Geneva uint64 `json:"geneva"`
}
type Status struct {
	State     string         `json:"state"`
	Reason    string         `json:"reason"`
	Workers   int            `json:"workers"`
	Effective int            `json:"effective_workers"`
	Queued    int            `json:"queued"`
	Slots     int            `json:"active_slots"`
	Retry     int            `json:"retry_after_seconds"`
	Remaining int            `json:"remaining_seconds"`
	RSS       uint64         `json:"child_rss_bytes"`
	Decisions Decisions      `json:"decisions"`
	Rejected  uint64         `json:"rejected"`
	Detection map[string]int `json:"detection"`
}

func EmptyStatus() Status {
	return Status{State: "disabled", Reason: "none", Workers: 1, Detection: map[string]int{confirmed: 0, suspected: 0, probable: 0, inconclusive: 0, reachable: 0}}
}
func seconds(until, now time.Time) int {
	return max(0, int((until.Sub(now)+time.Second-1)/time.Second))
}
func (m *Manager) Status() Status {
	st := EmptyStatus()
	if m == nil {
		return st
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.policy
	if p == nil {
		return st
	}
	now := time.Now()
	st.State = "idle"
	st.Workers = p.Workers
	st.Effective = min(p.Workers, runtimeWorkers())
	if m.workers > 0 {
		st.Effective = m.workers
	}
	st.RSS = m.load.last.Children
	st.Decisions = m.decisions
	st.Queued = len(m.queue)
	st.Rejected = m.rejected
	st.Remaining = seconds(m.until, now)
	st.Retry = seconds(m.hold, now)
	for _, r := range m.entries {
		if r.expires.IsZero() || r.expires.After(now) {
			st.Detection[r.state]++
		}
		if r.blocked && r.slot < 0 {
			delay := seconds(r.expires, now)
			if delay > 0 && (st.Retry == 0 || delay < st.Retry) {
				st.Retry = delay
			}
		}
	}
	for _, s := range m.slots {
		if s.alive() {
			st.Slots++
		}
	}
	switch {
	case m.paused:
		st.State = "paused"
		st.Reason = "stopped"
	case m.state != "":
		st.State = m.state
	case m.unavailable != "":
		st.State = "unavailable"
		st.Reason = m.unavailable
	case st.Retry > 0:
		st.State = "cooldown"
		if m.reason != "" {
			st.Reason = m.reason
		}
	}
	return st
}
