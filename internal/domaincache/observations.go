package domaincache

import (
	"github.com/miekg/dns"
	"net/netip"
	"sync"
	"time"
)

func fresh(r Record, ip netip.Addr, now time.Time) bool {
	for _, a := range r.Addresses {
		if a.ExpiresAt.After(now) {
			addr, err := netip.ParseAddr(a.IP)
			if err == nil && addr == ip {
				return true
			}
		}
	}
	return false
}
func (c *Cache) HasFreshAddress(name string, ip netip.Addr) bool {
	name = Normalize(name)
	c.mu.Lock()
	defer c.mu.Unlock()
	return fresh(c.records[name], ip, c.now())
}

// Observations is independent from the routing cache: unsolicited names
// cannot evict configured rules or schedule DNS refreshes.
type Observations struct {
	mu    sync.Mutex
	names map[string]*observation
	seq   uint64
}
type observation struct {
	record Record
	used   uint64
}

func (o *Observations) Reset() { o.mu.Lock(); o.names = nil; o.mu.Unlock() }
func (o *Observations) Observe(name string, m *dns.Msg, at time.Time) {
	name = Normalize(name)
	now := time.Now()
	if name == "" || m.Truncated || m.Rcode != dns.RcodeSuccess || !at.Add(5*time.Minute).After(now) {
		return
	}
	r := answerRecord(name, m, "observed", at, now)
	if r.Limited || r.Error != "" {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	old := o.names[name]
	if old != nil && old.record.CheckedAt.After(at) {
		return
	}
	if len(r.Addresses) == 0 {
		delete(o.names, name)
		return
	}
	if o.names == nil {
		o.names = make(map[string]*observation)
	}
	if old == nil && len(o.names) >= 256 {
		var victim string
		var oldest uint64
		for k, v := range o.names {
			if victim == "" || v.used < oldest {
				oldest = v.used
				victim = k
			}
		}
		delete(o.names, victim)
	}
	o.seq++
	o.names[name] = &observation{r, o.seq}
}
func (o *Observations) HasFreshAddress(name string, ip netip.Addr) bool {
	name = Normalize(name)
	o.mu.Lock()
	defer o.mu.Unlock()
	v := o.names[name]
	if v == nil {
		return false
	}
	now := time.Now()
	if !v.record.CheckedAt.Add(5 * time.Minute).After(now) {
		delete(o.names, name)
		return false
	}
	if !fresh(v.record, ip, now) {
		return false
	}
	o.seq++
	v.used = o.seq
	return true
}
