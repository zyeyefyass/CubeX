package compiler_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1039_IPv6ValidationAndPortableStrip(t *testing.T) {
	invalid := []string{
		"", "192.0.2.10", "fe80::1", "fe80::/10", "::1", "::1/128",
		"::", "::/128", "ff02::1", "ff00::/8", "not-an-ip", "2001:db8::/0",
	}
	for _, s := range invalid {
		if got, ok := schema.NormalizeAllowedIPv6CIDR(s); ok {
			t.Fatalf("expected %q to be rejected, got %q", s, got)
		}
	}
	valid := map[string]string{
		"fd00::10":            "fd00::10/128",
		"fc00:1234::/64":      "fc00:1234::/64",
		"2001:db8::25":        "2001:db8::25/128",
		"2001:db8:abcd::/48":  "2001:db8:abcd::/48",
		"[2001:db8::99]":      "2001:db8::99/128",
	}
	for in, want := range valid {
		got, ok := schema.NormalizeAllowedIPv6CIDR(in)
		if !ok || got != want {
			t.Fatalf("NormalizeAllowedIPv6CIDR(%q) = (%q, %v), want (%q, true)", in, got, ok, want)
		}
	}

	ir := schema.NewDefaultIR()
	ir.FamilyScenes = &schema.FamilyScenesConfig{NewDevicesDefaultDirect: true}
	ir.Network.IPv6 = true
	ir.Proxies = []schema.ProxyNode{
		{Name: "Node-US", Type: "vless", Server: "us.example.com", Port: 443, UUID: "11111111-1111-1111-1111-111111111111"},
	}
	ir.DevicePolicies = []schema.DevicePolicy{
		{IP: "192.0.2.10", IPv6s: []string{"fd00::10", "fe80::1", "2001:db8::25"}, Mode: "proxy"},
	}
	schema.SyncAllStrategyGroups(ir)

	cidrs := compiler.CollectWhitelistDeviceCIDRs(ir)
	joined := strings.Join(cidrs, ",")
	if !strings.Contains(joined, "fd00::10/128") || !strings.Contains(joined, "2001:db8::25/128") || strings.Contains(joined, "fe80::") {
		t.Fatalf("unexpected whitelist CIDRs: %v", cidrs)
	}

	mhPortable, err := compiler.BuildMihomoPortable(ir, compiler.PortableCompileOptions{RuleBaseURL: "https://example.com"})
	if err != nil {
		t.Fatalf("BuildMihomoPortable failed: %v", err)
	}
	sbPortable, err := compiler.BuildSingBoxPortable(ir, compiler.PortableCompileOptions{RuleBaseURL: "https://example.com"})
	if err != nil {
		t.Fatalf("BuildSingBoxPortable failed: %v", err)
	}
	for _, label := range []struct {
		name string
		body string
	}{
		{"mihomo", string(mhPortable)},
		{"sing-box", string(sbPortable)},
	} {
		for _, forbidden := range []string{"fd00::10", "2001:db8::25", schema.ProbeSlotGroupName} {
			if strings.Contains(label.body, forbidden) {
				t.Fatalf("portable %s must strip %q", label.name, forbidden)
			}
		}
	}
}

func TestV1039_TelegramIPv6AndSharedProbeSlotDomains(t *testing.T) {
	if err := schema.ValidateTelegramIPv6CIDRs(schema.TelegramOfficialIPv6CIDRs); err != nil {
		t.Fatalf("TelegramOfficialIPv6CIDRs invalid: %v", err)
	}
	if len(schema.TelegramOfficialIPv6CIDRs) != 5 {
		t.Fatalf("expected 5 official Telegram IPv6 CIDRs, got %d", len(schema.TelegramOfficialIPv6CIDRs))
	}

	ir := schema.NewDefaultIR()
	ir.Network.IPv6 = true
	ir.Proxies = []schema.ProxyNode{
		{Name: "Node-SG", Type: "vless", Server: "sg.example.com", Port: 443, UUID: "33333333-3333-3333-3333-333333333333"},
	}
	schema.SyncAllStrategyGroups(ir)

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	mhYAML := string(mhBytes)
	for _, tgV6 := range schema.TelegramOfficialIPv6CIDRs {
		want := "IP-CIDR6," + tgV6 + ",Telegram,no-resolve"
		if !strings.Contains(mhYAML, want) {
			t.Fatalf("Mihomo YAML missing %q", want)
		}
	}
	for _, dom := range schema.ProbeSlotDomains {
		if !strings.Contains(mhYAML, "AND,((SRC-IP-CIDR,127.0.0.0/8,no-resolve),(DOMAIN,"+dom+")),"+schema.ProbeSlotGroupName) {
			t.Fatalf("Mihomo YAML missing ProbeSlotDomains entry %q", dom)
		}
	}

	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(sbBytes, &parsed); err != nil {
		t.Fatalf("unmarshal sing-box failed: %v", err)
	}
	routeMap, _ := parsed["route"].(map[string]any)
	rules, _ := routeMap["rules"].([]any)
	foundTGV6 := false
	foundProbe := false
	for _, raw := range rules {
		rm, _ := raw.(map[string]any)
		if rm["outbound"] == "Telegram" {
			if cidrs, ok := rm["ip_cidr"].([]any); ok && len(cidrs) == len(schema.TelegramOfficialIPv6CIDRs) {
				foundTGV6 = true
			}
		}
		if rm["outbound"] == schema.ProbeSlotGroupName {
			if doms, ok := rm["domain"].([]any); ok && len(doms) == len(schema.ProbeSlotDomains) {
				foundProbe = true
			}
		}
	}
	if !foundTGV6 {
		t.Fatalf("sing-box route.rules missing Telegram official IPv6 ip_cidr rule")
	}
	if !foundProbe {
		t.Fatalf("sing-box route.rules missing shared ProbeSlotDomains rule")
	}

	// Verify IPv4-only does NOT inject Telegram IPv6 rules
	ir.Network.IPv6 = false
	mhV4, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo IPv4-only failed: %v", err)
	}
	if strings.Contains(string(mhV4), "IP-CIDR6,2001:b28:f23c::/48,Telegram") {
		t.Fatalf("IPv4-only Mihomo config must not inject Telegram IPv6 CIDRs")
	}
}
