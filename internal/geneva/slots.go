package geneva

import (
	"context"
	"errors"
	"time"
)

var errCapacity = errors.New("no free Geneva slot")

// Retirement is exclusive. A mark cannot be reused until every
// in-flight dial and child process from the previous assignment has exited.
func (m *Manager) retire(i int) {
	m.mu.Lock()
	s := m.slots[i]
	if s == nil {
		m.mu.Unlock()
		return
	}
	m.slots[i] = nil
	s.cancel()
	for _, r := range m.entries {
		if r.slot == i {
			r.slot = -1
		}
	}
	flows := s.flows
	s.flows = nil
	m.mu.Unlock()
	for f := range flows {
		f.Close()
	}
	s.dialing.Wait()
	<-s.done
}
func (m *Manager) reap(now time.Time) {
	for i := range m.slots {
		m.mu.Lock()
		s := m.slots[i]
		if s == nil {
			m.mu.Unlock()
			continue
		}
		remove := !s.alive()
		if !remove && len(s.flows) == 0 && now.Sub(s.last) >= time.Minute {
			remove = true
			for _, r := range m.entries {
				if r.slot == i && r.expires.After(now) {
					remove = false
					break
				}
			}
		}
		m.mu.Unlock()
		if remove {
			m.retire(i)
		}
	}
}
func (m *Manager) choose(strategy string) (index int, reuse bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	index = -1
	for i, s := range m.slots {
		if s.alive() && s.strategy == strategy {
			return i, true
		}
		if s == nil {
			index = i
			continue
		}
		if len(s.flows) == 0 && (index < 0 || m.slots[index] != nil && s.last.Before(m.slots[index].last)) {
			index = i
		}
	}
	if index >= 0 && m.slots[index] != nil {
		m.slots[index].cancel()
	}
	return index, false
}
func (m *Manager) tryActive(ctx context.Context, p *session, k Key) (int, []string) {
	var tried []string
	for i, s := range m.slots {
		if !s.alive() || ctx.Err() != nil {
			continue
		}
		tried = append(tried, s.strategy)
		if m.verifySlot(ctx, p, k, i) {
			return i, tried
		}
		if ctx.Err() == nil && s.alive() && p.Valid(k) {
			m.history.record(k, s.strategy, false)
		}
	}
	return -1, tried
}

func (m *Manager) verifySlot(ctx context.Context, p *session, k Key, i int) bool {
	before, err := m.packets(i)
	if err != nil || probe(ctx, k, p.Valid, nil, slotMark(i), 0) != success {
		return false
	}
	after, err := m.packets(i)
	return err == nil && after > before && m.slots[i].alive()
}

func (m *Manager) confirm(ctx context.Context, p *session, c *runtimeCLI, k Key, strategy string) (int, error) {
	if ctx.Err() != nil || !p.Valid(k) {
		return -1, context.Canceled
	}
	i, reuse := m.choose(strategy)
	if i < 0 {
		return -1, errCapacity
	}
	if !reuse {
		m.retire(i)
		s, err := c.runSlot(p.ctx, ctx, i, strategy)
		if err != nil {
			return -1, err
		}
		m.mu.Lock()
		m.slots[i] = s
		m.mu.Unlock()
	}
	if m.verifySlot(ctx, p, k, i) {
		return i, nil
	}
	if !reuse {
		m.retire(i)
	}
	return -1, errors.New("Geneva confirmation failed")
}
