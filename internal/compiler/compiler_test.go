package compiler_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func TestBuildMihomo(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.DevicePolicies = append(ir.DevicePolicies, schema.DevicePolicy{
		Name: "Test-NAS",
		IP:   "192.168.1.50",
		Mode: "bypass",
	})
	ir.DevicePolicies = append(ir.DevicePolicies, schema.DevicePolicy{
		Name:      "Test-PS5",
		IP:        "192.168.1.99",
		Mode:      "node",
		BoundNode: "JP-Gaming-01",
	})
	ir.DevicePolicies = append(ir.DevicePolicies, schema.DevicePolicy{
		Name: "Test-NAS-Media",
		IP:   "10.0.0.3",
		Mode: "media",
	})

	data, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}

	// Verify valid YAML
	var rawMap map[string]any
	if err := yaml.Unmarshal(data, &rawMap); err != nil {
		t.Fatalf("Generated Mihomo YAML is invalid: %v", err)
	}

	content := string(data)

	// Verify ports
	if !strings.Contains(content, "tproxy-port: 7893") {
		t.Errorf("Expected tproxy-port: 7893 in YAML")
	}
	if !strings.Contains(content, "device: cubex-tun") {
		t.Errorf("Expected device: cubex-tun in YAML")
	}

	// Verify top-priority device rules
	if !strings.Contains(content, "SRC-IP-CIDR,192.168.1.50/32,DIRECT") {
		t.Errorf("Expected bypass rule for NAS in YAML")
	}
	if !strings.Contains(content, "SRC-IP-CIDR,192.168.1.99/32,JP-Gaming-01") {
		t.Errorf("Expected bound node rule for PS5 in YAML")
	}
	if !strings.Contains(content, "AND,((SRC-IP-CIDR,10.0.0.3/32),(DOMAIN-KEYWORD,tmdb))") {
		t.Errorf("Expected media scraping acceleration rule for NAS in YAML")
	}
	if !strings.Contains(content, "SRC-IP-CIDR,10.0.0.3/32,DIRECT") {
		t.Errorf("Expected fallback direct rule for NAS in YAML")
	}
	if !strings.Contains(content, "AND,((SRC-IP-CIDR,10.0.0.3/32),(DOMAIN-KEYWORD,tmdb))") {
		t.Errorf("Expected NAS media rule for TMDB in Mihomo rules")
	}
	if !strings.Contains(content, "SRC-IP-CIDR,10.0.0.3/32,DIRECT") {
		t.Errorf("Expected NAS media fallback DIRECT in Mihomo rules")
	}
}

func TestBuildSingBox(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.DevicePolicies = append(ir.DevicePolicies, schema.DevicePolicy{
		Name: "Test-NAS",
		IP:   "192.168.1.50",
		Mode: "bypass",
	})
	ir.DevicePolicies = append(ir.DevicePolicies, schema.DevicePolicy{
		Name:      "Test-PS5",
		IP:        "192.168.1.99",
		Mode:      "node",
		BoundNode: "JP-Gaming-01",
	})
	ir.DevicePolicies = append(ir.DevicePolicies, schema.DevicePolicy{
		Name: "Test-NAS-Media",
		IP:   "10.0.0.3",
		Mode: "media",
	})

	data, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}

	// Verify valid JSON
	var rawMap map[string]any
	if err := json.Unmarshal(data, &rawMap); err != nil {
		t.Fatalf("Generated sing-box JSON is invalid: %v", err)
	}

	content := string(data)

	// Verify inbounds
	if runtime.GOOS != "windows" && !strings.Contains(content, "cubex-tun") {
		t.Errorf("Expected cubex-tun in sing-box config")
	}
	if !strings.Contains(content, "mixed-in") {
		t.Errorf("Expected mixed-in in sing-box config")
	}

	// Verify device rules
	if !strings.Contains(content, "192.168.1.50/32") {
		t.Errorf("Expected NAS CIDR in route rules")
	}
	if !strings.Contains(content, "JP-Gaming-01") {
		t.Errorf("Expected PS5 bound node in route rules")
	}
	if !strings.Contains(content, "10.0.0.3/32") {
		t.Errorf("Expected NAS media source_ip_cidr in sing-box route rules")
	}
	if !strings.Contains(content, "themoviedb.org") {
		t.Errorf("Expected NAS media domain_suffix in sing-box route rules")
	}
}

func TestSingboxDNSLeakPrevention(t *testing.T) {
	ir := schema.NewDefaultIR()
	data, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}

	var sbCfg map[string]any
	if err := json.Unmarshal(data, &sbCfg); err != nil {
		t.Fatalf("Invalid JSON: %v", err)
	}

	dnsSection, ok := sbCfg["dns"].(map[string]any)
	if !ok {
		t.Fatalf("dns section missing in sing-box config")
	}

	// 1. Verify Fake-IP server in servers list (sing-box 1.14+ compliant)
	servers, _ := dnsSection["servers"].([]any)
	hasDirectServer := false
	hasFakeIPServer := false
	hasRemoteServer := false

	for _, s := range servers {
		sMap, _ := s.(map[string]any)
		tag := sMap["tag"]
		if tag == "dns-direct" {
			hasDirectServer = true
		}
		if tag == "dns-fakeip" && sMap["type"] == "fakeip" {
			hasFakeIPServer = true
			if sMap["inet4_range"] != "198.19.0.0/16" && sMap["inet4_range"] != "198.18.0.0/15" && sMap["inet4_range"] != "198.18.0.0/16" {
				t.Errorf("Fake-IP inet4_range expected 198.18.0.0/16, got: %v", sMap["inet4_range"])
			}
		}
		if tag == "dns-remote" {
			hasRemoteServer = true
		}
	}

	if !hasDirectServer || !hasFakeIPServer || !hasRemoteServer {
		t.Errorf("sing-box missing core DNS servers (direct, fakeip, remote)")
	}

	// 3. Verify final fallback server is encrypted dns-remote (0 plaintext fallback)
	if dnsSection["final"] != "dns-remote" {
		t.Errorf("sing-box final DNS fallback must be dns-remote (encrypted proxy), got: %v", dnsSection["final"])
	}

	// 4. Verify rules order: Type 65 block -> domestic direct -> A/AAAA fakeip
	rules, _ := dnsSection["rules"].([]any)
	hasType65Rule := false
	hasDomesticRule := false
	hasFakeIPRule := false

	for _, r := range rules {
		rMap, _ := r.(map[string]any)
		qTypes, _ := rMap["query_type"].([]any)
		for _, qt := range qTypes {
			if qt == "HTTPS" && (rMap["action"] == "reject" || (rMap["action"] == "predefined" && rMap["rcode"] == "NOERROR")) {
				hasType65Rule = true
			}
			if qt == "A" && rMap["server"] == "dns-fakeip" {
				hasFakeIPRule = true
			}
		}
		if rMap["server"] == "dns-direct" {
			hasDomesticRule = true
		}
	}

	if !hasType65Rule {
		t.Errorf("sing-box missing HTTPS Type 65 block rule")
	}
	if !hasDomesticRule {
		t.Errorf("sing-box missing domestic direct DNS rule")
	}
	if !hasFakeIPRule {
		t.Errorf("sing-box missing fake-ip rule for foreign domains")
	}
}

func TestMihomoDNSLeakPrevention(t *testing.T) {
	ir := schema.NewDefaultIR()
	data, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}

	var mCfg map[string]any
	if err := yaml.Unmarshal(data, &mCfg); err != nil {
		t.Fatalf("Invalid YAML: %v", err)
	}

	dnsSection, ok := mCfg["dns"].(map[string]any)
	if !ok {
		t.Fatalf("dns section missing in Mihomo config")
	}

	// 1. Verify Fake-IP enhanced mode
	if dnsSection["enhanced-mode"] != "fake-ip" {
		t.Errorf("Mihomo enhanced-mode must be fake-ip, got: %v", dnsSection["enhanced-mode"])
	}

	// 2. Verify fake-ip-filter exists in rule mode and contains domestic domains (MRS rule-set or legacy geosite)
	if dnsSection["fake-ip-filter-mode"] != "rule" {
		t.Errorf("Mihomo fake-ip-filter-mode must be rule, got: %v", dnsSection["fake-ip-filter-mode"])
	}
	filters, _ := dnsSection["fake-ip-filter"].([]any)
	hasCN := false
	for _, f := range filters {
		if f == "RULE-SET,cn_domain,real-ip" || f == "GEOSITE,cn,real-ip" || f == "DOMAIN-SUFFIX,cn,real-ip" {
			hasCN = true
			break
		}
	}
	if !hasCN {
		t.Errorf("Mihomo fake-ip-filter must include domestic domains to prevent fake-ip leakage on direct sites")
	}

	// 3. Verify proxy-server-nameserver and direct-nameserver (prevents circular deadlocks and direct leaks)
	proxyDNS, _ := dnsSection["proxy-server-nameserver"].([]any)
	if len(proxyDNS) == 0 {
		t.Errorf("Mihomo missing proxy-server-nameserver")
	}
	directDNS, _ := dnsSection["direct-nameserver"].([]any)
	if len(directDNS) == 0 {
		t.Errorf("Mihomo missing direct-nameserver")
	}

	// 4. Verify disable-qtype-65 on DoH endpoints
	nameservers, _ := dnsSection["nameserver"].([]any)
	for _, ns := range nameservers {
		nsStr, _ := ns.(string)
		if strings.HasPrefix(nsStr, "https://") && !strings.Contains(nsStr, "disable-qtype-65=true") {
			t.Errorf("Mihomo remote DoH must have #disable-qtype-65=true: %s", nsStr)
		}
	}

	// 5. Verify nameserver-policy for domestic domains
	nsPolicy, _ := dnsSection["nameserver-policy"].(map[string]any)
	if nsPolicy["rule-set:cn_domain"] == nil && nsPolicy["geosite:cn,private"] == nil {
		t.Errorf("Mihomo missing nameserver-policy for domestic rules (rule-set:cn_domain or geosite:cn,private)")
	}

	// 5b. When local MRS rule-sets exist, enforce zero .dat (geosite:/GEOSITE,/GEOIP,/geoip: true) emission
	if _, err := os.Stat("../../etc/rules/cn_domain.mrs"); err == nil {
		mihomoText := string(data)
		for _, forbidden := range []string{"geosite:", "GEOSITE,", "GEOIP,", "geoip: true"} {
			if strings.Contains(mihomoText, forbidden) {
				t.Errorf("Mihomo YAML must NOT reference legacy .dat pattern %q when .mrs sets are available", forbidden)
			}
		}
	}

	// 6. Verify respect-rules
	if dnsSection["respect-rules"] != true {
		t.Errorf("Mihomo respect-rules must be true")
	}
}

func TestDefensiveNodeSanitation(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{
			Name:     "Valid-SS",
			Type:     "shadowsocks",
			Server:   "1.1.1.1",
			Port:     8388,
			Cipher:   "aes-256-gcm",
			Password: "password123",
		},
		{
			Name:     "Invalid-SS-MultiUser",
			Type:     "shadowsocks",
			Server:   "1.1.1.2",
			Port:     8388,
			Cipher:   "2022-blake3-aes-256-gcm",
			Password: "MjAyNjJrNXN6WWtHQVZPeA==:NkJGM0FGOTAtQURCRS00Mw==",
		},
		{
			Name:     "Valid-SS-MultiUser",
			Type:     "shadowsocks",
			Server:   "1.1.1.20",
			Port:     8388,
			Cipher:   "2022-blake3-aes-128-gcm",
			Password: "MjAyNjJrNXN6WWtHQVZPeA==:NkJGM0FGOTAtQURCRS00Mw==",
		},
		{
			Name:     "URLSafe-SS2022",
			Type:     "shadowsocks",
			Server:   "1.1.1.3",
			Port:     8388,
			Cipher:   "2022-blake3-aes-256-gcm",
			Password: "a6EHVcxkpKGp-XSY32DhL86p46IngnTqouoD8dYgNnc",
		},
		{
			Name:     "Hysteria2-NoTLS",
			Type:     "hysteria2",
			Server:   "1.1.1.4",
			Port:     8443,
			Password: "secretpassword",
			SNI:      "example.com",
			TLS:      false, // Intentionally false to verify auto-TLS
		},
		{
			Name:   "VLESS-Flow-NoTLS",
			Type:   "vless",
			Server: "1.1.1.5",
			Port:   443,
			UUID:   "9442a3e9-48f2-49b7-8e8e-0bfb446e9669",
			Flow:   "xtls-rprx-vision",
			SNI:    "example.com",
			TLS:    false, // Intentionally false to verify auto-TLS
		},
		{
			Name:   "Empty-Type-Node",
			Type:   "",
			Server: "1.1.1.6",
			Port:   443,
		},
	}

	// 1. Test Sing-box output
	sbData, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbMap struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(sbData, &sbMap); err != nil {
		t.Fatalf("JSON parse failed: %v", err)
	}

	sbOutbounds := make(map[string]map[string]any)
	for _, ob := range sbMap.Outbounds {
		if tag, ok := ob["tag"].(string); ok {
			sbOutbounds[tag] = ob
		}
	}

	// Invalid Multi-user SS-2022 must be excluded
	if _, ok := sbOutbounds["Invalid-SS-MultiUser"]; ok {
		t.Errorf("Invalid-SS-MultiUser must NOT be present in Sing-box outbounds")
	}

	// Valid Multi-user SS-2022 must be included
	if _, ok := sbOutbounds["Valid-SS-MultiUser"]; !ok {
		t.Errorf("Valid-SS-MultiUser must be present in Sing-box outbounds")
	}

	// Empty type node must be excluded
	if _, ok := sbOutbounds["Empty-Type-Node"]; ok {
		t.Errorf("Empty-Type-Node must NOT be present in Sing-box outbounds")
	}

	// URL-safe SS-2022 must be present with normalized std base64
	if ob, ok := sbOutbounds["URLSafe-SS2022"]; !ok {
		t.Errorf("URLSafe-SS2022 must be present in Sing-box outbounds")
	} else if ob["password"] != "a6EHVcxkpKGp+XSY32DhL86p46IngnTqouoD8dYgNnc=" {
		t.Errorf("URLSafe-SS2022 password was not normalized properly: %v", ob["password"])
	}

	// Hysteria2 must have TLS enabled
	if ob, ok := sbOutbounds["Hysteria2-NoTLS"]; !ok {
		t.Errorf("Hysteria2-NoTLS must be present in Sing-box outbounds")
	} else {
		tls, ok := ob["tls"].(map[string]any)
		if !ok || tls["enabled"] != true {
			t.Errorf("Hysteria2-NoTLS must have tls.enabled = true, got: %v", ob["tls"])
		}
	}

	// VLESS with flow must have TLS enabled
	if ob, ok := sbOutbounds["VLESS-Flow-NoTLS"]; !ok {
		t.Errorf("VLESS-Flow-NoTLS must be present in Sing-box outbounds")
	} else {
		tls, ok := ob["tls"].(map[string]any)
		if !ok || tls["enabled"] != true {
			t.Errorf("VLESS-Flow-NoTLS must have tls.enabled = true, got: %v", ob["tls"])
		}
	}

	// 2. Test Mihomo output
	mhData, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhMap struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(mhData, &mhMap); err != nil {
		t.Fatalf("YAML parse failed: %v", err)
	}

	mhProxies := make(map[string]map[string]any)
	for _, p := range mhMap.Proxies {
		if name, ok := p["name"].(string); ok {
			mhProxies[name] = p
		}
	}

	// Invalid Multi-user SS-2022 must be excluded
	if _, ok := mhProxies["Invalid-SS-MultiUser"]; ok {
		t.Errorf("Invalid-SS-MultiUser must NOT be present in Mihomo proxies")
	}

	// Valid Multi-user SS-2022 must be included
	if _, ok := mhProxies["Valid-SS-MultiUser"]; !ok {
		t.Errorf("Valid-SS-MultiUser must be present in Mihomo proxies")
	}

	// Empty type node must be excluded
	if _, ok := mhProxies["Empty-Type-Node"]; ok {
		t.Errorf("Empty-Type-Node must NOT be present in Mihomo proxies")
	}

	// URL-safe SS-2022 must be present with normalized std base64
	if p, ok := mhProxies["URLSafe-SS2022"]; !ok {
		t.Errorf("URLSafe-SS2022 must be present in Mihomo proxies")
	} else if p["password"] != "a6EHVcxkpKGp+XSY32DhL86p46IngnTqouoD8dYgNnc=" {
		t.Errorf("Mihomo URLSafe-SS2022 password was not normalized properly: %v", p["password"])
	}
}

func TestDNSRewriteCompilers(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.DNSRewriteEnabled = true
	ir.DNSRewrites = []schema.DNSRewriteRule{
		{
			ID:      "rw_1",
			Domain:  "services.googleapis.cn",
			Type:    schema.DNSRewriteTypeCNAME,
			Target:  "services.googleapis.com",
			Enabled: true,
		},
		{
			ID:      "rw_2",
			Domain:  "nas.lan",
			Type:    schema.DNSRewriteTypeA,
			Target:  "10.0.0.100",
			Enabled: true,
		},
	}

	// 1. Mihomo Verification
	mihomoYAML, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("CompileMihomo failed: %v", err)
	}
	var mihomoMap map[string]any
	if err := yaml.Unmarshal(mihomoYAML, &mihomoMap); err != nil {
		t.Fatalf("Unmarshal mihomoYAML failed: %v", err)
	}
	hosts, ok := mihomoMap["hosts"].(map[string]any)
	if !ok {
		t.Fatalf("Mihomo hosts map missing")
	}
	if hosts["services.googleapis.cn"] != "services.googleapis.com" {
		t.Errorf("Mihomo missing services.googleapis.cn rewrite: got %v", hosts["services.googleapis.cn"])
	}
	if hosts["nas.lan"] != "10.0.0.100" {
		t.Errorf("Mihomo missing nas.lan rewrite: got %v", hosts["nas.lan"])
	}

	// 2. Sing-box Verification
	singboxJSON, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("CompileSingBox failed: %v", err)
	}
	var singboxMap map[string]any
	if err := json.Unmarshal(singboxJSON, &singboxMap); err != nil {
		t.Fatalf("Unmarshal singboxJSON failed: %v", err)
	}
	dnsSec, _ := singboxMap["dns"].(map[string]any)
	dnsRules, _ := dnsSec["rules"].([]any)

	foundCNAME := false
	foundA := false
	for _, r := range dnsRules {
		rMap, _ := r.(map[string]any)
		if rMap["action"] == "predefined" {
			ansList, _ := rMap["answer"].([]any)
			for _, ans := range ansList {
				ansStr, _ := ans.(string)
				if strings.Contains(ansStr, "services.googleapis.cn. 300 IN CNAME services.googleapis.com.") {
					foundCNAME = true
				}
				if strings.Contains(ansStr, "nas.lan. 300 IN A 10.0.0.100") {
					foundA = true
				}
			}
		}
	}
	if !foundCNAME {
		t.Errorf("Sing-box missing CNAME rewrite rule")
	}
	if !foundA {
		t.Errorf("Sing-box missing A rewrite rule")
	}
}

func TestHysteria2PortHoppingCompilation(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{
			Name:      "Hy2-Hopping-Test",
			Type:      "hysteria2",
			Server:    "103.204.174.208",
			Port:      8443,
			Ports:     "20000-40000",
			Password:  "mypassword",
			RawConfig: map[string]any{"mport": "20000-40000"},
		},
	}
	ir.Groups = []schema.StrategyGroup{
		{
			Name:    "PROXY",
			Type:    "select",
			Proxies: []string{"Hy2-Hopping-Test"},
		},
	}

	// 1. Verify Sing-box compilation
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbConfig map[string]any
	if err := json.Unmarshal(sbBytes, &sbConfig); err != nil {
		t.Fatalf("Unmarshal Singbox JSON failed: %v", err)
	}
	outbounds, _ := sbConfig["outbounds"].([]any)
	var hy2Sb map[string]any
	for _, ob := range outbounds {
		obMap, _ := ob.(map[string]any)
		if obMap["tag"] == "Hy2-Hopping-Test" {
			hy2Sb = obMap
			break
		}
	}
	if hy2Sb == nil {
		t.Fatalf("Hy2-Hopping-Test not found in Sing-box outbounds")
	}
	// server_port must be absent, server_ports must be ["20000:40000"]
	if _, ok := hy2Sb["server_port"]; ok {
		t.Errorf("Sing-box Hysteria2 with port hopping must NOT have server_port, got %v", hy2Sb["server_port"])
	}
	serverPorts, ok := hy2Sb["server_ports"].([]any)
	if !ok || len(serverPorts) == 0 || serverPorts[0] != "20000:40000" {
		t.Errorf("Sing-box Hysteria2 server_ports mismatch: got %v", hy2Sb["server_ports"])
	}
	if hy2Sb["hop_interval"] != "30s" {
		t.Errorf("Sing-box Hysteria2 hop_interval mismatch: got %v", hy2Sb["hop_interval"])
	}

	// 2. Verify Mihomo compilation
	mihomoBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mihomoConfig map[string]any
	if err := yaml.Unmarshal(mihomoBytes, &mihomoConfig); err != nil {
		t.Fatalf("Unmarshal Mihomo YAML failed: %v", err)
	}
	proxies, _ := mihomoConfig["proxies"].([]any)
	var hy2Mihomo map[string]any
	for _, p := range proxies {
		pMap, _ := p.(map[string]any)
		if pMap["name"] == "Hy2-Hopping-Test" {
			hy2Mihomo = pMap
			break
		}
	}
	if hy2Mihomo == nil {
		t.Fatalf("Hy2-Hopping-Test not found in Mihomo proxies")
	}
	if hy2Mihomo["ports"] != "20000-40000" {
		t.Errorf("Mihomo Hysteria2 ports mismatch: got %v", hy2Mihomo["ports"])
	}
	if hy2Mihomo["hop-interval"] != 30 {
		t.Errorf("Mihomo Hysteria2 hop-interval mismatch: got %v", hy2Mihomo["hop-interval"])
	}
}

func TestStrategyGroupAndSpeedtestFeatures(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Groups = append(ir.Groups, schema.StrategyGroup{
		Name:    "Test-LB",
		Type:    "loadbalance",
		Proxies: []string{"DIRECT"},
	})
	ir.Groups = append(ir.Groups, schema.StrategyGroup{
		Name:    "Test-URLTest",
		Type:    "urltest",
		Proxies: []string{"DIRECT"},
	})

	// 1. Mihomo Verification
	mihomoBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	mihomoStr := string(mihomoBytes)

	// Check 5s timeout & 120s loadbalance interval
	if !strings.Contains(mihomoStr, "timeout: 5000") {
		t.Errorf("Expected timeout: 5000 in Mihomo YAML")
	}
	if !strings.Contains(mihomoStr, "interval: 120") {
		t.Errorf("Expected interval: 120 for load-balance in Mihomo YAML")
	}
	if !strings.Contains(mihomoStr, "strategy: consistent-hashing") {
		t.Errorf("Expected strategy: consistent-hashing in Mihomo YAML")
	}

	// Check domestic speedtest -> DIRECT
	if !strings.Contains(mihomoStr, "DOMAIN-SUFFIX,speedtest.cn,DIRECT") {
		t.Errorf("Expected DOMAIN-SUFFIX,speedtest.cn,DIRECT in Mihomo rules")
	}
	if !strings.Contains(mihomoStr, "DOMAIN-SUFFIX,10010.com,DIRECT") {
		t.Errorf("Expected DOMAIN-SUFFIX,10010.com,DIRECT in Mihomo rules")
	}

	// 2. SingBox Verification
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	sbStr := string(sbBytes)

	// Check sing-box speedtest rules
	if !strings.Contains(sbStr, "speedtest.cn") {
		t.Errorf("Expected speedtest.cn in Sing-box route rules")
	}
	if !strings.Contains(sbStr, "speedtest.net") {
		t.Errorf("Expected speedtest.net in Sing-box route rules")
	}
}

func TestDualCoreProtocolsSnellHttpupgradeXhttp(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{
			Name:     "Snell-v4",
			Type:     "snell",
			Server:   "1.2.3.4",
			Port:     6160,
			Password: "psk-v4-secret",
			RawConfig: map[string]any{
				"version":   4,
				"obfs-opts": map[string]any{"mode": "http", "host": "bing.com"},
			},
		},
		{
			Name:     "Snell-v6",
			Type:     "snell",
			Server:   "1.2.3.5",
			Port:     6161,
			Password: "psk-v6-secret",
			RawConfig: map[string]any{
				"version": 6,
			},
		},
		{
			Name:     "Snell-v5-SkipSB",
			Type:     "snell",
			Server:   "1.2.3.6",
			Port:     6162,
			Password: "psk-v5-secret",
			RawConfig: map[string]any{
				"version": 5,
			},
		},
		{
			Name:    "VLESS-HttpUpgrade",
			Type:    "vless",
			Server:  "hu.example.com",
			Port:    443,
			UUID:    "11111111-2222-3333-4444-555555555555",
			TLS:     true,
			SNI:     "hu.example.com",
			Network: "httpupgrade",
			Path:    "/hu-path",
			RawConfig: map[string]any{
				"httpupgrade-opts": map[string]any{
					"path": "/hu-path",
					"host": "cdn.hu.example.com",
				},
			},
		},
		{
			Name:    "VLESS-XHTTP-MihomoOnly",
			Type:    "vless",
			Server:  "xh.example.com",
			Port:    443,
			UUID:    "11111111-2222-3333-4444-555555555555",
			TLS:     true,
			SNI:     "xh.example.com",
			Network: "xhttp",
			Path:    "/xh-path",
			RawConfig: map[string]any{
				"xhttp-opts": map[string]any{
					"path": "/xh-path",
					"host": "cdn.xh.example.com",
					"mode": "auto",
				},
			},
		},
	}
	ir.Groups = append(ir.Groups, schema.StrategyGroup{
		Name:    "Protocol-Test-Group",
		Type:    "select",
		Proxies: []string{"Snell-v4", "Snell-v6", "Snell-v5-SkipSB", "VLESS-HttpUpgrade", "VLESS-XHTTP-MihomoOnly"},
	})

	// 1. Verify Mihomo preserves all 5 nodes cleanly
	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhCfg map[string]any
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("Mihomo YAML unmarshal failed: %v", err)
	}
	mhProxies := map[string]map[string]any{}
	for _, raw := range mhCfg["proxies"].([]any) {
		if pm, ok := raw.(map[string]any); ok {
			mhProxies[pm["name"].(string)] = pm
		}
	}
	for _, want := range []string{"Snell-v4", "Snell-v6", "Snell-v5-SkipSB", "VLESS-HttpUpgrade", "VLESS-XHTTP-MihomoOnly"} {
		if _, ok := mhProxies[want]; !ok {
			t.Errorf("Mihomo missing expected proxy %s", want)
		}
	}
	if mhProxies["Snell-v4"]["psk"] != "psk-v4-secret" || mhProxies["Snell-v4"]["password"] != nil {
		t.Errorf("Mihomo Snell-v4 must use psk without password: %+v", mhProxies["Snell-v4"])
	}
	if mhProxies["VLESS-HttpUpgrade"]["network"] != "httpupgrade" {
		t.Errorf("Mihomo httpupgrade network mismatch: %+v", mhProxies["VLESS-HttpUpgrade"])
	}
	if mhProxies["VLESS-XHTTP-MihomoOnly"]["network"] != "xhttp" {
		t.Errorf("Mihomo xhttp network mismatch: %+v", mhProxies["VLESS-XHTTP-MihomoOnly"])
	}

	// 2. Verify Sing-box preserves snell v4/v6 & httpupgrade, skips snell v5 & xhttp cleanly without dangling group tags
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbCfg struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("SingBox JSON unmarshal failed: %v", err)
	}
	sbOutbounds := map[string]map[string]any{}
	for _, ob := range sbCfg.Outbounds {
		if tag, ok := ob["tag"].(string); ok {
			sbOutbounds[tag] = ob
		}
	}
	if ob, ok := sbOutbounds["Snell-v4"]; !ok || ob["psk"] != "psk-v4-secret" || int(ob["version"].(float64)) != 4 {
		t.Errorf("SingBox Snell-v4 mismatch: %+v", ob)
	}
	if ob, ok := sbOutbounds["Snell-v6"]; !ok || ob["psk"] != "psk-v6-secret" || int(ob["version"].(float64)) != 6 {
		t.Errorf("SingBox Snell-v6 mismatch: %+v", ob)
	}
	if _, ok := sbOutbounds["Snell-v5-SkipSB"]; ok {
		t.Errorf("SingBox must skip unsupported snell v5")
	}
	if _, ok := sbOutbounds["VLESS-XHTTP-MihomoOnly"]; ok {
		t.Errorf("SingBox must skip unsupported xhttp transport")
	}
	huOb, ok := sbOutbounds["VLESS-HttpUpgrade"]
	if !ok {
		t.Fatalf("SingBox missing VLESS-HttpUpgrade")
	}
	tr, _ := huOb["transport"].(map[string]any)
	if tr["type"] != "httpupgrade" || tr["path"] != "/hu-path" || tr["host"] != "cdn.hu.example.com" {
		t.Errorf("SingBox httpupgrade transport mismatch: %+v", tr)
	}
	// Ensure no dangling skipped tags remain in selector outbounds
	if grp, ok := sbOutbounds["Protocol-Test-Group"]; ok {
		members, _ := grp["outbounds"].([]any)
		for _, m := range members {
			if m == "VLESS-XHTTP-MihomoOnly" || m == "Snell-v5-SkipSB" {
				t.Errorf("SingBox group must NOT contain skipped node tag %v", m)
			}
		}
	}
}

func TestSingboxDNSFakeIPFilterSplitORRules(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.DNS.FakeIPFilter = []string{"+.custom-internal.corp"}

	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbCfg struct {
		DNS struct {
			Rules []map[string]any `json:"rules"`
		} `json:"dns"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("SingBox JSON unmarshal failed: %v", err)
	}

	foundCustomSuffixOnly := false
	foundGeositeCNOnly := false
	for _, r := range sbCfg.DNS.Rules {
		if r["server"] != "dns-direct" {
			continue
		}
		_, hasSuffix := r["domain_suffix"]
		_, hasRuleSet := r["rule_set"]
		if hasSuffix && hasRuleSet {
			t.Errorf("SingBox dns-direct rule must NOT combine domain_suffix and rule_set in the same AND map: %+v", r)
		}
		if hasSuffix {
			for _, s := range r["domain_suffix"].([]any) {
				if s == "custom-internal.corp" {
					foundCustomSuffixOnly = true
				}
			}
		}
		if hasRuleSet {
			for _, rs := range r["rule_set"].([]any) {
				if rs == "geosite-cn" {
					foundGeositeCNOnly = true
				}
			}
		}
	}
	if !foundCustomSuffixOnly {
		t.Errorf("SingBox dns.rules missing custom FakeIPFilter domain_suffix -> dns-direct OR rule")
	}
	if !foundGeositeCNOnly {
		t.Errorf("SingBox dns.rules missing separate geosite-cn -> dns-direct OR rule")
	}
}

func TestFnOSLuckySTUNAndTUNConvergence(t *testing.T) {
	// 1. Default Mode: Fake-IP convergence routing (RouteAllTraffic = false)
	ir := schema.NewDefaultIR()
	ir.Network.RouteAllTraffic = false

	mihomoData, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mihomoMap map[string]any
	if err := yaml.Unmarshal(mihomoData, &mihomoMap); err != nil {
		t.Fatalf("Mihomo YAML invalid: %v", err)
	}

	tunMap, ok := mihomoMap["tun"].(map[string]any)
	if !ok {
		t.Fatalf("Mihomo tun config missing")
	}
	routeAddrs, ok := tunMap["route-address"].([]any)
	if !ok || len(routeAddrs) == 0 {
		t.Errorf("Expected route-address in default convergence mode, got: %+v", tunMap["route-address"])
	} else if routeAddrs[0] != "198.18.0.0/15" {
		t.Errorf("Expected route-address to be 198.18.0.0/15, got: %v", routeAddrs[0])
	}
	if _, hasExclude := tunMap["route-exclude-address"]; hasExclude {
		t.Errorf("Default convergence mode must NOT set route-exclude-address (0.0.0.0/0 must not be captured)")
	}

	// Verify STUN bypass in Mihomo fake-ip-filter
	dnsMap := mihomoMap["dns"].(map[string]any)
	fakeipFilters := dnsMap["fake-ip-filter"].([]any)
	foundSTUNFilter := false
	for _, f := range fakeipFilters {
		if f == "DOMAIN-WILDCARD,+.stun.*,real-ip" || f == "DOMAIN-WILDCARD,stun.*,real-ip" {
			foundSTUNFilter = true
			break
		}
	}
	if !foundSTUNFilter {
		t.Errorf("Mihomo fake-ip-filter missing STUN bypass rule (DOMAIN-WILDCARD,+.stun.*,real-ip)")
	}

	// 2. Sing-box convergence verification
	sbData, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbMap map[string]any
	if err := json.Unmarshal(sbData, &sbMap); err != nil {
		t.Fatalf("SingBox JSON invalid: %v", err)
	}

	if runtime.GOOS != "windows" {
		inbounds := sbMap["inbounds"].([]any)
		var tunInbound map[string]any
		for _, in := range inbounds {
			m := in.(map[string]any)
			if m["type"] == "tun" {
				tunInbound = m
				break
			}
		}
		if tunInbound == nil {
			t.Fatalf("Singbox tun inbound missing")
		}
		sbRouteAddrs, ok := tunInbound["route_address"].([]any)
		if !ok || len(sbRouteAddrs) == 0 {
			t.Errorf("Expected route_address in SingBox tun inbound, got: %+v", tunInbound["route_address"])
		} else if sbRouteAddrs[0] != "198.18.0.0/15" {
			t.Errorf("Expected Singbox route_address to be 198.18.0.0/15, got: %v", sbRouteAddrs[0])
		}
	}

	// Verify Singbox DNS direct rule for STUN/TURN with precise regex
	sbDNS := sbMap["dns"].(map[string]any)
	sbRules := sbDNS["rules"].([]any)
	foundSTUNDNS := false
	for _, r := range sbRules {
		m := r.(map[string]any)
		if m["server"] == "dns-direct" {
			if reg, hasReg := m["domain_regex"].([]any); hasReg {
				for _, k := range reg {
					if str, ok := k.(string); ok && strings.Contains(str, "stun") {
						foundSTUNDNS = true
						break
					}
				}
			}
		}
	}
	if !foundSTUNDNS {
		t.Errorf("Singbox DNS rules missing domain_regex for STUN/TURN -> dns-direct rule")
	}
}

func TestCompileDualCoreSafePassthroughPause(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Meta.ProxyPaused = true
	ir.Meta.ProxyMode = schema.ModeDirect

	// 1. Mihomo YAML verification: mode=direct, fake-ip disabled (enhanced-mode=normal), MATCH,DIRECT
	mihomoBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed in safe passthrough pause: %v", err)
	}
	var mCfg map[string]any
	if err := yaml.Unmarshal(mihomoBytes, &mCfg); err != nil {
		t.Fatalf("unmarshal mihomo yaml failed: %v", err)
	}
	if mCfg["mode"] != "direct" {
		t.Errorf("expected mihomo mode=direct, got %v", mCfg["mode"])
	}
	mDNS, _ := mCfg["dns"].(map[string]any)
	if mDNS["enhanced-mode"] == "fake-ip" {
		t.Errorf("expected mihomo enhanced-mode != fake-ip when paused, got %v", mDNS["enhanced-mode"])
	}
	if _, hasFakeRange := mDNS["fake-ip-range"]; hasFakeRange {
		t.Errorf("expected mihomo fake-ip-range omitted when paused")
	}
	mRules, _ := mCfg["rules"].([]any)
	if len(mRules) != 1 || mRules[0] != "MATCH,DIRECT" {
		t.Errorf("expected mihomo rules=[MATCH,DIRECT] when paused, got %v", mRules)
	}

	// 2. sing-box JSON verification: no dns-fakeip server/rule, dns.final=dns-direct, route.final=direct, hijack-dns preserved
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("CompileSingboxJSON failed in safe passthrough pause: %v", err)
	}
	var sbCfg map[string]any
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("unmarshal singbox json failed: %v", err)
	}
	sbDNS, _ := sbCfg["dns"].(map[string]any)
	if sbDNS["final"] != "dns-direct" {
		t.Errorf("expected singbox dns.final=dns-direct when paused, got %v", sbDNS["final"])
	}
	for _, s := range sbDNS["servers"].([]any) {
		sm, _ := s.(map[string]any)
		if sm["tag"] == "dns-fakeip" || sm["type"] == "fakeip" {
			t.Errorf("expected singbox dns.servers not to contain fakeip when paused: %+v", sm)
		}
	}
	for _, r := range sbDNS["rules"].([]any) {
		rm, _ := r.(map[string]any)
		if rm["server"] == "dns-fakeip" {
			t.Errorf("expected singbox dns.rules not to route to dns-fakeip when paused: %+v", rm)
		}
	}
	sbRoute, _ := sbCfg["route"].(map[string]any)
	if sbRoute["final"] != "direct" {
		t.Errorf("expected singbox route.final=direct when paused, got %v", sbRoute["final"])
	}
	hasHijack := false
	for _, r := range sbRoute["rules"].([]any) {
		rm, _ := r.(map[string]any)
		if rm["action"] == "hijack-dns" {
			hasHijack = true
			break
		}
	}
	if !hasHijack {
		t.Errorf("expected singbox route.rules to preserve hijack-dns so :53 DNS stays online when paused")
	}
}

func TestSingboxNoEmptyDomainRuleOnZeroDomainProxies(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = nil
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbCfg map[string]any
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("unmarshal singbox json failed: %v", err)
	}
	sbDNS, _ := sbCfg["dns"].(map[string]any)
	for i, r := range sbDNS["rules"].([]any) {
		rm, _ := r.(map[string]any)
		if domains, hasDomain := rm["domain"]; hasDomain {
			arr, _ := domains.([]any)
			if len(arr) == 0 {
				t.Fatalf("singbox dns.rules[%d] contains empty domain array which matches all queries and leaks DNS: %+v", i, rm)
			}
		}
	}

	// Also verify custom ip:port direct_dns splits server and server_port cleanly in sing-box config
	ir.DNS.DirectDNS = []string{"192.168.99.254:5353"}
	sbBytes2, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox with custom ip:port failed: %v", err)
	}
	var sbCfg2 map[string]any
	if err := json.Unmarshal(sbBytes2, &sbCfg2); err != nil {
		t.Fatalf("unmarshal singbox json failed: %v", err)
	}
	foundCustomPort := false
	for _, s := range sbCfg2["dns"].(map[string]any)["servers"].([]any) {
		sm, _ := s.(map[string]any)
		if sm["tag"] == "dns-direct" {
			if sm["server"] != "192.168.99.254" || int(sm["server_port"].(float64)) != 5353 {
				t.Fatalf("expected dns-direct server=192.168.99.254 server_port=5353, got %+v", sm)
			}
			foundCustomPort = true
		}
	}
	if !foundCustomPort {
		t.Fatalf("dns-direct server not found")
	}
}

func TestRealitySpiderXDualCoreIsolationAndFakeIPCIDR(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{
			Name:    "VLESS-Reality-SpiderX",
			Type:    "vless",
			Server:  "reality.example.com",
			Port:    443,
			UUID:    "9442a3e9-48f2-49b7-8e8e-0bfb446e9669",
			Flow:    "xtls-rprx-vision",
			TLS:     true,
			SNI:     "www.apple.com",
			Network: "tcp",
			RawConfig: map[string]any{
				"client-fingerprint": "chrome",
				"reality-opts": map[string]any{
					"public-key": "dGVzdC1yZWFsaXR5LXB1YmtleS0xMjM0NTY3ODkwMTI",
					"short-id":   "a1b2c3d4",
					"spider-x":   "/news",
				},
			},
		},
	}

	// 1. sing-box JSON must omit unsupported spider_x while keeping public_key & short_id
	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sbCfg struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("unmarshal singbox json failed: %v", err)
	}
	var realityNode map[string]any
	for _, ob := range sbCfg.Outbounds {
		if ob["tag"] == "VLESS-Reality-SpiderX" {
			realityNode = ob
			break
		}
	}
	if realityNode == nil {
		t.Fatalf("missing VLESS-Reality-SpiderX outbound in sing-box config")
	}
	tlsObj, _ := realityNode["tls"].(map[string]any)
	realityObj, _ := tlsObj["reality"].(map[string]any)
	if realityObj["public_key"] == "" || realityObj["short_id"] != "a1b2c3d4" {
		t.Fatalf("expected sing-box reality public_key and short_id preserved, got %+v", realityObj)
	}
	if _, hasSpiderX := realityObj["spider_x"]; hasSpiderX {
		t.Fatalf("sing-box reality config must NOT emit unsupported spider_x field, got %+v", realityObj)
	}

	// 2. Mihomo YAML must preserve spider-x and allocate orthogonal default fake-ip-range 198.18.0.0/16
	ir.DNS.FakeIPRange = ""
	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhCfg map[string]any
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("unmarshal mihomo yaml failed: %v", err)
	}
	mhDNS, _ := mhCfg["dns"].(map[string]any)
	if mhDNS["fake-ip-range"] != "198.18.0.0/16" {
		t.Fatalf("expected mihomo default fake-ip-range 198.18.0.0/16, got %v", mhDNS["fake-ip-range"])
	}
	mhProxies, _ := mhCfg["proxies"].([]any)
	var mhReality map[string]any
	for _, raw := range mhProxies {
		if pm, ok := raw.(map[string]any); ok && pm["name"] == "VLESS-Reality-SpiderX" {
			mhReality = pm
			break
		}
	}
	if mhReality == nil {
		t.Fatalf("missing VLESS-Reality-SpiderX proxy in mihomo yaml")
	}
	mhROpts, _ := mhReality["reality-opts"].(map[string]any)
	if mhROpts["spider-x"] != "/news" {
		t.Fatalf("expected mihomo reality-opts.spider-x=/news preserved, got %+v", mhROpts)
	}
}

func TestIsRuleSetAvailable_Paths(t *testing.T) {
	// Verify that isRuleSetAvailable returns false for non-existent files without panic
	if compiler.IsRuleSetAvailable("non_existent_rule_set.mrs", 100) {
		t.Fatal("expected non-existent rule set to be unavailable")
	}

	// Create a temp rule file in a temp dir and verify discovery
	tmpDir := t.TempDir()
	testRule := filepath.Join(tmpDir, "test_rule.mrs")
	if err := os.WriteFile(testRule, []byte("dummy-rule-content-larger-than-10-bytes"), 0644); err != nil {
		t.Fatalf("failed to write test rule: %v", err)
	}

	if !compiler.IsRuleSetAvailable(testRule, 10) {
		t.Fatalf("expected %s to be available", testRule)
	}
	if compiler.IsRuleSetAvailable(testRule, 1000) {
		t.Fatalf("expected minSize 1000 to reject file of size %d", len("dummy-rule-content-larger-than-10-bytes"))
	}
}
