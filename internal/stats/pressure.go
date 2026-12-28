package stats

import (
	"path/filepath"
	"strconv"
)

// Pressure samples the router, daemon and managed children in one procfs pass.
type Pressure struct{ Idle, Total, Available, RSS, Children uint64 }

func ReadPressure(root string, pids []int) (Pressure, bool) {
	var p Pressure
	var ok bool
	p.Idle, p.Total, ok = readCPU(filepath.Join(root, "stat"))
	if !ok {
		return p, false
	}
	_, kb, ok := readMem(filepath.Join(root, "meminfo"))
	if !ok || kb == 0 {
		return p, false
	}
	p.Available = kb << 10
	_, p.RSS, ok = readProcess(filepath.Join(root, "self", "stat"))
	if !ok {
		return p, false
	}
	for _, pid := range pids {
		_, rss, ok := readProcess(filepath.Join(root, strconv.Itoa(pid), "stat"))
		if !ok {
			return p, false
		}
		p.Children += rss
	}
	return p, true
}
