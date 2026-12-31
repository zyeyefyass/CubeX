package compiler_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func TestV1033_EmptyRulesDirGracefulDegradationDualCore(t *testing.T) {
	emptyStore := t.TempDir()
	emptyRulesDir := filepath.Join(emptyStore, "etc", "rules")
	if err := os.MkdirAll(emptyRulesDir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CUBEX_STORE_DIR", emptyStore)

	ir := schema.NewDefaultIR()
	ir.AdBlockEnabled = true
	ir.Proxies = buildRichSampleNodes()
	schema.SyncAllStrategyGroups(ir)

	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox empty rules dir failed: %v", err)
	}
	sbStr := string(sbBytes)
	if strings.Contains(sbStr, "adblocksingbox.srs") || strings.Contains(sbStr, "geosite-cn.srs") || strings.Contains(sbStr, "geoip-cn.srs") {
		t.Fatalf("sing-box must skip missing local .srs sets in empty rules dir:\n%s", sbStr)
	}

	var sbDoc struct {
		DNS struct {
			Rules []map[string]any `json:"rules"`
		} `json:"dns"`
		Route struct {
			RuleSet []map[string]any `json:"rule_set"`
			Rules   []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(sbBytes, &sbDoc); err != nil {
		t.Fatalf("unmarshal singbox json: %v", err)
	}
	if len(sbDoc.Route.RuleSet) != 0 {
		t.Fatalf("expected 0 route.rule_set when rules/ is empty, got %d", len(sbDoc.Route.RuleSet))
	}
	for _, dr := range sbDoc.DNS.Rules {
		if _, hasRS := dr["rule_set"]; hasRS {
			t.Fatalf("dns.rules leaked dangling rule_set ref when rules/ is empty: %+v", dr)
		}
	}
	for _, rr := range sbDoc.Route.Rules {
		if _, hasRS := rr["rule_set"]; hasRS {
			t.Fatalf("route.rules leaked dangling rule_set ref when rules/ is empty: %+v", rr)
		}
	}

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo empty rules dir failed: %v", err)
	}
	var mhDoc struct {
		RuleProviders map[string]any `yaml:"rule-providers"`
		Rules         []string       `yaml:"rules"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhDoc); err != nil {
		t.Fatalf("unmarshal mihomo yaml: %v", err)
	}
	if len(mhDoc.RuleProviders) != 0 {
		t.Fatalf("expected 0 rule-providers when rules/ is empty, got %d", len(mhDoc.RuleProviders))
	}
	for _, r := range mhDoc.Rules {
		if strings.Contains(r, "RULE-SET,") {
			t.Fatalf("mihomo rules leaked RULE-SET when rules/ is empty: %s", r)
		}
	}

	// Real sing-box v1.14.13 check with completely empty rules dir must succeed (0 ERROR / 0 WARN)
	if sbBin := findRepoBin(t, "sing-box.exe"); sbBin != "" {
		cfgPath := filepath.Join(t.TempDir(), "sb_empty_rules.json")
		_ = os.WriteFile(cfgPath, sbBytes, 0644)
		out, err := exec.Command(sbBin, "check", "-c", cfgPath, "-D", filepath.Join(emptyStore, "etc")).CombinedOutput()
		if err != nil {
			t.Fatalf("sing-box check failed with empty rules dir: %v\n%s", err, string(out))
		}
		if strings.Contains(strings.ToLower(string(out)), "warn") || strings.Contains(strings.ToLower(string(out)), "deprecated") {
			t.Fatalf("sing-box check emitted warning/deprecated on empty rules dir:\n%s", string(out))
		}
	}

	// Real mihomo v1.19.36 -t with completely empty etc/ dir must succeed without GeoSite download failure
	if mhBin := findRepoBin(t, "mihomo.exe"); mhBin != "" {
		cfgPath := filepath.Join(t.TempDir(), "mh_empty_rules.yaml")
		_ = os.WriteFile(cfgPath, mhBytes, 0644)
		if out, err := exec.Command(mhBin, "-t", "-d", filepath.Join(emptyStore, "etc"), "-f", cfgPath).CombinedOutput(); err != nil {
			t.Fatalf("mihomo -t failed with empty etc dir: %v\n%s", err, string(out))
		}
	}
}

func TestV1033_ChainedProxyGroupTargetCycleAvoidanceAndPortable(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "[香港] HK-Transit", Type: "trojan", Server: "hk-transit.example.com", Port: 443, Password: "p1"},
		{Name: "[日本] JP-Landing", Type: "vless", Server: "jp-landing.example.com", Port: 443, UUID: "11111111-1111-4111-8111-111111111111", DialerProxy: "🇭🇰 香港自动"},
		{Name: "[香港] HK-SelfGroupLoop", Type: "trojan", Server: "hk-exit.example.com", Port: 443, Password: "p2", DialerProxy: "🇭🇰 香港自动"},
		{Name: "[美国] US-Dangling", Type: "trojan", Server: "us-dangling.example.com", Port: 443, Password: "p3", DialerProxy: "DIRECT"},
		{Name: "[新加坡] SG-CycleA", Type: "trojan", Server: "sg-a.example.com", Port: 443, Password: "p4", DialerProxy: "[新加坡] SG-CycleB"},
		{Name: "[新加坡] SG-CycleB", Type: "trojan", Server: "sg-b.example.com", Port: 443, Password: "p5", DialerProxy: "[新加坡] SG-CycleA"},
		{Name: "[自建] Home-Relay", Type: "socks5", Server: "192.168.10.20", Port: 1080},
		{Name: "[自建] Exit-Over-Local", Type: "trojan", Server: "exit-public.example.com", Port: 443, Password: "p6", DialerProxy: "[自建] Home-Relay"},
		{Name: "[自建] Exit-Over-Node", Type: "trojan", Server: "exit-public2.example.com", Port: 443, Password: "p7", DialerProxy: "[香港] HK-Transit"},
	}

	// Simulate legacy RawConfig dialer migration via NormalizeDefaults
	legacyNode := schema.ProxyNode{
		Name: "[自建] Legacy-Detour", Type: "trojan", Server: "legacy.example.com", Port: 443, Password: "p8",
		RawConfig: map[string]any{"dialer-proxy": "[香港] HK-Transit"},
	}
	ir.Proxies = append(ir.Proxies, legacyNode)
	ir.NormalizeDefaults()
	if ir.Proxies[len(ir.Proxies)-1].DialerProxy != "[香港] HK-Transit" {
		t.Fatalf("NormalizeDefaults did not migrate RawConfig dialer-proxy")
	}

	schema.SyncAllStrategyGroups(ir)

	// Verify HK-SelfGroupLoop was excluded from 🇭🇰 香港自动 to avoid group cycle
	for _, g := range ir.Groups {
		if g.Name == "🇭🇰 香港自动" {
			for _, m := range g.Proxies {
				if m == "[香港] HK-SelfGroupLoop" {
					t.Fatalf("HK-SelfGroupLoop must be automatically excluded from 🇭🇰 香港自动")
				}
			}
		}
	}

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo chained failed: %v", err)
	}
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox chained failed: %v", err)
	}

	var mhDoc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhDoc); err != nil {
		t.Fatal(err)
	}
	mhMap := map[string]map[string]any{}
	for _, p := range mhDoc.Proxies {
		if n, _ := p["name"].(string); n != "" {
			mhMap[n] = p
		}
	}
	if mhMap["[日本] JP-Landing"]["dialer-proxy"] != "🇭🇰 香港自动" {
		t.Fatalf("Mihomo expected group dialer-proxy '🇭🇰 香港自动', got %v", mhMap["[日本] JP-Landing"]["dialer-proxy"])
	}
	if _, hasBad := mhMap["[美国] US-Dangling"]["dialer-proxy"]; hasBad {
		t.Fatalf("Mihomo must strip reserved DIRECT target")
	}
	if mhMap["[新加坡] SG-CycleA"]["dialer-proxy"] != nil && mhMap["[新加坡] SG-CycleB"]["dialer-proxy"] != nil {
		t.Fatalf("Mihomo must break A<->B cycle")
	}

	var sbDoc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(sbBytes, &sbDoc); err != nil {
		t.Fatal(err)
	}
	sbMap := map[string]map[string]any{}
	for _, ob := range sbDoc.Outbounds {
		if tag, _ := ob["tag"].(string); tag != "" {
			sbMap[tag] = ob
		}
	}
	if sbMap["[日本] JP-Landing"]["detour"] != "🇭🇰 香港自动" {
		t.Fatalf("sing-box expected group detour '🇭🇰 香港自动', got %v", sbMap["[日本] JP-Landing"]["detour"])
	}
	if _, hasBad := sbMap["[美国] US-Dangling"]["detour"]; hasBad {
		t.Fatalf("sing-box must strip reserved DIRECT detour")
	}
	if sbMap["[新加坡] SG-CycleA"]["detour"] != nil && sbMap["[新加坡] SG-CycleB"]["detour"] != nil {
		t.Fatalf("sing-box must break A<->B detour cycle")
	}

	// Real dual-core syntax checks
	if sbBin := findRepoBin(t, "sing-box.exe"); sbBin != "" {
		cfgPath := filepath.Join(t.TempDir(), "sb_chain.json")
		_ = os.WriteFile(cfgPath, sbBytes, 0644)
		etcDir := filepath.Join(filepath.Dir(filepath.Dir(sbBin)), "etc")
		if out, err := exec.Command(sbBin, "check", "-c", cfgPath, "-D", etcDir).CombinedOutput(); err != nil {
			t.Fatalf("real sing-box check failed on chained config: %v\n%s", err, string(out))
		}
	}
	if mhBin := findRepoBin(t, "mihomo.exe"); mhBin != "" {
		cfgPath := filepath.Join(t.TempDir(), "mh_chain.yaml")
		_ = os.WriteFile(cfgPath, mhBytes, 0644)
		etcDir := filepath.Join(filepath.Dir(filepath.Dir(mhBin)), "etc")
		if out, err := exec.Command(mhBin, "-t", "-d", etcDir, "-f", cfgPath).CombinedOutput(); err != nil {
			t.Fatalf("real mihomo -t failed on chained config: %v\n%s", err, string(out))
		}
	}

	// Portable mode: private Home-Relay removed -> Exit-Over-Local detour stripped, Exit-Over-Node detour kept
	mhPort, err := compiler.BuildMihomoPortable(ir, compiler.PortableCompileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var mhPortDoc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	_ = yaml.Unmarshal(mhPort, &mhPortDoc)
	pmap := map[string]map[string]any{}
	for _, p := range mhPortDoc.Proxies {
		if n, _ := p["name"].(string); n != "" {
			pmap[n] = p
		}
	}
	if _, ok := pmap["[自建] Exit-Over-Local"]["dialer-proxy"]; ok {
		t.Fatalf("portable export must strip detour referencing removed private relay node")
	}
	if pmap["[自建] Exit-Over-Node"]["dialer-proxy"] != "[香港] HK-Transit" {
		t.Fatalf("portable export must preserve public node relay chain")
	}
}
