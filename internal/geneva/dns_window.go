package geneva

import "time"

// DNSCounts covers only client decisions that could check a name/address pair.
type DNSCounts struct {
	Checked uint64 `json:"checked"`
	Missing uint64 `json:"missing"`
}

// One bucket per monotonic second, independent of traffic volume and NTP jumps.
type dnsWindow struct {
	start   time.Time
	buckets [300]struct {
		second int64
		DNSCounts
	}
}

func (w *dnsWindow) observe(now time.Time, reason SkipReason) {
	if reason != Eligible && reason != MissingDNS {
		return
	}
	if w.start.IsZero() {
		w.start = now
	}
	second := int64(now.Sub(w.start) / time.Second)
	b := &w.buckets[second%int64(len(w.buckets))]
	if b.second != second {
		b.second = second
		b.DNSCounts = DNSCounts{}
	}
	b.Checked++
	if reason == MissingDNS {
		b.Missing++
	}
}

func (w *dnsWindow) counts(now time.Time) (total DNSCounts) {
	second := int64(now.Sub(w.start) / time.Second)
	for i := range w.buckets {
		b := &w.buckets[i]
		if second-b.second < int64(len(w.buckets)) {
			total.Checked += b.Checked
			total.Missing += b.Missing
		}
	}
	return total
}
