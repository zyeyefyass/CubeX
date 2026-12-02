package netenv

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// RouterFingerprint describes the auto-identified upstream main router brand and recommended CubeX guide.
type RouterFingerprint struct {
	GatewayIP           string `json:"gateway_ip"`
	GatewayMAC          string `json:"gateway_mac,omitempty"`
	Brand               string `json:"brand"`
	Family              string `json:"family"` // "routeros" | "ikuai" | "openwrt" | "consumer" | "virtual" | "unknown"
	ModelHint           string `json:"model_hint,omitempty"`
	Confidence          string `json:"confidence"` // "high" | "medium" | "low"
	RecommendedPlatform string `json:"recommended_platform"` // "routeros" | "ikuai" | "openwrt" | "manual"
	ManualGuideKey      string `json:"manual_guide_key,omitempty"` // "xiaomi" | "asus" | "tplink" | "huawei" | "zte" | "generic"
	Source              string `json:"source"` // "oui+http" | "http" | "oui" | "none"
	DetectedAt          string `json:"detected_at"`
}

type ouiEntry struct {
	Brand    string
	Family   string
	Platform string
	GuideKey string
}

// Compact curated OUI prefix table (~110 high-frequency home/soft-router & LAN device prefixes, <8KB RAM).
var curatedOUI = map[string]ouiEntry{
	// MikroTik RouterOS
	"00:0C:42": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"08:55:31": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"18:FD:74": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"2C:C8:1B": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"48:8F:5A": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"48:A9:8A": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"4C:5E:0C": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"64:D1:54": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"6C:3B:6B": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"74:4D:28": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"78:9A:18": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"B8:69:F4": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"C4:AD:34": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"CC:2D:E0": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"D4:01:C3": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"D4:CA:6D": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"DC:2C:6E": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},
	"E4:8D:8C": {Brand: "MikroTik", Family: "routeros", Platform: "routeros"},

	// iKuai (爱快硬件路由)
	"00:0E:C6": {Brand: "爱快 iKuai", Family: "ikuai", Platform: "ikuai"},
	"7C:B5:9B": {Brand: "爱快 iKuai", Family: "ikuai", Platform: "ikuai"},

	// GL.iNet / OpenWrt 常见硬件
	"94:83:C4": {Brand: "GL.iNet (OpenWrt)", Family: "openwrt", Platform: "openwrt"},
	"E4:95:6E": {Brand: "GL.iNet (OpenWrt)", Family: "openwrt", Platform: "openwrt"},

	// 小米 / 红米路由
	"04:CF:8C": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"0C:1D:AF": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"14:F6:5A": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"28:6C:07": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"34:CE:00": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"50:64:2B": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"64:09:80": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"64:CC:2E": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"74:AC:5F": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"78:11:DC": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"8C:BE:BE": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"9C:9D:7E": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"C4:0B:CB": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"D4:97:0B": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"F0:B4:29": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},
	"FC:64:BA": {Brand: "小米 / Redmi", Family: "consumer", Platform: "manual", GuideKey: "xiaomi"},

	// 华硕 ASUS
	"04:92:26": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"04:D4:C4": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"08:60:6E": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"10:7B:44": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"1C:87:2C": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"24:4B:FE": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"2C:FD:A1": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"30:85:A9": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"38:D5:47": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"40:B0:76": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"50:46:5D": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"60:45:CB": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"70:8B:CD": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"AC:22:0B": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"AC:9E:17": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"B0:6E:BF": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"D4:5D:64": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"F0:2F:74": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},
	"FC:34:97": {Brand: "华硕 ASUS", Family: "consumer", Platform: "manual", GuideKey: "asus"},

	// TP-Link / 普联
	"14:CC:20": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"1C:3B:F3": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"30:B5:C2": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"50:C7:BF": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"50:D4:F7": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"60:E3:27": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"68:D7:9A": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"74:DA:88": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"84:16:F9": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"98:DA:C4": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"A0:F3:C1": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"B0:4E:26": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"C0:25:E9": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"D8:0D:17": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"E8:DE:27": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},
	"F4:EC:38": {Brand: "TP-Link", Family: "consumer", Platform: "manual", GuideKey: "tplink"},

	// 华为 / 荣耀
	"00:E0:FC": {Brand: "华为 / 荣耀", Family: "consumer", Platform: "manual", GuideKey: "huawei"},
	"04:BD:70": {Brand: "华为 / 荣耀", Family: "consumer", Platform: "manual", GuideKey: "huawei"},
	"0C:37:DC": {Brand: "华为 / 荣耀", Family: "consumer", Platform: "manual", GuideKey: "huawei"},
	"24:09:95": {Brand: "华为 / 荣耀", Family: "consumer", Platform: "manual", GuideKey: "huawei"},
	"34:6B:D3": {Brand: "华为 / 荣耀", Family: "consumer", Platform: "manual", GuideKey: "huawei"},
	"48:46:FB": {Brand: "华为 / 荣耀", Family: "consumer", Platform: "manual", GuideKey: "huawei"},
	"5C:B3:95": {Brand: "华为 / 荣耀", Family: "consumer", Platform: "manual", GuideKey: "huawei"},
	"70:72:3C": {Brand: "华为 / 荣耀", Family: "consumer", Platform: "manual", GuideKey: "huawei"},
	"88:E3:AB": {Brand: "华为 / 荣耀", Family: "consumer", Platform: "manual", GuideKey: "huawei"},
	"AC:E2:15": {Brand: "华为 / 荣耀", Family: "consumer", Platform: "manual", GuideKey: "huawei"},
	"C8:D1:5E": {Brand: "华为 / 荣耀", Family: "consumer", Platform: "manual", GuideKey: "huawei"},
	"E0:24:7F": {Brand: "华为 / 荣耀", Family: "consumer", Platform: "manual", GuideKey: "huawei"},

	// 中兴 ZTE / H3C / 锐捷 / 网件 / Ubiquiti
	"00:1E:73": {Brand: "中兴 ZTE", Family: "consumer", Platform: "manual", GuideKey: "zte"},
	"34:E0:CF": {Brand: "中兴 ZTE", Family: "consumer", Platform: "manual", GuideKey: "zte"},
	"6C:8B:2F": {Brand: "中兴 ZTE", Family: "consumer", Platform: "manual", GuideKey: "zte"},
	"CC:7B:35": {Brand: "中兴 ZTE", Family: "consumer", Platform: "manual", GuideKey: "zte"},
	"00:0F:E2": {Brand: "新华三 H3C", Family: "consumer", Platform: "manual", GuideKey: "generic"},
	"38:22:D6": {Brand: "新华三 H3C", Family: "consumer", Platform: "manual", GuideKey: "generic"},
	"58:69:6C": {Brand: "锐捷 Ruijie", Family: "consumer", Platform: "manual", GuideKey: "generic"},
	"80:05:88": {Brand: "锐捷 Ruijie", Family: "consumer", Platform: "manual", GuideKey: "generic"},
	"00:14:6C": {Brand: "网件 NETGEAR", Family: "consumer", Platform: "manual", GuideKey: "generic"},
	"A0:21:B7": {Brand: "网件 NETGEAR", Family: "consumer", Platform: "manual", GuideKey: "generic"},
	"18:E8:29": {Brand: "Ubiquiti UniFi", Family: "consumer", Platform: "manual", GuideKey: "generic"},
	"78:8A:20": {Brand: "Ubiquiti UniFi", Family: "consumer", Platform: "manual", GuideKey: "generic"},

	// 常见终端 & NAS & 虚拟化网卡
	"00:11:32": {Brand: "群晖 Synology", Family: "consumer", Platform: "manual", GuideKey: "generic"},
	"00:E0:4C": {Brand: "Realtek", Family: "virtual", Platform: "manual", GuideKey: "generic"},
	"B8:AE:ED": {Brand: "Realtek", Family: "virtual", Platform: "manual", GuideKey: "generic"},
	"00:1A:2B": {Brand: "Apple", Family: "consumer", Platform: "manual", GuideKey: "generic"},
	"F0:99:B6": {Brand: "Apple", Family: "consumer", Platform: "manual", GuideKey: "generic"},
	"AC:DE:48": {Brand: "Apple", Family: "consumer", Platform: "manual", GuideKey: "generic"},
	"BC:D1:D3": {Brand: "Apple", Family: "consumer", Platform: "manual", GuideKey: "generic"},
	"BC:24:11": {Brand: "Proxmox VE", Family: "virtual", Platform: "manual", GuideKey: "generic"},
	"00:50:56": {Brand: "VMware", Family: "virtual", Platform: "manual", GuideKey: "generic"},
	"00:0C:29": {Brand: "VMware", Family: "virtual", Platform: "manual", GuideKey: "generic"},
	"52:54:00": {Brand: "QEMU/KVM", Family: "virtual", Platform: "manual", GuideKey: "generic"},
}

var (
	fpCacheMu    sync.RWMutex
	fpCacheMap   = make(map[string]cachedFP)
	fpCacheTTL   = 5 * time.Minute
	arpTablePath = "/proc/net/arp"
)

type cachedFP struct {
	fp        RouterFingerprint
	expiresAt time.Time
}

// LookupOUI resolves a MAC address prefix to a vendor name and optional router hint.
func LookupOUI(mac string) (brand string, family string, platform string, guideKey string, ok bool) {
	norm := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(mac), "-", ":"))
	if len(norm) < 8 {
		return "通用网卡", "unknown", "manual", "generic", false
	}
	if e, exists := curatedOUI[norm[:8]]; exists {
		return e.Brand, e.Family, e.Platform, e.GuideKey, true
	}
	return "以太网终端", "unknown", "manual", "generic", false
}

// LookupGatewayMACFromARP reads /proc/net/arp (zero network traffic) to find the MAC of gatewayIP.
func LookupGatewayMACFromARP(gatewayIP string) string {
	return lookupMACInARPFile(arpTablePath, gatewayIP)
}

func lookupMACInARPFile(path, targetIP string) string {
	targetIP = strings.TrimSpace(targetIP)
	if targetIP == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	if sc.Scan() {
		// skip header
	}
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 4 && fields[0] == targetIP {
			mac := strings.ToUpper(fields[3])
			if mac != "" && mac != "00:00:00:00:00:00" {
				return mac
			}
		}
	}
	return ""
}

// DetectRouterFingerprint identifies the upstream gateway router via passive ARP OUI first,
// optionally supplemented by a single bounded read-only HTTP fingerprint (1.2s timeout, cached 5m).
func DetectRouterFingerprint(gatewayIP string, allowHTTPProbe bool) RouterFingerprint {
	gw := strings.TrimSpace(gatewayIP)
	now := time.Now()
	if gw == "" {
		return RouterFingerprint{
			Brand:               "未探测到主路由",
			Family:              "unknown",
			Confidence:          "low",
			RecommendedPlatform: "manual",
			ManualGuideKey:      "generic",
			Source:              "none",
			DetectedAt:          now.Format(time.RFC3339),
		}
	}

	cacheKey := gw + "|" + boolTag(allowHTTPProbe)
	fpCacheMu.RLock()
	if c, ok := fpCacheMap[cacheKey]; ok && now.Before(c.expiresAt) {
		fpCacheMu.RUnlock()
		return c.fp
	}
	fpCacheMu.RUnlock()

	fp := RouterFingerprint{
		GatewayIP:           gw,
		GatewayMAC:          LookupGatewayMACFromARP(gw),
		Brand:               "通用路由器",
		Family:              "unknown",
		Confidence:          "low",
		RecommendedPlatform: "manual",
		ManualGuideKey:      "generic",
		Source:              "none",
		DetectedAt:          now.Format(time.RFC3339),
	}

	if fp.GatewayMAC != "" {
		brand, family, plat, guide, matched := LookupOUI(fp.GatewayMAC)
		if matched {
			fp.Brand = brand
			fp.Family = family
			fp.RecommendedPlatform = plat
			fp.ManualGuideKey = guide
			fp.Source = "oui"
			if family == "routeros" || family == "ikuai" || family == "openwrt" || family == "consumer" {
				fp.Confidence = "high"
			} else {
				fp.Confidence = "medium"
			}
		}
	}

	// Only probe gateway HTTP passively if OUI wasn't a definitive soft-router/consumer brand
	if allowHTTPProbe && (fp.Family == "unknown" || fp.Family == "virtual") {
		if httpBrand, httpFamily, httpPlat, httpGuide, modelHint, ok := probeGatewayHTTP(gw); ok {
			fp.Brand = httpBrand
			fp.Family = httpFamily
			fp.RecommendedPlatform = httpPlat
			fp.ManualGuideKey = httpGuide
			fp.ModelHint = modelHint
			fp.Confidence = "high"
			if fp.Source == "oui" {
				fp.Source = "oui+http"
			} else {
				fp.Source = "http"
			}
		}
	}

	fpCacheMu.Lock()
	if len(fpCacheMap) >= 16 {
		clear(fpCacheMap)
	}
	fpCacheMap[cacheKey] = cachedFP{fp: fp, expiresAt: now.Add(fpCacheTTL)}
	fpCacheMu.Unlock()
	return fp
}

func boolTag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func probeGatewayHTTP(gatewayIP string) (brand, family, platform, guideKey, modelHint string, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()

	client := &http.Client{
		Timeout: 1200 * time.Millisecond,
		Transport: &http.Transport{
			Proxy: nil,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 2 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+gatewayIP+"/", nil)
	if err != nil {
		return "", "", "", "", "", false
	}
	req.Header.Set("User-Agent", "CubeX-Fingerprint/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", "", "", "", false
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	sig := strings.ToLower(resp.Header.Get("Server") + " " + resp.Header.Get("Location") + " " + string(bodyBytes))
	return MatchRouterHTTPSignature(sig)
}

// MatchRouterHTTPSignature classifies common soft-router and consumer router admin pages from HTTP headers/HTML snippet.
func MatchRouterHTTPSignature(lowerSig string) (brand, family, platform, guideKey, modelHint string, ok bool) {
	s := strings.ToLower(lowerSig)
	switch {
	case strings.Contains(s, "routeros") || strings.Contains(s, "mikrotik") || strings.Contains(s, "webfig"):
		return "MikroTik RouterOS", "routeros", "routeros", "", "RouterOS WebFig", true
	case strings.Contains(s, "ikuai") || strings.Contains(s, "爱快"):
		return "爱快 iKuai", "ikuai", "ikuai", "", "iKuai Web 控制台", true
	case strings.Contains(s, "istoreos"):
		return "iStoreOS (OpenWrt)", "openwrt", "openwrt", "", "iStoreOS LuCI", true
	case strings.Contains(s, "luci") || strings.Contains(s, "openwrt") || strings.Contains(s, "immortalwrt"):
		return "OpenWrt", "openwrt", "openwrt", "", "OpenWrt LuCI", true
	case strings.Contains(s, "miwifi") || strings.Contains(s, "xiaomi") || strings.Contains(s, "小米路由"):
		return "小米 / Redmi", "consumer", "manual", "xiaomi", "MiWiFi", true
	case strings.Contains(s, "asuswrt") || strings.Contains(s, "asus router"):
		return "华硕 ASUS", "consumer", "manual", "asus", "ASUSWRT", true
	case strings.Contains(s, "tp-link") || strings.Contains(s, "tplink"):
		return "TP-Link", "consumer", "manual", "tplink", "TP-Link 管理台", true
	case strings.Contains(s, "huawei") || strings.Contains(s, "hilink"):
		return "华为 / 荣耀", "consumer", "manual", "huawei", "HiLink", true
	default:
		return "", "", "", "", "", false
	}
}
