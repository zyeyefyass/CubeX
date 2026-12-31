package compiler

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func makeWhitelistTestIR(mode schema.ProxyMode, policies []schema.DevicePolicy) *schema.ConfigIR {
	ir := schema.NewDefaultIR()
	ir.Meta.ProxyMode = mode
	ir.Network.IPv6 = true
	ir.Network.LocalLANIP = "192.0.2.2"
	ir.DNS.EnableFakeIP = true
	ir.Proxies = []schema.ProxyNode{
		{Name: "Test-Node", Type: "trojan", Server: "node.example.net", Port: 443, Password: "pw"},
	}
	schema.SyncAllStrategyGroups(ir)
	ir.FamilyScenes = &schema.FamilyScenesConfig{
		NewDevicesDefaultDirect: true,
		GamingDeviceIPs:         []string{"192.0.2.10"},
	}
	ir.DevicePolicies = policies
	ir.UserOverrides = &schema.UserOverrideRules{
		ForceProxyDomains: []string{"forced.example.com"},
	}
	return ir
}

func TestV1037_WhitelistEmptySafeFallbackNoEmptySelectors(t *testing.T) {
	ir := makeWhitelistTestIR(schema.ModeGlobal, []schema.DevicePolicy{
		{IP: "192.0.2.20", Mode: "bypass"},
		{IP: "192.0.2.21", Mode: "rule"},
		{IP: "192.0.2.22", Mode: "node", BoundNode: "DIRECT"},
		{IP: "192.0.2.23", Mode: "proxy", SceneTag: "office", BypassAdblock: true},
	})

	// Mihomo: 0 whitelisted devices -> normal DNS (no fake-ip), no OR,(), MATCH,DIRECT, probe-slot kept
	mhBytes, err := BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	mhStr := string(mhBytes)
	if strings.Contains(mhStr, "OR,()") || strings.Contains(mhStr, "NOT,((OR,()))") {
		t.Fatalf("Mihomo must never emit empty OR,()")
	}
	if !strings.Contains(mhStr, "enhanced-mode: normal") {
		t.Fatalf("Mihomo empty whitelist must disable fake-ip (enhanced-mode: normal)")
	}
	if !strings.Contains(mhStr, schema.ProbeSlotGroupName) {
		t.Fatalf("Mihomo empty whitelist must preserve cubex-probe-slot")
	}
	var mhCfg map[string]any
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("invalid Mihomo YAML: %v", err)
	}
	rules, _ := mhCfg["rules"].([]any)
	if len(rules) == 0 || rules[len(rules)-1] != "MATCH,DIRECT" {
		t.Fatalf("Mihomo empty whitelist must end with MATCH,DIRECT, got %v", rules)
	}

	// sing-box: 0 whitelisted devices -> no dns-fakeip, no empty source_ip_cidr, final=direct, probe-slot kept
	sbBytes, err := BuildSingBoxWithResolvConfAndSlot(ir, "", nil, "192.0.2.1", nil)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	sbStr := string(sbBytes)
	if strings.Contains(sbStr, `"source_ip_cidr": []`) {
		t.Fatalf("sing-box must never emit empty source_ip_cidr")
	}
	if strings.Contains(sbStr, `"dns-fakeip"`) {
		t.Fatalf("sing-box empty whitelist must omit dns-fakeip")
	}
	if !strings.Contains(sbStr, schema.ProbeSlotGroupName) {
		t.Fatalf("sing-box empty whitelist must preserve cubex-probe-slot")
	}
	var sbCfg map[string]any
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("invalid sing-box JSON: %v", err)
	}
	route := sbCfg["route"].(map[string]any)
	if route["final"] != "direct" {
		t.Fatalf("sing-box empty whitelist final=%v, want direct", route["final"])
	}
}

func TestV1037_WhitelistSingleAnd50DevicesAndGlobalPriority(t *testing.T) {
	// 1. Single device + global mode
	ir1 := makeWhitelistTestIR(schema.ModeGlobal, []schema.DevicePolicy{
		{IP: "192.0.2.10", Mode: "proxy"},
	})
	mh1, err := BuildMihomo(ir1)
	if err != nil {
		t.Fatalf("BuildMihomo(1) failed: %v", err)
	}
	mh1Str := string(mh1)
	wantSingle := "NOT,((SRC-IP-CIDR,192.0.2.10/32,no-resolve)),DIRECT"
	if !strings.Contains(mh1Str, wantSingle) {
		t.Fatalf("Mihomo single whitelist guard missing %q", wantSingle)
	}
	// Guard must appear strictly BEFORE forced.example.com and global MATCH
	if idxGuard, idxForce := strings.Index(mh1Str, wantSingle), strings.Index(mh1Str, "forced.example.com"); idxForce > 0 && idxGuard > idxForce {
		t.Fatalf("Mihomo whitelist guard must precede ForceProxyDomains")
	}

	// 2. Multi device (50 mixed IPv4 + IPv6) + SHIM_IP + OpenWrt forwarder exemption
	var pols []schema.DevicePolicy
	for i := 1; i <= 48; i++ {
		pols = append(pols, schema.DevicePolicy{IP: fmt.Sprintf("192.0.2.%d", i+10), Mode: "proxy"})
	}
	pols = append(pols,
		schema.DevicePolicy{IP: "2001:db8::10", Mode: "media"},
		schema.DevicePolicy{IP: "2001:db8::20", Mode: "node", BoundNode: "Test-Node"},
	)
	ir50 := makeWhitelistTestIR(schema.ModeGlobal, pols)
	ir50.Network.ForwarderExemptIPs = []string{"192.0.2.250"}
	t.Setenv("CUBEX_OPENWRT_SHIM_IP", "192.0.2.231")

	mh50, err := BuildMihomo(ir50)
	if err != nil {
		t.Fatalf("BuildMihomo(50) failed: %v", err)
	}
	if !strings.Contains(string(mh50), "NOT,((OR,(") {
		t.Fatalf("Mihomo multi whitelist must emit NOT,((OR,(...))),DIRECT")
	}

	sb50, err := BuildSingBoxWithResolvConfAndSlot(ir50, "", nil, "192.0.2.1", nil)
	if err != nil {
		t.Fatalf("BuildSingBox(50) failed: %v", err)
	}
	var sbCfg map[string]any
	if err := json.Unmarshal(sb50, &sbCfg); err != nil {
		t.Fatalf("invalid sing-box JSON: %v", err)
	}
	// Verify DNS layer invert rule includes SHIM_IP, gateway IP, loopback, and configured OpenWrt host IP
	dnsRules := sbCfg["dns"].(map[string]any)["rules"].([]any)
	foundDNSGuard := false
	for _, r := range dnsRules {
		rm := r.(map[string]any)
		if rm["invert"] == true && rm["server"] == "dns-direct" {
			foundDNSGuard = true
			rawList := rm["source_ip_cidr"].([]any)
			got := make(map[string]bool)
			for _, item := range rawList {
				got[item.(string)] = true
			}
			for _, must := range []string{"127.0.0.0/8", "::1/128", "192.0.2.1/32", "192.0.2.231/32", "192.0.2.250/32", "192.0.2.11/32", "2001:db8::10/128"} {
				if !got[must] {
					t.Fatalf("sing-box DNS whitelist exempt list missing %s", must)
				}
			}
		}
	}
	if !foundDNSGuard {
		t.Fatalf("sing-box missing DNS-layer invert whitelist guard")
	}

	// Verify route layer invert rule appears BEFORE forced.example.com and global final
	routeRules := sbCfg["route"].(map[string]any)["rules"].([]any)
	guardIdx, forceIdx := -1, -1
	for i, r := range routeRules {
		rm := r.(map[string]any)
		if rm["invert"] == true && rm["outbound"] == "direct" && rm["source_ip_cidr"] != nil {
			guardIdx = i
		}
		if doms, ok := rm["domain_suffix"].([]any); ok {
			for _, d := range doms {
				if d == "forced.example.com" {
					forceIdx = i
				}
			}
		}
	}
	if guardIdx < 0 || (forceIdx >= 0 && guardIdx > forceIdx) {
		t.Fatalf("sing-box route whitelist guard missing or after ForceProxyDomains (guard=%d force=%d)", guardIdx, forceIdx)
	}
}

func TestV1037_PortableExportClearsFamilyScenesAndForwarderExempt(t *testing.T) {
	ir := makeWhitelistTestIR(schema.ModeRule, []schema.DevicePolicy{
		{IP: "192.0.2.10", Mode: "proxy"},
	})
	ir.Network.ForwarderExemptIPs = []string{"192.0.2.250"}
	clone := ir.Clone()
	prepareIRForPortable(clone)
	if clone.FamilyScenes != nil {
		t.Fatalf("prepareIRForPortable must clear FamilyScenes, got %+v", clone.FamilyScenes)
	}
	if len(clone.DevicePolicies) != 0 {
		t.Fatalf("prepareIRForPortable must clear DevicePolicies, got %+v", clone.DevicePolicies)
	}
	if len(clone.Network.ForwarderExemptIPs) != 0 {
		t.Fatalf("prepareIRForPortable must clear ForwarderExemptIPs, got %+v", clone.Network.ForwarderExemptIPs)
	}

	mhPort, err := BuildMihomoPortable(ir, PortableCompileOptions{})
	if err != nil {
		t.Fatalf("BuildMihomoPortable failed: %v", err)
	}
	if strings.Contains(string(mhPort), "NOT,((SRC-IP-CIDR,") || strings.Contains(string(mhPort), "192.0.2.10") {
		t.Fatalf("portable Mihomo must never carry family whitelist rules")
	}
	sbPort, err := BuildSingBoxPortable(ir, PortableCompileOptions{})
	if err != nil {
		t.Fatalf("BuildSingBoxPortable failed: %v", err)
	}
	if strings.Contains(string(sbPort), "192.0.2.10") || strings.Contains(string(sbPort), "192.0.2.250") {
		t.Fatalf("portable sing-box must never carry family whitelist or forwarder IPs")
	}
}
