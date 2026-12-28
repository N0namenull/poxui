package geneva

import (
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func keyFor(host string, port uint16) Key {
	return Key{Host: host, Addr: netip.AddrPortFrom(netip.AddrFrom4([4]byte{203, 0, 113, 1}), port)}
}

func TestStrategyValidationRejectsInjection(t *testing.T) {
	real := "[TCP:flags:PA]-drop-| \\/"
	for _, bad := range []string{"", "-tls", "--mark 0x20000000", "tls", "[TCP] drop", "-s x"} {
		if validateStrategy(bad) == nil {
			t.Errorf("validateStrategy(%q) accepted", bad)
		}
	}
	if validateStrategy(real) != nil {
		t.Fatalf("real strategy rejected")
	}
	var h strategyHistory
	h.record(keyFor("bad.example.test", 443), "--mark 0x20000000", true)
	h.record(keyFor("bad.example.test", 443), "tls", true)
	if got := h.snapshot(); len(got) != 0 {
		t.Fatalf("injected strategies stored: %+v", got)
	}
}

func TestHistoryZeroReady(t *testing.T) {
	var h strategyHistory
	if got := h.snapshot(); got != nil {
		t.Fatalf("zero history snapshot = %+v", got)
	}
	if got := h.candidates(443); got != nil {
		t.Fatalf("zero history candidates = %+v", got)
	}
	if err := h.remove("1"); err == nil {
		t.Fatal("remove on zero history should fail")
	}
	if err := h.remove(""); err != nil {
		t.Fatalf("clear on zero history: %v", err)
	}
	// run must terminate promptly on cancelled context.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("run did not stop")
	}
}

func TestHistoryRecordSuccessAndFailure(t *testing.T) {
	var h strategyHistory
	h.record(keyFor("a.example.test", 443), "[TCP:PA]-x-| \\/", true)
	h.record(keyFor("b.example.test", 443), "[TCP:PA]-x-| \\/", true) // dedup by strategy
	h.record(keyFor("c.example.test", 80), "http", false)
	h.record(keyFor("e", 80), "nope", false) // unknown strategy: not a failure record

	snap := h.snapshot()
	if len(snap) != 1 {
		t.Fatalf("snapshot = %+v", snap)
	}
	s := snap[0]
	if s.ID != "1" || s.Strategy != "[TCP:PA]-x-| \\/" || s.Successes != 2 || s.Failures != 0 {
		t.Fatalf("stat = %+v", s)
	}
	if !s.HTTPS || s.HTTP {
		t.Fatalf("protocol flags = %+v", s)
	}
	if s.Rating != 1 || s.LastSuccess == 0 {
		t.Fatalf("rating/last = %+v", s)
	}
	// Failure on existing strategy counts.
	h.record(keyFor("a.example.test", 443), "[TCP:PA]-x-| \\/", false)
	snap = h.snapshot()
	if snap[0].Failures != 1 || snap[0].Successes != 2 {
		t.Fatalf("after failure: %+v", snap[0])
	}
}

func TestHistoryCandidatesRankedByProtocol(t *testing.T) {
	var h strategyHistory
	h.record(keyFor("a", 80), "[TCP:PA]-h-| \\/", true)
	h.record(keyFor("a", 443), "[TCP:PA]-x-| \\/", true)
	h.record(keyFor("a", 443), "[TCP:PA]-x-| \\/", true) // 2 successes for tls
	c := h.candidates(443)
	if len(c) == 0 || c[0] != "[TCP:PA]-x-| \\/" {
		t.Fatalf("443 candidates = %+v", c)
	}
	if c2 := h.candidates(80); len(c2) == 0 || c2[0] != "[TCP:PA]-h-| \\/" {
		t.Fatalf("80 candidates = %+v", c2)
	}
}

func TestHistoryMaxStrategies(t *testing.T) {
	var h strategyHistory
	for i := range historyMaxStrategies + 5 {
		h.record(keyFor("h", 443), "[TCP:PA]-s"+strconv.Itoa(i)+"| \\/", true)
	}
	if len(h.snapshot()) != historyMaxStrategies {
		t.Fatalf("strategies = %d, want %d", len(h.snapshot()), historyMaxStrategies)
	}
}

func TestHistoryPersistReloadAndRemove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "strategies.json")
	var h strategyHistory
	h.init(path)
	h.record(keyFor("secret.example.test", 443), "[TCP:PA]-x-| \\/", true)
	ctx, cancel := context.WithCancel(context.Background())
	go h.run(ctx)
	h.persist() // force immediate write
	cancel()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !json.Valid(data) {
		t.Fatal("invalid JSON persisted")
	}
	// No plaintext host anywhere in the file.
	for _, secret := range []string{"secret.example.test", "example.test"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("plaintext host persisted: %s", data)
		}
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(path)
		if fi.Mode().Perm()&0077 != 0 {
			t.Fatalf("permissions %v leak host data", fi.Mode())
		}
	}

	var h2 strategyHistory
	h2.init(path)
	snap := h2.snapshot()
	if len(snap) != 1 || snap[0].Strategy != "[TCP:PA]-x-| \\/" || snap[0].Successes != 1 {
		t.Fatalf("reloaded = %+v", snap)
	}
	if h2.candidates(443)[0] != "[TCP:PA]-x-| \\/" {
		t.Fatalf("candidates after reload = %+v", h2.candidates(443))
	}
	if err := h2.remove("1"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := h2.remove("1"); err == nil {
		t.Fatal("double remove should fail")
	}
	if err := h2.remove(""); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if len(h2.snapshot()) != 0 {
		t.Fatal("clear left entries")
	}
	// Corrupt file must start empty, not panic.
	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte("{not json"), 0600)
	var h3 strategyHistory
	h3.init(bad)
	if len(h3.snapshot()) != 0 {
		t.Fatal("corrupt file loaded")
	}
	// Missing file starts empty.
	var h4 strategyHistory
	h4.init(filepath.Join(dir, "missing.json"))
	if len(h4.snapshot()) != 0 {
		t.Fatal("missing file loaded")
	}
}
