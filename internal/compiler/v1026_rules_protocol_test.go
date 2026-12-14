package compiler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func TestNormalizeGeoRuleValue(t *testing.T) {
	cases := map[string]string{
		"rule-set:tiktok":         "tiktok",
		"GEOSITE:cn":              "cn",
		"  RuleSet:geosite:steam ": "steam",
		"geoip:private":           "private",
		"netflix":                 "netflix",
	}
	for in, want := range cases {
		if got := NormalizeGeoRuleValue(in); got != want {
			t.Fatalf("NormalizeGeoRuleValue(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShouldLogCompilerStatThrottle(t *testing.T) {
	if !ShouldLogCompilerStat("TestThrottleTag", "10->5") {
		t.Fatalf("first stat log should pass")
	}
	if ShouldLogCompilerStat("TestThrottleTag", "10->5") {
		t.Fatalf("duplicate signature within 60s should be throttled")
	}
	if !ShouldLogCompilerStat("TestThrottleTag", "10->4") {
		t.Fatalf("changed signature should immediately log")
	}
}

func TestV1026DualCoreRuleAndProtocolFidelity(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Meta.ActiveEngine = schema.EngineMihomo
	ir.Proxies = []schema.ProxyNode{
		{
			Name:           "VLESS-Test",
			Type:           "vless",
			Server:         "203.0.113.10",
			Port:           443,
			UUID:           "11111111-1111-1111-1111-111111111111",
			TLS:            true,
			SNI:            "cdn.example.com",
			Network:        "ws",
			RawConfig: map[string]any{
				"alterId": 0,
				"cipher":  "auto",
			},
		},
		{
			Name:           "AnyTLS-Test",
			Type:           "anytls",
			Server:         "203.0.113.20",
			Port:           8443,
			Password:       "secret-pass",
			TLS:            true,
			SNI:            "any.example.com",
			ALPN:           []string{"h2", "http/1.1"},
			SkipCertVerify: false,
			RawConfig: map[string]any{
				"skip-cert-verify": false,
				"servername":       "any.example.com",
			},
		},
	}
	ir.Rules = []schema.Rule{
		{Type: "GEOSITE", Value: "rule-set:tiktok", Target: "🌐 国外流量"},
		{Type: "RULE-SET", Value: "rule-set:unknown-external", Target: "🌐 国外流量"},
	}
	schema.SyncAllStrategyGroups(ir)

	mhBytes, err := BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	mhStr := string(mhBytes)
	if strings.Contains(mhStr, "rule-set:tiktok") {
		t.Fatalf("Mihomo config must never contain raw rule-set:tiktok prefix:\n%s", mhStr)
	}

	var mhParsed struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhParsed); err != nil {
		t.Fatalf("unmarshal Mihomo YAML: %v", err)
	}
	for _, p := range mhParsed.Proxies {
		switch p["name"] {
		case "VLESS-Test":
			if _, has := p["alterId"]; has {
				t.Fatalf("vless node must strip alterId, got %+v", p)
			}
			if _, has := p["cipher"]; has {
				t.Fatalf("vless node must strip auto cipher, got %+v", p)
			}
		case "AnyTLS-Test":
			if _, has := p["servername"]; has {
				t.Fatalf("anytls node must not emit redundant servername key: %+v", p)
			}
			if p["sni"] != "any.example.com" {
				t.Fatalf("anytls expected sni=any.example.com, got %+v", p["sni"])
			}
			if skip, ok := p["skip-cert-verify"].(bool); ok && skip {
				t.Fatalf("anytls explicit skip-cert-verify=false must not be forcibly overwritten to true")
			}
		}
	}

	sbBytes, err := BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbParsed struct {
		Outbounds []map[string]any `json:"outbounds"`
		Route     struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(sbBytes, &sbParsed); err != nil {
		t.Fatalf("unmarshal SingBox JSON: %v", err)
	}
	foundAnyTLS := false
	for _, ob := range sbParsed.Outbounds {
		if ob["tag"] == "AnyTLS-Test" {
			foundAnyTLS = true
			tlsMap, _ := ob["tls"].(map[string]any)
			alpn, _ := tlsMap["alpn"].([]any)
			if len(alpn) != 2 || alpn[0] != "h2" || alpn[1] != "http/1.1" {
				t.Fatalf("sing-box anytls expected preserved ALPN [h2 http/1.1], got %+v", tlsMap["alpn"])
			}
		}
	}
	if !foundAnyTLS {
		t.Fatalf("expected AnyTLS-Test outbound in sing-box config")
	}
}
