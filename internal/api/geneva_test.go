package api

import (
	"strings"
	"testing"
)

type controlDaemon struct {
	*fakeDaemon
	paused bool
	calls  int
}

func (d *controlDaemon) SetGenevaPaused(v bool) error { d.calls++; d.paused = v; return nil }

type strategyDaemon struct {
	*fakeDaemon
	removed []string
}

func (d *strategyDaemon) RemoveGenevaStrategy(id string) error {
	d.removed = append(d.removed, id)
	return nil
}
func TestGenevaControls(t *testing.T) {
	s, f := newServer()
	uri := "/api/geneva/"
	if got := do(t, s.Handler(), "POST", uri+"pause", "{}", "secret", lan); got.Code != 503 {
		t.Fatal(got.Code)
	}
	d := &controlDaemon{fakeDaemon: f}
	s.D = d
	h := s.Handler()
	if got := do(t, h, "POST", uri+"pause", "{}", "", lan); got.Code != 401 {
		t.Fatal(got.Code)
	}
	f.cfg.API.NoTokenFrom = []string{"192.168.7.0/24"}
	if got := do(t, h, "POST", uri+"pause", "{}", "", lan); got.Code != 403 || !strings.Contains(got.Body.String(), "panel_token_required") {
		t.Fatal(got.Code, got.Body)
	}
	for _, body := range []string{"null", `{"host":"example.test"}`, "{}{}"} {
		if got := do(t, h, "POST", uri+"pause", body, "secret", lan); got.Code != 400 {
			t.Fatal(got.Code, body)
		}
	}
	if d.calls != 0 {
		t.Fatal("unauthorized control")
	}
	rev := f.cfg.Revision
	for _, action := range []string{"pause", "pause", "resume"} {
		if got := do(t, h, "POST", uri+action, "{}", "secret", lan); got.Code != 200 || d.paused != (action == "pause") || f.cfg.Revision != rev {
			t.Fatal(got.Code, got.Body)
		}
	}
}

func TestGenevaStrategyDelete(t *testing.T) {
	s, f := newServer()
	uri := "/api/geneva/strategies/delete"
	if got := do(t, s.Handler(), "POST", uri, `{"id":"abc"}`, "secret", lan); got.Code != 503 {
		t.Fatal(got.Code)
	}
	sd := &strategyDaemon{fakeDaemon: f}
	s.D = sd
	h := s.Handler()
	if got := do(t, h, "POST", uri, `{"id":"abc"}`, "", lan); got.Code != 401 {
		t.Fatal(got.Code)
	}
	f.cfg.API.NoTokenFrom = []string{"192.168.7.0/24"}
	if got := do(t, h, "POST", uri, `{"id":"abc"}`, "", lan); got.Code != 403 {
		t.Fatal(got.Code, got.Body)
	}
	for _, body := range []string{`null`, `{}`, `{"id":""}`, `{"id":"  "}`, `{"id":"a b"}`, `{"id":5}`} {
		if got := do(t, h, "POST", uri, body, "secret", lan); got.Code != 400 {
			t.Fatal(got.Code, body, got.Body)
		}
	}
	if len(sd.removed) != 0 {
		t.Fatal("unauthorized delete", sd.removed)
	}
	if got := do(t, h, "POST", uri, `{"id":"abc"}`, "secret", lan); got.Code != 200 || len(sd.removed) != 1 || sd.removed[0] != "abc" {
		t.Fatal(got.Code, got.Body, sd.removed)
	}
	uri = "/api/geneva/strategies/clear"
	if got := do(t, h, "POST", uri, "{}", "", lan); got.Code != 403 {
		t.Fatal(got.Code)
	}
	for _, body := range []string{"null", `{"id":"abc"}`} {
		if got := do(t, h, "POST", uri, body, "secret", lan); got.Code != 400 {
			t.Fatal(got.Code)
		}
	}
	if got := do(t, h, "POST", uri, "{}", "secret", lan); got.Code != 200 || len(sd.removed) != 2 || sd.removed[1] != "" {
		t.Fatal(got.Code, sd.removed)
	}
}
