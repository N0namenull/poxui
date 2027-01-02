package daemon

import (
	"context"
	"errors"
	"time"

	"github.com/n0namenull/poxui/internal/configstore"
	"github.com/n0namenull/poxui/internal/geoip"
	"github.com/n0namenull/poxui/internal/microgeo"
	"github.com/n0namenull/poxui/internal/model"
)

// GeoUpdateStatus reports a usable revision even while a later release fails.
// Never expose signed redirect URLs or local filesystem paths to the panel.
type GeoUpdateStatus struct {
	Digest   string    `json:"digest,omitempty"`
	Checking bool      `json:"checking"`
	Failed   bool      `json:"failed"`
	Next     time.Time `json:"next"`
	failures int
}

// One worker bounds peak memory. Sources have independent deadlines and retries.
func (d *Daemon) runMicroGeo(ctx context.Context) {
	for ctx.Err() == nil {
		delay := geoip.CheckInterval
		for _, kind := range []string{"site", "ip"} {
			next := d.checkMicroGeo(ctx, kind, time.Now())
			if !next.IsZero() {
				delay = min(delay, time.Until(next))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-d.geoWake:
		case <-time.After(delay):
		}
	}
}

func (d *Daemon) checkMicroGeo(ctx context.Context, kind string, now time.Time) time.Time {
	d.mu.Lock()
	if d.cfg == nil || ctx.Err() != nil {
		d.mu.Unlock()
		return time.Time{}
	}
	pin, auto := d.cfg.MicroGeo.Source(kind)
	if !auto {
		delete(d.geoUpdates, kind)
		d.mu.Unlock()
		return time.Time{}
	}
	if d.geoUpdates == nil {
		d.geoUpdates = make(map[string]GeoUpdateStatus, 2)
	}
	st, initialized := d.geoUpdates[kind]
	if st.Next.After(now) && (pin == "" || pin == st.Digest) {
		d.mu.Unlock()
		return st.Next
	}
	st.Checking = true
	if pin != "" {
		st.Digest = pin
	}
	d.geoUpdates[kind] = st
	d.mu.Unlock()
	if !initialized && pin == "" {
		st.Digest = microgeo.Cached(d.opt.ConfigPath, kind)
		d.mu.Lock()
		d.geoUpdates[kind] = st
		d.mu.Unlock()
	}
	digest, err := d.refreshMicroGeo(ctx, kind, pin, st.Digest)
	d.mu.Lock()
	defer d.mu.Unlock()
	st.Checking = false
	st.Failed = err != nil
	if err != nil {
		st.failures++
		st.Next = now.Add(geoip.Backoff(st.failures))
		if ctx.Err() == nil && !errors.Is(err, ErrStaleConfig) {
			d.log.Warn("Geo catalog refresh failed; retaining previous rules", "source", kind, "retry", st.Next, "invalid_snapshot", errors.Is(err, microgeo.ErrSnapshot))
		}
	} else {
		st.Digest = digest
		st.failures = 0
		st.Next = now.Add(geoip.CheckInterval)
	}
	d.geoUpdates[kind] = st
	return st.Next
}

// Release downloads run outside d.mu. Never roll back edits made during a
// download, or make an unused catalog change the configuration revision.
func (d *Daemon) refreshMicroGeo(ctx context.Context, kind, pin, cached string) (string, error) {
	path := d.opt.ConfigPath
	d.pruneMicroGeo(kind, cached)
	download, cancel := context.WithTimeout(ctx, 2*time.Minute)
	digest, err := microgeo.Download(download, d.geoStore.Client, path, kind)
	cancel()
	if err != nil {
		return "", err
	}
	if digest != cached {
		values, err := microgeo.Catalog(ctx, path, kind, digest)
		if err != nil || len(values.Values) == 0 {
			return "", microgeo.ErrSnapshot
		}
	}
	d.mu.Lock()
	current, auto := d.cfg.MicroGeo.Source(kind)
	blocked := d.startupBlocked != nil
	var candidate *model.Config
	if !auto || pin != current || d.unsaved != nil || d.rollbackPending != nil || d.dependenciesPending {
		d.mu.Unlock()
		return "", ErrStaleConfig
	}
	if pin != "" && (pin != digest || blocked) {
		candidate = d.cfg.Clone()
		candidate.Revision = d.cfg.Revision
		if kind == "site" {
			candidate.MicroGeo.Site = digest
		} else {
			candidate.MicroGeo.IP = digest
		}
	}
	d.mu.Unlock()
	if candidate != nil {
		if err := d.Apply(ctx, candidate); err != nil {
			return "", err
		}
	}
	if err := microgeo.Remember(path, kind, digest); err != nil {
		return "", err
	}
	return digest, nil
}

// Leave the cache intact if the saved rollback chain cannot be established.
func (d *Daemon) pruneMicroGeo(kind, cached string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.unsaved != nil || d.rollbackPending != nil || d.saveDurabilityUncertain {
		return
	}
	path := d.opt.ConfigPath
	prev, err := configstore.Previous(path)
	if err != nil && !errors.Is(err, configstore.ErrNoPrevious) {
		return
	}
	var rollback string
	if prev != nil {
		rollback, _ = prev.MicroGeo.Source(kind)
	}
	current, _ := d.cfg.MicroGeo.Source(kind)
	if err := microgeo.Prune(path, kind, cached, current, rollback); err != nil {
		d.log.Warn("Could not prune old Geo catalogs", "source", kind)
	}
}
