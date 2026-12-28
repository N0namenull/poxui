package netfilter

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenevaMarkConflicts(t *testing.T) {
	for rule, conflict := range map[string]bool{
		"0: from all lookup local":                              false,
		"100: from all fwmark 0x1/0x1 lookup 100":               false,
		"100: from all fwmark 0x12 lookup 10":                   false,
		"100: from all fwmark 0x11000000 lookup vpn":            true,
		"100: from all fwmark 0x10000000/0xf0000000 lookup vpn": true,
		"100: from all fwmark 0x20000000 lookup vpn":            true,
		"100: from all fwmark 0x0/0x0 lookup vpn":               true,
		"100: from all fwmark 0x12000000/bad lookup vpn":        true,
		"100: from all fwmark 0x13000000 lookup vpn":            true,
		"100: from all fwmark 0x14000000/0xf0000000 lookup vpn": true,
		"100: from all fwmark 0x15000000 lookup vpn":            false,
		"100: from all fwmark 0x21000000 lookup vpn":            false,
		"100: not from all fwmark 0x1 lookup vpn":               true,
	} {
		if genevaPolicyConflict(rule) != conflict {
			t.Errorf("unexpected mark admission: %s", rule)
		}
	}
}

func TestGenevaReservedPorts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tcp")
	if checkGenevaPorts(path) == nil {
		t.Fatal("accepted missing socket inventory")
	}
	for _, tc := range []struct {
		port  int
		state string
		busy  bool
	}{{29999, "0A", false}, {30000, "0A", true}, {30127, "01", true}, {30128, "01", true}, {30255, "0A", true},
		{30256, "01", true}, {30383, "01", true}, {30384, "01", false}, {30064, "06", false}} {
		data := fmt.Sprintf("sl local_address rem_address st\n0: 00000000:%04X 00000000:0000 %s\n", tc.port, tc.state)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if (checkGenevaPorts(path) != nil) != tc.busy {
			t.Fatal(tc)
		}
	}
}

func TestGenevaPlanHasThreeLanes(t *testing.T) {
	plan := GenevaPlan()
	for _, want := range []string{"--sport 30000:30127", "--sport 30128:30255", "--sport 30256:30383", "--queue-num 322", "--queue-num 323", "--queue-num 324", "0x13000000", "0x14000000"} {
		if !strings.Contains(plan, want) {
			t.Errorf("dry run missing %q", want)
		}
	}
}
