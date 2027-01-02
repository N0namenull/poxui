package geneva

import (
	"context"
	"errors"
	"net"
	"runtime"
	"slices"
	"sync"
	"time"
)

// Policy contains immutable, generation-scoped capabilities. It cannot resolve
// names or request an arbitrary route through the engine.
type Policy struct {
	FWMark            uint32
	Workers           int
	Processes         int
	Timeout, Cooldown time.Duration
	Check             func(Key) SkipReason
	VPN               vpnDial
}

func (p *Policy) Valid(k Key) bool { return p.Check(k) == Eligible }

type Firewall interface {
	PrepareGeneva() error
	CheckGeneva() error
	RemoveGeneva() error
}
type record struct {
	state         string
	lastPath      string
	slot          int
	expires, used time.Time
	blocked       bool
}
type session struct {
	Policy
	ctx    context.Context
	cancel context.CancelFunc
}

type searchJob struct {
	key     Key
	cancel  context.CancelFunc
	until   time.Time
	workers int
}

// The dispatcher owns lane allocation and joins all lanes before firewall teardown.
// slotMu protects runtime assignments across probes; never acquire it under mu.
type Manager struct {
	detector
	mu                      sync.Mutex
	firewall                Firewall
	packets                 func(int) (uint64, error)
	wake                    chan struct{}
	done                    chan struct{}
	generation              uint64
	policy                  *session
	entries                 map[Key]*record
	queue                   []Key
	jobs                    [3]*searchJob
	running                 sync.WaitGroup
	slotMu                  sync.RWMutex
	history                 strategyHistory
	reused                  uint64
	hold                    time.Time
	reason, unavailable     string
	paused, checking, ready bool
	cli                     *runtimeCLI
	slots                   [2]*slot
	health                  health
	budget                  budget
	load                    pressure
	rejected                uint64
	decisions               Decisions
	connected               uint64
	dns                     dnsWindow
	observed                uint64
	skipped                 Skipped
}

func New(f Firewall, packets func(int) (uint64, error)) *Manager {
	m := &Manager{firewall: f, packets: packets, wake: make(chan struct{}, 1), done: make(chan struct{})}
	m.signal = m.recordResult
	return m
}
func (m *Manager) notify() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}
func (m *Manager) cancelLocked() {
	for _, j := range m.jobs {
		if j != nil {
			j.cancel()
		}
	}
	m.clearQueue()
}
func (m *Manager) clearQueue() {
	for _, k := range m.queue {
		if r := m.entries[k]; r != nil && r.state == suspected {
			delete(m.entries, k)
		}
	}
	m.queue = nil
}

// Fence can be called while Apply owns the engine lock. No process wait or
// filesystem operation runs here. Old handlers cannot enqueue new work.
func (m *Manager) Fence() { m.mu.Lock(); defer m.mu.Unlock(); m.fenceLocked() }
func (m *Manager) fenceLocked() {
	m.generation++
	m.cancelLocked()
	if m.policy != nil {
		m.policy.cancel()
	}
	m.policy = nil
	m.entries = nil
	m.dns = dnsWindow{}
	m.health = health{}
	m.load = pressure{}
	m.ready = false
	m.notify()
}
func runtimeWorkers() int { return min(2, runtime.NumCPU()) }
func (m *Manager) Activate(p Policy) {
	if p.Processes == 0 {
		p.Processes = 2
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.policy != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.policy = &session{p, ctx, cancel}
	m.budget.parallel = p.Processes == 3 && p.VPN != nil
	m.entries = make(map[Key]*record)
	m.unavailable = "binary"
	m.notify()
}
func (m *Manager) Pause(pause bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.policy == nil {
		return errors.New("Geneva disabled")
	}
	m.paused = pause
	if pause {
		m.cancelLocked()
	}
	return nil
}
func (m *Manager) Check() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.policy != nil {
		m.checking = true
		m.notify()
	}
}
func (m *Manager) recordResult(k Key, gen uint64, v outcome) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.policy
	if p == nil || gen != m.generation || m.paused || !p.Valid(k) {
		return
	}
	now := time.Now()
	if v == success {
		m.health.add(k, now)
		if r := m.entries[k]; r != nil && r.state == suspected {
			delete(m.entries, k)
			if j := m.busy(k); j != nil && j.key == k {
				j.cancel()
			}
			if i := slices.Index(m.queue, k); i >= 0 {
				m.queue = slices.Delete(m.queue, i, i+1)
			}
		}
		return
	}
	if v == failed || v == restricted {
		m.enqueue(k, now)
	}
}
func (m *Manager) busy(k Key) *searchJob {
	for _, j := range m.jobs {
		if j != nil && j.key.name() == k.name() {
			return j
		}
	}
	return nil
}
func (m *Manager) capacity() int {
	if m.policy == nil || m.policy.VPN == nil || m.load.cpu >= 65 || m.load.last.Available < 80<<20 || m.load.last.RSS+m.load.last.Children >= 80<<20 {
		return 1
	}
	return min(len(m.jobs), m.policy.Processes)
}
func (m *Manager) enqueue(k Key, now time.Time) {
	if m.paused || now.Before(m.hold) || m.budget.blocked(k, now) || m.busy(k) != nil || slices.ContainsFunc(m.queue, func(q Key) bool { return q.name() == k.name() }) {
		return
	}
	r := m.entries[k]
	if r != nil && now.Before(r.expires) && r.state != reachable {
		return
	}
	if len(m.queue) >= 32 {
		m.rejected++
		return
	}
	if r == nil && len(m.entries) >= 128 {
		var victim Key
		var oldest time.Time
		for key, v := range m.entries {
			if m.busy(key) != nil || slices.Contains(m.queue, key) {
				continue
			}
			if !v.expires.After(now) {
				victim = key
				break
			}
			if v.state == reachable && (oldest.IsZero() || v.used.Before(oldest)) {
				victim = key
				oldest = v.used
			}
		}
		if victim.Host == "" {
			m.rejected++
			return
		}
		delete(m.entries, victim)
	}
	if r == nil || !r.blocked {
		m.entries[k] = &record{state: suspected, slot: -1, used: now}
	}
	m.queue = append(m.queue, k)
	m.notify()
}

// Skip records connections that could not supply a key for Decide.
func (m *Manager) Skip(reason SkipReason) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.policy != nil {
		m.skipped.add(reason)
	}
}

func (m *Manager) Decide(k Key, discover bool) Decision {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.policy
	d := Decision{Path: "vpn", Slot: -1, Generation: m.generation}
	if discover {
		d.Path = "direct"
	}
	if p == nil {
		return d
	}
	now := time.Now()
	r := m.entries[k]
	reason := p.Check(k)
	m.dns.observe(now, reason)
	valid := reason == Eligible
	if !valid {
		m.skipped.add(reason)
	}
	if r != nil && r.blocked {
		if !valid {
			// A later DNS reply must not resurrect a revoked assignment.
			r.slot = -1
		}
		if valid || now.Before(r.expires) {
			d.Path = "vpn"
		}
	}
	if valid {
		switch {
		case r != nil && now.Before(r.expires):
			r.used = now
			if r.state == reachable {
				d.Path = "direct"
				d.Observe = discover
			} else if r.slot >= 0 && m.ready && m.slots[r.slot].alive() {
				d.Path = "geneva"
				d.Slot = r.slot
			} else if d.Path == "direct" {
				d.Observe = true
			}
		case !discover || r != nil && r.blocked:
			m.enqueue(k, now)
		default:
			d.Observe = true
		}
	}
	if d.Path == "vpn" && p.VPN == nil {
		d.Path = "block"
	}
	if d.Observe {
		m.observed++
	}
	// A slot selection is tentative until the marked dial completes.
	if r != nil && r.blocked && d.Path != "geneva" {
		r.lastPath = d.Path
	}
	switch d.Path {
	case "direct":
		m.decisions.Direct++
	case "vpn":
		m.decisions.VPN++
	case "block":
		m.decisions.Block++
	case "geneva":
		m.decisions.Geneva++
	}
	return d
}

// DialContext accounts only client dials, never strategy verification probes.
func (m *Manager) DialContext(ctx context.Context, k Key, d Decision) (net.Conn, error) {
	m.mu.Lock()
	r := m.entries[k]
	if r == nil || d.Generation != m.generation {
		m.mu.Unlock()
		return nil, net.ErrClosed
	}
	index := d.Slot
	s := m.slots[index]
	if r.slot != index || !m.ready || !s.alive() || !m.policy.Valid(k) || !r.expires.After(time.Now()) {
		m.recordFallback(r)
		m.mu.Unlock()
		return nil, net.ErrClosed
	}
	s.dialing.Add(1)
	m.mu.Unlock()
	defer s.dialing.Done()
	c, err := s.dial(ctx, k, index)
	m.mu.Lock()
	if err == nil && m.entries[k] == r && r.slot == index && m.ready && s.alive() && m.slots[index] == s && r.expires.After(time.Now()) && m.policy.Valid(k) {
		flow := m.attachClient(k, r, s, c)
		m.mu.Unlock()
		return flow, nil
	}
	if m.entries[k] == r {
		m.recordFallback(r)
		if err != nil {
			r.slot = -1
		}
	}
	m.mu.Unlock()
	if err == nil {
		c.Close()
		err = net.ErrClosed
	}
	return nil, err
}

// attachClient runs under mu after revalidating the slot and DNS binding.
func (m *Manager) attachClient(k Key, r *record, s *slot, c net.Conn) *markedConn {
	flow := &markedConn{Conn: c}
	flow.release = func(failed bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(s.flows, flow)
		s.last = time.Now()
		if failed && m.entries[k] == r {
			r.slot = -1
		}
	}
	s.flows[flow] = struct{}{}
	m.connected++
	r.lastPath = "geneva"
	s.last = time.Now()
	return flow
}

// The engine uses the configured fallback on every rejected marked dial.
func (m *Manager) recordFallback(r *record) {
	r.lastPath = "vpn"
	if m.policy.VPN == nil {
		r.lastPath = "block"
	}
}
