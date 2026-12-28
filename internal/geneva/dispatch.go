package geneva

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/n0namenull/poxui/internal/stats"
)

// Run owns one dispatcher and one sampler. No job spawns another job.
func (m *Manager) Run(ctx context.Context) {
	defer close(m.done)
	dispatchDone := make(chan struct{})
	go func() { defer close(dispatchDone); m.dispatch(ctx) }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			m.Fence()
			<-dispatchDone
			return
		case now := <-tick.C:
			m.sweep(now)
			m.sample(now)
		}
	}
}
func (m *Manager) Wait() { <-m.done }
func (m *Manager) sample(now time.Time) {
	m.mu.Lock()
	p, c := m.policy, m.cli
	m.mu.Unlock()
	if p == nil {
		return
	}
	var ids []int
	if c != nil {
		ids = c.children()
	}
	sample, ok := stats.ReadPressure("/proc", ids)
	// A short-lived helper can be reaped between the PID snapshot and stat.
	if !ok && len(ids) > 0 {
		if live := c.children(); !slices.Equal(live, ids) {
			sample, ok = stats.ReadPressure("/proc", live)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if p != m.policy {
		return
	}
	stop := m.load.sample(sample, ok)
	if stop != "" {
		m.cancelLocked()
		m.reason = stop
		m.hold = now.Add(time.Minute)
		if stop == "memory" {
			for _, s := range m.slots {
				if s != nil {
					s.cancel()
				}
			}
		}
	}
	if len(m.queue) > 0 || m.slots[0] != nil || m.slots[1] != nil {
		m.notify()
	}
}

// All changes to the executable and queues are serialized here, including
// recovery after a firewall reload and cleanup after cancellation.
func (m *Manager) dispatch(ctx context.Context) {
	var active *session
	var c *runtimeCLI
	installed := false
	cleanup := func() {
		for i := range m.slots {
			m.retire(i)
		}
		if installed {
			m.firewall.RemoveGeneva()
			installed = false
		}
	}
	defer func() {
		cleanup()
		if c != nil {
			c.remove()
		}
	}()
	if len(payload) > 0 && m.firewall != nil {
		m.firewall.RemoveGeneva()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		}
		m.mu.Lock()
		p, check := m.policy, m.checking
		m.checking = false
		m.mu.Unlock()
		if p != active {
			cleanup()
			active = p
			if p == nil {
				if c != nil {
					c.remove()
					c = nil
				}
				m.mu.Lock()
				m.cli = nil
				m.mu.Unlock()
				continue
			}
			if c == nil {
				c, _ = materialize(p.ctx)
			}
			check = true
		}
		if p == nil {
			continue
		}
		if check {
			reason := ""
			if c == nil {
				reason = "binary"
				if len(payload) == 0 {
					reason = "platform"
				}
			} else if m.firewall == nil || p.FWMark&0x33000000 != 0 {
				reason = "firewall"
			} else if !installed || m.firewall.CheckGeneva() != nil {
				if installed {
					m.mu.Lock()
					m.ready = false
					m.mu.Unlock()
					cleanup()
				}
				if m.firewall.PrepareGeneva() != nil {
					reason = "firewall"
					m.firewall.RemoveGeneva()
				} else {
					installed = true
				}
			}
			m.mu.Lock()
			if m.policy == p {
				m.cli = c
				m.ready = installed
				m.unavailable = reason
			}
			m.mu.Unlock()
		}
		m.reap(time.Now())
		m.next(p, c)
	}
}
func (m *Manager) next(p *session, c *runtimeCLI) {
	m.mu.Lock()
	if p != m.policy || m.paused || len(m.queue) == 0 || m.load.last.Total == 0 || !m.load.valid {
		m.mu.Unlock()
		return
	}
	now := time.Now()
	if reason := m.load.admission(); reason != "" {
		m.cancelLocked()
		m.reason = reason
		m.hold = now.Add(time.Minute)
		m.mu.Unlock()
		return
	}
	k := m.queue[0]
	m.queue = m.queue[1:]
	if len(m.queue) != 0 {
		m.notify()
	}
	r := m.entries[k]
	if r == nil || !p.Valid(k) {
		if r != nil && r.state == suspected {
			delete(m.entries, k)
		}
		m.mu.Unlock()
		return
	}
	if !m.budget.check(now) {
		if r.state == suspected {
			delete(m.entries, k)
		}
		m.reason = "budget"
		m.hold = m.budget.nextCheck(now)
		m.rejected += uint64(len(m.queue) + 1)
		m.cancelLocked()
		m.mu.Unlock()
		return
	}
	job, cancel := context.WithCancel(p.ctx)
	m.current = k
	m.abort = cancel
	m.state = "checking"
	m.reason = ""
	m.until = now.Add(15 * time.Second)
	h := m.health
	m.mu.Unlock()
	defer func() {
		cancel()
		m.mu.Lock()
		if m.entries[k] == r && r.state == suspected {
			delete(m.entries, k)
		}
		m.current = Key{}
		m.abort = nil
		m.state = ""
		m.workers = 0
		m.until = time.Time{}
		m.mu.Unlock()
	}()
	control, healthy := h.controls(k, now, p.Valid)
	diagnostic, end := context.WithTimeout(job, 15*time.Second)
	result := diagnose(diagnostic, k, p.VPN != nil, control, healthy, func(ctx context.Context, key Key, vpn bool) outcome {
		var dial vpnDial
		if vpn {
			dial = p.VPN
		}
		return probe(ctx, key, p.Valid, dial, 0, 0)
	}, time.Second)
	end()
	m.mu.Lock()
	if job.Err() != nil || m.entries[k] != r || !p.Valid(k) {
		m.mu.Unlock()
		return
	}
	now = time.Now()
	r.state = result
	r.used = now
	r.slot = -1
	r.expires = now.Add(5 * time.Minute)
	switch result {
	case reachable:
		r.blocked = false
		r.expires = now.Add(30 * time.Minute)
		m.mu.Unlock()
		return
	case inconclusive:
		m.mu.Unlock()
		return
	}
	r.blocked = true
	if !m.ready || c == nil {
		m.mu.Unlock()
		return
	}
	limited := result == probable
	duration := m.budget.start(k, now, p.Timeout, limited)
	if duration <= 0 {
		m.reason = "budget"
		m.mu.Unlock()
		return
	}
	m.state = "searching"
	m.until = now.Add(duration)
	search, stop := context.WithTimeout(job, duration)
	workers := min(p.Workers, runtimeWorkers())
	if limited {
		workers = 1
	}
	m.workers = workers
	var active []string
	for _, s := range m.slots {
		if s.alive() {
			active = append(active, s.strategy)
		}
	}
	m.mu.Unlock()
	strategy, err := c.search(search, k, workers, limited, active, p.Valid)
	index := -1
	if err == nil {
		index, err = m.confirm(search, p, c, k, strategy)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	defer stop()
	now = time.Now()
	ok := err == nil && search.Err() == nil && m.policy == p && m.ready && p.Valid(k) && m.slots[index].alive()
	m.budget.finish(k, now, p.Cooldown, ok)
	if m.entries[k] != r {
		return
	}
	if ok {
		r.slot = index
		r.expires = now.Add(30 * time.Minute)
		return
	}
	r.expires = now.Add(p.Cooldown)
	if m.reason == "" {
		m.reason = "failed"
		if errors.Is(search.Err(), context.DeadlineExceeded) {
			m.reason = "timeout"
		} else if errors.Is(err, errCapacity) {
			m.reason = "capacity"
		}
	}
}
