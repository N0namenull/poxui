//go:build geneva_bundle && poxui_netns

package geneva

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/n0namenull/poxui/internal/netfilter"
)

// Run only inside a fresh network namespace. The endpoint is local so this
// exercises the production pipe and mark protocol without an external target.
func TestGenevaExternalQueue(t *testing.T) {
	if os.Getenv("POXUI_ISOLATED_NETNS") != "1" {
		t.Fatal("requires a disposable network namespace")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	c, err := materialize(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.remove()
	ln, err := net.Listen("tcp4", "127.0.0.1:80")
	if err != nil {
		t.Fatal(err)
	}
	srv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "target.test" || r.URL.Path != "/" || r.Header.Get("Range") != "bytes=0-65535" {
			http.Error(w, "bad probe", 400)
			return
		}
		fmt.Fprint(w, "ok")
	})}
	go srv.Serve(ln)
	defer srv.Close()
	// Accounting is a prerequisite, never something the daemon enables.
	if err := os.WriteFile("/proc/sys/net/netfilter/nf_conntrack_acct", []byte("1\n"), 0); err != nil {
		t.Fatal(err)
	}
	fw := netfilter.NewFirewall()
	if _, err := netfilter.GenevaPackets(0); err == nil {
		t.Fatal("accepted a missing runtime queue")
	}
	if err := fw.PrepareGeneva(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := fw.RemoveGeneva(); err != nil {
			t.Error(err)
		}
	}()
	if err := fw.CheckGeneva(); err != nil {
		t.Fatal(err)
	}
	key := Key{"target.test", netip.MustParseAddrPort("127.0.0.1:80")}
	valid := func(k Key) bool { return k == key }
	strategy, _, err := c.search(ctx, key, 2, false, 0, nil, &strategyHistory{}, valid)
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.runSlot(ctx, ctx, 0, strategy)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.cancel(); <-s.done }()
	if err := fw.PrepareGeneva(); err == nil {
		t.Fatal("admitted a second owner over an occupied runtime queue")
	}
	before, err := netfilter.GenevaPackets(0)
	if err != nil {
		t.Fatal(err)
	}
	if probe(ctx, key, valid, nil, slotMark(0), 0) != success {
		t.Fatal("marked HTTP probe failed")
	}
	after, err := netfilter.GenevaPackets(0)
	if err != nil || after <= before {
		t.Fatalf("runtime queue packets: %d → %d (%v)", before, after, err)
	}
	if err := fw.CheckGeneva(); err != nil {
		t.Fatalf("healthy runtime rejected: %v", err)
	}

	// An unsuccessful external evaluation must not publish the highest
	// scoring failed candidate from evolve.
	e := evaluation{workers: 2, remaining: 11, test: func(context.Context, int) bool { return false }}
	if winner, err := e.run(ctx, c, key, evolveArgs()); err != nil || winner != "" || e.remaining >= 11 {
		t.Fatalf("unsuccessful evolve: winner=%q remaining=%d err=%v", winner, e.remaining, err)
	}
}
