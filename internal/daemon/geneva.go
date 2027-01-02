package daemon

import (
	"context"
	"errors"
	"github.com/n0namenull/poxui/internal/geneva"
	"github.com/n0namenull/poxui/internal/model"
	"github.com/n0namenull/poxui/internal/netfilter"
	"net"
	"reflect"
	"slices"
	"strings"
	"time"
)

// Revision-only and panel-only changes must not restart working slots.
func sameRouting(a, b *model.Config, old, next netfilter.Plan) bool {
	return a != nil && reflect.DeepEqual(a.Geneva, b.Geneva) && reflect.DeepEqual(a.Groups, b.Groups) && reflect.DeepEqual(a.Clients, b.Clients) && reflect.DeepEqual(a.Networks, b.Networks) && reflect.DeepEqual(a.DNS, b.DNS) && reflect.DeepEqual(a.Connections, b.Connections) && reflect.DeepEqual(a.MicroGeo, b.MicroGeo) && reflect.DeepEqual(a.LAN, b.LAN) && reflect.DeepEqual(a.Intercept, b.Intercept) && slices.Equal(old.Bypass, next.Bypass) && slices.Equal(old.ProtectedPrefixes, next.ProtectedPrefixes)
}
func (d *Daemon) fenceGeneva() {
	if d.geneva != nil {
		d.geneva.Fence()
	}
}

// Called under d.mu only after the DNS and firewall generations are ready.
func (d *Daemon) enableGeneva() {
	if d.geneva == nil || d.cfg == nil || !d.cfg.Geneva.Active() || !d.planOn || d.planPending || d.closed {
		return
	}
	g := d.cfg.Geneva
	plan := d.plan
	generation := d.eng.Generation()
	fallback := d.cfg.GenevaFallback()
	server := d.serverHosts[fallback]
	matcher := d.domainFallback.Load()
	local := d.cfg.DNS.LocalDNS()
	policy := geneva.Policy{Processes: g.Processes.Or(2), Workers: g.Workers.Or(1), Timeout: time.Duration(g.TimeoutSeconds.Or(30)) * time.Second, Cooldown: time.Duration(g.CooldownMinutes.Or(60)) * time.Minute}
	policy.FWMark = plan.FWMark
	policy.Check = func(k geneva.Key) geneva.SkipReason {
		ip := k.Addr.Addr()
		if generation != d.eng.Generation() || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() || strings.EqualFold(k.Host, strings.TrimSuffix(server, ".")) {
			return geneva.Protected
		}
		// A local override invalidates even a still-fresh public answer from the previous policy.
		if _, owned := local.Lookup(k.Host); owned {
			return geneva.Protected
		}
		for _, prefix := range plan.Bypass {
			if prefix.Contains(ip) {
				return geneva.Protected
			}
		}
		for _, prefix := range plan.ProtectedPrefixes {
			if prefix.Contains(ip) {
				return geneva.Protected
			}
		}
		hasFresh := d.observations.HasFreshAddress
		if matcher != nil {
			for range matcher.Tags(k.Host) {
				hasFresh = d.domains.HasFreshAddress
				break
			}
		}
		if !hasFresh(k.Host, ip) {
			return geneva.MissingDNS
		}
		return geneva.Eligible
	}
	if fallback != model.TargetBlock {
		policy.VPN = func(ctx context.Context, k geneva.Key) (net.Conn, error) {
			out, engCtx, ok := d.eng.OutboundAt(fallback, generation)
			if !ok || out == nil || out.Type() != "vless" {
				return nil, net.ErrClosed
			}
			return dialDNSOutbound(ctx, "tcp", k.Addr.String(), fallback, out, engCtx, true, nil)
		}
	}
	d.geneva.Activate(policy)
}
func (d *Daemon) SetGenevaPaused(paused bool) error {
	if d.geneva == nil {
		return errors.New("Geneva unavailable")
	}
	return d.geneva.Pause(paused)
}

// An empty id is reserved for the explicit clear action.
func (d *Daemon) RemoveGenevaStrategy(id string) error {
	if d.geneva == nil {
		return errors.New("Geneva unavailable")
	}
	return d.geneva.RemoveStrategy(id)
}
