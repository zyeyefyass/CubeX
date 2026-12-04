package compiler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func TestV1018_ConsoleSTUNConsistencyDualCore(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "JP-UDP", Type: "trojan", Server: "jp.example.net", Port: 443, Password: "pass"},
	}
	ir.FamilyScenes = &schema.FamilyScenesConfig{
		GamingLowLatency: true,
	}
	schema.SyncAllStrategyGroups(ir)

	// Verify extended Nintendo suffixes are registered
	joinedSuffixes := strings.Join(BuiltinGameConsoleSuffixes, ",")
	for _, want := range []string{"nintendowifi.net", "nintendo.co.jp", "nintendo.jp", "nintendo.eu"} {
		if !strings.Contains(joinedSuffixes, want) {
			t.Fatalf("BuiltinGameConsoleSuffixes missing %q", want)
		}
	}

	// 1. Mihomo: game console fake-ip rules MUST precede +.stun.* real-ip rules
	mhBytes, err := BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhMap map[string]any
	if err := yaml.Unmarshal(mhBytes, &mhMap); err != nil {
		t.Fatalf("unmarshal mihomo yaml: %v", err)
	}
	dnsMap := mhMap["dns"].(map[string]any)
	filters := dnsMap["fake-ip-filter"].([]any)
	nintendoFakeIdx, wifiFakeIdx, stunRealIdx := -1, -1, -1
	for i, raw := range filters {
		s, _ := raw.(string)
		if s == "DOMAIN-SUFFIX,nintendo.net,fake-ip" {
			nintendoFakeIdx = i
		}
		if s == "DOMAIN-SUFFIX,nintendowifi.net,fake-ip" {
			wifiFakeIdx = i
		}
		if s == "DOMAIN-WILDCARD,+.stun.*,real-ip" && stunRealIdx == -1 {
			stunRealIdx = i
		}
	}
	if nintendoFakeIdx < 0 || wifiFakeIdx < 0 || stunRealIdx < 0 {
		t.Fatalf("missing expected fake-ip-filter rules: nintendo=%d nintendowifi=%d stun=%d", nintendoFakeIdx, wifiFakeIdx, stunRealIdx)
	}
	if nintendoFakeIdx >= stunRealIdx || wifiFakeIdx >= stunRealIdx {
		t.Fatalf("game console fake-ip rules must appear before +.stun.* real-ip: nintendo=%d nintendowifi=%d stun=%d", nintendoFakeIdx, wifiFakeIdx, stunRealIdx)
	}

	// 2. sing-box: console domain_suffix -> dns-fakeip MUST precede domain_regex stun/turn -> dns-direct
	sbBytes, err := BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbMap map[string]any
	if err := json.Unmarshal(sbBytes, &sbMap); err != nil {
		t.Fatalf("unmarshal singbox json: %v", err)
	}
	sbDNS := sbMap["dns"].(map[string]any)
	sbRules := sbDNS["rules"].([]any)
	sbGameIdx, sbStunIdx := -1, -1
	for i, raw := range sbRules {
		m, _ := raw.(map[string]any)
		if m["server"] == "dns-fakeip" {
			if ds, ok := m["domain_suffix"].([]any); ok {
				for _, d := range ds {
					if d == "nintendowifi.net" {
						sbGameIdx = i
						break
					}
				}
			}
		}
		if m["server"] == "dns-direct" {
			if dr, ok := m["domain_regex"].([]any); ok {
				for _, r := range dr {
					if str, ok := r.(string); ok && strings.Contains(str, "stun") {
						sbStunIdx = i
						break
					}
				}
			}
		}
	}
	if sbGameIdx < 0 || sbStunIdx < 0 || sbGameIdx >= sbStunIdx {
		t.Fatalf("sing-box game dns-fakeip rule (%d) must precede stun dns-direct rule (%d)", sbGameIdx, sbStunIdx)
	}

	// 3. Explicit ForceDirectDomains override must win over GamingLowLatency
	ir.UserOverrides = &schema.UserOverrideRules{
		ForceDirectDomains: []string{"nintendo.net"},
	}
	pol := ResolveDomainDNSPolicy(ir, true)
	for _, gs := range pol.GameProxySuffixes {
		if gs == "nintendo.net" {
			t.Fatalf("expected explicit ForceDirectDomains to exclude nintendo.net from GameProxySuffixes")
		}
	}
}
