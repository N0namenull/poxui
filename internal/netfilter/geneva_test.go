package netfilter

import (
	"fmt"
	"os"
	"path/filepath"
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
	}{{29999, "0A", false}, {30000, "0A", true}, {30127, "01", true}, {30128, "01", false}, {30064, "06", false}} {
		data := fmt.Sprintf("sl local_address rem_address st\n0: 00000000:%04X 00000000:0000 %s\n", tc.port, tc.state)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if (checkGenevaPorts(path) != nil) != tc.busy {
			t.Fatal(tc)
		}
	}
}
