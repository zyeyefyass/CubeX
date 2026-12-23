package compiler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func TestIssue29_DDNSFakeIPBypassDualCore(t *testing.T) {
	ddnsHosts := []string{
		"ddns.net",
		"duckdns.org",
		"no-ip.com",
		"no-ip.org",
		"no-ip.biz",
		"dyndns.org",
		"dynv6.com",
		"3322.org",
		"f3322.net",
		"oray.net",
		"oray.com",
		"synology.me",
		"myqnapcloud.com",
		"asuscomm.com",
		"tpddns.cn",
	}

	builtinSet := make(map[string]bool, len(schema.BuiltinFakeIPFilterDomains))
	for _, e := range schema.BuiltinFakeIPFilterDomains {
		builtinSet[strings.ToLower(strings.TrimSpace(e))] = true
	}
	for _, h := range ddnsHosts {
		if !builtinSet["+."+h] {
			t.Fatalf("BuiltinFakeIPFilterDomains missing DDNS entry +.%s", h)
		}
	}

	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "HK-01", Type: "ss", Server: "203.0.113.30", Port: 443, Cipher: "aes-128-gcm", Password: "secret"},
	}
	schema.SyncAllStrategyGroups(ir)

	// 1. Mihomo: fake-ip-filter-mode=rule must emit DOMAIN-SUFFIX,<host>,real-ip
	mhBytes, err := BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhCfg struct {
		DNS struct {
			FakeIPFilterMode string   `yaml:"fake-ip-filter-mode"`
			FakeIPFilter     []string `yaml:"fake-ip-filter"`
		} `yaml:"dns"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("unmarshal mihomo failed: %v", err)
	}
	if mhCfg.DNS.FakeIPFilterMode != "rule" {
		t.Fatalf("fake-ip-filter-mode = %q, want rule", mhCfg.DNS.FakeIPFilterMode)
	}
	mhRules := make(map[string]bool, len(mhCfg.DNS.FakeIPFilter))
	for _, r := range mhCfg.DNS.FakeIPFilter {
		mhRules[strings.ToLower(strings.TrimSpace(r))] = true
	}
	for _, h := range ddnsHosts {
		want := "domain-suffix," + h + ",real-ip"
		if !mhRules[want] {
			t.Fatalf("Mihomo fake-ip-filter missing %q", want)
		}
	}

	// 2. sing-box: dns.rules must route bare domain_suffix entries to dns-direct
	sbBytes, err := BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbCfg struct {
		DNS struct {
			Rules []struct {
				Server       string   `json:"server"`
				DomainSuffix []string `json:"domain_suffix"`
			} `json:"rules"`
		} `json:"dns"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("unmarshal sing-box failed: %v", err)
	}
	sbDirect := make(map[string]bool)
	for _, rule := range sbCfg.DNS.Rules {
		if rule.Server == "dns-direct" {
			for _, s := range rule.DomainSuffix {
				sbDirect[strings.ToLower(strings.TrimSpace(s))] = true
			}
		}
	}
	for _, h := range ddnsHosts {
		if !sbDirect[h] {
			t.Fatalf("sing-box dns-direct rules missing domain_suffix %q", h)
		}
	}
}
