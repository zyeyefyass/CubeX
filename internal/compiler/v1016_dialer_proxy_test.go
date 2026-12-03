package compiler

import (
	"encoding/json"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func TestV1016_DialerProxyRemapAndStripDualCore(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Subscriptions = []schema.Subscription{
		{ID: "sub1", Name: "MySub", URL: "https://sub.example.com/1", Enabled: true},
	}
	ir.Proxies = []schema.ProxyNode{
		{
			SubID:    "sub1",
			Name:     "[MySub] RelayA",
			Type:     "trojan",
			Server:   "relay.example.com",
			Port:     443,
			Password: "p1",
		},
		{
			SubID:    "sub1",
			Name:     "[MySub] ExitRemap",
			Type:     "trojan",
			Server:   "exit1.example.com",
			Port:     443,
			Password: "p2",
			RawConfig: map[string]any{
				"dialer-proxy": "RelayA",
			},
		},
		{
			SubID:    "sub1",
			Name:     "[MySub] ExitDangling",
			Type:     "trojan",
			Server:   "exit2.example.com",
			Port:     443,
			Password: "p3",
			RawConfig: map[string]any{
				"dialer-proxy":     "NonExistentHop",
				"underlying-proxy": "NonExistentGroup",
			},
		},
	}
	schema.SyncAllStrategyGroups(ir)

	mhRaw, err := BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhDoc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(mhRaw, &mhDoc); err != nil {
		t.Fatalf("unmarshal mihomo yaml: %v", err)
	}
	byName := make(map[string]map[string]any)
	for _, p := range mhDoc.Proxies {
		if n, ok := p["name"].(string); ok {
			byName[n] = p
		}
	}
	if got, _ := byName["[MySub] ExitRemap"]["dialer-proxy"].(string); got != "[MySub] RelayA" {
		t.Fatalf("expected Mihomo ExitRemap dialer-proxy remapped to '[MySub] RelayA', got %q", got)
	}
	if _, exists := byName["[MySub] ExitDangling"]["dialer-proxy"]; exists {
		t.Fatalf("expected dangling Mihomo dialer-proxy stripped, got %+v", byName["[MySub] ExitDangling"])
	}
	if _, exists := byName["[MySub] ExitDangling"]["underlying-proxy"]; exists {
		t.Fatalf("expected dangling Mihomo underlying-proxy stripped, got %+v", byName["[MySub] ExitDangling"])
	}

	sbRaw, err := BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingbox failed: %v", err)
	}
	var sbDoc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(sbRaw, &sbDoc); err != nil {
		t.Fatalf("unmarshal singbox json: %v", err)
	}
	sbByTag := make(map[string]map[string]any)
	for _, ob := range sbDoc.Outbounds {
		if tag, ok := ob["tag"].(string); ok {
			sbByTag[tag] = ob
		}
	}
	if got, _ := sbByTag["[MySub] ExitRemap"]["detour"].(string); got != "[MySub] RelayA" {
		t.Fatalf("expected sing-box ExitRemap detour remapped to '[MySub] RelayA', got %q", got)
	}
	if _, exists := sbByTag["[MySub] ExitDangling"]["detour"]; exists {
		t.Fatalf("expected dangling sing-box detour stripped, got %+v", sbByTag["[MySub] ExitDangling"])
	}
}
