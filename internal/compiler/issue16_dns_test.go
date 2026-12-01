package compiler_test

import (
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func TestIssue16_MihomoEmojiSpaceGroupDoHAndDryRun(t *testing.T) {
	const emojiGroup = "🌐 国外流量"
	escapedGroup := url.PathEscape(emojiGroup)
	if strings.Contains(escapedGroup, "+") {
		t.Fatalf("url.PathEscape must not produce '+' for spaces: %s", escapedGroup)
	}

	gotURL := compiler.FormatMihomoDoHWithProxy("https://1.1.1.1/dns-query", emojiGroup)
	wantURL := "https://1.1.1.1/dns-query#" + escapedGroup + "&disable-qtype-65=true"
	if gotURL != wantURL {
		t.Fatalf("FormatMihomoDoHWithProxy mismatch:\n got: %s\nwant: %s", gotURL, wantURL)
	}

	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "HK-Edge-01", Type: "ss", Server: "198.51.100.10", Port: 443, Cipher: "aes-128-gcm", Password: "secret"},
	}
	schema.SyncAllStrategyGroups(ir)

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}

	var mhCfg struct {
		DNS struct {
			Nameserver       []string            `yaml:"nameserver"`
			Fallback         []string            `yaml:"fallback"`
			NameserverPolicy map[string][]string `yaml:"nameserver-policy"`
		} `yaml:"dns"`
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("unmarshal mihomo yaml failed: %v", err)
	}

	// Verify fallback/remote DNS carries escaped Emoji+space group fragment
	remoteEndpoints := mhCfg.DNS.Fallback
	if len(remoteEndpoints) == 0 {
		remoteEndpoints = mhCfg.DNS.Nameserver
	}
	foundEscaped := false
	for _, ep := range remoteEndpoints {
		if strings.Contains(ep, "#"+escapedGroup) && strings.Contains(ep, "disable-qtype-65=true") {
			foundEscaped = true
			break
		}
		if strings.Contains(ep, "+") {
			t.Fatalf("DoH endpoint contains '+' which breaks Mihomo proxy matching: %s", ep)
		}
	}
	if !foundEscaped {
		t.Fatalf("expected DoH endpoint with escaped group %q, got %v", escapedGroup, remoteEndpoints)
	}

	// Verify top-level IP-CIDR rules route 1.1.1.1/32 & 8.8.8.8/32 via emojiGroup
	wantRule1 := "IP-CIDR,1.1.1.1/32," + emojiGroup + ",no-resolve"
	wantRule2 := "IP-CIDR,8.8.8.8/32," + emojiGroup + ",no-resolve"
	hasR1, hasR2 := false, false
	for _, r := range mhCfg.Rules {
		if r == wantRule1 {
			hasR1 = true
		}
		if r == wantRule2 {
			hasR2 = true
		}
	}
	if !hasR1 || !hasR2 {
		t.Fatalf("missing DoH IP-CIDR proxy rules (1.1.1.1=%v, 8.8.8.8=%v) in rules: %v", hasR1, hasR2, mhCfg.Rules[:minInt(10, len(mhCfg.Rules))])
	}

	// Real mihomo.exe -t validation if binary exists in repo
	mhBin := filepath.Join("..", "..", "bin", "mihomo.exe")
	if _, statErr := os.Stat(mhBin); statErr == nil {
		tmpDir := t.TempDir()
		cfgPath := filepath.Join(tmpDir, "config.yaml")
		if err := os.WriteFile(cfgPath, mhBytes, 0644); err != nil {
			t.Fatal(err)
		}
		out, chkErr := exec.Command(mhBin, "-t", "-d", tmpDir, "-f", cfgPath).CombinedOutput()
		if chkErr != nil {
			t.Fatalf("mihomo.exe -t failed with Emoji+space group: %v\n%s", chkErr, string(out))
		}
		t.Logf("mihomo.exe -t output:\n%s", strings.TrimSpace(string(out)))
	}

	// Also validate sing-box check with Emoji+space group
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	sbBin := filepath.Join("..", "..", "bin", "sing-box.exe")
	etcDir := filepath.Join("..", "..", "etc")
	if _, statErr := os.Stat(sbBin); statErr == nil {
		tmpDir := t.TempDir()
		cfgPath := filepath.Join(tmpDir, "config.json")
		if err := os.WriteFile(cfgPath, sbBytes, 0644); err != nil {
			t.Fatal(err)
		}
		if out, chkErr := exec.Command(sbBin, "check", "-c", cfgPath, "-D", etcDir).CombinedOutput(); chkErr != nil {
			t.Fatalf("sing-box.exe check failed: %v\n%s", chkErr, string(out))
		}
	}
}

func TestIssue16_ZeroProxyDowngradesToDomesticDoHNeverPlainUDP1111(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = nil
	schema.SyncAllStrategyGroups(ir)

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	mhStr := string(mhBytes)
	if strings.Contains(mhStr, "https://1.1.1.1/dns-query") || strings.Contains(mhStr, "https://8.8.8.8/dns-query") {
		t.Fatalf("zero-proxy Mihomo config must not dial overseas DoH 1.1.1.1/8.8.8.8 directly")
	}
	if !strings.Contains(mhStr, "https://dns.alidns.com/dns-query") {
		t.Fatalf("zero-proxy Mihomo config must use domestic DoH dns.alidns.com")
	}

	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbCfg struct {
		DNS struct {
			Servers []map[string]any `json:"servers"`
			Final   string           `json:"final"`
		} `json:"dns"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("unmarshal singbox json failed: %v", err)
	}
	if sbCfg.DNS.Final != "dns-remote" {
		t.Fatalf("zero-proxy sing-box dns.final = %q, want dns-remote (backed by domestic DoH)", sbCfg.DNS.Final)
	}
	for _, srv := range sbCfg.DNS.Servers {
		if srv["tag"] == "dns-remote" {
			if srv["server"] == "1.1.1.1" || srv["server"] == "8.8.8.8" {
				t.Fatalf("zero-proxy sing-box dns-remote must not use overseas/plaintext %v", srv)
			}
			if srv["type"] != "https" || srv["server"] != "dns.alidns.com" {
				t.Fatalf("zero-proxy sing-box dns-remote = %v, want https://dns.alidns.com", srv)
			}
		}
	}
}

func TestIssue16_DNSPolicyStrictPrecedence_ProxyOverDirectOverBuiltinPT(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "JP-01", Type: "ss", Server: "198.51.100.20", Port: 443, Cipher: "aes-128-gcm", Password: "secret"},
	}
	ir.UserOverrides = &schema.UserOverrideRules{
		// Conflict: audiences.me is in BuiltinPT, ForceDirectDomains, AND ForceProxyDomains.
		// ForceProxyDomains MUST win across fake-ip-filter, nameserver-policy, and rules.
		ForceProxyDomains:  []string{"audiences.me"},
		ForceDirectDomains: []string{"audiences.me", "nas-direct.example.cn"},
	}
	schema.SyncAllStrategyGroups(ir)

	policy := compiler.ResolveDomainDNSPolicy(ir, false)
	for _, f := range policy.MihomoFakeIPFilter {
		if strings.Contains(f, "audiences.me") {
			t.Fatalf("ForceProxyDomain audiences.me leaked into MihomoFakeIPFilter: %v", f)
		}
	}
	for _, d := range policy.MihomoDirectNSPolicyDomains {
		if strings.Contains(d, "audiences.me") {
			t.Fatalf("ForceProxyDomain audiences.me leaked into MihomoDirectNSPolicyDomains: %v", d)
		}
	}
	for _, s := range policy.SingboxDirectSuffixes {
		if s == "audiences.me" {
			t.Fatalf("ForceProxyDomain audiences.me leaked into SingboxDirectSuffixes")
		}
	}

	// Non-overridden builtin PT domain (keepfrds.com) MUST remain in FakeIPFilter AND Mihomo nameserver-policy
	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhCfg struct {
		DNS struct {
			FakeIPFilter     []string            `yaml:"fake-ip-filter"`
			NameserverPolicy map[string][]string `yaml:"nameserver-policy"`
		} `yaml:"dns"`
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("unmarshal mihomo yaml failed: %v", err)
	}
	if _, ok := mhCfg.DNS.NameserverPolicy["+.keepfrds.com"]; !ok {
		t.Fatalf("expected +.keepfrds.com in Mihomo nameserver-policy")
	}
	if _, ok := mhCfg.DNS.NameserverPolicy["+.nas-direct.example.cn"]; !ok {
		t.Fatalf("expected ForceDirectDomain +.nas-direct.example.cn in Mihomo nameserver-policy")
	}
	if len(mhCfg.Rules) == 0 || mhCfg.Rules[0] != "DOMAIN-SUFFIX,audiences.me,🌐 国外流量" {
		t.Fatalf("expected ForceProxyDomain audiences.me at top of rules, got %v", mhCfg.Rules[:minInt(5, len(mhCfg.Rules))])
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestV10_DomesticDNSDirectBindingAndRealCoreValidation(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "HK-01", Type: "ss", Server: "hk.example.com", Port: 443, Cipher: "aes-128-gcm", Password: "secret"},
	}
	ir.Groups = []schema.StrategyGroup{
		{Name: "🌐 国外流量", Type: "select", Proxies: []string{"HK-01"}},
		{Name: "🎯 国内流量", Type: "select", Proxies: []string{"HK-01", "DIRECT"}},
	}
	schema.SyncAllStrategyGroups(ir)

	if got := compiler.FormatMihomoDirectDNS("https://dns.alidns.com/dns-query"); got != "https://dns.alidns.com/dns-query#DIRECT&disable-qtype-65=true" {
		t.Fatalf("FormatMihomoDirectDNS DoH mismatch: %q", got)
	}
	if got := compiler.FormatMihomoDirectDNS("223.5.5.5"); got != "223.5.5.5#DIRECT" {
		t.Fatalf("FormatMihomoDirectDNS IP mismatch: %q", got)
	}

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhCfg struct {
		DNS struct {
			DirectNameserver []string `yaml:"direct-nameserver"`
			Nameserver       []string `yaml:"nameserver"`
		} `yaml:"dns"`
		ProxyGroups []struct {
			Name    string   `yaml:"name"`
			Proxies []string `yaml:"proxies"`
		} `yaml:"proxy-groups"`
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("unmarshal mihomo yaml failed: %v", err)
	}
	if len(mhCfg.DNS.DirectNameserver) < 2 || mhCfg.DNS.DirectNameserver[0] != "223.5.5.5#DIRECT" || mhCfg.DNS.DirectNameserver[1] != "119.29.29.29#DIRECT" {
		t.Fatalf("expected direct-nameserver with #DIRECT, got %v", mhCfg.DNS.DirectNameserver)
	}
	has223Rule, has223BackupRule, has119Rule, hasAliDomain := false, false, false, false
	for _, r := range mhCfg.Rules {
		if r == "IP-CIDR,223.5.5.5/32,DIRECT,no-resolve" {
			has223Rule = true
		}
		if r == "IP-CIDR,223.6.6.6/32,DIRECT,no-resolve" {
			has223BackupRule = true
		}
		if r == "IP-CIDR,119.29.29.29/32,DIRECT,no-resolve" {
			has119Rule = true
		}
		if r == "DOMAIN,dns.alidns.com,DIRECT" {
			hasAliDomain = true
		}
	}
	if !has223Rule || !has223BackupRule || !has119Rule || !hasAliDomain {
		t.Fatalf("missing top DIRECT rules for domestic DNS: %v", mhCfg.Rules[:minInt(14, len(mhCfg.Rules))])
	}
	for _, g := range mhCfg.ProxyGroups {
		if g.Name == "🎯 国内流量" && (len(g.Proxies) == 0 || g.Proxies[0] != "DIRECT") {
			t.Fatalf("expected Mihomo 🎯 国内流量 first=DIRECT, got %v", g.Proxies)
		}
	}

	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	sbStr := string(sbBytes)
	if !strings.Contains(sbStr, `"detour":"direct"`) && !strings.Contains(sbStr, `"detour": "direct"`) {
		t.Fatalf("expected sing-box domestic DNS detour: direct")
	}
	if !strings.Contains(sbStr, "223.5.5.5/32") || !strings.Contains(sbStr, "119.29.29.29/32") {
		t.Fatalf("expected sing-box top-level domestic DNS ip_cidr direct rules")
	}

	// Real dual-core validation when binaries exist in repo bin/
	if mihomoBin := findRepoBin(t, "mihomo.exe"); mihomoBin != "" {
		tmpDir := t.TempDir()
		cfgPath := filepath.Join(tmpDir, "config.yaml")
		if err := os.WriteFile(cfgPath, mhBytes, 0644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(mihomoBin, "-t", "-d", tmpDir, "-f", cfgPath).CombinedOutput(); err != nil {
			t.Fatalf("bin/mihomo.exe -t failed: %v\n%s", err, string(out))
		}
	}
	if sbBin := findRepoBin(t, "sing-box.exe"); sbBin != "" {
		tmpDir := t.TempDir()
		cfgPath := filepath.Join(tmpDir, "config.json")
		if err := os.WriteFile(cfgPath, sbBytes, 0644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(sbBin, "check", "-c", cfgPath, "-D", filepath.Join("..", "..", "etc")).CombinedOutput(); err != nil {
			t.Fatalf("bin/sing-box.exe check failed: %v\n%s", err, string(out))
		}
	}
}

func TestIssue16_SubdomainForceProxyExemptsParentFakeIPFilterBothCores(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "JP-01", Type: "ss", Server: "198.51.100.10", Port: 443, Cipher: "aes-256-gcm", Password: "test"},
	}
	ir.UserOverrides = &schema.UserOverrideRules{
		ForceProxyDomains:  []string{"pt.keepfrds.com", "sub.example.cn"},
		ForceDirectDomains: []string{"keepfrds.com"},
	}
	schema.SyncAllStrategyGroups(ir)

	// 1. Mihomo: fake-ip-filter-mode MUST be "rule" with ForceProxyDomains -> fake-ip strictly preceding
	//    RULE-SET,cn_domain,real-ip; parent keepfrds.com stripped; unrelated bypasses preserved;
	//    Fake-IP range isolated to 198.18.0.0/16 and sniffer.skip-domain must not contain broad +.apple.com.
	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhCfg struct {
		DNS struct {
			FakeIPRange      string              `yaml:"fake-ip-range"`
			FakeIPFilterMode string              `yaml:"fake-ip-filter-mode"`
			FakeIPFilter     []string            `yaml:"fake-ip-filter"`
			NameserverPolicy map[string][]string `yaml:"nameserver-policy"`
		} `yaml:"dns"`
		Sniffer struct {
			SkipDomain []string `yaml:"skip-domain"`
		} `yaml:"sniffer"`
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("unmarshal mihomo yaml failed: %v", err)
	}
	if mhCfg.DNS.FakeIPRange != "198.18.0.0/16" {
		t.Fatalf("expected Mihomo orthogonal fake-ip-range 198.18.0.0/16, got %q", mhCfg.DNS.FakeIPRange)
	}
	if mhCfg.DNS.FakeIPFilterMode != "rule" {
		t.Fatalf("expected Mihomo fake-ip-filter-mode=rule, got %q", mhCfg.DNS.FakeIPFilterMode)
	}
	for _, sd := range mhCfg.Sniffer.SkipDomain {
		if strings.EqualFold(strings.TrimSpace(sd), "+.apple.com") {
			t.Fatalf("sniffer.skip-domain must not include overly broad +.apple.com")
		}
	}
	proxyRulePos := -1
	cnRulePos := -1
	hasParentKeepfrds := false
	hasSubKeepfrdsRealIP := false
	hasTrackerWildcard := false
	hasAudiences := false
	hasCN := false
	for i, f := range mhCfg.DNS.FakeIPFilter {
		switch strings.TrimSpace(f) {
		case "DOMAIN-SUFFIX,pt.keepfrds.com,fake-ip":
			if proxyRulePos == -1 {
				proxyRulePos = i
			}
		case "RULE-SET,cn_domain,real-ip", "GEOSITE,cn,real-ip":
			if cnRulePos == -1 {
				cnRulePos = i
			}
		case "DOMAIN-SUFFIX,keepfrds.com,real-ip":
			hasParentKeepfrds = true
		case "DOMAIN-SUFFIX,pt.keepfrds.com,real-ip":
			hasSubKeepfrdsRealIP = true
		case "DOMAIN-WILDCARD,+.tracker.*,real-ip":
			hasTrackerWildcard = true
		case "DOMAIN-SUFFIX,audiences.me,real-ip":
			hasAudiences = true
		case "DOMAIN-SUFFIX,cn,real-ip":
			hasCN = true
		}
	}
	if proxyRulePos == -1 {
		t.Fatalf("expected DOMAIN-SUFFIX,pt.keepfrds.com,fake-ip in Mihomo fake-ip-filter")
	}
	if cnRulePos != -1 && proxyRulePos >= cnRulePos {
		t.Fatalf("expected pt.keepfrds.com fake-ip rule (%d) strictly before cn_domain real-ip rule (%d)", proxyRulePos, cnRulePos)
	}
	if hasParentKeepfrds || hasSubKeepfrdsRealIP {
		t.Fatalf("expected neither keepfrds.com nor pt.keepfrds.com real-ip rule, got parent=%v sub=%v", hasParentKeepfrds, hasSubKeepfrdsRealIP)
	}
	if !hasTrackerWildcard || !hasAudiences || !hasCN {
		t.Fatalf("expected unrelated bypass entries preserved: tracker=%v audiences=%v cn=%v", hasTrackerWildcard, hasAudiences, hasCN)
	}
	if _, ok := mhCfg.DNS.NameserverPolicy["+.pt.keepfrds.com"]; !ok {
		t.Fatalf("expected +.pt.keepfrds.com in Mihomo nameserver-policy")
	}

	// 2. sing-box: orthogonal Fake-IP pool 198.19.0.0/16 & dns-fakeip rule for pt.keepfrds.com before dns-direct.
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbCfg struct {
		DNS struct {
			Servers []map[string]any `json:"servers"`
			Rules   []struct {
				DomainSuffix []string `json:"domain_suffix"`
				Server       string   `json:"server"`
			} `json:"rules"`
		} `json:"dns"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("unmarshal sing-box json failed: %v", err)
	}
	sbFakeIPRange := ""
	for _, s := range sbCfg.DNS.Servers {
		if s["tag"] == "dns-fakeip" {
			sbFakeIPRange, _ = s["inet4_range"].(string)
		}
	}
	if sbFakeIPRange != "198.19.0.0/16" {
		t.Fatalf("expected sing-box orthogonal inet4_range 198.19.0.0/16, got %q", sbFakeIPRange)
	}
	proxyRuleIdx, directParentIdx := -1, -1
	for i, r := range sbCfg.DNS.Rules {
		for _, s := range r.DomainSuffix {
			if r.Server == "dns-fakeip" && s == "pt.keepfrds.com" && proxyRuleIdx == -1 {
				proxyRuleIdx = i
			}
			if r.Server == "dns-direct" && s == "keepfrds.com" && directParentIdx == -1 {
				directParentIdx = i
			}
		}
	}
	if proxyRuleIdx == -1 {
		t.Fatalf("expected sing-box dns-fakeip rule containing pt.keepfrds.com")
	}
	if directParentIdx != -1 && proxyRuleIdx > directParentIdx {
		t.Fatalf("expected sing-box pt.keepfrds.com dns-fakeip rule (%d) before keepfrds.com dns-direct rule (%d)", proxyRuleIdx, directParentIdx)
	}

	// 3. Real dual-core validation when binaries exist in repo bin/
	if mihomoBin := findRepoBin(t, "mihomo.exe"); mihomoBin != "" {
		tmpDir := t.TempDir()
		cfgPath := filepath.Join(tmpDir, "config.yaml")
		if err := os.WriteFile(cfgPath, mhBytes, 0644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(mihomoBin, "-t", "-d", tmpDir, "-f", cfgPath).CombinedOutput(); err != nil {
			t.Fatalf("bin/mihomo.exe -t failed: %v\n%s", err, string(out))
		}
	}
	if sbBin := findRepoBin(t, "sing-box.exe"); sbBin != "" {
		tmpDir := t.TempDir()
		cfgPath := filepath.Join(tmpDir, "config.json")
		if err := os.WriteFile(cfgPath, sbBytes, 0644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(sbBin, "check", "-c", cfgPath, "-D", filepath.Join("..", "..", "etc")).CombinedOutput(); err != nil {
			t.Fatalf("bin/sing-box.exe check failed: %v\n%s", err, string(out))
		}
	}
}

func findRepoBin(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join("..", "..", "bin", name)
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		return p
	}
	return ""
}

func TestIssue16_DualCoreSnifferForceDNSMappingAndFakeIPTTLAlignment(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "HK-01", Type: "ss", Server: "198.51.100.55", Port: 443, Cipher: "aes-128-gcm", Password: "secret"},
	}
	schema.SyncAllStrategyGroups(ir)

	// 1. Mihomo: force-dns-mapping MUST be true (root cause of Issue #16 CN=tzcdn.ksc-test.com),
	//    parse-pure-ip & override-destination MUST be true (sniffs sing-box 198.19.x.x peer Fake-IPs),
	//    and dns.fake-ip-ttl MUST be 1s with orthogonal 198.18.0.0/16 range under 198.18.0.0/15 TUN route.
	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhCfg struct {
		TUN struct {
			RouteAddress []string `yaml:"route-address"`
		} `yaml:"tun"`
		DNS struct {
			EnhancedMode string `yaml:"enhanced-mode"`
			FakeIPRange  string `yaml:"fake-ip-range"`
			FakeIPTTL    int    `yaml:"fake-ip-ttl"`
		} `yaml:"dns"`
		Sniffer struct {
			Enable              bool `yaml:"enable"`
			ForceDNSMapping     bool `yaml:"force-dns-mapping"`
			ParsePureIP         bool `yaml:"parse-pure-ip"`
			OverrideDestination bool `yaml:"override-destination"`
			Sniff               map[string]struct {
				OverrideDestination bool `yaml:"override-destination"`
			} `yaml:"sniff"`
		} `yaml:"sniffer"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("unmarshal mihomo yaml failed: %v", err)
	}
	if !mhCfg.Sniffer.Enable || !mhCfg.Sniffer.ForceDNSMapping || !mhCfg.Sniffer.ParsePureIP || !mhCfg.Sniffer.OverrideDestination {
		t.Fatalf("Mihomo sniffer misconfigured (Issue #16 regression): %+v", mhCfg.Sniffer)
	}
	for _, proto := range []string{"HTTP", "TLS", "QUIC"} {
		if entry, ok := mhCfg.Sniffer.Sniff[proto]; !ok || !entry.OverrideDestination {
			t.Fatalf("Mihomo sniffer.%s must set override-destination=true, got %+v", proto, mhCfg.Sniffer.Sniff)
		}
	}
	if mhCfg.DNS.EnhancedMode != "fake-ip" || mhCfg.DNS.FakeIPRange != "198.18.0.0/16" || mhCfg.DNS.FakeIPTTL != 1 {
		t.Fatalf("Mihomo DNS Fake-IP settings unexpected: %+v", mhCfg.DNS)
	}
	if len(mhCfg.TUN.RouteAddress) == 0 || mhCfg.TUN.RouteAddress[0] != "198.18.0.0/15" {
		t.Fatalf("Mihomo TUN route-address must cover 198.18.0.0/15 supernet, got %v", mhCfg.TUN.RouteAddress)
	}

	// 2. sing-box: orthogonal 198.19.0.0/16 Fake-IP pool, rewrite_ttl=1 on all dns-fakeip rules,
	//    and route sniff action must include http, tls, and quic for cross-core 198.18.x.x recovery.
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbCfg struct {
		DNS struct {
			Servers []map[string]any `json:"servers"`
			Rules   []map[string]any `json:"rules"`
		} `json:"dns"`
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("unmarshal sing-box json failed: %v", err)
	}
	fakeIPRulesChecked := 0
	for _, r := range sbCfg.DNS.Rules {
		if r["server"] == "dns-fakeip" {
			fakeIPRulesChecked++
			ttl, ok := r["rewrite_ttl"].(float64)
			if !ok || int(ttl) != 1 {
				t.Fatalf("sing-box dns-fakeip rule missing rewrite_ttl=1: %+v", r)
			}
		}
	}
	if fakeIPRulesChecked == 0 {
		t.Fatalf("expected at least one sing-box dns-fakeip rule")
	}
	foundSniffWithQUIC := false
	for _, r := range sbCfg.Route.Rules {
		if r["action"] == "sniff" {
			sniffers, _ := r["sniffer"].([]any)
			hasHTTP, hasTLS, hasQUIC := false, false, false
			for _, s := range sniffers {
				switch s {
				case "http":
					hasHTTP = true
				case "tls":
					hasTLS = true
				case "quic":
					hasQUIC = true
				}
			}
			if hasHTTP && hasTLS && hasQUIC {
				foundSniffWithQUIC = true
				break
			}
		}
	}
	if !foundSniffWithQUIC {
		t.Fatalf("sing-box route sniff rule must include http, tls, and quic sniffers")
	}
}
