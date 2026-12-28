package geneva

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Exercise actual pipe ownership, shutdown and protocol framing in a child.
func TestProcessFixture(t *testing.T) {
	for _, a := range os.Args {
		if a == "--oversize" {
			fmt.Println(strings.Repeat("x", 70000))
			os.Exit(0)
		}
		if a == "--partial" {
			fmt.Print("{")
			os.Exit(0)
		}
		if a == "--hung" {
			signal.Ignore(syscall.SIGTERM)
			fmt.Println("ready")
			time.Sleep(time.Minute)
			os.Exit(0)
		}
		if a == "--evaluate" {
			s := `[TCP:flags:PA]-drop-| \/`
			fmt.Println("0\tignored")
			fmt.Println(`{"ev":"future"}`)
			json.NewEncoder(os.Stdout).Encode(map[string]any{"ev": "eval_request", "strategy": s, "run": 0, "id": 1, "lports": "30000-30063"})
			line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			if strings.Contains(line, "true") {
				json.NewEncoder(os.Stdout).Encode(map[string]any{"ev": "eval", "strategy": s, "outcome": "ok"})
			}
			os.Exit(0)
		}
	}
}
func TestProcessLifecycle(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := &runtimeCLI{path: path}
	args := func(mode string) []string { return []string{"-test.run=^TestProcessFixture$", "--", mode} }
	for _, mode := range []string{"--oversize", "--partial"} {
		if err = c.run(t.Context(), args(mode), func([]byte, io.Writer) error { return nil }); !errors.Is(err, errProtocol) {
			t.Fatal(mode, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	ready := false
	err = c.run(ctx, args("--hung"), func([]byte, io.Writer) error { ready = true; cancel(); return nil })
	if !ready || !errors.Is(err, context.Canceled) || len(c.children()) != 0 {
		t.Fatal(ready, err, c.children())
	}
	e := evaluation{workers: 1, remaining: 3, test: func(context.Context, int) bool { return true }}
	s, err := e.run(t.Context(), c, keyOf(1), args("--evaluate"))
	if err != nil || s == "" || e.remaining != 2 {
		t.Fatal(s, err, e.remaining)
	}
}
func TestBundledVersion(t *testing.T) {
	if len(payload) == 0 {
		t.Skip("requires Linux geneva_bundle")
	}
	c, err := materialize(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer c.remove()
	var lib []struct{ Strategy string }
	if err := c.query(t.Context(), &lib, "library", "--client-side", "--test", "tls", "--json"); err != nil || len(lib) == 0 {
		t.Fatal(err)
	}
	if _, err = c.check(t.Context(), lib[0].Strategy); err != nil {
		t.Fatal(err)
	}
}
