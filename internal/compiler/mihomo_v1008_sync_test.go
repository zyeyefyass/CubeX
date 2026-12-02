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

func TestV1008_MihomoTFOAlignmentWithSingbox(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{
			Name:   "vless-default",
			Type:   "vless",
			Server: "203.0.113.10",
			Port:   443,
			UUID:   "11111111-2222-3333-4444-555555555555",
			TLS:    true,
			SNI:    "example.com",
		},
		{
			Name:     "vmess-false-tfo",
			Type:     "vmess",
			Server:   "203.0.113.11",
			Port:     443,
			UUID:     "22222222-2222-3333-4444-555555555555",
			RawConfig: map[string]any{"tfo": false},
		},
		{
			Name:     "trojan-str-tfo",
			Type:     "trojan",
			Server:   "203.0.113.12",
			Port:     443,
			Password: "secret",
			RawConfig: map[string]any{"tfo": "true"},
		},
		{
			Name:     "ss-no-tfo",
			Type:     "ss",
			Server:   "203.0.113.13",
			Port:     8388,
			Cipher:   "aes-128-gcm",
			Password: "secret",
		},
		{
			Name:     "shadowsocks-true-tfo",
			Type:     "shadowsocks",
			Server:   "203.0.113.14",
			Port:     8388,
			Cipher:   "aes-128-gcm",
			Password: "secret",
			RawConfig: map[string]any{"tfo": true},
		},
		{
			Name:      "vless-true-tfo",
			Type:      "vless",
			Server:    "203.0.113.15",
			Port:      443,
			UUID:      "33333333-2222-3333-4444-555555555555",
			TLS:       true,
			SNI:       "example.org",
			RawConfig: map[string]any{"tfo": true},
		},
	}
	schema.SyncAllStrategyGroups(ir)

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhCfg struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("unmarshal mihomo yaml failed: %v", err)
	}

	byName := make(map[string]map[string]any, len(mhCfg.Proxies))
	for _, p := range mhCfg.Proxies {
		name, _ := p["name"].(string)
		byName[name] = p
	}

	for _, disabledName := range []string{"vless-default", "vmess-false-tfo", "trojan-str-tfo", "ss-no-tfo"} {
		p, ok := byName[disabledName]
		if !ok {
			t.Fatalf("missing proxy %q in Mihomo output", disabledName)
		}
		if v, exists := p["tfo"]; exists {
			t.Fatalf("proxy %q must omit tfo unless RawConfig[\"tfo\"] == true, got %v", disabledName, v)
		}
	}

	for _, enabledName := range []string{"shadowsocks-true-tfo", "vless-true-tfo"} {
		p, ok := byName[enabledName]
		if !ok {
			t.Fatalf("missing proxy %q in Mihomo output", enabledName)
		}
		if v, _ := p["tfo"].(bool); !v {
			t.Fatalf("proxy %q with RawConfig[\"tfo\"]=true must preserve tfo=true, got %v", enabledName, p["tfo"])
		}
	}

	// Verify sing-box parity
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbCfg struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("unmarshal sing-box json failed: %v", err)
	}
	sbByTag := make(map[string]map[string]any, len(sbCfg.Outbounds))
	for _, ob := range sbCfg.Outbounds {
		tag, _ := ob["tag"].(string)
		sbByTag[tag] = ob
	}
	if _, exists := sbByTag["vless-default"]["tcp_fast_open"]; exists {
		t.Fatalf("sing-box vless-default must omit tcp_fast_open")
	}
	if v, _ := sbByTag["vless-true-tfo"]["tcp_fast_open"].(bool); !v {
		t.Fatalf("sing-box vless-true-tfo must preserve tcp_fast_open=true")
	}
}

func TestV1008_MihomoHysteria2ObfsGuard(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{
			Name:      "hy2-none-lower",
			Type:      "hysteria2",
			Server:    "203.0.113.20",
			Port:      443,
			Password:  "p1",
			RawConfig: map[string]any{"obfs": "none", "obfs-password": "stray-password"},
		},
		{
			Name:      "hy2-none-upper",
			Type:      "hy2",
			Server:    "203.0.113.21",
			Port:      443,
			Password:  "p2",
			RawConfig: map[string]any{"obfs": "NoNe"},
		},
		{
			Name:      "hy2-missing-pass",
			Type:      "hysteria2",
			Server:    "203.0.113.22",
			Port:      443,
			Password:  "p3",
			RawConfig: map[string]any{"obfs": "salamander"},
		},
		{
			Name:      "hy2-blank-pass",
			Type:      "hysteria2",
			Server:    "203.0.113.23",
			Port:      443,
			Password:  "p4",
			RawConfig: map[string]any{"obfs": "salamander", "obfs-password": "   "},
		},
		{
			Name:      "hy2-map-empty-pass",
			Type:      "hysteria2",
			Server:    "203.0.113.24",
			Port:      443,
			Password:  "p5",
			RawConfig: map[string]any{"obfs": map[string]any{"type": "salamander"}},
		},
		{
			Name:      "hy2-map-none",
			Type:      "hysteria2",
			Server:    "203.0.113.25",
			Port:      443,
			Password:  "p6",
			RawConfig: map[string]any{"obfs": map[string]any{"type": "NONE", "password": "abc"}},
		},
		{
			Name:      "hy2-valid-str",
			Type:      "hysteria2",
			Server:    "203.0.113.26",
			Port:      443,
			Password:  "p7",
			RawConfig: map[string]any{"obfs": "salamander", "obfs-password": "obfs-secret-1"},
		},
		{
			Name:      "hy2-valid-map",
			Type:      "hysteria2",
			Server:    "203.0.113.27",
			Port:      443,
			Password:  "p8",
			RawConfig: map[string]any{"obfs": map[string]any{"type": "salamander", "password": "obfs-secret-2"}},
		},
	}
	schema.SyncAllStrategyGroups(ir)

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhCfg struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("unmarshal mihomo yaml failed: %v", err)
	}

	byName := make(map[string]map[string]any, len(mhCfg.Proxies))
	for _, p := range mhCfg.Proxies {
		name, _ := p["name"].(string)
		byName[name] = p
	}

	for _, strippedName := range []string{
		"hy2-none-lower",
		"hy2-none-upper",
		"hy2-missing-pass",
		"hy2-blank-pass",
		"hy2-map-empty-pass",
		"hy2-map-none",
	} {
		p, ok := byName[strippedName]
		if !ok {
			t.Fatalf("missing proxy %q", strippedName)
		}
		if _, hasObfs := p["obfs"]; hasObfs {
			t.Fatalf("proxy %q must delete obfs, got %v", strippedName, p["obfs"])
		}
		if _, hasPwd := p["obfs-password"]; hasPwd {
			t.Fatalf("proxy %q must delete obfs-password, got %v", strippedName, p["obfs-password"])
		}
	}

	if p := byName["hy2-valid-str"]; p["obfs"] != "salamander" || p["obfs-password"] != "obfs-secret-1" {
		t.Fatalf("hy2-valid-str unexpected obfs fields: obfs=%v obfs-password=%v", p["obfs"], p["obfs-password"])
	}
	if p := byName["hy2-valid-map"]; p["obfs"] != "salamander" || p["obfs-password"] != "obfs-secret-2" {
		t.Fatalf("hy2-valid-map unexpected obfs fields: obfs=%v obfs-password=%v", p["obfs"], p["obfs-password"])
	}

	// Verify sing-box also ignores obfs: none
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbCfg struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("unmarshal sing-box json failed: %v", err)
	}
	for _, ob := range sbCfg.Outbounds {
		if ob["tag"] == "hy2-none-lower" {
			if _, hasObfs := ob["obfs"]; hasObfs {
				t.Fatalf("sing-box hy2-none-lower must omit obfs block, got %v", ob["obfs"])
			}
		}
	}

	// Optional real binary dry-run check when binaries exist under ../../bin or via CUBEX_MIHOMO_BIN
	mhBin := filepath.Join("..", "..", "bin", "mihomo.exe")
	if _, statErr := os.Stat(mhBin); statErr != nil {
		if envBin := strings.TrimSpace(os.Getenv("CUBEX_MIHOMO_BIN")); envBin != "" {
			mhBin = envBin
		}
	}
	if _, statErr := os.Stat(mhBin); statErr == nil {
		tmpDir := t.TempDir()
		cfgPath := filepath.Join(tmpDir, "config.yaml")
		if err := os.WriteFile(cfgPath, mhBytes, 0644); err != nil {
			t.Fatal(err)
		}
		if out, chkErr := exec.Command(mhBin, "-t", "-d", tmpDir, "-f", cfgPath).CombinedOutput(); chkErr != nil {
			t.Fatalf("mihomo.exe -t failed: %v\n%s", chkErr, string(out))
		}
	}
}

func TestV1008_MihomoNTPDirectRulesAndFakeIPCoverage(t *testing.T) {
	ntpDomains := []string{
		"ntp.nasa.gov",
		"time.nist.gov",
		"time.android.com",
		"time.cloudflare.com",
		"time.aws.com",
		"ntp.ubuntu.com",
		"ntp.aliyun.com",
		"ntp.tencent.com",
	}

	// 1. Verify BuiltinFakeIPFilterDomains in internal/schema/ir.go covers all 8 NTP domains
	builtinSet := make(map[string]bool, len(schema.BuiltinFakeIPFilterDomains))
	for _, entry := range schema.BuiltinFakeIPFilterDomains {
		builtinSet[strings.ToLower(strings.TrimSpace(entry))] = true
	}
	for _, d := range ntpDomains {
		if !builtinSet[d] && !builtinSet["+."+d] && !builtinSet["*."+d] {
			t.Fatalf("BuiltinFakeIPFilterDomains missing NTP domain %q", d)
		}
	}

	// 2. Verify ResolveDomainDNSPolicy maps all 8 NTP domains to real-ip / dns-direct
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "HK-01", Type: "ss", Server: "203.0.113.30", Port: 443, Cipher: "aes-128-gcm", Password: "secret"},
	}
	schema.SyncAllStrategyGroups(ir)

	for _, hasMRS := range []bool{false, true} {
		policy := compiler.ResolveDomainDNSPolicy(ir, hasMRS)
		realIPRules := make(map[string]bool, len(policy.MihomoFakeIPFilterRules))
		for _, r := range policy.MihomoFakeIPFilterRules {
			realIPRules[strings.ToLower(r)] = true
		}
		sbSuffixes := make(map[string]bool, len(policy.SingboxDirectSuffixes))
		for _, s := range policy.SingboxDirectSuffixes {
			sbSuffixes[strings.ToLower(s)] = true
		}
		for _, d := range ntpDomains {
			wantRule := "domain-suffix," + d + ",real-ip"
			if !realIPRules[wantRule] {
				t.Fatalf("ResolveDomainDNSPolicy(hasMRS=%v) missing Mihomo real-ip rule %q", hasMRS, wantRule)
			}
			if !sbSuffixes[d] {
				t.Fatalf("ResolveDomainDNSPolicy(hasMRS=%v) missing SingboxDirectSuffixes %q", hasMRS, d)
			}
		}
	}

	// 3. Verify BuildMihomo emits DST-PORT,123,DIRECT above all explicit NTP DOMAIN-SUFFIX rules
	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhCfg struct {
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("unmarshal mihomo yaml failed: %v", err)
	}

	ruleIndex := make(map[string]int, len(mhCfg.Rules))
	for i, r := range mhCfg.Rules {
		if _, exists := ruleIndex[r]; !exists {
			ruleIndex[r] = i
		}
	}

	udp123Idx, okUDP := ruleIndex["AND,((NETWORK,UDP),(DST-PORT,123)),DIRECT"]
	port123Idx, okPort := ruleIndex["DST-PORT,123,DIRECT"]
	if !okUDP || !okPort {
		t.Fatalf("missing port 123 DIRECT rules: udp123=%v port123=%v", okUDP, okPort)
	}
	matchIdx, okMatch := ruleIndex["MATCH,🐟 漏网之鱼"]
	if !okMatch {
		matchIdx = len(mhCfg.Rules) - 1
	}

	allNTP := append([]string{"pool.ntp.org", "time.windows.com", "time.apple.com", "time.google.com"}, ntpDomains...)
	for _, d := range allNTP {
		want := "DOMAIN-SUFFIX," + d + ",DIRECT"
		idx, ok := ruleIndex[want]
		if !ok {
			t.Fatalf("Mihomo rules missing top-priority NTP rule %q", want)
		}
		if idx <= udp123Idx || idx <= port123Idx {
			t.Fatalf("NTP rule %q (idx=%d) must appear below UDP/DST-PORT 123 rules (udp=%d, port=%d)", want, idx, udp123Idx, port123Idx)
		}
		if idx >= matchIdx {
			t.Fatalf("NTP rule %q (idx=%d) must appear above MATCH (idx=%d)", want, idx, matchIdx)
		}
	}
}

func TestV1008_SingboxDirectDNSBootstrapAndLoopbackGuard(t *testing.T) {
	tmp := t.TempDir()
	resolvPath := filepath.Join(tmp, "resolv.conf")
	if err := os.WriteFile(resolvPath, []byte("nameserver 127.0.0.1\n"), 0644); err != nil {
		t.Fatal(err)
	}

	ir := schema.NewDefaultIR()
	ir.DNS.DirectDNS = []string{"https://dns.alidns.com/dns-query"}
	ir.Proxies = []schema.ProxyNode{
		{Name: "HK-01", Type: "vless", Server: "203.0.113.40", Port: 443, UUID: "11111111-2222-3333-4444-555555555555", TLS: true, SNI: "example.com"},
	}
	schema.SyncAllStrategyGroups(ir)

	sbBytes, err := compiler.BuildSingBoxWithResolvConf(ir, resolvPath, []string{"192.168.10.2"}, "192.168.10.1")
	if err != nil {
		t.Fatalf("BuildSingBoxWithResolvConf failed: %v", err)
	}

	var sbCfg map[string]any
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("invalid sing-box json: %v", err)
	}

	dnsDirect := findDNSServer(t, sbCfg, "dns-direct")
	if dnsDirect["domain_resolver"] != "dns-bootstrap" {
		t.Fatalf("domain-based dns-direct must set domain_resolver=dns-bootstrap to avoid self-loop, got %v", dnsDirect["domain_resolver"])
	}

	dnsLocal := findDNSServer(t, sbCfg, "dns-local")
	if dnsLocal["type"] != "udp" || dnsLocal["server"] != "192.168.10.1" {
		t.Fatalf("127.0.0.1 resolv.conf must downgrade dns-local to upstream udp, got %+v", dnsLocal)
	}

	inbounds, _ := sbCfg["inbounds"].([]any)
	foundDNSIn := false
	for _, raw := range inbounds {
		inb, _ := raw.(map[string]any)
		if inb["tag"] == "dns-in" {
			foundDNSIn = true
			if inb["listen"] != "0.0.0.0" {
				t.Fatalf("dns-in listen = %v, want 0.0.0.0", inb["listen"])
			}
			if port, _ := inb["listen_port"].(float64); int(port) != 53 {
				t.Fatalf("dns-in listen_port = %v, want 53", inb["listen_port"])
			}
		}
	}
	if !foundDNSIn {
		t.Fatalf("dns-in inbound missing from sing-box config")
	}

	// Real sing-box v1.14.7 check (zero warnings / zero deprecated) when binary is available
	sbBin := filepath.Join("..", "..", "bin", "sing-box.exe")
	if _, statErr := os.Stat(sbBin); statErr != nil {
		if envBin := strings.TrimSpace(os.Getenv("CUBEX_SINGBOX_BIN")); envBin != "" {
			sbBin = envBin
		}
	}
	if _, statErr := os.Stat(sbBin); statErr == nil {
		cfgPath := filepath.Join(tmp, "singbox_v1008.json")
		if err := os.WriteFile(cfgPath, sbBytes, 0644); err != nil {
			t.Fatal(err)
		}
		etcDir := filepath.Join("..", "..", "etc")
		out, chkErr := exec.Command(sbBin, "check", "-c", cfgPath, "-D", etcDir).CombinedOutput()
		if chkErr != nil {
			t.Fatalf("sing-box check failed: %v\n%s", chkErr, string(out))
		}
		low := strings.ToLower(string(out))
		for _, bad := range []string{"warn", "error", "deprecated"} {
			if strings.Contains(low, bad) {
				t.Fatalf("sing-box check emitted %q:\n%s", bad, string(out))
			}
		}
	}
}
