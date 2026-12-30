package model

import (
	"strings"
	"testing"
)

func TestGenevaValidation(t *testing.T) {
	for _, s := range []string{"workers: 0", "workers: 3", "workers: 1.5", "processes: 0", "processes: 4", "processes: 2.5", "timeout_seconds: 4", "timeout_seconds: 61", "cooldown_minutes: 4", "cooldown_minutes: 1441"} {
		if _, err := Parse([]byte("geneva: {" + s + "}")); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
	for _, s := range []string{"workers: 1, timeout_seconds: 5, cooldown_minutes: 5", "workers: 2, timeout_seconds: 60, cooldown_minutes: 1440", "processes: 1", "processes: 3"} {
		if _, err := Parse([]byte("geneva: {" + s + "}")); err != nil {
			t.Fatal(err)
		}
	}
	for _, target := range []string{TargetGeneva, TargetVPNOnly, TargetDirectOnly, DiscoverTag} {
		cfg := &Config{Connections: []Connection{{ID: target, Type: ConnLink, Link: "socks5://203.0.113.1:1080"}}, Groups: []Group{{Name: "old", Target: target}}}
		cfg.Defaults()
		if err := cfg.Validate(); err != nil {
			t.Fatal(err)
		}
		cfg.Geneva = &Geneva{}
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "rename") {
			t.Fatal("reserved", target, err)
		}
	}
	for _, s := range []string{"entries: [192.0.2.0/24]", "udp_ports: ['53']", "countries: [US]", "geosite_tags: [news]"} {
		if _, err := Parse([]byte("geneva: {}\ngroups: [{name: test, target: geneva, " + s + "}]")); err == nil {
			t.Error(s)
		}
	}
}

func TestGenevaRedirectPortRange(t *testing.T) {
	cfg := &Config{Geneva: &Geneva{Enabled: true}}
	cfg.Defaults()
	for _, base := range []uint16{29968, 29969, 29999, 30000, 30383, 30384, 65535} {
		cfg.Intercept.TCPPort = base
		if err := cfg.Validate(); err != nil {
			t.Fatalf("existing settings at %d must remain readable: %v", base, err)
		}
		err := cfg.ValidateDraft()
		if base >= 29969 && base <= 30383 {
			if err == nil || !strings.Contains(err.Error(), "Geneva probe ports") {
				t.Errorf("overlap at %d: %v", base, err)
			}
		} else if err != nil {
			t.Errorf("disjoint range at %d: %v", base, err)
		}
	}
	cfg.Geneva.Enabled = false
	cfg.Intercept.TCPPort = 29999
	if err := cfg.ValidateDraft(); err != nil {
		t.Fatal(err)
	}
}
