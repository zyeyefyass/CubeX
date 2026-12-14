package compiler

import (
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestDisabledNodesExcludedFromGatewayAndPortableConfigs(t *testing.T) {
	ir := schema.NewDefaultIR()
	enabledNode := schema.ProxyNode{
		Name:     "Enabled-HK",
		Type:     "trojan",
		Server:   "203.0.113.50",
		Port:     443,
		Password: "ok",
		SubID:    "sub-1",
	}
	disabledNode := schema.ProxyNode{
		Name:     "Disabled-Dead-Node",
		Type:     "trojan",
		Server:   "203.0.113.51",
		Port:     443,
		Password: "dead",
		SubID:    "sub-1",
		Disabled: true,
	}
	allDisabled := []schema.ProxyNode{disabledNode}
	ir.Subscriptions = []schema.Subscription{{ID: "sub-1", Name: "S", Enabled: true}}
	ir.Proxies = []schema.ProxyNode{enabledNode, disabledNode}
	schema.SyncAllStrategyGroups(ir)

	usable, _ := CountPortableFilteredProxies(ir)
	if usable != 1 {
		t.Fatalf("expected CountPortableFilteredProxies=1 (excluding disabled node), got %d", usable)
	}

	mhGw, err := BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo gateway failed: %v", err)
	}
	if strings.Contains(string(mhGw), "Disabled-Dead-Node") {
		t.Fatalf("gateway Mihomo config leaked disabled node")
	}

	sbGw, err := BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox gateway failed: %v", err)
	}
	if strings.Contains(string(sbGw), "Disabled-Dead-Node") {
		t.Fatalf("gateway SingBox config leaked disabled node")
	}

	opts := DefaultSlotOptions("")
	opts.PortableMode = true
	mhPort, err := BuildMihomoWithSlot(ir, &opts)
	if err != nil {
		t.Fatalf("BuildMihomo portable failed: %v", err)
	}
	if strings.Contains(string(mhPort), "Disabled-Dead-Node") {
		t.Fatalf("portable Mihomo export leaked disabled node")
	}

	sbPort, err := BuildSingBoxWithSlot(ir, &opts)
	if err != nil {
		t.Fatalf("BuildSingBox portable failed: %v", err)
	}
	if strings.Contains(string(sbPort), "Disabled-Dead-Node") {
		t.Fatalf("portable SingBox export leaked disabled node")
	}

	// Verify all-disabled pool compiles cleanly with DIRECT fallback (no empty outbound/group crash)
	irAllDisabled := schema.NewDefaultIR()
	irAllDisabled.Proxies = allDisabled
	schema.SyncAllStrategyGroups(irAllDisabled)
	if _, err := BuildMihomo(irAllDisabled); err != nil {
		t.Fatalf("all-disabled Mihomo compile must fall back safely: %v", err)
	}
	if _, err := BuildSingBox(irAllDisabled); err != nil {
		t.Fatalf("all-disabled SingBox compile must fall back safely: %v", err)
	}
}
