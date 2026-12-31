package compiler_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1023_ProbeSlotDualStackLoopbackRulesInBothCores(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "Node-HK-01", Type: "vless", Server: "hk01.example.com", Port: 443, UUID: "11111111-1111-1111-1111-111111111111"},
		{Name: "Node-JP-01", Type: "vless", Server: "jp01.example.com", Port: 443, UUID: "22222222-2222-2222-2222-222222222222"},
	}
	schema.SyncAllStrategyGroups(ir)

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	mhYAML := string(mhBytes)
	if !strings.Contains(mhYAML, "name: "+schema.ProbeSlotGroupName) {
		t.Fatalf("Mihomo YAML missing selector %s", schema.ProbeSlotGroupName)
	}
	wantV4Rule := "AND,((SRC-IP-CIDR,127.0.0.0/8,no-resolve),(DOMAIN,speed.cloudflare.com))," + schema.ProbeSlotGroupName
	wantV6Rule := "AND,((SRC-IP-CIDR,::1/128,no-resolve),(DOMAIN,speed.cloudflare.com))," + schema.ProbeSlotGroupName
	wantCFV4 := "AND,((SRC-IP-CIDR,127.0.0.0/8,no-resolve),(DOMAIN,cloudflare.com))," + schema.ProbeSlotGroupName
	wantCFV6 := "AND,((SRC-IP-CIDR,::1/128,no-resolve),(DOMAIN,cloudflare.com))," + schema.ProbeSlotGroupName
	if !strings.Contains(mhYAML, wantV4Rule) || !strings.Contains(mhYAML, wantV6Rule) || !strings.Contains(mhYAML, wantCFV4) || !strings.Contains(mhYAML, wantCFV6) {
		t.Fatalf("Mihomo YAML missing dual-stack loopback rules for %s:\nwant:\n%s\n%s\n%s\n%s", schema.ProbeSlotGroupName, wantV4Rule, wantV6Rule, wantCFV4, wantCFV6)
	}
	if idxLoop, idxGlobal := strings.Index(mhYAML, wantV4Rule), strings.Index(mhYAML, "DOMAIN,speed.cloudflare.com,🌐 国外流量"); idxGlobal > 0 && idxLoop > idxGlobal {
		t.Fatalf("Mihomo loopback probe rule must precede global speed.cloudflare.com rule")
	}

	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(sbBytes, &parsed); err != nil {
		t.Fatalf("unmarshal sing-box JSON failed: %v", err)
	}

	outbounds, _ := parsed["outbounds"].([]any)
	foundSlot := false
	for _, raw := range outbounds {
		ob, _ := raw.(map[string]any)
		if ob["tag"] == schema.ProbeSlotGroupName && ob["type"] == "selector" {
			foundSlot = true
			break
		}
	}
	if !foundSlot {
		t.Fatalf("sing-box outbounds missing selector %s", schema.ProbeSlotGroupName)
	}

	routeMap, _ := parsed["route"].(map[string]any)
	rules, _ := routeMap["rules"].([]any)
	foundDualLoopbackRule := false
	for _, raw := range rules {
		rm, _ := raw.(map[string]any)
		if rm["outbound"] != schema.ProbeSlotGroupName {
			continue
		}
		cidrs, _ := rm["source_ip_cidr"].([]any)
		domains, _ := rm["domain"].([]any)
		hasV4, hasV6, hasDom, hasCF := false, false, false, false
		for _, c := range cidrs {
			if c == "127.0.0.0/8" {
				hasV4 = true
			}
			if c == "::1/128" {
				hasV6 = true
			}
		}
		for _, d := range domains {
			if d == "speed.cloudflare.com" {
				hasDom = true
			}
			if d == "cloudflare.com" {
				hasCF = true
			}
		}
		if hasV4 && hasV6 && hasDom && hasCF {
			foundDualLoopbackRule = true
			break
		}
	}
	if !foundDualLoopbackRule {
		t.Fatalf("sing-box route.rules missing dual-stack source_ip_cidr [127.0.0.0/8, ::1/128] + speed.cloudflare.com rule for %s", schema.ProbeSlotGroupName)
	}
}
