package domaincache

import (
	"fmt"
	"github.com/miekg/dns"
	"net/netip"
	"testing"
	"time"
)

func TestObservationBound(t *testing.T) {
	var o Observations
	now := time.Now()
	ip := netip.MustParseAddr("192.0.2.1")
	for i := 0; i <= 256; i++ {
		n := fmt.Sprintf("www%d.test.", i)
		rr, _ := dns.NewRR(n + " 500 IN A 192.0.2.1")
		o.Observe(n, &dns.Msg{Answer: []dns.RR{rr}}, now)
	}
	if o.HasFreshAddress("www0.test", ip) || !o.HasFreshAddress("WWW256.TEST.", ip) {
		t.Fatal("LRU or normalization")
	}
	for _, ttl := range []int{0, 1} {
		a, _ := dns.NewRR("x.test. 900 IN A 192.0.2.1")
		cn, _ := dns.NewRR(fmt.Sprintf("y.test. %d IN CNAME x.test.", ttl))
		o.Observe("y.test", &dns.Msg{Answer: []dns.RR{cn, a}}, now.Add(-2*time.Second))
		if o.HasFreshAddress("y.test", ip) {
			t.Fatal("expired CNAME")
		}
	}
}
