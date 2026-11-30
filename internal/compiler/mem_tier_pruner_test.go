package compiler_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func TestBatch2_MemoryTierProfilesAndDualCoreSizing(t *testing.T) {
	cases := []struct {
		ramMB    string
		wantTier string
		wantCap  int
	}{
		{"384", "ultra-low", 512},
		{"768", "low", 1024},
		{"1024", "standard", 1536},
		{"4096", "high", 2048},
	}

	for _, tc := range cases {
		t.Run(tc.wantTier, func(t *testing.T) {
			t.Setenv("CUBEX_HOST_RAM_MB", tc.ramMB)
			prof := compiler.ResolveMemoryTierProfile()
			if prof.TierName != tc.wantTier || prof.MihomoDNSCacheSize != tc.wantCap || prof.SingboxDNSCacheCap != tc.wantCap {
				t.Fatalf("tier=%+v, want tier=%s cap=%d", prof, tc.wantTier, tc.wantCap)
			}

			ir := schema.NewDefaultIR()
			mhBytes, err := compiler.BuildMihomo(ir)
			if err != nil {
				t.Fatalf("BuildMihomo failed: %v", err)
			}
			var mhCfg struct {
				GeodataLoader string `yaml:"geodata-loader"`
				DNS           struct {
					CacheSize int `yaml:"cache-size"`
				} `yaml:"dns"`
			}
			if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
				t.Fatalf("unmarshal mihomo failed: %v", err)
			}
			if mhCfg.GeodataLoader != "memconservative" || mhCfg.DNS.CacheSize != tc.wantCap {
				t.Fatalf("Mihomo loader=%q cache-size=%d, want memconservative/%d", mhCfg.GeodataLoader, mhCfg.DNS.CacheSize, tc.wantCap)
			}

			sbBytes, err := compiler.BuildSingBox(ir)
			if err != nil {
				t.Fatalf("BuildSingBox failed: %v", err)
			}
			var sbCfg struct {
				DNS struct {
					CacheCapacity int `json:"cache_capacity"`
				} `json:"dns"`
			}
			if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
				t.Fatalf("unmarshal singbox failed: %v", err)
			}
			if sbCfg.DNS.CacheCapacity != tc.wantCap {
				t.Fatalf("sing-box cache_capacity=%d, want %d", sbCfg.DNS.CacheCapacity, tc.wantCap)
			}
		})
	}
}

func TestBatch2_MihomoMRSRulePrunerWithRealEtcDir(t *testing.T) {
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	etcDir := filepath.Join(origDir, "..", "..", "etc")
	if err := os.Chdir(etcDir); err != nil {
		t.Fatalf("chdir to etc failed: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })

	// Case 1: AdBlock disabled & standard default groups -> must prune 217heidai_ads, privacy_domain, and redundant domestic/unused MRS sets
	ir := schema.NewDefaultIR()
	ir.AdBlockEnabled = false
	ir.Proxies = []schema.ProxyNode{
		{Name: "HK-01", Type: "ss", Server: "198.51.100.10", Port: 443, Cipher: "aes-128-gcm", Password: "pwd"},
	}
	schema.SyncAllStrategyGroups(ir)

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhCfg struct {
		RuleProviders map[string]any `yaml:"rule-providers"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("unmarshal mihomo failed: %v", err)
	}
	if _, hasAds := mhCfg.RuleProviders["217heidai_ads"]; hasAds {
		t.Fatalf("217heidai_ads must be pruned when AdBlockEnabled=false")
	}
	if _, hasPriv := mhCfg.RuleProviders["privacy_domain"]; hasPriv {
		t.Fatalf("privacy_domain must be pruned when AdBlockEnabled=false")
	}
	if _, hasCN := mhCfg.RuleProviders["cn_domain"]; !hasCN {
		t.Fatalf("cn_domain must be retained")
	}
	if len(mhCfg.RuleProviders) >= 40 {
		t.Fatalf("expected Mihomo RulePruner to prune 49 MRS sets below 40 (got %d)", len(mhCfg.RuleProviders))
	}
	t.Logf("Mihomo active rule-providers (AdBlock=false, full groups): %d sets", len(mhCfg.RuleProviders))

	// Case 1b: Minimal groups (no dedicated streaming/game groups) -> prunes down to <= 8 core sets
	irMin := ir.Clone()
	irMin.Groups = []schema.StrategyGroup{
		{Name: "🌐 国外流量", Type: "select", Proxies: []string{"HK-01", "DIRECT"}},
	}
	mhMinBytes, err := compiler.BuildMihomo(irMin)
	if err != nil {
		t.Fatalf("BuildMihomo(minimal) failed: %v", err)
	}
	var mhMinCfg struct {
		RuleProviders map[string]any `yaml:"rule-providers"`
	}
	if err := yaml.Unmarshal(mhMinBytes, &mhMinCfg); err != nil {
		t.Fatalf("unmarshal minimal mihomo failed: %v", err)
	}
	if len(mhMinCfg.RuleProviders) > 8 {
		t.Fatalf("expected minimal-group Mihomo rule-providers <= 8, got %d", len(mhMinCfg.RuleProviders))
	}
	t.Logf("Mihomo active rule-providers (minimal groups): %d sets", len(mhMinCfg.RuleProviders))

	// Validate pruned config with real mihomo.exe -t
	mhBin := filepath.Join(origDir, "..", "..", "bin", "mihomo.exe")
	if _, statErr := os.Stat(mhBin); statErr == nil {
		tmpCfg := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(tmpCfg, mhBytes, 0644); err != nil {
			t.Fatal(err)
		}
		if out, chkErr := exec.Command(mhBin, "-t", "-d", etcDir, "-f", tmpCfg).CombinedOutput(); chkErr != nil {
			t.Fatalf("mihomo.exe -t failed after RulePruner: %v\n%s", chkErr, string(out))
		}
	}

	// Validate sing-box check with real etcDir as well
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	sbBin := filepath.Join(origDir, "..", "..", "bin", "sing-box.exe")
	if _, statErr := os.Stat(sbBin); statErr == nil {
		tmpCfg := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(tmpCfg, sbBytes, 0644); err != nil {
			t.Fatal(err)
		}
		if out, chkErr := exec.Command(sbBin, "check", "-c", tmpCfg, "-D", etcDir).CombinedOutput(); chkErr != nil {
			t.Fatalf("sing-box.exe check failed: %v\n%s", chkErr, string(out))
		}
	}

	// Case 2: DirectPassthrough must prune all rule-providers to 0
	irDirect := ir.Clone()
	irDirect.Meta.ProxyPaused = true
	directBytes, err := compiler.BuildMihomo(irDirect)
	if err != nil {
		t.Fatalf("BuildMihomo(direct) failed: %v", err)
	}
	var mhDirect struct {
		RuleProviders map[string]any `yaml:"rule-providers"`
	}
	if err := yaml.Unmarshal(directBytes, &mhDirect); err != nil {
		t.Fatalf("unmarshal direct mihomo failed: %v", err)
	}
	if len(mhDirect.RuleProviders) != 0 {
		t.Fatalf("expected 0 rule-providers in direct passthrough mode, got %d", len(mhDirect.RuleProviders))
	}
}
