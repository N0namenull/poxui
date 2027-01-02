package engine

import (
	"context"
	"fmt"
	"github.com/n0namenull/poxui/internal/geneva"
	"github.com/n0namenull/poxui/internal/stats"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/log"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
	"net"
	"net/netip"
)

// GenevaRouter is injected only in the live daemon, not during validation.
type GenevaRouter interface {
	Decide(geneva.Key, bool) geneva.Decision
	Skip(geneva.SkipReason)
	DialContext(context.Context, geneva.Key, geneva.Decision) (net.Conn, error)
	Observe(context.Context, geneva.Key, uint64, net.Conn, error) net.Conn
}
type genevaKey struct{}
type genevaOptions struct {
	Fallback string `json:"fallback"`
	Discover bool   `json:"discover"`
}
type genevaOutbound struct {
	outbound.Adapter
	opts             genevaOptions
	registry         adapter.OutboundManager
	manager          GenevaRouter
	direct, fallback adapter.Outbound
}

func newGenevaOutbound(ctx context.Context, _ adapter.Router, _ log.ContextLogger, tag string, opt genevaOptions) (adapter.Outbound, error) {
	if opt.Fallback == "" || opt.Fallback == "direct" || opt.Fallback == tag {
		return nil, fmt.Errorf("invalid Geneva fallback %q", opt.Fallback)
	}
	manager, _ := ctx.Value(genevaKey{}).(GenevaRouter)
	return &genevaOutbound{Adapter: outbound.NewAdapter("poxui-geneva", tag, []string{"tcp", "udp"}, []string{"direct", opt.Fallback}), opts: opt, manager: manager, registry: service.FromContext[adapter.OutboundManager](ctx)}, nil
}
func (g *genevaOutbound) Start(stage adapter.StartStage, _ *adapter.Scope) error {
	if stage != adapter.StartStateStart {
		return nil
	}
	g.direct, _ = g.registry.Outbound("direct")
	g.fallback, _ = g.registry.Outbound(g.opts.Fallback)
	if g.direct == nil || g.fallback == nil || (g.fallback.Type() != "vless" && g.fallback.Type() != "block") {
		return fmt.Errorf("invalid Geneva dependencies")
	}
	return nil
}
func (g *genevaOutbound) normal() adapter.Outbound {
	if g.opts.Discover {
		return g.direct
	}
	return g.fallback
}
func (g *genevaOutbound) ListenPacket(ctx context.Context, dst M.Socksaddr) (net.PacketConn, error) {
	if g.manager != nil {
		g.manager.Skip(geneva.Unsupported)
	}
	return g.normal().ListenPacket(ctx, dst)
}
func sniffKey(m *adapter.InboundContext, dst M.Socksaddr) (geneva.Key, geneva.SkipReason) {
	if !dst.Addr.Is4() || dst.Fqdn != "" || (dst.Port != 80 && dst.Port != 443) {
		return geneva.Key{}, geneva.Unsupported
	}
	if m == nil || m.Domain == "" || m.ECHPublicName != "" {
		return geneva.Key{}, geneva.HiddenName
	}
	if (dst.Port == 443 && m.Protocol != "tls") || (dst.Port == 80 && m.Protocol != "http") {
		return geneva.Key{}, geneva.Unsupported
	}
	name := stats.HostOf(*m)
	if name == stats.InvalidHost {
		return geneva.Key{}, geneva.HiddenName
	}
	if _, err := netip.ParseAddr(name); err == nil {
		return geneva.Key{}, geneva.HiddenName
	}
	return geneva.Key{Host: name, Addr: netip.AddrPortFrom(dst.Addr, dst.Port)}, geneva.Eligible
}
func (g *genevaOutbound) DialContext(ctx context.Context, network string, dst M.Socksaddr) (net.Conn, error) {
	if g.manager == nil {
		return g.normal().DialContext(ctx, network, dst)
	}
	if network != "tcp" {
		g.manager.Skip(geneva.Unsupported)
		return g.normal().DialContext(ctx, network, dst)
	}
	k, reason := sniffKey(adapter.ContextFrom(ctx), dst)
	if reason != geneva.Eligible {
		g.manager.Skip(reason)
		return g.normal().DialContext(ctx, network, dst)
	}
	d := g.manager.Decide(k, g.opts.Discover)
	switch d.Path {
	case "direct":
		c, err := g.direct.DialContext(ctx, network, dst)
		if d.Observe {
			c = g.manager.Observe(ctx, k, d.Generation, c, err)
		}
		return c, err
	case "geneva":
		if c, err := g.manager.DialContext(ctx, k, d); err == nil {
			return c, nil
		}
	}
	return g.fallback.DialContext(ctx, network, dst)
}
