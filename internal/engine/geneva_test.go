package engine

import (
	"context"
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
	k, ok := sniffKey(&m, addr)
	if !ok || k.Host != "www.test" {
		t.Fatal(k)
	}
	m.ECHPublicName = "cover.test"
	if _, ok = sniffKey(&m, addr); ok {
		t.Fatal("ECH")
	}
	m.ECHPublicName = ""
	m.Domain = ""
	if _, ok = sniffKey(&m, addr); ok {
		t.Fatal("missing name")
	}
}
