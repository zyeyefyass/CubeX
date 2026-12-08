package compiler

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func buildPortableTestIR() *schema.ConfigIR {
	ir := schema.NewDefaultIR()
	ir.Network.LocalLANIP = "192.168.100.10"
	ir.Network.MixedPort = 7890
	ir.Network.TProxyPort = 7893
	ir.Network.RedirPort = 7892
	ir.Network.ClashAPIPort = 9090
	ir.Network.ClashSecret = "gateway-only-secret"
	ir.DNS.DirectDNS = []string{"192.168.100.1", "223.5.5.5"}
	ir.DNS.RemoteDNS = []string{"192.168.100.1:5353", "https://1.1.1.1/dns-query"}
	ir.DevicePolicies = []schema.DevicePolicy{
		{IP: "192.168.100.88", Mode: "bypass"},
	}
	ir.Proxies = []schema.ProxyNode{
		{Name: "DIRECT", Type: "direct"},
		{Name: "REJECT", Type: "block"},
		{
			Name:     "Local-APK-Cascade",
			Type:     "socks5",
			Server:   "127.0.0.1",
			Port:     35230,
			SubID:    "custom",
			Password: "",
		},
		{
			Name:   "LAN-Gateway-Node",
			Type:   "http",
			Server: "192.168.100.20",
			Port:   8888,
			SubID:  "custom",
		},
		{
			Name:     "HK-Edge-01",
			Type:     "trojan",
			Server:   "hk1.example.net",
			Port:     443,
			Password: "pw1",
			SNI:      "hk1.example.net",
			SubID:    "sub_test",
		},
	}
	ir.Subscriptions = []schema.Subscription{
		{ID: "sub_test", Name: "TestSub", URL: "https://sub.example.net/sub", Enabled: true},
	}
	schema.SyncAllStrategyGroups(ir)
	return ir
}

func TestBuildMihomoPortable_StripsGatewayArtifactsAndProbeSlot(t *testing.T) {
	ir := buildPortableTestIR()
	out, err := BuildMihomoPortable(ir, PortableCompileOptions{})
	if err != nil {
		t.Fatalf("BuildMihomoPortable failed: %v", err)
	}
	text := string(out)

	var cfg map[string]any
	if err := yaml.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("unmarshal portable YAML: %v", err)
	}
	for _, forbiddenKey := range []string{"tproxy-port", "redir-port", "external-controller", "secret", "bind-address"} {
		if _, exists := cfg[forbiddenKey]; exists {
			t.Fatalf("portable Mihomo YAML must omit %q, got:\n%s", forbiddenKey, text)
		}
	}
	if cfg["allow-lan"] != false {
		t.Fatalf("expected allow-lan=false in portable Mihomo YAML, got %v", cfg["allow-lan"])
	}

	tunMap, _ := cfg["tun"].(map[string]any)
	if _, hasDev := tunMap["device"]; hasDev {
		t.Fatalf("portable Mihomo tun must omit device cubex-tun, got %v", tunMap["device"])
	}
	if _, hasRouteAddr := tunMap["route-address"]; hasRouteAddr {
		t.Fatalf("portable Mihomo tun must omit 198.18.0.0/15 route-address, got %v", tunMap["route-address"])
	}
	if _, hasExcl := tunMap["route-exclude-address"]; !hasExcl {
		t.Fatalf("portable Mihomo tun must include route-exclude-address for home Wi-Fi bypass")
	}

	if strings.Contains(text, schema.ProbeSlotGroupName) {
		t.Fatalf("portable Mihomo YAML must strip %s", schema.ProbeSlotGroupName)
	}
	if strings.Contains(text, "Local-APK-Cascade") || strings.Contains(text, "LAN-Gateway-Node") {
		t.Fatalf("portable Mihomo YAML must strip local loopback/private upstream nodes")
	}
	if strings.Contains(text, "192.168.100.1") || strings.Contains(text, "192.168.100.10") {
		t.Fatalf("portable Mihomo YAML must strip private gateway DNS/LAN IP dependencies")
	}
	if !strings.Contains(text, "HK-Edge-01") {
		t.Fatalf("portable Mihomo YAML must retain public proxy node HK-Edge-01")
	}
	if !strings.Contains(text, "IP-CIDR,192.168.0.0/16,DIRECT,no-resolve") {
		t.Fatalf("portable Mihomo YAML must retain LAN no-resolve bypass rule")
	}
	if strings.Contains(text, "./rules/") {
		t.Fatalf("portable Mihomo YAML without RuleBaseURL must not emit local ./rules/ paths")
	}
}

func TestBuildSingBoxPortable_StripsGatewayArtifactsAndProbeSlot(t *testing.T) {
	ir := buildPortableTestIR()
	out, err := BuildSingBoxPortable(ir, PortableCompileOptions{})
	if err != nil {
		t.Fatalf("BuildSingBoxPortable failed: %v", err)
	}
	text := string(out)

	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("unmarshal portable sing-box JSON: %v", err)
	}
	if strings.Contains(text, schema.ProbeSlotGroupName) {
		t.Fatalf("portable sing-box JSON must strip %s", schema.ProbeSlotGroupName)
	}
	if strings.Contains(text, "Local-APK-Cascade") || strings.Contains(text, "LAN-Gateway-Node") {
		t.Fatalf("portable sing-box JSON must strip local loopback/private upstream nodes")
	}
	if strings.Contains(text, "192.168.100.1") || strings.Contains(text, "cubex-tun") || strings.Contains(text, "198.18.0.0/15") {
		t.Fatalf("portable sing-box JSON must strip gateway DNS, cubex-tun, and 198.18.0.0/15 route_address:\n%s", text)
	}

	inbounds, _ := cfg["inbounds"].([]any)
	for _, rawInb := range inbounds {
		inb, _ := rawInb.(map[string]any)
		tag, _ := inb["tag"].(string)
		if tag == "tproxy-in" || tag == "redir-in" || tag == "dns-in" {
			t.Fatalf("portable sing-box inbounds must strip %q", tag)
		}
		if tag == "tun-in" {
			if _, hasIf := inb["interface_name"]; hasIf {
				t.Fatalf("portable tun-in must omit interface_name")
			}
			if _, hasExcl := inb["route_exclude_address"]; !hasExcl {
				t.Fatalf("portable tun-in must define route_exclude_address")
			}
		}
	}

	routeMap, _ := cfg["route"].(map[string]any)
	if routeMap["auto_detect_interface"] != true {
		t.Fatalf("portable sing-box route must set auto_detect_interface=true, got %v", routeMap["auto_detect_interface"])
	}
	if _, hasDefIf := routeMap["default_interface"]; hasDefIf {
		t.Fatalf("portable sing-box route must omit gateway default_interface")
	}

	expMap, _ := cfg["experimental"].(map[string]any)
	if _, hasClashAPI := expMap["clash_api"]; hasClashAPI {
		t.Fatalf("portable sing-box experimental must omit clash_api")
	}
	cacheMap, _ := expMap["cache_file"].(map[string]any)
	if cacheMap["path"] != "cache.db" {
		t.Fatalf("portable sing-box cache_file.path = %v, want cache.db", cacheMap["path"])
	}
}

func TestBuildPortable_WithSameOriginRuleBaseURL_EmitsTokenizedRemoteRules(t *testing.T) {
	tmp := t.TempDir()
	rulesDir := filepath.Join(tmp, "etc", "rules")
	if err := os.MkdirAll(rulesDir, 0755); err != nil {
		t.Fatalf("mkdir rulesDir: %v", err)
	}
	for _, fn := range []string{"cn_domain.mrs", "cn_ip.mrs", "ads_domain.mrs", "privacy_domain.mrs", "geosite-cn.srs", "geoip-cn.srs", "adblocksingbox.srs", "privacy.srs"} {
		if err := os.WriteFile(filepath.Join(rulesDir, fn), make([]byte, 256), 0644); err != nil {
			t.Fatalf("write dummy rule %s: %v", fn, err)
		}
	}
	t.Setenv("CUBEX_STORE_DIR", tmp)

	ir := buildPortableTestIR()
	opts := PortableCompileOptions{
		RuleBaseURL: "https://gw.example.com",
		ExportToken: "tok_abc_123",
	}

	mhOut, err := BuildMihomoPortable(ir, opts)
	if err != nil {
		t.Fatalf("BuildMihomoPortable with baseURL: %v", err)
	}
	mhText := string(mhOut)
	if !strings.Contains(mhText, "https://gw.example.com/sub/rules/cn_domain.mrs?token=tok_abc_123") {
		t.Fatalf("expected tokenized remote MRS rule URL in Mihomo portable output, got:\n%s", mhText)
	}

	sbOut, err := BuildSingBoxPortable(ir, opts)
	if err != nil {
		t.Fatalf("BuildSingBoxPortable with baseURL: %v", err)
	}
	sbText := string(sbOut)
	if !strings.Contains(sbText, "https://gw.example.com/sub/rules/geosite-cn.srs?token=tok_abc_123") {
		t.Fatalf("expected tokenized remote SRS rule URL in sing-box portable output, got:\n%s", sbText)
	}
}
