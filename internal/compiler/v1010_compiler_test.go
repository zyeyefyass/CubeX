package compiler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func TestV1010_SingboxMediaModeSplitsKeywordAndSuffixAsOR(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "HK-Edge-01", Type: "trojan", Server: "hk.example.net", Port: 443, Password: "test"},
	}
	schema.SyncAllStrategyGroups(ir)
	ir.DevicePolicies = []schema.DevicePolicy{
		{IP: "192.168.50.88", Mode: "media"},
	}

	sbBytes, err := BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var cfg struct {
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(sbBytes, &cfg); err != nil {
		t.Fatalf("unmarshal sing-box json: %v", err)
	}

	var kwRuleIdx, sufRuleIdx, directFallbackIdx = -1, -1, -1
	var suffixList []string
	for idx, r := range cfg.Route.Rules {
		srcs, _ := r["source_ip_cidr"].([]any)
		hasNAS := false
		for _, s := range srcs {
			if s == "192.168.50.88/32" {
				hasNAS = true
			}
		}
		if !hasNAS {
			continue
		}
		_, hasKw := r["domain_keyword"]
		rawSuf, hasSuf := r["domain_suffix"]
		outbound, _ := r["outbound"].(string)

		if hasKw && hasSuf {
			t.Fatalf("BUG REGRESSION: sing-box media rule #%d mixes domain_keyword AND domain_suffix in one rule: %+v", idx, r)
		}
		if hasKw && outbound != "direct" {
			kwRuleIdx = idx
		}
		if hasSuf && outbound != "direct" {
			sufRuleIdx = idx
			if arr, ok := rawSuf.([]any); ok {
				for _, x := range arr {
					if str, ok := x.(string); ok {
						suffixList = append(suffixList, str)
					}
				}
			}
		}
		if !hasKw && !hasSuf && outbound == "direct" {
			directFallbackIdx = idx
		}
	}

	if kwRuleIdx == -1 || sufRuleIdx == -1 || directFallbackIdx == -1 {
		t.Fatalf("expected separate keyword(%d), suffix(%d), and direct fallback(%d) rules for NAS media mode", kwRuleIdx, sufRuleIdx, directFallbackIdx)
	}
	if !(kwRuleIdx < directFallbackIdx && sufRuleIdx < directFallbackIdx) {
		t.Fatalf("expected media accel rules before direct fallback: kw=%d suf=%d direct=%d", kwRuleIdx, sufRuleIdx, directFallbackIdx)
	}
	joined := strings.Join(suffixList, ",")
	for _, want := range []string{"docker.io", "ghcr.io", "github.com", "thetvdb.com", "omdbapi.com", "emby.media"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing expected media suffix %q in sing-box rule: %s", want, joined)
		}
	}
}

func TestV1010_DDNSDirectAndCubexLocalDualCore(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Network.LocalLANIP = "192.168.88.2"
	ir.Proxies = []schema.ProxyNode{
		{Name: "JP-Node-01", Type: "trojan", Server: "jp.example.net", Port: 443, Password: "test"},
	}
	ir.FamilyScenes = &schema.FamilyScenesConfig{
		NASMediaPTGuard:  true,
		CustomPTDomains:  []string{"tracker.mypt.org"},
		GamingLowLatency: true,
		GamingDeviceIPs:  []string{"192.168.88.66"},
	}
	schema.SyncAllStrategyGroups(ir)

	// 1. Mihomo assertions
	mhBytes, err := BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhMap map[string]any
	if err := yaml.Unmarshal(mhBytes, &mhMap); err != nil {
		t.Fatalf("unmarshal mihomo yaml: %v", err)
	}
	hosts, _ := mhMap["hosts"].(map[string]any)
	if hosts[CubexLocalHostname] != "192.168.88.2" {
		t.Fatalf("expected mihomo hosts[cubex.local]=192.168.88.2, got %v", hosts[CubexLocalHostname])
	}
	mhStr := string(mhBytes)
	for _, must := range []string{
		"DOMAIN,alidns.aliyuncs.com,DIRECT",
		"DOMAIN,ip.3322.net,DIRECT",
		"DOMAIN,ddns.oray.com,DIRECT",
		"DST-PORT,6881-6889,DIRECT",
		"DOMAIN-SUFFIX,tracker.mypt.org,DIRECT",
		"AND,((SRC-IP-CIDR,192.168.88.66/32),(NETWORK,UDP),(DST-PORT,3478-3479)),DIRECT",
		"DOMAIN-SUFFIX,playstation.net,",
	} {
		if !strings.Contains(mhStr, must) {
			t.Fatalf("Mihomo output missing expected v10.1.0 rule %q", must)
		}
	}

	// 2. sing-box assertions
	sbBytes, err := BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	sbStr := string(sbBytes)
	for _, must := range []string{
		"cubex.local. 60 IN A 192.168.88.2",
		`"alidns.aliyuncs.com"`,
		`"ip.3322.net"`,
		`"6881:6889"`,
		`"tracker.mypt.org"`,
		`"3478:3479"`,
		`"playstation.net"`,
	} {
		if !strings.Contains(sbStr, must) {
			t.Fatalf("sing-box output missing expected v10.1.0 entry %q", must)
		}
	}
}

func TestV1010_IsValidLANIPv4RejectsInvalidAndFakeIP(t *testing.T) {
	invalid := []string{"", "127.0.0.1", "0.0.0.0", "198.18.0.1", "198.19.12.34", "224.0.0.251", "169.254.1.2", "::1", "not-an-ip"}
	for _, ip := range invalid {
		if IsValidLANIPv4(ip) {
			t.Fatalf("expected IsValidLANIPv4(%q) == false", ip)
		}
	}
	valid := []string{"192.168.1.2", "10.10.0.8", "172.16.0.20"}
	for _, ip := range valid {
		if !IsValidLANIPv4(ip) {
			t.Fatalf("expected IsValidLANIPv4(%q) == true", ip)
		}
	}
}
