package engine

import (
	"context"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter/certificate"
	"github.com/sagernet/sing-box/adapter/endpoint"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/adapter/service"
	"github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/dns/transport"
	"github.com/sagernet/sing-box/dns/transport/hosts"
	"github.com/sagernet/sing-box/dns/transport/local"
	"github.com/sagernet/sing-box/protocol/block"
	"github.com/sagernet/sing-box/protocol/direct"
	"github.com/sagernet/sing-box/protocol/vless"
	// These client transports register their constructors at package initialization.
	_ "github.com/sagernet/sing-box/transport/v2rayquic"
	_ "github.com/sagernet/sing-box/transport/v2rayxhttp"
)

// BuildVariant identifies the protocol registry compiled into this executable.
const BuildVariant = "micro"

// Context registers only what a 128 MiB router needs: redirect/tproxy
// interception and a direct inbound, direct, VLESS, and block outbounds,
// and UDP/TCP/TLS/HTTPS DNS transports with hosts/local
// fallbacks. include.*, subscription egress, FakeIP, selector/urltest groups,
// SOCKS, Trojan, Shadowsocks and TrustTunnel are deliberately absent.
func Context(ctx context.Context) context.Context {
	in := inbound.NewRegistry()
	registerGatedInbounds(in)
	direct.RegisterInbound(in)

	out := outbound.NewRegistry()
	direct.RegisterOutbound(out)
	block.RegisterOutbound(out)
	vless.RegisterOutbound(out)
	outbound.Register[genevaOptions](out, "poxui-geneva", newGenevaOutbound)

	ep := endpoint.NewRegistry()

	dnsReg := dns.NewTransportRegistry()
	transport.RegisterUDP(dnsReg)
	transport.RegisterTCP(dnsReg)
	transport.RegisterTLS(dnsReg)
	transport.RegisterHTTPS(dnsReg)
	hosts.RegisterTransport(dnsReg)
	local.RegisterTransport(dnsReg)

	return box.Context(ctx, in, out, ep, dnsReg, service.NewRegistry(), certificate.NewRegistry())
}
