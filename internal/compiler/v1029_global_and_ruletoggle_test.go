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

func TestV1029_TelegramCIDRsValidation(t *testing.T) {
	if err := schema.ValidateTelegramCIDRs(schema.TelegramOfficialIPv4CIDRs); err != nil {
		t.Fatalf("TelegramOfficialIPv4CIDRs validation failed: %v", err)
	}
	if len(schema.TelegramOfficialIPv4CIDRs) < 8 {
		t.Fatalf("expected >=8 Telegram CIDRs, got %d", len(schema.TelegramOfficialIPv4CIDRs))
	}
}

func TestV1029_ModeGlobalDualCoreSymmetryAndRulesPreserved(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = buildRichSampleNodes()
	ir.Meta.ProxyMode = schema.ModeGlobal
	ir.Meta.GlobalTarget = "HK-Reality-01"
	schema.SyncAllStrategyGroups(ir)

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo global failed: %v", err)
	}
	var mhCfg struct {
		Mode string `yaml:"mode"`
		DNS  struct {
			DirectNameserver      []string `yaml:"default-nameserver"`
			ProxyServerNameserver []string `yaml:"proxy-server-nameserver"`
			FakeIPFilterMode      string   `yaml:"fake-ip-filter-mode"`
			FakeIPFilter          []string `yaml:"fake-ip-filter"`
		} `yaml:"dns"`
		ProxyGroups []struct {
			Name    string   `yaml:"name"`
			Proxies []string `yaml:"proxies"`
		} `yaml:"proxy-groups"`
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("yaml unmarshal failed: %v", err)
	}

	// 专家补丁1：严禁输出 mode: global 导致跳过 rules 段引发内网失联/自环
	if mhCfg.Mode != "rule" {
		t.Fatalf("Mihomo ModeGlobal must emit mode='rule' to keep rules engine active, got %q", mhCfg.Mode)
	}
	if len(mhCfg.Rules) == 0 || mhCfg.Rules[len(mhCfg.Rules)-1] != "MATCH,HK-Reality-01" {
		t.Fatalf("expected Mihomo global rules end with MATCH,HK-Reality-01, got %v", mhCfg.Rules)
	}

	joinedRules := strings.Join(mhCfg.Rules, "\n")
	if !strings.Contains(joinedRules, "IP-CIDR,192.168.0.0/16,DIRECT,no-resolve") ||
		!strings.Contains(joinedRules, "IP-CIDR,223.6.6.6/32,DIRECT,no-resolve") ||
		!strings.Contains(joinedRules, "IP-CIDR,119.28.28.28/32,DIRECT,no-resolve") {
		t.Fatalf("Mihomo ModeGlobal missing LAN/backup-DNS DIRECT rules:\n%s", joinedRules)
	}
	if strings.Contains(joinedRules, "RULE-SET,cn_domain,") {
		t.Fatalf("Mihomo ModeGlobal must NOT bypass domestic sites via cn_domain rule")
	}

	hasGlobalGroup := false
	for _, g := range mhCfg.ProxyGroups {
		if g.Name == "GLOBAL" && len(g.Proxies) > 0 && g.Proxies[0] == "HK-Reality-01" {
			hasGlobalGroup = true
		}
	}
	if !hasGlobalGroup {
		t.Fatalf("expected GLOBAL selector group starting with HK-Reality-01")
	}
	if mhCfg.DNS.FakeIPFilterMode != "rule" || len(mhCfg.DNS.FakeIPFilter) == 0 {
		t.Fatalf("expected Mihomo ModeGlobal fake-ip-filter-mode=rule with non-empty entries, got mode=%q len=%d", mhCfg.DNS.FakeIPFilterMode, len(mhCfg.DNS.FakeIPFilter))
	}
	for _, f := range mhCfg.DNS.FakeIPFilter {
		if !strings.HasSuffix(f, ",real-ip") && !strings.HasSuffix(f, ",fake-ip") {
			t.Fatalf("Mihomo ModeGlobal fake-ip-filter entry missing rule action suffix: %q", f)
		}
	}

	// sing-box symmetry
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox global failed: %v", err)
	}
	var sbCfg struct {
		Route struct {
			Final string           `json:"final"`
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
		Experimental struct {
			ClashAPI struct {
				DefaultMode string `json:"default_mode"`
			} `json:"clash_api"`
		} `json:"experimental"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("singbox json unmarshal failed: %v", err)
	}
	if sbCfg.Route.Final != "HK-Reality-01" {
		t.Fatalf("expected singbox route.final='HK-Reality-01', got %q", sbCfg.Route.Final)
	}
	if sbCfg.Experimental.ClashAPI.DefaultMode != "rule" {
		t.Fatalf("expected singbox clash_api.default_mode='rule' to match mihomo, got %q", sbCfg.Experimental.ClashAPI.DefaultMode)
	}

	sbStr := string(sbBytes)
	if strings.Contains(sbStr, `"geosite-cn"`) || strings.Contains(sbStr, `"217heidai-ads"`) {
		t.Fatalf("singbox ModeGlobal should prune geosite-cn and adblock rule_sets")
	}

	// Real sing-box / mihomo syntax verification if binaries are present
	if sbBin := findRepoBin(t, "sing-box.exe"); sbBin != "" {
		tmp := t.TempDir()
		cfgPath := filepath.Join(tmp, "sb_global.json")
		_ = os.WriteFile(cfgPath, sbBytes, 0644)
		etcDir := filepath.Join(filepath.Dir(filepath.Dir(sbBin)), "etc")
		if out, err := exec.Command(sbBin, "check", "-c", cfgPath, "-D", etcDir).CombinedOutput(); err != nil {
			t.Fatalf("sing-box check failed: %v\n%s", err, string(out))
		}
	}
}

func TestV1029_GroupRuleRoutingToggleDualCore(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = buildRichSampleNodes()
	ir.Meta.ProxyMode = schema.ModeRule
	schema.SyncAllStrategyGroups(ir)

	for i := range ir.Groups {
		if ir.Groups[i].Name == "Telegram" || ir.Groups[i].Name == "Steam 游戏" || ir.Groups[i].Name == "🛑 广告拦截" {
			ir.Groups[i].RuleDisabled = true
		}
	}

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	mhStr := string(mhBytes)
	if strings.Contains(mhStr, "telegram.org,Telegram") || strings.Contains(mhStr, "steampowered.com,Steam 游戏") {
		t.Fatalf("Mihomo should omit dedicated rules for RuleDisabled groups:\n%s", mhStr)
	}
	if strings.Contains(mhStr, "RULE-SET,217heidai_ads,REJECT") {
		t.Fatalf("Mihomo should omit adblock reject rule when 🛑 广告拦截 RuleDisabled=true")
	}

	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	sbStr := string(sbBytes)
	if strings.Contains(sbStr, `"telegram.org"`) || strings.Contains(sbStr, `"steampowered.com"`) {
		t.Fatalf("singbox should omit dedicated rules for RuleDisabled groups")
	}
	if strings.Contains(sbStr, `"217heidai-ads"`) {
		t.Fatalf("singbox should prune 217heidai-ads when 🛑 广告拦截 RuleDisabled=true")
	}
}
