package daemon

import (
	"github.com/miekg/dns"
	"github.com/n0namenull/poxui/internal/compile"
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
	if st := d.geneva.Status(); st.Observed != 1 || st.Skipped.DNS != 1 || st.Skipped.Protected != 4 {
		t.Fatalf("unexpected admission counts without VPN: observed %d, skipped %+v", st.Observed, st.Skipped)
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

func TestGenevaLocalOverridesAndUnsafePlan(t *testing.T) {
	cfg := quietConfig(t)
	cfg.Geneva = &model.Geneva{Enabled: true}
	cfg.Groups = []model.Group{{Name: "sites", Target: model.TargetGeneva, Entries: []string{"example.test"}}}
	cfg.DNS.Records = []model.DNSRecord{{Name: "printer.example.test", IP: "192.0.2.1"}, {Name: "*.home.example.test", IP: "192.0.2.2"}}
	d := newMemoryDaemon(t, filepath.Join(t.TempDir(), "config.yaml"), &gateRunner{})
	d.cfg, d.planOn = cfg, true
	d.domainFallback.Store(compile.NewDNSFallbackMatcher(cfg))
	d.enableGeneva()
	defer d.fenceGeneva()
	k := geneva.Key{Addr: netip.MustParseAddrPort("198.51.100.1:443")}
	for _, name := range []string{"printer.example.test", "nas.home.example.test", "home.example.test"} {
		k.Host = name
		d.domains.ObserveAtState(name, dnsAnswer(name+".", 300, "198.51.100.1"), "observed", time.Now())
		if got := d.geneva.Decide(k, true).Observe; got != (name == "home.example.test") {
			t.Fatalf("observation for %s with cached public address: %v", name, got)
		}
	}
	d.discardUnsafePlanLocked(t.Context())
	if d.geneva.Decide(k, true).Observe || d.geneva.Status().State != "disabled" {
		t.Fatal("Geneva still active after unsafe route was detached")
	}
}
