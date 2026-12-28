package geneva

import (
	"github.com/n0namenull/poxui/internal/stats"
	"slices"
	"time"
)

type attempt struct {
	key      hostPort
	at       time.Time
	duration time.Duration
}
type hostPort struct {
	host string
	port uint16
}

func (k Key) name() hostPort { return hostPort{k.Host, k.Addr.Port()} }

type penalty struct {
	until    time.Time
	failures []time.Time
}
type budget struct {
	parallel  bool
	checks    []time.Time
	searches  []attempt
	penalties map[hostPort]penalty
}

func trimTimes(times []time.Time, cut time.Time) []time.Time {
	for len(times) > 0 && !times[0].After(cut) {
		times = times[1:]
	}
	return times
}

// The three-process profile allows filling two runtime slots plus three
// searches. All profiles share the same 120-second and 24-check hourly caps.
func (b *budget) burstLimit() int {
	if b.parallel {
		return 5
	}
	return 4
}
func (b *budget) nextCheck(now time.Time) time.Time {
	b.checks = trimTimes(b.checks, now.Add(-time.Hour))
	var until time.Time
	if len(b.checks) >= 24 {
		until = b.checks[0].Add(time.Hour)
	}
	if burst := trimTimes(b.checks, now.Add(-time.Minute)); len(burst) >= b.burstLimit() {
		if retry := burst[len(burst)-b.burstLimit()].Add(time.Minute); retry.After(until) {
			until = retry
		}
	}
	return until
}
func (b *budget) check(now time.Time) bool {
	if !b.nextCheck(now).IsZero() {
		return false
	}
	b.checks = append(b.checks, now)
	return true
}
func (b *budget) blocked(k Key, now time.Time) bool {
	p := b.penalties[k.name()]
	return now.Before(p.until) || len(trimTimes(p.failures, now.Add(-24*time.Hour))) >= 2
}
func (b *budget) start(k Key, now time.Time, timeout time.Duration, limited bool) time.Duration {
	if b.blocked(k, now) {
		return 0
	}
	hour := now.Add(-time.Hour)
	b.searches = slices.DeleteFunc(b.searches, func(a attempt) bool { return !a.at.Add(a.duration).After(hour) })
	left := 120 * time.Second
	starts := 0
	for _, a := range b.searches {
		if a.at.After(hour) {
			starts++
		}
		left -= min(a.duration, a.at.Add(a.duration).Sub(hour))
	}
	if starts >= b.burstLimit() || left <= 0 {
		return 0
	}
	if b.penalties == nil {
		b.penalties = make(map[hostPort]penalty)
	}
	for id, p := range b.penalties {
		if !now.Before(p.until) && len(trimTimes(p.failures, now.Add(-24*time.Hour))) == 0 {
			delete(b.penalties, id)
		}
	}
	if limited {
		timeout = min(timeout, 10*time.Second)
		p := b.penalties[k.name()]
		p.until = now.Add(24 * time.Hour)
		b.penalties[k.name()] = p
	}
	// Reserve the full allowance until this particular lane finishes.
	duration := min(left, timeout)
	b.searches = append(b.searches, attempt{at: now, key: k.name(), duration: duration})
	return duration
}
func (b *budget) finish(k Key, now time.Time, cooldown time.Duration, ok bool) {
	for i := len(b.searches) - 1; i >= 0; i-- {
		a := &b.searches[i]
		if a.key == k.name() {
			a.duration = now.Sub(a.at)
			break
		}
	}
	if ok {
		return
	}
	id := k.name()
	p := b.penalties[id]
	p.failures = append(trimTimes(p.failures, now.Add(-24*time.Hour)), now)
	if deadline := now.Add(cooldown); deadline.After(p.until) {
		p.until = deadline
	}
	b.penalties[id] = p
}

type pressure struct {
	last  stats.Pressure
	high  int
	valid bool
	cpu   float64
}

func (p *pressure) sample(next stats.Pressure, ok bool) (stop string) {
	prev := p.last
	p.last = next
	p.valid = ok && prev.Total > 0 && next.Total > prev.Total && next.Idle >= prev.Idle
	if !ok {
		return "memory"
	}
	if p.valid {
		total := next.Total - prev.Total
		p.cpu = 100 * float64(total-min(total, next.Idle-prev.Idle)) / float64(total)
	}
	if next.Available < 48<<20 || next.RSS+next.Children >= 96<<20 {
		return "memory"
	}
	if p.valid && p.cpu >= 90 {
		p.high++
	} else {
		p.high = 0
	}
	if p.high >= 3 {
		return "cpu"
	}
	return ""
}
func (p pressure) admission() string {
	if !p.valid || p.last.Available < 64<<20 || p.last.RSS+p.last.Children >= 96<<20 {
		return "memory"
	}
	if p.cpu >= 80 {
		return "cpu"
	}
	return ""
}
