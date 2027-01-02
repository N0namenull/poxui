package microgeo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/n0namenull/poxui/internal/geoip"
	"github.com/n0namenull/poxui/internal/model"
)

// Only these public release assets can be fetched. Micro intercepts IPv4 only.
var releases = map[string]geoip.GitHubRelease{
	"site": {Repo: "v2fly/domain-list-community", Asset: "dlc.dat"},
	"ip":   {Repo: "sapics/ip-location-db", Tag: "latest", Asset: "user-country-ipv4.mmdb"},
}

func autoDir(path, kind string) string { return filepath.Join(snapshotDir(path, kind), "auto") }

// Download stages an immutable release without changing the last good revision.
// A verified local digest avoids downloading the same payload again.
func Download(ctx context.Context, c *http.Client, path, kind string) (string, error) {
	source, ok := releases[kind]
	if !ok || path == "" {
		return "", ErrSnapshot
	}
	assets, err := source.Resolve(ctx, c, time.Now())
	if err != nil {
		return "", err
	}
	a := assets[0]
	if !model.ValidMicroGeoDigest(a.SHA256) {
		return "", errors.New("release lacks SHA-256")
	}
	if f, _, err := open(path, kind, a.SHA256); err == nil {
		f.Close()
		return a.SHA256, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil || req.URL.Scheme != "https" || req.URL.Host != "github.com" || req.URL.User != nil {
		return "", errors.New("invalid release URL")
	}
	res, err := c.Do(req)
	if err != nil {
		return "", errors.New("release download failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("release download returned HTTP %d", res.StatusCode)
	}
	if res.ContentLength > model.MicroGeoMaxSnapshotBytes {
		return "", ErrSnapshot
	}
	return stage(ctx, autoDir(path, kind), kind, res.Body, a.SHA256)
}

func currentDigest(dir string) string {
	f, err := os.Open(filepath.Join(dir, "current"))
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 65))
	if err != nil || !model.ValidMicroGeoDigest(string(data)) {
		return ""
	}
	return string(data)
}

// Cached returns the previous verified list for offline use before any group
// pins a revision. Applied configuration always takes precedence over this hint.
func Cached(path, kind string) string {
	digest := currentDigest(autoDir(path, kind))
	f, _, err := open(path, kind, digest)
	if err != nil {
		return ""
	}
	f.Close()
	return digest
}

// Remember is called only after catalog validation and any required Apply.
func Remember(path, kind, digest string) error {
	dir := autoDir(path, kind)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file := filepath.Join(dir, "current")
	if currentDigest(dir) == digest {
		return nil
	}
	tmp := file + ".tmp"
	os.Remove(tmp)
	if err := os.WriteFile(tmp, []byte(digest), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// Prune only owns automatic downloads. The caller serializes with Apply and
// supplies the published catalog, active configuration and rollback references.
func Prune(path, kind string, keep ...string) error {
	dir := autoDir(path, kind)
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.Type().IsRegular() && model.ValidMicroGeoDigest(f.Name()) && !slices.Contains(keep, f.Name()) {
			if err := os.Remove(filepath.Join(dir, f.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
