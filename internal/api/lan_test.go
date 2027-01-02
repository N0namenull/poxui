package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/n0namenull/poxui/internal/daemon"
)

func TestPrimaryLANPanel(t *testing.T) {
	s, f := newServer()
	f.panelLAN = []netip.Prefix{netip.MustParsePrefix("192.168.7.1/24")}
	control := &controlDaemon{fakeDaemon: f}
	s.D = control
	h := s.Handler()
	request := func(method, path, body, peer, dst, host, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host, r.RemoteAddr = host, peer
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Forwarded-For", "192.168.7.88")
		addr := &net.TCPAddr{IP: net.ParseIP(dst), Port: 8086}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, addr)))
		return w
	}
	const local = "192.168.7.1"
	for _, tc := range []struct {
		peer, dst, host string
		want            int
	}{
		{lan, local, routerHost, 200},
		{lan, local, "router.lan", 200},
		{lan, local, "rebind.example", 401},
		{"192.168.8.88:5010", local, routerHost, 401},
		{lan, "10.0.0.1", routerHost, 401},
		{"203.0.113.7:5010", local, routerHost, 403},
	} {
		if got := request("GET", "/api/config", "", tc.peer, tc.dst, tc.host, ""); got.Code != tc.want {
			t.Errorf("%+v: %d", tc, got.Code)
		}
	}
	w := request("GET", "/api/session", "", lan, local, routerHost, "")
	var session struct {
		Authed  bool
		Primary bool `json:"primary_lan"`
		Network string
	}
	if json.Unmarshal(w.Body.Bytes(), &session) != nil || !session.Authed || !session.Primary || session.Network != "192.168.7.0/24" {
		t.Fatal(w.Body)
	}
	if got := request("POST", "/api/geneva/pause", "{}", lan, local, routerHost, "https://foreign.example"); got.Code != 403 || control.calls != 0 {
		t.Fatal("foreign origin reached control", got.Code)
	}
	if got := request("POST", "/api/geneva/pause", "{}", lan, local, routerHost, routerOrigin); got.Code != 200 || !control.paused {
		t.Fatal("local pause failed", got.Code)
	}
	body := `{"dns":{"records":[{"name":"printer.example.test","ip":"192.0.2.1"}]}}`
	if got := request("PUT", "/api/config", body, lan, local, routerHost, routerOrigin); got.Code != 200 || len(f.cfg.DNS.Records) != 1 {
		t.Fatal(got.Code, got.Body)
	}
	for _, body := range []string{`{"api":{"token_file":"/etc/hostname"}}`, `{"lan":{"interface":"guest"}}`} {
		if got := request("PUT", "/api/config", body, lan, local, routerHost, routerOrigin); got.Code != 403 {
			t.Fatal("changed trust boundary", got.Code)
		}
	}
	f.cfg.API.RequireToken = true
	if len(daemon.PanelLANAddresses(f.cfg)) != 0 {
		t.Fatal("primary LAN still authorized")
	}
	if got := request("PUT", "/api/config", `{"api":{"require_token":true}}`, lan, local, routerHost, routerOrigin); got.Code != 403 {
		t.Fatal("stale local grant survived policy change", got.Code)
	}
}
