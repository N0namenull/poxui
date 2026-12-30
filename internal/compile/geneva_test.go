package compile

import (
	"github.com/n0namenull/poxui/internal/model"
	"net/netip"
	"slices"
	"testing"
)

func TestGenevaSplit(t *testing.T) {
	cfg := &model.Config{Geneva: &model.Geneva{Enabled: true}, Groups: []model.Group{{Name: "auto", Target: "geneva", Entries: []string{"*.Example.test."}}, {Name: "direct", Target: "direct-only", Entries: []string{"example.test"}}, {Name: "vpn", Target: "vpn-only", Entries: []string{"example.test"}}, {Name: "existing", Target: "direct", Entries: []string{"192.0.2.1"}}}}
	cfg.Defaults()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	m := NewDomainMatcher(cfg)
	if !m.Match("www.EXAMPLE.test.") || m.Match("badexample.test") {
		t.Fatal("label match")
	}
	for _, enabled := range []bool{false, true} {
		cfg.Geneva.Enabled = enabled
		_, _, groups, _ := groupRuleSets(cfg, t.TempDir(), t.TempDir(), "", nil)
		var named []string
		for _, g := range groups {
			if !g.dns {
				named = append(named, g.target)
			} else if g.target == "geneva" {
				t.Fatal("DNS fallback used Geneva")
			}
		}
		want := []string{"block", "direct", "direct", "block"}
		if enabled {
			want[3] = "geneva"
		}
		if !slices.Equal(named, want) {
			t.Fatalf("targets: %v", named)
		}
		rules := sourceRules([]policy{{mode: model.ModeSplit, source: netip.MustParsePrefix("192.168.10.0/24")}}, groups, nil, model.DiscoverTag)
		_, clients := clientRouting(cfg.Groups, []clientSourceClass{{tag: "split"}}, "", groups, nil, model.DiscoverTag)
		if len(rules) != len(clients) || rules[len(rules)-1]["outbound"] != model.DiscoverTag {
			t.Fatal(rules, clients)
		}
		for i := range rules {
			if rules[i]["outbound"] != clients[i]["outbound"] {
				t.Fatal(i)
			}
		}
	}
}
