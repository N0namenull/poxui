package geneva

import (
	"cmp"
	"slices"
	"time"
)

// SkipReason identifies where a connection failed admission, without logging destinations.
type SkipReason uint8

const (
	Eligible SkipReason = iota
	Unsupported
	HiddenName
	MissingDNS
	Protected
)

type Skipped struct {
	Unsupported uint64 `json:"unsupported"`
	Name        uint64 `json:"name"`
	DNS         uint64 `json:"dns"`
	Protected   uint64 `json:"protected"`
}

func (s *Skipped) add(reason SkipReason) {
	switch reason {
	case Unsupported:
		s.Unsupported++
	case HiddenName:
		s.Name++
	case MissingDNS:
		s.DNS++
	case Protected:
		s.Protected++
	}
}

type Decisions struct {
	VPN    uint64 `json:"vpn"`
	Direct uint64 `json:"direct"`
	Block  uint64 `json:"block"`
	Geneva uint64 `json:"geneva"`
}
type JobStatus struct {
	Host    string `json:"host"`
	Port    uint16 `json:"port"`
	State   string `json:"state"`
	Workers int    `json:"workers"`
}

func (m *Manager) SetHistoryPath(path string)     { m.history.init(path) }
func (m *Manager) RemoveStrategy(id string) error { return m.history.remove(id) }

// RouteStatus exposes only live detection results, not IPs or browsing history.
type RouteStatus struct {
	Host  string `json:"host"`
	Port  uint16 `json:"port"`
	State string `json:"state"`
	Path  string `json:"path"`
}

type Status struct {
	Processes  int            `json:"processes"`
	Capacity   int            `json:"effective_processes"`
	Searches   int            `json:"active_searches"`
	Jobs       []JobStatus    `json:"jobs"`
	Reused     uint64         `json:"reused"`
	Strategies []StrategyStat `json:"strategies"`
	State      string         `json:"state"`
	Reason     string         `json:"reason"`
	Workers    int            `json:"workers"`
	Effective  int            `json:"effective_workers"`
	Queued     int            `json:"queued"`
	Slots      int            `json:"active_slots"`
	Retry      int            `json:"retry_after_seconds"`
	Remaining  int            `json:"remaining_seconds"`
	RSS        uint64         `json:"child_rss_bytes"`
	Decisions  Decisions      `json:"decisions"`
	Connected  uint64         `json:"connected"`
	DNSWindow  DNSCounts      `json:"dns_window"`
	Routes     []RouteStatus  `json:"routes"`
	Observed   uint64         `json:"observed"`
	Skipped    Skipped        `json:"skipped"`
	Rejected   uint64         `json:"rejected"`
	Detection  map[string]int `json:"detection"`
}

func EmptyStatus() Status {
	return Status{
		State: "disabled", Reason: "none", Processes: 2, Workers: 1,
		Jobs: []JobStatus{}, Strategies: []StrategyStat{}, Routes: []RouteStatus{},
		Detection: map[string]int{confirmed: 0, suspected: 0, probable: 0, inconclusive: 0, reachable: 0},
	}
}
func seconds(until, now time.Time) int {
	return max(0, int((until.Sub(now)+time.Second-1)/time.Second))
}
func (m *Manager) Status() Status {
	st := EmptyStatus()
	if m == nil {
		return st
	}
	if saved := m.history.snapshot(); len(saved) != 0 {
		st.Strategies = saved
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st.Reused = m.reused
	p := m.policy
	if p == nil {
		return st
	}
	now := time.Now()
	st.State = "idle"
	st.Workers = p.Workers
	st.Effective = min(p.Workers, runtimeWorkers())
	st.Processes = p.Processes
	st.Capacity = m.capacity()
	if p.VPN == nil {
		st.Effective = 1
	}
	for _, j := range m.jobs {
		if j == nil {
			continue
		}
		state := "checking"
		if j.workers > 0 {
			state = "searching"
			st.Searches++
			st.Effective = j.workers
		}
		st.Jobs = append(st.Jobs, JobStatus{j.key.Host, j.key.Addr.Port(), state, j.workers})
		st.Remaining = max(st.Remaining, seconds(j.until, now))
	}
	st.RSS = m.load.last.Children
	st.Decisions = m.decisions
	st.Connected = m.connected
	st.DNSWindow = m.dns.counts(now)
	st.Observed = m.observed
	st.Skipped = m.skipped
	st.Queued = len(m.queue)
	st.Rejected = m.rejected
	st.Retry = seconds(m.hold, now)
	for k, r := range m.entries {
		if r.expires.IsZero() || r.expires.After(now) {
			st.Detection[r.state]++
			if r.state == confirmed || r.state == probable {
				st.Routes = append(st.Routes, RouteStatus{k.Host, k.Addr.Port(), r.state, r.lastPath})
			}
		}
		if r.blocked && r.slot < 0 {
			delay := seconds(r.expires, now)
			if delay > 0 && (st.Retry == 0 || delay < st.Retry) {
				st.Retry = delay
			}
		}
	}
	// Multiple addresses can give the same visible result for a domain.
	slices.SortFunc(st.Routes, func(a, b RouteStatus) int {
		return cmp.Or(cmp.Compare(a.Host, b.Host), cmp.Compare(a.Port, b.Port),
			cmp.Compare(a.State, b.State), cmp.Compare(a.Path, b.Path))
	})
	st.Routes = slices.Compact(st.Routes)
	for _, s := range m.slots {
		if s.alive() {
			st.Slots++
		}
	}
	switch {
	case m.paused:
		st.State = "paused"
		st.Reason = "stopped"
	case st.Searches > 0:
		st.State = "searching"
	case len(st.Jobs) > 0:
		st.State = "checking"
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
