package netfilter

import (
	"context"
	"fmt"
	"strings"
)

const earlyDNSTable = "poxui_dns"

// ConfigureOpenWrt selects the native fw4 lifecycle before the first Apply.
// Even after package removal, a previous process may have left its hook behind.
func (f *Firewall) ConfigureOpenWrt(httpsDNSProxy bool) {
	f.nativeOpenWrt = true
	f.earlyDNS = httpsDNSProxy
}

// fw4 Force DNS and iptables-nft both use dstnat (-100); equal priorities
// depend on registration order. Claim only ordinary PoxUI DNS before either,
// after the dedicated scoped inlet (-105). Router-originated queries never
// enter this hook, including dnsmasq and https-dns-proxy bootstrap lookups.
func earlyDNSChains(p Plan) ([]scopeChain, error) {
	var rules []string
	except := ""
	if len(p.DNSBypassSources) != 0 {
		except = " ip saddr != " + scopeLiteralSet(p.DNSBypassSources)
	}
	for _, in := range p.Interfaces {
		if in == "lo" || (p.OpenWrtScope != nil && in == p.OpenWrtScope.Ingress) {
			continue
		}
		if in == "" || len(in) > 15 || strings.ContainsAny(in, "*\\\"") || p.DNSPort == 0 {
			return nil, fmt.Errorf("invalid OpenWrt DNS interception interface or port")
		}
		for _, proto := range []string{"udp", "tcp"} {
			rules = append(rules, fmt.Sprintf("iifname %q%s %s dport 53 counter redirect to :%d", in, except, proto, p.DNSPort))
		}
	}
	if len(rules) == 0 {
		return nil, nil
	}
	return []scopeChain{{"dns", "nat", "prerouting", -101, rules}}, nil
}

func (f *Firewall) replaceEarlyDNS(ctx context.Context, p Plan) error {
	if !f.earlyDNS {
		return f.removeEarlyDNS(ctx)
	}
	chains, err := earlyDNSChains(p)
	if err != nil {
		return err
	}
	if len(chains) == 0 {
		return f.removeEarlyDNS(ctx)
	}
	return f.replaceNFTTable(ctx, earlyDNSTable, chains)
}

func (f *Firewall) verifyEarlyDNS(ctx context.Context, p Plan) error {
	chains, err := earlyDNSChains(p)
	if err != nil || len(chains) == 0 {
		return err
	}
	return f.verifyNFTTable(ctx, earlyDNSTable, chains)
}

func (f *Firewall) removeEarlyDNS(ctx context.Context) error {
	return f.Run.Run(ctx, deleteNFTTable(earlyDNSTable), "nft", "-f", "-")
}
