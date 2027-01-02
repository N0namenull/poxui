package engine

import (
	"context"
	"github.com/n0namenull/poxui/internal/geneva"
	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
	"net/netip"
	"testing"
)

func TestGenevaRegistry(t *testing.T) {
	if err := Validate(context.Background(), []byte(`{"outbounds":[{"type":"direct","tag":"direct"},{"type":"block","tag":"block"},{"type":"poxui-geneva","tag":"poxui-discover","discover":true,"fallback":"block"}]}`)); err != nil {
		t.Fatal(err)
	}
}
func TestGenevaSniff(t *testing.T) {
	addr := M.Socksaddr{Addr: netip.MustParseAddr("192.0.2.1"), Port: 443}
	m := adapter.InboundContext{Domain: "WWW.Test.", Protocol: "tls"}
	k, reason := sniffKey(&m, addr)
	if reason != geneva.Eligible || k.Host != "www.test" {
		t.Fatal(k)
	}
	m.ECHPublicName = "cover.test"
	if _, reason = sniffKey(&m, addr); reason != geneva.HiddenName {
		t.Fatal("ECH")
	}
	m.ECHPublicName = ""
	m.Domain = ""
	if _, reason = sniffKey(&m, addr); reason != geneva.HiddenName {
		t.Fatal("missing name")
	}
	addr.Port = 8080
	if _, reason = sniffKey(&m, addr); reason != geneva.Unsupported {
		t.Fatal("unexpected port")
	}
}
