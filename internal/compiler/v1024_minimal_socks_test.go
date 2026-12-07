package compiler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func TestV1024_DualEngineCompileSocks5AndHTTPProxies(t *testing.T) {
	socksNode := schema.ProxyNode{
		Name:     "LocalSocks",
		SubID:    "custom",
		Type:     "socks5",
		Server:   "127.0.0.1",
		Port:     35230,
		Password: "p1",
		RawConfig: map[string]any{
			"name":     "LocalSocks",
			"type":     "socks5",
			"server":   "127.0.0.1",
			"port":     35230,
			"username": "u1",
			"password": "p1",
		},
	}
	httpNode := schema.ProxyNode{
		Name:           "HTTPSUp",
		SubID:          "custom",
		Type:           "https",
		Server:         "203.0.113.30",
		Port:           8443,
		Password:       "p2",
		TLS:            true,
		SNI:            "edge.example.com",
		SkipCertVerify: true,
		RawConfig: map[string]any{
			"name":     "HTTPSUp",
			"type":     "http",
			"server":   "203.0.113.30",
			"port":     8443,
			"username": "u2",
			"password": "p2",
		},
	}

	ir := schema.NewDefaultIR()
	ir.Proxies = append(ir.Proxies, socksNode, httpNode)
	schema.SyncAllStrategyGroups(ir)

	// 1. Mihomo compilation
	mihomoBytes, err := BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mihomoCfg struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(mihomoBytes, &mihomoCfg); err != nil {
		t.Fatalf("yaml.Unmarshal mihomo failed: %v", err)
	}
	foundMihomo := map[string]map[string]any{}
	for _, p := range mihomoCfg.Proxies {
		if name, ok := p["name"].(string); ok {
			foundMihomo[name] = p
		}
	}
	if p, ok := foundMihomo["[自建] LocalSocks"]; !ok || p["type"] != "socks5" || p["username"] != "u1" || p["password"] != "p1" {
		t.Fatalf("Mihomo missing or malformed socks5 node: %+v (keys=%v)", p, foundMihomo)
	}
	if p, ok := foundMihomo["[自建] HTTPSUp"]; !ok || p["type"] != "http" || p["username"] != "u2" || p["tls"] != true {
		t.Fatalf("Mihomo missing or malformed https node: %+v", p)
	}

	// 2. sing-box compilation
	sbBytes, err := BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbCfg struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("json.Unmarshal sing-box failed: %v", err)
	}
	foundSB := map[string]map[string]any{}
	for _, o := range sbCfg.Outbounds {
		if tag, ok := o["tag"].(string); ok {
			foundSB[tag] = o
		}
	}
	if p, ok := foundSB["[自建] LocalSocks"]; !ok || p["type"] != "socks" || p["version"] != "5" || p["username"] != "u1" || p["password"] != "p1" {
		t.Fatalf("sing-box missing or malformed socks node: %+v", p)
	} else if _, hasTLS := p["tls"]; hasTLS {
		t.Fatalf("sing-box socks outbound must NOT emit invalid tls block: %+v", p)
	}
	if p, ok := foundSB["[自建] HTTPSUp"]; !ok || p["type"] != "http" || p["username"] != "u2" || p["tls"] == nil {
		t.Fatalf("sing-box missing or malformed http/tls node: %+v", p)
	}
}

func TestV1024_MinimalGroupsZeroDanglingFallbackAndReversibility(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = append(ir.Proxies, schema.ProxyNode{
		Name:     "🇯🇵 日本-01",
		Type:     "ss",
		Server:   "198.51.100.60",
		Port:     8388,
		Cipher:   "aes-128-gcm",
		Password: "secret",
		SubID:    "sub_test",
	})
	ir.Groups = append(ir.Groups, schema.StrategyGroup{
		Name:     "MyCustomGroup",
		Type:     "select",
		Proxies:  []string{"🇯🇵 日本-01", "DIRECT"},
		Now:      "🇯🇵 日本-01",
		IsCustom: true,
	})
	ir.Rules = append(ir.Rules,
		schema.Rule{Type: "domain_suffix", Value: "custom-yt.example.com", Target: "YouTube"},
		schema.Rule{Type: "domain_suffix", Value: "custom-jp.example.com", Target: "🇯🇵 日本自动"},
		schema.Rule{Type: "domain_suffix", Value: "custom-own.example.com", Target: "MyCustomGroup"},
	)

	// Activate minimal core groups
	ir.Meta.MinimalGroups = true
	schema.SyncAllStrategyGroups(ir)

	if len(ir.Groups) != 4 {
		t.Fatalf("expected 3 core + 1 custom = 4 groups in minimal mode, got %d: %+v", len(ir.Groups), ir.Groups)
	}

	// Verify Mihomo has zero dangling rule targets or proxy-group references
	mBytes, err := BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo minimal failed: %v", err)
	}
	var mCfg struct {
		Proxies     []map[string]any `yaml:"proxies"`
		ProxyGroups []struct {
			Name    string   `yaml:"name"`
			Proxies []string `yaml:"proxies"`
		} `yaml:"proxy-groups"`
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(mBytes, &mCfg); err != nil {
		t.Fatalf("yaml.Unmarshal failed: %v", err)
	}
	validMihomo := map[string]bool{"DIRECT": true, "REJECT": true, "COMPATIBLE": true, "PASS": true}
	for _, p := range mCfg.Proxies {
		if n, ok := p["name"].(string); ok {
			validMihomo[n] = true
		}
	}
	for _, g := range mCfg.ProxyGroups {
		validMihomo[g.Name] = true
	}
	for _, rule := range mCfg.Rules {
		parts := strings.Split(rule, ",")
		target := parts[len(parts)-1]
		if target == "no-resolve" && len(parts) >= 2 {
			target = parts[len(parts)-2]
		}
		if !validMihomo[target] {
			t.Fatalf("Mihomo rule %q references non-existent target %q", rule, target)
		}
	}

	// Verify sing-box has zero dangling rule outbounds
	sbBytes, err := BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox minimal failed: %v", err)
	}
	var sbCfg struct {
		Outbounds []map[string]any `json:"outbounds"`
		Route     struct {
			Rules []map[string]any `json:"rules"`
			Final string           `json:"final"`
		} `json:"route"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	validSB := map[string]bool{}
	for _, o := range sbCfg.Outbounds {
		if tag, ok := o["tag"].(string); ok {
			validSB[tag] = true
		}
	}
	for _, rule := range sbCfg.Route.Rules {
		if ob, ok := rule["outbound"].(string); ok && ob != "" && !validSB[ob] {
			t.Fatalf("sing-box route rule references non-existent outbound %q: %+v", ob, rule)
		}
	}
	if !validSB[sbCfg.Route.Final] {
		t.Fatalf("sing-box route.final %q does not exist", sbCfg.Route.Final)
	}

	// Toggle back to standard mode -> must cleanly restore full groups & preserve custom group
	ir.Meta.MinimalGroups = false
	schema.SyncAllStrategyGroups(ir)
	if len(ir.Groups) <= 15 {
		t.Fatalf("expected standard full groups restored when MinimalGroups=false, got %d", len(ir.Groups))
	}
}
