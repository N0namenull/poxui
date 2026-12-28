package daemon

import (
	"github.com/miekg/dns"
	"github.com/n0namenull/poxui/internal/geneva"
	"github.com/n0namenull/poxui/internal/model"
	"github.com/n0namenull/poxui/internal/netfilter"
	"net/netip"
	"path/filepath"
	"testing"
	"time"
)

func TestGenevaAdmission(t *testing.T) {
	cfg := quietConfig(t)
	cfg.Geneva = &model.Geneva{Enabled: true}
	d := newMemoryDaemon(t, filepath.Join(t.TempDir(), "config.yaml"), &gateRunner{})
	d.cfg = cfg
	d.planOn = true
	d.plan.Bypass = netfilter.DefaultBypass()
	d.plan.ProtectedPrefixes = []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")}
	d.enableGeneva()
	defer d.fenceGeneva()
	for _, ip := range []string{"192.168.1.1", "203.0.113.1", "198.51.100.1"} {
		k := geneva.Key{Host: "example.test", Addr: netip.AddrPortFrom(netip.MustParseAddr(ip), 443)}
		if d.geneva.Decide(k, true).Observe {
			t.Fatal("missing DNS", ip)
		}
		rr, _ := dns.NewRR("example.test. 30 IN A " + ip)
		d.observations.Observe(k.Host, &dns.Msg{Answer: []dns.RR{rr}}, time.Now())
		if got := d.geneva.Decide(k, true).Observe; got != (ip == "198.51.100.1") {
			t.Fatal(ip, got)
		}
	}
	next := cfg.Clone()
	next.Groups = []model.Group{{Target: model.TargetVPNOnly, Name: "force", Entries: []string{"example.test"}}}
	if sameRouting(cfg, next, d.plan, d.plan) {
		t.Fatal("new exception did not fence old policy")
	}
	d.fenceGeneva()
	if d.geneva.Status().State != "disabled" {
		t.Fatal("stale policy")
	}
}
