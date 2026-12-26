package compiler_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func resolveCoreBinForTest(t *testing.T, name string) string {
	t.Helper()
	var cands []string
	if runtime.GOOS == "windows" {
		cands = append(cands, filepath.Join("..", "..", "bin", name+".exe"))
	} else {
		archDir := runtime.GOARCH
		if archDir == "arm" {
			archDir = "armv7"
		}
		cands = append(cands, filepath.Join("..", "..", "bin", archDir, name))
	}
	for _, p := range cands {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func runRealDualCoreDryCheck(t *testing.T, name string, ir *schema.ConfigIR, portable bool) ([]byte, []byte) {
	t.Helper()
	var mhBytes, sbBytes []byte
	var err error
	if portable {
		mhBytes, err = compiler.BuildMihomoPortable(ir, compiler.PortableCompileOptions{
			RuleBaseURL: "http://192.168.50.2:2026",
			ExportToken: "test-token",
		})
	} else {
		mhBytes, err = compiler.BuildMihomo(ir)
	}
	if err != nil {
		t.Fatalf("%s BuildMihomo failed: %v", name, err)
	}

	if portable {
		sbBytes, err = compiler.BuildSingBoxPortable(ir, compiler.PortableCompileOptions{
			RuleBaseURL: "http://192.168.50.2:2026",
			ExportToken: "test-token",
		})
	} else {
		sbBytes, err = compiler.BuildSingBox(ir)
	}
	if err != nil {
		t.Fatalf("%s BuildSingBox failed: %v", name, err)
	}

	etcDir := filepath.Join("..", "..", "etc")
	tmp := t.TempDir()

	if mhBin := resolveCoreBinForTest(t, "mihomo"); mhBin != "" {
		mhCfgPath := filepath.Join(tmp, name+".yaml")
		if err := os.WriteFile(mhCfgPath, mhBytes, 0644); err != nil {
			t.Fatal(err)
		}
		out, mErr := exec.Command(mhBin, "-t", "-d", etcDir, "-f", mhCfgPath).CombinedOutput()
		outStr := string(out)
		if mErr != nil {
			t.Fatalf("%s real mihomo v1.19.36 -t failed: %v\noutput:\n%s", name, mErr, outStr)
		}
		low := strings.ToLower(outStr)
		for _, bad := range []string{"error", "fatal", "warn", "deprecated"} {
			if strings.Contains(low, bad) {
				t.Fatalf("%s mihomo -t emitted %q:\n%s", name, bad, outStr)
			}
		}
	}

	if sbBin := resolveCoreBinForTest(t, "sing-box"); sbBin != "" {
		sbCfgPath := filepath.Join(tmp, name+".json")
		if err := os.WriteFile(sbCfgPath, sbBytes, 0644); err != nil {
			t.Fatal(err)
		}
		out, sErr := exec.Command(sbBin, "check", "-c", sbCfgPath, "-D", etcDir).CombinedOutput()
		outStr := string(out)
		if sErr != nil {
			t.Fatalf("%s real sing-box check failed: %v\noutput:\n%s", name, sErr, outStr)
		}
		low := strings.ToLower(outStr)
		for _, bad := range []string{"error", "warn", "deprecated"} {
			if strings.Contains(low, bad) {
				t.Fatalf("%s sing-box check emitted %q:\n%s", name, bad, outStr)
			}
		}
	}

	return mhBytes, sbBytes
}

func TestV1032_MihomoVersionAnchor(t *testing.T) {
	sbVer, mhVer := config.MetaCoreVersions(filepath.Join("..", "..", "meta.json"))
	if sbVer != "v1.14.11" || config.DefaultSingBoxVersion != "v1.14.11" {
		t.Fatalf("sing-box baseline drifted: meta=%q default=%q", sbVer, config.DefaultSingBoxVersion)
	}
	if mhVer != "v1.19.36" || config.DefaultMihomoVersion != "v1.19.36" {
		t.Fatalf("mihomo target mismatch: meta=%q default=%q", mhVer, config.DefaultMihomoVersion)
	}
}

func TestV1032_SanitizePortRangeAndHy2DualCore(t *testing.T) {
	cases := []struct {
		raw       string
		sep       string
		wantSlice []string
		wantJoin  string
	}{
		{"20000-70000", "-", nil, ""},
		{"65536-80", "-", nil, ""},
		{"0-443", "-", nil, ""},
		{"abc,bad-port", "-", nil, ""},
		{"20000-30000,70000-80000,50000-40000,443", "-", []string{"20000-30000", "443"}, "20000-30000,443"},
		{"20000:30000,70000-80000,8443", ":", []string{"20000:30000", "8443:8443"}, "20000:30000,8443:8443"},
		{"443-443", ":", []string{"443:443"}, "443:443"},
	}
	for _, tc := range cases {
		gotSlice, gotJoin := compiler.SanitizePortRange(tc.raw, tc.sep)
		if gotJoin != tc.wantJoin || len(gotSlice) != len(tc.wantSlice) {
			t.Fatalf("SanitizePortRange(%q, %q) = (%v, %q), want (%v, %q)", tc.raw, tc.sep, gotSlice, gotJoin, tc.wantSlice, tc.wantJoin)
		}
	}

	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{
			Name:     "Hy2-All-Invalid",
			Type:     "hysteria2",
			Server:   "203.0.113.21",
			Port:     8443,
			Ports:    "20000-70000,65536-80",
			Password: "secret",
			TLS:      true,
			SNI:      "example.net",
			RawConfig: map[string]any{
				"ports": "20000-70000",
				"mport": "65536-80",
			},
		},
		{
			Name:     "Hy2-Mixed-Valid",
			Type:     "hysteria2",
			Server:   "203.0.113.22",
			Port:     9443,
			Ports:    "20000-30000,70000-80000,443",
			Password: "secret",
			TLS:      true,
			SNI:      "example.org",
		},
	}
	schema.SyncAllStrategyGroups(ir)

	mhBytes, sbBytes := runRealDualCoreDryCheck(t, "hy2_port_sanitize", ir, false)

	var mhCfg struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatal(err)
	}
	for _, p := range mhCfg.Proxies {
		switch p["name"] {
		case "Hy2-All-Invalid":
			if _, ok := p["ports"]; ok {
				t.Fatalf("Hy2-All-Invalid should strip invalid ports, got %v", p["ports"])
			}
			if _, ok := p["mport"]; ok {
				t.Fatalf("Hy2-All-Invalid should strip invalid mport, got %v", p["mport"])
			}
		case "Hy2-Mixed-Valid":
			if p["ports"] != "20000-30000,443" {
				t.Fatalf("Hy2-Mixed-Valid ports = %v, want 20000-30000,443", p["ports"])
			}
		}
	}

	var sbCfg struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatal(err)
	}
	for _, ob := range sbCfg.Outbounds {
		switch ob["tag"] {
		case "Hy2-All-Invalid":
			if _, ok := ob["server_ports"]; ok {
				t.Fatalf("sing-box Hy2-All-Invalid should omit server_ports, got %v", ob["server_ports"])
			}
			if ob["server_port"] == nil {
				t.Fatalf("sing-box Hy2-All-Invalid must retain base server_port")
			}
		case "Hy2-Mixed-Valid":
			arr, _ := ob["server_ports"].([]any)
			if len(arr) != 2 || arr[0] != "20000:30000" || arr[1] != "443:443" {
				t.Fatalf("sing-box Hy2-Mixed-Valid server_ports = %v, want [20000:30000 443:443]", ob["server_ports"])
			}
		}
	}
}

func TestV1032_ECSScopedDirectAndPortableStripAndNoAAAA(t *testing.T) {
	// Reject private/loopback/link-local/CGNAT/Fake-IP/IPv6
	for _, bad := range []string{"192.168.1.0/24", "10.0.0.1", "172.16.5.1", "127.0.0.1", "169.254.1.1", "100.64.0.1", "198.18.0.1", "2001:db8::/32"} {
		if got, err := schema.ValidateAndNormalizeECSSubnet(bad); err == nil {
			t.Fatalf("ValidateAndNormalizeECSSubnet(%q) unexpectedly succeeded: %q", bad, got)
		}
	}
	norm, err := schema.ValidateAndNormalizeECSSubnet("198.51.100.25")
	if err != nil || norm != "198.51.100.0/24" {
		t.Fatalf("ValidateAndNormalizeECSSubnet(198.51.100.25) = (%q, %v), want 198.51.100.0/24", norm, err)
	}

	// Single '#' + '&' fragment composition guard
	frag := compiler.AppendMihomoDNSParams("https://dns.alidns.com/dns-query#DIRECT&disable-qtype-65=true", "ecs=198.51.100.0/24", "disable-ipv6=true")
	if strings.Count(frag, "#") != 1 || !strings.Contains(frag, "&ecs=198.51.100.0/24&disable-ipv6=true") {
		t.Fatalf("AppendMihomoDNSParams invalid format: %q", frag)
	}

	ir := schema.NewDefaultIR()
	ir.Proxies = buildRichSampleNodes()
	ir.DNS.DirectDNS = []string{"223.5.5.5", "https://dns.alidns.com/dns-query"}
	ir.DNS.RemoteDNS = []string{"https://1.1.1.1/dns-query"}
	ir.DNS.ECSEnabled = true
	ir.DNS.ECSSubnet = "198.51.100.25"
	ir.DNS.NoAAAADomains = []string{"badv6.cn", "broken-dual.example.org"}
	schema.SyncAllStrategyGroups(ir)

	// 1. Default mode with ECS + NoAAAA (real core check!)
	mhBytes, sbBytes := runRealDualCoreDryCheck(t, "ecs_and_noaaaa_default", ir, false)

	var mhCfg struct {
		DNS struct {
			DirectNameserver []string            `yaml:"direct-nameserver"`
			Nameserver       []string            `yaml:"nameserver"`
			NameserverPolicy map[string][]string `yaml:"nameserver-policy"`
		} `yaml:"dns"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatal(err)
	}
	if len(mhCfg.DNS.DirectNameserver) == 0 || !strings.Contains(mhCfg.DNS.DirectNameserver[0], "ecs=198.51.100.0/24") {
		t.Fatalf("Mihomo direct-nameserver missing ECS: %v", mhCfg.DNS.DirectNameserver)
	}
	for _, ep := range mhCfg.DNS.DirectNameserver {
		if strings.Count(ep, "#") > 1 {
			t.Fatalf("Mihomo direct DNS endpoint contains double '#': %q", ep)
		}
	}
	for _, ep := range mhCfg.DNS.Nameserver {
		if strings.Contains(ep, "ecs=") {
			t.Fatalf("SECURITY VIOLATION: overseas nameserver leaked local ECS subnet: %q", ep)
		}
	}
	cnPolicy := strings.Join(mhCfg.DNS.NameserverPolicy["+.badv6.cn"], ",")
	if !strings.Contains(cnPolicy, "disable-ipv6=true") || !strings.Contains(cnPolicy, "ecs=198.51.100.0/24") || strings.Contains(cnPolicy, "1.1.1.1") {
		t.Fatalf("unexpected Mihomo NoAAAA domestic policy: %q", cnPolicy)
	}
	remotePolicy := strings.Join(mhCfg.DNS.NameserverPolicy["+.broken-dual.example.org"], ",")
	if !strings.Contains(remotePolicy, "disable-ipv6=true") || strings.Contains(remotePolicy, "ecs=198.51.100.0/24") || !strings.Contains(remotePolicy, "1.1.1.1") {
		t.Fatalf("unexpected Mihomo NoAAAA remote policy (must proxy without ECS leak): %q", remotePolicy)
	}

	var sbCfg struct {
		DNS struct {
			Rules []map[string]any `json:"rules"`
		} `json:"dns"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatal(err)
	}
	foundNoAAAA, foundDirectECS := false, false
	for _, rule := range sbCfg.DNS.Rules {
		if qt, ok := rule["query_type"].([]any); ok && len(qt) == 1 && qt[0] == "AAAA" && rule["action"] == "predefined" {
			foundNoAAAA = true
		}
		if srv, _ := rule["server"].(string); srv == "dns-direct" {
			if rule["client_subnet"] == "198.51.100.0/24" {
				foundDirectECS = true
			}
		} else if _, hasCS := rule["client_subnet"]; hasCS {
			t.Fatalf("sing-box leaked client_subnet to non-direct DNS rule: %+v", rule)
		}
	}
	if !foundNoAAAA || !foundDirectECS {
		t.Fatalf("sing-box missing NoAAAA(%v) or direct ECS(%v)", foundNoAAAA, foundDirectECS)
	}

	// 2. Global mode + Direct passthrough mode also preserve NoAAAA & pass real core checks
	irGlobal := ir.Clone()
	irGlobal.Meta.ProxyMode = schema.ModeGlobal
	runRealDualCoreDryCheck(t, "ecs_and_noaaaa_global", irGlobal, false)

	irDirect := ir.Clone()
	irDirect.Meta.ProxyMode = schema.ModeDirect
	irDirect.Meta.ProxyPaused = true
	runRealDualCoreDryCheck(t, "ecs_and_noaaaa_direct", irDirect, false)

	// 3. Portable export MUST strip ECS subnet while keeping NoAAAA
	mhPortBytes, sbPortBytes := runRealDualCoreDryCheck(t, "portable_strip_ecs", ir, true)
	if strings.Contains(string(mhPortBytes), "198.51.100.0/24") {
		t.Fatalf("Portable Mihomo export leaked local ECSSubnet!")
	}
	if strings.Contains(string(sbPortBytes), `"client_subnet"`) || strings.Contains(string(sbPortBytes), "198.51.100.0/24") {
		t.Fatalf("Portable sing-box export leaked local ECSSubnet!")
	}
	if !strings.Contains(string(mhPortBytes), "disable-ipv6=true") || !strings.Contains(string(sbPortBytes), "broken-dual.example.org") {
		t.Fatalf("Portable dual-core export unexpectedly dropped NoAAAA protection")
	}
}

func TestV1032_OfficeBypassAdblockAndFakeIPExpansion(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = buildRichSampleNodes()
	ir.AdBlockEnabled = true
	ir.UserOverrides = &schema.UserOverrideRules{
		ForceRejectDomains: []string{"forced-reject.example.com"},
	}
	ir.DevicePolicies = []schema.DevicePolicy{
		{IP: "192.168.50.88", Mode: "bypass", SceneTag: "office", BypassAdblock: true},
		{IP: "", Mode: "bypass", SceneTag: "office", BypassAdblock: true},
		{IP: "not-a-valid-ip", Mode: "bypass", SceneTag: "office", BypassAdblock: true},
		{IP: "-", Mode: "bypass", SceneTag: "office", BypassAdblock: true},
	}
	schema.SyncAllStrategyGroups(ir)

	mhBytes, sbBytes := runRealDualCoreDryCheck(t, "office_bypass_adblock", ir, false)

	// Verify Fake-IP builtin enterprise VPN & Apple discovery entries compiled into config
	mhStr := string(mhBytes)
	for _, want := range []string{"tailscale.com", "zerotier.com", "_airplay._tcp.local", "tenpay.com"} {
		if !strings.Contains(mhStr, want) {
			t.Fatalf("Mihomo missing expanded Fake-IP builtin entry %q", want)
		}
	}

	// Verify office terminal DIRECT rule precedes ForceReject & adblock rule-set
	officeIdx := strings.Index(mhStr, "SRC-IP-CIDR,192.168.50.88/32,DIRECT")
	rejectIdx := strings.Index(mhStr, "DOMAIN-SUFFIX,forced-reject.example.com,REJECT")
	adIdx := strings.Index(mhStr, "RULE-SET,217heidai_ads,REJECT")
	if officeIdx < 0 || rejectIdx < 0 || adIdx < 0 {
		t.Fatalf("missing expected rules in Mihomo output (office=%d reject=%d ad=%d)", officeIdx, rejectIdx, adIdx)
	}
	if officeIdx > rejectIdx || officeIdx > adIdx {
		t.Fatalf("office BypassAdblock must precede ForceReject and Adblock (office=%d reject=%d ad=%d)", officeIdx, rejectIdx, adIdx)
	}
	if strings.Contains(mhStr, "SRC-IP-CIDR,/32") || strings.Contains(mhStr, "SRC-IP-CIDR,-,") || strings.Contains(mhStr, "not-a-valid-ip") {
		t.Fatalf("invalid/empty DevicePolicy leaked malformed SRC-IP-CIDR into Mihomo config")
	}

	var sbCfg struct {
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatal(err)
	}
	sbOfficeIdx, sbRejectIdx, sbAdIdx := -1, -1, -1
	for i, r := range sbCfg.Route.Rules {
		if srcs, ok := r["source_ip_cidr"].([]any); ok && len(srcs) == 1 && srcs[0] == "192.168.50.88/32" && r["outbound"] == "direct" && sbOfficeIdx == -1 {
			sbOfficeIdx = i
		}
		if ds, ok := r["domain_suffix"].([]any); ok && len(ds) == 1 && ds[0] == "forced-reject.example.com" && sbRejectIdx == -1 {
			sbRejectIdx = i
		}
		if rs, ok := r["rule_set"].([]any); ok && len(rs) > 0 && rs[0] == "217heidai-ads" && sbAdIdx == -1 {
			sbAdIdx = i
		}
	}
	if sbOfficeIdx < 0 || sbRejectIdx < 0 || sbAdIdx < 0 || sbOfficeIdx > sbRejectIdx || sbOfficeIdx > sbAdIdx {
		t.Fatalf("sing-box office BypassAdblock rule ordering invalid: office=%d reject=%d ad=%d", sbOfficeIdx, sbRejectIdx, sbAdIdx)
	}
}
