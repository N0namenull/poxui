package daemon

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/n0namenull/poxui/internal/configstore"
	"github.com/n0namenull/poxui/internal/geoip"
	"github.com/n0namenull/poxui/internal/microgeo"
	"github.com/n0namenull/poxui/internal/model"
)

// Model the two publisher endpoints, including metadata independent of payload.
type catalogTransport struct {
	assets              map[string][]byte
	broken              bool
	requests, downloads int
	onDownload          func()
}

func (c *catalogTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.requests++
	var body []byte
	switch req.URL.Host + req.URL.Path {
	case "api.github.com/repos/v2fly/domain-list-community/releases/latest", "api.github.com/repos/sapics/ip-location-db/releases/tags/latest":
		name := "dlc.dat"
		if req.URL.Path == "/repos/sapics/ip-location-db/releases/tags/latest" {
			name = "user-country-ipv4.mmdb"
		}
		body = fmt.Appendf(nil, `{"assets":[{"name":%q,"browser_download_url":"https://github.com/download/%s","digest":"sha256:%x"}]}`, name, name, sha256.Sum256(c.assets[name]))
	case "github.com/download/dlc.dat", "github.com/download/user-country-ipv4.mmdb":
		c.downloads++
		if c.onDownload != nil {
			c.onDownload()
		}
		body = c.assets[filepath.Base(req.URL.Path)]
		if c.broken {
			body = []byte("truncated")
		}
	default:
		return nil, fmt.Errorf("unexpected request %s", req.URL)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Header: make(http.Header)}, nil
}

func siteRelease(tag, domain string) []byte {
	entry := append([]byte{10, byte(len(tag))}, tag...)
	entry = append(entry, 18, byte(len(domain)+4), 8, 2, 18, byte(len(domain)))
	return append([]byte{10, byte(len(entry) + len(domain))}, append(entry, domain...)...)
}

func TestAutomaticCatalogs(t *testing.T) {
	holdMemoryLimit(t)
	path := writeSavedConfig(t, quietConfig(t))
	d := newMemoryDaemon(t, path, &gateRunner{})
	t.Cleanup(d.shutdown)
	ctx := t.Context()
	d.mu.Lock()
	blocked, err := d.startLocked(ctx, d.applyLocked)
	d.mu.Unlock()
	if err != nil || blocked != nil {
		t.Fatalf("start: %v", err)
	}
	initial := d.Config().Revision
	db := filepath.Join(t.TempDir(), "country.mmdb")
	writeGeo(t, db, map[string]string{"203.0.113.0/24": "DE"})
	ip, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	server := &catalogTransport{assets: map[string][]byte{"dlc.dat": siteRelease("video", "old.example"), "user-country-ipv4.mmdb": ip}}
	d.geoStore.Client.Transport = server
	now := time.Now()
	due := d.checkMicroGeo(ctx, "site", now)
	d.checkMicroGeo(ctx, "ip", now)
	st := d.Status(ctx).GeoUpdates
	site := st["site"].Digest
	if !due.Equal(now.Add(24*time.Hour)) || d.Config().Revision != initial || site == "" || microgeo.Cached(path, "site") != site {
		t.Fatalf("initial download changed draft or did not cache: %+v", st)
	}
	if codes, err := d.GeoCatalog(ctx, "ip", st["ip"].Digest); err != nil || !slices.Equal(codes.Values, []string{"DE"}) || codes.Prefixes["DE"] != 1 {
		t.Fatalf("country list: %v %v", codes, err)
	}
	d.checkMicroGeo(ctx, "site", due.Add(-time.Second))
	if server.requests != 4 {
		t.Fatal("download attempted before deadline")
	}
	cfg := d.Config()
	cfg.MicroGeo = &model.MicroGeo{Site: site, SiteMode: "auto", IP: st["ip"].Digest, IPMode: "auto"}
	cfg.Groups = []model.Group{{Name: "video", Target: model.TargetBlock, GeoSiteTags: []string{"video"}}, {Name: "country", Target: model.TargetBlock, Countries: []string{"DE"}}}
	if err := d.Apply(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	before := d.Config().Revision
	due = d.checkMicroGeo(ctx, "site", due)
	if server.downloads != 2 || d.Config().Revision != before {
		t.Fatal("unchanged digest redownloaded or reapplied")
	}
	server.assets["dlc.dat"] = siteRelease("video", "new.example")
	server.broken = true
	retry := d.checkMicroGeo(ctx, "site", due)
	if !retry.Equal(due.Add(geoip.Backoff(1))) || !d.Status(ctx).GeoUpdates["site"].Failed || d.Config().Revision != before {
		t.Fatal("corruption replaced a good revision or skipped backoff")
	}
	server.broken = false
	server.assets["dlc.dat"] = siteRelease("different", "new.example")
	retry = d.checkMicroGeo(ctx, "site", retry)
	if d.Config().Revision != before || microgeo.Cached(path, "site") != site || !slices.Equal(d.activeGeo.rules.Sites["video"].Suffix, []string{"old.example"}) {
		t.Fatal("missing category changed live policy")
	}
	server.assets["dlc.dat"] = siteRelease("video", "new.example")
	due = d.checkMicroGeo(ctx, "site", retry)
	saved, err := configstore.Load(path)
	if err != nil || saved.MicroGeo.Site == site || saved.MicroGeo.Site != microgeo.Cached(path, "site") || !slices.Equal(d.activeGeo.rules.Sites["video"].Suffix, []string{"new.example"}) || d.Status(ctx).GeoUpdates["site"].Failed {
		t.Fatalf("new release not activated: %v", err)
	}
	writeGeo(t, db, map[string]string{"198.51.100.0/24": "DE"})
	server.assets["user-country-ipv4.mmdb"], err = os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	d.checkMicroGeo(ctx, "ip", due)
	if prefixes := d.activeGeo.rules.Countries["DE"]; len(prefixes) != 1 || prefixes[0].String() != "198.51.100.0/24" {
		t.Fatalf("country not refreshed: %v", prefixes)
	}
	for i := range 10 {
		server.assets["dlc.dat"] = siteRelease("video", fmt.Sprintf("v%d.example", i))
		due = d.checkMicroGeo(ctx, "site", due)
	}
	if !slices.Equal(d.activeGeo.rules.Sites["video"].Suffix, []string{"v9.example"}) {
		t.Fatal("rotation stopped at storage limit")
	}
	prev, err := configstore.Previous(path)
	if err != nil {
		t.Fatal(err)
	}
	if rules, err := microgeo.Load(ctx, path, prev); err != nil || !slices.Equal(rules.Sites["video"].Suffix, []string{"v8.example"}) {
		t.Fatalf("rollback snapshot lost: %v", err)
	}
	server.onDownload = func() {
		draft := d.Config()
		draft.MicroGeo.SiteMode = ""
		draft.MicroGeo.IPMode = "off"
		draft.MicroGeo.IP = ""
		draft.Groups = draft.Groups[:1]
		if err := d.Apply(ctx, draft); err != nil {
			t.Fatal(err)
		}
	}
	server.assets["dlc.dat"] = siteRelease("video", "stale.example")
	due = d.checkMicroGeo(ctx, "site", due)
	requests := server.requests
	d.checkMicroGeo(ctx, "site", due)
	d.checkMicroGeo(ctx, "ip", due)
	if server.requests != requests || d.Config().MicroGeo.SiteMode != "" || !slices.Equal(d.activeGeo.rules.Sites["video"].Suffix, []string{"v9.example"}) {
		t.Fatal("disabled or manual source overwritten")
	}
}
