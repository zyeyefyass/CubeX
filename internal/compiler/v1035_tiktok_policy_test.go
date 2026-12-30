package compiler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func TestV1035TikTokRoutesToAIWithoutHurtingByteDance(t *testing.T) {
	// 1. Verify builtinBizRules ordering: bytedance (domestic) precedes tiktok (AI)
	byteIdx, tiktokIdx := -1, -1
	for i, spec := range builtinBizRules {
		switch spec.slug {
		case "bytedance":
			byteIdx = i
			if spec.targetKind != bizTargetDomestic {
				t.Fatalf("bytedance must stay bizTargetDomestic, got %d", spec.targetKind)
			}
		case "tiktok":
			tiktokIdx = i
			if spec.targetKind != bizTargetAI {
				t.Fatalf("tiktok must route to bizTargetAI, got %d", spec.targetKind)
			}
		}
	}
	if byteIdx < 0 || tiktokIdx < 0 || byteIdx >= tiktokIdx {
		t.Fatalf("expected bytedance (%d) before tiktok (%d)", byteIdx, tiktokIdx)
	}

	// 2. Mixed subscription (HK + US + SG): TikTok resolves to AI group (excluding HK/MO/DIRECT)
	mixedIR := schema.NewDefaultIR()
	mixedIR.Proxies = []schema.ProxyNode{
		{Name: "HK-01", Type: "ss", Server: "203.0.113.1", Port: 443, Cipher: "aes-256-gcm", Password: "pw1"},
		{Name: "US-01", Type: "ss", Server: "203.0.113.2", Port: 443, Cipher: "aes-256-gcm", Password: "pw2"},
		{Name: "SG-01", Type: "ss", Server: "203.0.113.3", Port: 443, Cipher: "aes-256-gcm", Password: "pw3"},
	}
	schema.SyncAllStrategyGroups(mixedIR)

	mhBytes, err := BuildMihomo(mixedIR)
	if err != nil {
		t.Fatalf("BuildMihomo mixed failed: %v", err)
	}
	var mhDoc map[string]any
	if err := yaml.Unmarshal(mhBytes, &mhDoc); err != nil {
		t.Fatalf("yaml.Unmarshal mixed failed: %v", err)
	}
	aiGroup := ""
	for _, rawG := range mhDoc["proxy-groups"].([]any) {
		g := rawG.(map[string]any)
		name := g["name"].(string)
		if strings.Contains(name, "AI") {
			aiGroup = name
			for _, p := range g["proxies"].([]any) {
				ps := p.(string)
				if ps == "HK-01" || ps == "DIRECT" {
					t.Fatalf("AI group %q must exclude HK/MO/DIRECT, found %q", name, ps)
				}
			}
		}
	}
	if aiGroup == "" {
		t.Fatalf("expected AI proxy group in mixed subscription")
	}
	tiktokRuleFound := false
	for _, rawR := range mhDoc["rules"].([]any) {
		rs := rawR.(string)
		if strings.Contains(rs, "tiktok_mrs,") {
			tiktokRuleFound = true
			if !strings.HasSuffix(rs, ","+aiGroup) {
				t.Fatalf("expected tiktok_mrs -> %q, got %q", aiGroup, rs)
			}
		}
	}
	if !tiktokRuleFound {
		t.Fatalf("expected tiktok_mrs rule in mixed Mihomo config")
	}

	// Verify sing-box mixed compilation succeeds with valid JSON
	sbBytes, err := BuildSingBox(mixedIR)
	if err != nil {
		t.Fatalf("BuildSingBox mixed failed: %v", err)
	}
	var sbDoc map[string]any
	if err := json.Unmarshal(sbBytes, &sbDoc); err != nil {
		t.Fatalf("json.Unmarshal mixed failed: %v", err)
	}

	// 3. Pure HK/MO subscription: safe fallback, zero empty proxy groups
	hkOnlyIR := schema.NewDefaultIR()
	hkOnlyIR.Proxies = []schema.ProxyNode{
		{Name: "HK-01", Type: "ss", Server: "203.0.113.10", Port: 443, Cipher: "aes-256-gcm", Password: "pw1"},
		{Name: "MO-01", Type: "ss", Server: "203.0.113.11", Port: 443, Cipher: "aes-256-gcm", Password: "pw2"},
	}
	schema.SyncAllStrategyGroups(hkOnlyIR)
	mhHK, err := BuildMihomo(hkOnlyIR)
	if err != nil {
		t.Fatalf("BuildMihomo HK-only failed: %v", err)
	}
	var hkDoc map[string]any
	if err := yaml.Unmarshal(mhHK, &hkDoc); err != nil {
		t.Fatalf("yaml.Unmarshal HK-only failed: %v", err)
	}
	for _, rawG := range hkDoc["proxy-groups"].([]any) {
		g := rawG.(map[string]any)
		if len(g["proxies"].([]any)) == 0 {
			t.Fatalf("HK-only proxy group %q must not be empty", g["name"])
		}
	}
	if _, err := BuildSingBox(hkOnlyIR); err != nil {
		t.Fatalf("BuildSingBox HK-only failed: %v", err)
	}

	// 4. MinimalGroups & Portable export: no dangling outbound target for tiktok
	minIR := schema.NewDefaultIR()
	minIR.Meta.MinimalGroups = true
	minIR.Proxies = []schema.ProxyNode{
		{Name: "US-01", Type: "ss", Server: "203.0.113.20", Port: 443, Cipher: "aes-256-gcm", Password: "pw1"},
	}
	schema.SyncAllStrategyGroups(minIR)
	mhMin, err := BuildMihomoPortable(minIR, PortableCompileOptions{
		RuleBaseURL: "https://example.com",
		ExportToken: "tok123",
	})
	if err != nil {
		t.Fatalf("BuildMihomoPortable minimal failed: %v", err)
	}
	var minDoc map[string]any
	if err := yaml.Unmarshal(mhMin, &minDoc); err != nil {
		t.Fatalf("yaml.Unmarshal minimal failed: %v", err)
	}
	validGroups := map[string]bool{"DIRECT": true, "REJECT": true, "GLOBAL": true}
	for _, rawG := range minDoc["proxy-groups"].([]any) {
		g := rawG.(map[string]any)
		validGroups[g["name"].(string)] = true
	}
	for _, rawR := range minDoc["rules"].([]any) {
		rs := rawR.(string)
		if strings.Contains(rs, "tiktok_mrs,") {
			parts := strings.Split(rs, ",")
			target := parts[len(parts)-1]
			if !validGroups[target] {
				t.Fatalf("minimal portable tiktok_mrs points to dangling group %q", target)
			}
		}
	}
	if _, err := BuildSingBoxPortable(minIR, PortableCompileOptions{
		RuleBaseURL: "https://example.com",
		ExportToken: "tok123",
	}); err != nil {
		t.Fatalf("BuildSingBoxPortable minimal failed: %v", err)
	}
}
