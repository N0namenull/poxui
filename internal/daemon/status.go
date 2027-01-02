package daemon

import (
	"context"
	"maps"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/n0namenull/poxui/internal/geneva"
	"github.com/n0namenull/poxui/internal/model"
	"github.com/n0namenull/poxui/internal/stats"
)

// NoTokenFrom returns trusted dashboard networks from the atomic configuration
// snapshot, avoiding locks and configuration copies on every API request.
func (d *Daemon) NoTokenFrom() []netip.Prefix {
	if cfg := d.live.Load(); cfg != nil {
		return cfg.API.NoTokenPrefixes()
	}
	return nil
}

// PanelLAN resolves the current primary interface, never the editable Split
// networks. Keep the host bits so the API can verify the socket destination.
func (d *Daemon) PanelLAN() []netip.Prefix {
	return PanelLANAddresses(d.live.Load())
}

func PanelLANAddresses(cfg *model.Config) []netip.Prefix {
	if cfg == nil || cfg.API.RequireToken || len(cfg.API.NoTokenFrom) != 0 || cfg.LAN.Interface == cfg.LAN.WAN {
		return nil
	}
	iface, err := net.InterfaceByName(cfg.LAN.Interface)
	if err != nil || iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
		return nil
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return nil
	}
	var lan []netip.Prefix
	for _, addr := range addrs {
		p, err := netip.ParsePrefix(addr.String())
		if err == nil && p.Addr().IsPrivate() && p.Masked().Addr().IsPrivate() && p.Bits() > 0 {
			lan = append(lan, p)
		}
	}
	return lan
}

// Config returns a deep copy of the current configuration and its revision.
func (d *Daemon) Config() *model.Config {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfg == nil {
		return nil
	}
	clone := d.cfg.Clone()
	clone.Revision = d.cfg.Revision
	return clone
}

// Status summarizes daemon, engine, interception, and connection health for the API.
type Status struct {
	GeoUpdates    map[string]GeoUpdateStatus `json:"geo_updates,omitempty"`
	Geneva        geneva.Status              `json:"geneva"`
	Started       time.Time                  `json:"started"`
	Mode          string                     `json:"mode"`
	Sources       int                        `json:"sources"`
	Connections   int                        `json:"connections"`
	Groups        int                        `json:"groups"`
	Entries       int                        `json:"entries"`
	Clients       int                        `json:"clients"`
	OnlineDevices int                        `json:"online_devices"`
	DNS           string                     `json:"dns"`
	Firewall      bool                       `json:"firewall"`
	// OpenWrtScope is active when the scope firewall and both listeners are
	// ready, guarded when only the fenced plan with ordinary rules is healthy,
	// and unavailable for any other configured state. An empty value means the
	// applied configuration does not use openwrt_scope.
	OpenWrtScope string `json:"openwrt_scope,omitempty"`
	Restored     int    `json:"restored"`
	// ConfigRevision identifies the applied snapshot that owns the feed status.
	ConfigRevision string `json:"config_revision,omitempty"`
	// SavePending marks a live configuration whose YAML write failed and is
	// being retried; a restart before it succeeds would restore older state.
	SavePending bool `json:"save_pending,omitempty"`
	// SaveDurabilityUncertain distinguishes an unconfirmed root commit from a failed write before commit.
	SaveDurabilityUncertain bool `json:"save_durability_uncertain,omitempty"`
	// ConfigMigrationPending means startup has not yet committed the split format.
	ConfigMigrationPending bool `json:"config_migration_pending,omitempty"`
}

// Status snapshots runtime health under d.mu and checks active firewall entry jumps.
func (d *Daemon) Status(ctx context.Context) Status {
	d.mu.Lock()
	defer d.mu.Unlock()
	st := Status{Started: d.started, Restored: d.restored, OnlineDevices: len(d.neighbors.Unique)}
	st.Geneva = d.geneva.Status()
	st.GeoUpdates = maps.Clone(d.geoUpdates)
	if d.cfg == nil {
		return st
	}
	if len(d.cfg.LAN.AdditionalInterfaces) != 0 {
		for mac := range d.neighbors.Multiple {
			if _, known := d.neighbors.Unique[mac]; !known {
				st.OnlineDevices++
			}
		}
	}
	st.Mode = string(d.cfg.Intercept.Mode)
	st.Sources = d.plan.SourceCount()
	st.Connections = len(d.cfg.Connections)
	st.Groups = len(d.cfg.Groups)
	st.Clients = len(d.cfg.Clients)
	for _, g := range d.cfg.Groups {
		st.Entries += len(g.Entries)
	}
	if d.dns != nil {
		st.DNS = d.dns.Addr()
	}
	st.Firewall = d.planOn && !d.planPending && !d.planDetachPending && !d.dependenciesPending && d.opt.Firewall.Healthy(ctx, d.plan)
	// A pending rollback keeps the previous snapshot even if d.cfg was briefly
	// replaced while preparing a rejected draft.
	scopeCfg := d.cfg
	if d.rollbackPending != nil {
		scopeCfg = d.rollbackPending
	}
	st.OpenWrtScope = d.openWrtScopeStateLocked(scopeCfg, st.Firewall)
	st.SavePending = d.unsaved != nil
	st.SaveDurabilityUncertain = d.saveDurabilityUncertain
	st.ConfigMigrationPending = d.migrationPending
	st.ConfigRevision = d.cfg.Revision
	return st
}

// retireConnectionHistoryLocked drops removed tags without truncating live flows.
func (d *Daemon) retireConnectionHistoryLocked(prev, next *model.Config) {
	for _, connection := range next.Connections {
		delete(d.retiredTags, connection.ID)
	}
	d.pruneRetiredHistoryLocked()
	if prev != nil {
		for _, connection := range prev.Connections {
			id := connection.ID
			if slices.ContainsFunc(next.Connections, func(current model.Connection) bool { return current.ID == id }) {
				continue
			}
			if !d.stats.Retire(id) {
				if d.retiredTags == nil {
					d.retiredTags = make(map[string]struct{})
				}
				d.retiredTags[id] = struct{}{}
			}
		}
	}
}

func (d *Daemon) pruneRetiredHistoryLocked() {
	for id := range d.retiredTags {
		if d.stats.Retire(id) {
			delete(d.retiredTags, id)
		}
	}
}

// Stats returns connection traffic history and summaries.
func (d *Daemon) Stats(withSeries bool) stats.Snapshot { return d.stats.Snapshot(withSeries) }

// Hosts returns per-host traffic for one connection.
func (d *Daemon) Hosts(tag, query string, limit int) ([]stats.Host, int) {
	return d.stats.Hosts(tag, query, limit)
}
