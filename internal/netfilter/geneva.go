package netfilter

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Only sockets explicitly marked by the local dialer enter these queues.
// Generated packets are untracked but never pass through a queue a second time.
var genevaJumps = [...]Jump{{"raw", "OUTPUT", "POXUI_GNV_RAW"}, {"mangle", "OUTPUT", "POXUI_GNV_OUT"}}

const genevaTCP = "-p tcp -m multiport --dports 80,443 -m mark --mark "
const genevaWindow = " -m connbytes --connbytes 1:12 --connbytes-dir original --connbytes-mode packets -j NFQUEUE --queue-num "

// Three isolated search lanes: marks 0x12000000/0x13000000/0x14000000,
// queues 322/323/324, local probe ports 30000+128*lane..30127+128*lane.
const genevaLanes = 3
const genevaProbePorts = 128

func genevaLaneRule(lane int) string {
	return genevaTCP + fmt.Sprintf("0x%x", 0x12000000+uint64(lane)*0x01000000) +
		fmt.Sprintf(" -m tcp --sport %d:%d", 30000+genevaProbePorts*lane, 30000+genevaProbePorts*lane+genevaProbePorts-1) +
		genevaWindow + strconv.Itoa(322+lane)
}

var genevaRules = [...][]string{
	{genevaTCP + "0x20000000 -j CT --notrack"},
	{genevaTCP + "0x10000000" + genevaWindow + "320",
		genevaTCP + "0x11000000" + genevaWindow + "321",
		genevaLaneRule(0),
		genevaLaneRule(1),
		genevaLaneRule(2)},
}

// GenevaPlan is separate from the mandatory interception transaction.
func GenevaPlan() string {
	var b strings.Builder
	for i, j := range genevaJumps {
		fmt.Fprintf(&b, "*%s\n:%s - [0:0]\n-F %s\n", j.Table, j.To, j.To)
		for _, rule := range genevaRules[i] {
			fmt.Fprintf(&b, "-A %s %s\n", j.To, rule)
		}
		fmt.Fprintf(&b, "COMMIT\n# -I OUTPUT 1 -j %s\n", j.To)
	}
	return b.String()
}

const queueFile = "/proc/net/netfilter/nfnetlink_queue"

// The eighth column is the per-queue packet sequence, not queue depth.
func queueState(slot int) (uint64, bool, error) {
	f, err := os.Open(queueFile)
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 8 {
			return 0, false, errors.New("invalid NFQUEUE counters")
		}
		q, err := strconv.Atoi(fields[0])
		if err != nil {
			return 0, false, err
		}
		if (slot < 0 && q >= 320 && q <= 321+genevaLanes) || q == 320+slot && slot >= 0 {
			n, err := strconv.ParseUint(fields[7], 10, 64)
			return n, true, err
		}
	}
	return 0, false, s.Err()
}

func GenevaPackets(slot int) (uint64, error) {
	n, found, err := queueState(slot)
	if err == nil && !found {
		err = errors.New("Geneva queue unavailable")
	}
	return n, err
}

// Check IPv4 rules against the complete value under the rule's own mask.
func genevaPolicyConflict(rules string) bool {
	for line := range strings.SplitSeq(rules, "\n") {
		fields := strings.Fields(line)
		for i, field := range fields {
			if field != "fwmark" {
				continue
			}
			if i+1 == len(fields) {
				return true
			}
			value, mask, masked := strings.Cut(fields[i+1], "/")
			if !masked {
				mask = "0xffffffff"
			}
			v, e1 := strconv.ParseUint(value, 0, 32)
			m, e2 := strconv.ParseUint(mask, 0, 32)
			if e1 != nil || e2 != nil || strings.Contains(line, " not ") {
				return true
			}
			if 0x20000000&m == v&m {
				return true
			}
			for i := range 2 + genevaLanes {
				mark := 0x10000000 + uint64(i)*0x01000000
				if mark&m == v&m {
					return true
				}
			}
		}
	}
	return false
}

func checkGenevaPorts(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Scan() // header
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 4 {
			return errors.New("invalid TCP socket inventory")
		}
		_, port, _ := strings.Cut(fields[1], ":")
		n, err := strconv.ParseUint(port, 16, 16)
		if err != nil {
			return err
		}
		if n >= 30000 && n < 30000+genevaProbePorts*genevaLanes && fields[3] != "06" {
			return errors.New("Geneva probe port in use")
		}
	}
	return s.Err()
}

func (f *Firewall) genevaPrerequisites(ctx context.Context) error {
	acct, err := os.ReadFile("/proc/sys/net/netfilter/nf_conntrack_acct")
	if err != nil || strings.TrimSpace(string(acct)) != "1" {
		return errors.New("conntrack accounting unavailable")
	}
	runner, ok := f.Run.(interface {
		Capture(context.Context, string, ...string) ([]byte, error)
	})
	if !ok {
		return errors.New("policy routing inventory unavailable")
	}
	rules, err := runner.Capture(ctx, "ip", "-4", "rule", "show")
	if err != nil {
		return err
	}
	if genevaPolicyConflict(string(rules)) {
		return errors.New("Geneva mark conflicts with policy routing")
	}
	return nil
}

func (f *Firewall) PrepareGeneva() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.genevaPrerequisites(ctx); err != nil {
		return err
	}
	if _, busy, err := queueState(-1); err != nil {
		return err
	} else if busy {
		return errors.New("Geneva queue in use")
	}
	if err := checkGenevaPorts("/proc/net/tcp"); err != nil {
		return err
	}
	if err := checkGenevaPorts("/proc/net/tcp6"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	plan := GenevaPlan()
	if err := f.restore(ctx, plan, "--test"); err != nil {
		return err
	}
	if err := f.restore(ctx, plan); err != nil {
		return err
	}
	for _, j := range genevaJumps {
		if f.Run.Run(ctx, "", f.IPTables, "-w", "-t", j.Table, "-C", j.From, "-j", j.To) == nil {
			continue
		}
		if err := f.Run.Run(ctx, "", f.IPTables, "-w", "-t", j.Table, "-I", j.From, "1", "-j", j.To); err != nil {
			return err
		}
	}
	return f.checkGenevaRules(ctx)
}

func (f *Firewall) checkGenevaRules(ctx context.Context) error {
	for i, j := range genevaJumps {
		if err := f.Run.Run(ctx, "", f.IPTables, "-w", "-t", j.Table, "-C", j.From, "-j", j.To); err != nil {
			return err
		}
		for _, rule := range genevaRules[i] {
			args := append([]string{"-w", "-t", j.Table, "-C", j.To}, strings.Fields(rule)...)
			if err := f.Run.Run(ctx, "", f.IPTables, args...); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *Firewall) CheckGeneva() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.genevaPrerequisites(ctx); err != nil {
		return err
	}
	return f.checkGenevaRules(ctx)
}

func (f *Firewall) RemoveGeneva() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var failures []error
	for i := len(genevaJumps) - 1; i >= 0; i-- {
		j := genevaJumps[i]
		for ctx.Err() == nil {
			err := f.Run.Run(ctx, "", f.IPTables, "-w", "-t", j.Table, "-D", j.From, "-j", j.To)
			if err != nil {
				if !jumpAbsent(err, j) && f.Run.Run(ctx, "", f.IPTables, "-w", "-t", j.Table, "-C", j.From, "-j", j.To) == nil {
					failures = append(failures, err)
				}
				break
			}
		}
		if f.Run.Run(ctx, "", f.IPTables, "-w", "-t", j.Table, "-S", j.To) != nil {
			continue
		}
		for _, op := range []string{"-F", "-X"} {
			if err := f.Run.Run(ctx, "", f.IPTables, "-w", "-t", j.Table, op, j.To); err != nil {
				failures = append(failures, err)
				break
			}
		}
	}
	return errors.Join(append(failures, ctx.Err())...)
}
