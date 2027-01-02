package netfilter

import (
	"strings"
	"testing"
)

func TestOpenWrtDNSPreservesScopeAndBypass(t *testing.T) {
	p := testScopePlan()
	p.Interfaces = append(p.Interfaces, "guest", "lo")
	r := &scopeTestRunner{}
	f := &Firewall{Run: r}
	f.ConfigureOpenWrt(true)
	if err := f.Apply(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	batch := r.batches[len(r.batches)-1]
	if !strings.Contains(batch, "type nat hook prerouting priority -101;") || strings.Count(batch, "redirect to") != 4 {
		t.Fatalf("expected two protocols on each ordinary LAN before fw4: %s", batch)
	}
	for _, in := range []string{"family", "guest"} {
		for _, proto := range []string{"tcp", "udp"} {
			match := `iifname "` + in + `" ip saddr != { 192.0.2.10 } ` + proto + ` dport 53 counter redirect to :15353`
			if !strings.Contains(batch, match) {
				t.Fatalf("missing %s in %s", match, batch)
			}
		}
	}
	// Losing all ordinary interfaces must not leave the old redirection live.
	p.Interfaces = []string{"work"}
	if err := f.Apply(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if got := r.batches[len(r.batches)-1]; !strings.HasSuffix(got, "delete table ip poxui_dns\n") {
		t.Fatalf("stale redirect after ingress removal: %s", got)
	}
}

func TestOpenWrtDNSRejectsWildcard(t *testing.T) {
	p := testScopePlan()
	p.Interfaces = []string{"br-*"}
	if _, err := earlyDNSChains(p); err == nil {
		t.Fatal("wildcard would capture unconfigured networks")
	}
}
