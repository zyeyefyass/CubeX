package compiler

import (
	"fmt"

	stdnet "net"

	"log"

	"os"
	"regexp"

	"strings"

	"github.com/zyeyefyass/CubeX/internal/schema"

	"gopkg.in/yaml.v3"
)

// isMRSAvailable checks whether a compiled binary Mihomo rule set exists on disk.
func isMRSAvailable(ruleFilename string) bool {
	return isRuleSetAvailable(ruleFilename, 16)
}

// BuildMihomo transcompiles CubeX Universal IR to production Mihomo config.yaml

func BuildMihomo(ir *schema.ConfigIR) ([]byte, error) {
	return BuildMihomoWithSlot(ir, nil)
}

// BuildMihomoWithSlot 支持传入 Make-Before-Break 瞬态双槽隔离参数（绝不污染持久化 config.ir.json）
func BuildMihomoWithSlot(ir *schema.ConfigIR, slot *SlotCompileOptions) ([]byte, error) {

	if ir == nil {

		return nil, fmt.Errorf("config IR is nil")

	}

	ir = ir.Clone()

	hadOrigProxies, disabledNodes := collectPreSanitizeDeviceTargetState(ir)

	SanitizeIR(ir)

	portableActive := slot != nil && slot.PortableMode
	if portableActive {
		prepareIRForPortable(ir)
	}

	net := ir.Network
	if net.MixedPort <= 0 {
		net.MixedPort = 7890
	}
	if net.RedirPort <= 0 {
		net.RedirPort = 7892
	}
	if net.TProxyPort <= 0 {
		net.TProxyPort = 7893
	}
	if net.ClashAPIPort <= 0 {
		net.ClashAPIPort = 9090
	}
	slotActive := slot != nil && slot.Enabled && !portableActive
	if slotActive {
		if slot.TunInterface != "" {
			net.TunInterface = slot.TunInterface
		}
		if slot.TunIPv4 != "" {
			net.TunIPv4 = slot.TunIPv4
		}
		if slot.DNSPort > 0 {
			net.DNSPort = slot.DNSPort
		}
		if slot.MixedPort > 0 {
			net.MixedPort = slot.MixedPort
		}
		if slot.ClashAPIPort > 0 {
			net.ClashAPIPort = slot.ClashAPIPort
		}
	}

	dns := ir.DNS
	if strings.TrimSpace(dns.FakeIPRange) == "" {
		dns.FakeIPRange = "198.18.0.0/15"
	}

	proxyMode := string(ir.Meta.ProxyMode)
	if proxyMode == "" {
		proxyMode = string(schema.ModeRule)
	}
	isDirectPassthrough := ir.Meta.ProxyPaused || ir.Meta.ProxyMode == schema.ModeDirect
	isGlobalMode := !isDirectPassthrough && ir.Meta.ProxyMode == schema.ModeGlobal
	whitelistActive := IsDeviceWhitelistActive(ir) && !isDirectPassthrough
	whitelistCIDRs := CollectWhitelistDeviceCIDRs(ir)
	whitelistEmpty := whitelistActive && len(whitelistCIDRs) == 0
	// 专家补丁：即使处于全局代理模式 (ModeGlobal)，Mihomo 也必须维持 mode: rule 保证规则引擎完全生效，
	// 严禁输出 mode: global 导致内核跳过 rules 段引发局域网失联或 DNS/节点自环死锁。
	effectiveMihomoMode := proxyMode
	if isGlobalMode {
		effectiveMihomoMode = string(schema.ModeRule)
	}
	if isDirectPassthrough {
		effectiveMihomoMode = string(schema.ModeDirect)
	}

	logLevel := "info"

	if ir.Meta.LogLevel != "" {

		logLevel = ir.Meta.LogLevel

	}

	extCtrlHost := "0.0.0.0"
	if slotActive {
		extCtrlHost = "127.0.0.1"
	}
	cfg := map[string]any{

		"mixed-port": net.MixedPort,

		"allow-lan": net.AllowLAN && !portableActive,

		"mode": effectiveMihomoMode,

		"log-level": logLevel,

		"ipv6": net.IPv6,

		"unified-delay": true,

		"tcp-concurrent": true,

		"geodata-mode": true,

		"geodata-loader": ResolveMemoryTierProfile().MihomoGeodataLoader,

		"find-process-mode": "off",

		"keep-alive-idle": 30,

		"keep-alive-interval": 15,
	}
	if !portableActive {
		cfg["external-controller"] = fmt.Sprintf("%s:%d", extCtrlHost, net.ClashAPIPort)
		cfg["secret"] = net.ClashSecret
	}
	if slotActive {
		cfg["bind-address"] = "127.0.0.1"
	}
	if !portableActive && (!slotActive || !slot.DisableTProxy) {
		cfg["redir-port"] = net.RedirPort
		cfg["tproxy-port"] = net.TProxyPort
	}

	tunMTU := net.TunMTU

	if tunMTU <= 0 || tunMTU > 1400 {

		tunMTU = 1400

	}

	tunStack := net.TunStack

	if tunStack == "" {

		tunStack = "mixed"

	}

	legacyKernel, legacyRel := IsLegacyLinuxKernel()
	tunGSO := true
	tunEndpointIndepNAT := true
	if legacyKernel {
		// Linux 4.4.x kernels lack full TUN GSO / VirtioNetHdr offload support.
		tunStack = "gvisor"
		tunGSO = false
		tunEndpointIndepNAT = false
		log.Printf("[Compiler] 检测到 Linux 老内核 (%s)，Mihomo TUN 自动启用 gvisor 兼容模式并关闭 GSO", legacyRel)
	}

	// TUN Configuration (Zero-copy gvisor/mixed stack with local subnet bypass)
	tunEnabled := true
	if envDisable := strings.ToLower(strings.TrimSpace(os.Getenv("CUBEX_DISABLE_TUN"))); envDisable == "1" || envDisable == "true" {
		tunEnabled = false
	}
	tunAutoRoute := true
	if slotActive && slot.DisableAutoRoute {
		tunAutoRoute = false
	}
	tunCfg := map[string]any{
		"enable":                   tunEnabled,
		"stack":                    tunStack,
		"auto-route":               tunAutoRoute,
		"auto-redirect":            false,
		"auto-detect-interface":    true,
		"strict-route":             false,
		"dns-mode":                 "hijack",
		"mtu":                      tunMTU,
		"gso":                      tunGSO,
		"gso-max-size":             65536,
		"udp-timeout":              60,
		"endpoint-independent-nat": tunEndpointIndepNAT,
	}
	if !portableActive && net.TunInterface != "" {
		tunCfg["device"] = net.TunInterface
	}
	if slotActive && net.TunIPv4 != "" {
		tunCfg["inet4-address"] = []string{net.TunIPv4}
	}

	// 飞牛 / NAS 宿主机共生零冲突架构：
	// 默认收敛 TUN 路由至 Fake-IP 网段 (198.18.0.0/15 与 fc00::/18)，不再强占宿主机 0.0.0.0/0。
	// 便携随身模式下放开全局代理接管并显式排除家庭/企业内网网段，防止回到 Wi-Fi 时产生流量环路。
	if portableActive {
		excl := portableLANBypassCIDRs()
		if net.IPv6 && (!legacyKernel || HasKernelIPv6Stack()) {
			excl = append(excl, "fc00::/7", "fe80::/10", "::1/128")
		}
		tunCfg["route-exclude-address"] = excl
	} else if !net.RouteAllTraffic {
		routeAddrs := []string{"198.18.0.0/15"}
		if net.IPv6 && (!legacyKernel || HasKernelIPv6Stack()) {
			routeAddrs = append(routeAddrs, "fc00::/18")
		}
		tunCfg["route-address"] = routeAddrs
	} else {
		tunCfg["route-exclude-address"] = portableLANBypassCIDRs()
	}

	tunCfg["dns-hijack"] = []string{
		"tcp://any:53",
		"udp://any:53",
	}
	cfg["tun"] = tunCfg

	// Sniffer (Optimized for zero Fake-IP corruption & preserving true TLS/HTTP/QUIC SNI)
	// Note: In Mihomo, force-dns-mapping=true forces SNI/Host sniffing & destination override even when
	// traffic matched a Fake-IP/DNS mapping, eliminating stale cache.db collisions after dual-core hot-switches.
	// parse-pure-ip=true simultaneously sniffs traffic targeting sing-box's orthogonal Fake-IP pool (198.19.0.0/16).
	cfg["sniffer"] = map[string]any{
		"enable":               true,
		"force-dns-mapping":    true,
		"parse-pure-ip":        true,
		"override-destination": true,
		"sniff": map[string]any{
			"HTTP": map[string]any{
				"ports":                []any{80, "8080-8880"},
				"override-destination": true,
			},
			"TLS": map[string]any{
				"ports":                []int{443, 8443},
				"override-destination": true,
			},
			"QUIC": map[string]any{
				"ports":                []int{443, 8443},
				"override-destination": true,
			},
		},
		"skip-domain": []string{
			"dlg.io.mi.com",
			"+.mijia.tech",
			"+.io.mi.com",
			"+.homekit.apple.com",
			"+.push.apple.com",
		},
	}

	// Profile for persistent selection storage (<=256MB 关闭 store-fake-ip 防双倍占用物理内存)
	memProf := ResolveMemoryTierProfile()
	cfg["profile"] = map[string]any{
		"store-selected": true,
		"store-fake-ip":  memProf.StoreFakeIPPersist,
	}

	// Determine outbound proxy group for remote DoH queries
	foreignGroup := ""
	for _, g := range ir.Groups {
		if g.Name == "🌐 国外流量" || g.Name == "🚀 国外" || g.Name == "PROXY" || g.Name == "🐟 漏网之鱼" {
			foreignGroup = g.Name
			break
		}
	}
	if foreignGroup == "" {
		for _, g := range ir.Groups {
			if !g.Disabled && g.Name != "DIRECT" && g.Name != "REJECT" && g.Name != "🎯 全球直连" && g.Name != "🛑 广告拦截" {
				foreignGroup = g.Name
				break
			}
		}
	}
	if foreignGroup == "" {
		foreignGroup = "DIRECT"
	}

	resolveGlobalTarget := func(validSet map[string]bool) string {
		if !isGlobalMode {
			return foreignGroup
		}
		cand := strings.TrimSpace(ir.Meta.GlobalTarget)
		if cand != "" && cand != schema.ProbeSlotGroupName && !strings.EqualFold(cand, "REJECT") && !strings.EqualFold(cand, "block") {
			if validSet[cand] || strings.EqualFold(cand, "DIRECT") {
				if strings.EqualFold(cand, "DIRECT") {
					return "DIRECT"
				}
				return cand
			}
		}
		if foreignGroup != "" && validSet[foreignGroup] {
			return foreignGroup
		}
		return "DIRECT"
	}

	preValidTargets := map[string]bool{"DIRECT": true}
	var preNodeDomains, preNodeIPs []string
	for _, sub := range ir.Subscriptions {
		if !sub.Enabled || (sub.TotalBytes > 0 && sub.UsedBytes >= sub.TotalBytes) {
			continue
		}
	}
	for _, g := range ir.Groups {
		if !g.Disabled && g.Name != "" {
			preValidTargets[g.Name] = true
		}
	}
	for _, p := range ir.Proxies {
		if p.Disabled || p.Name == "" || p.Server == "" || p.Port <= 0 || schema.IsInformationalOrInvalidNode(p.Name) {
			continue
		}
		ptype := strings.ToLower(p.Type)
		if ptype == "direct" || ptype == "block" || ptype == "reject" || ptype == "" {
			continue
		}
		preValidTargets[p.Name] = true
		if isIPAddress(p.Server) {
			cidr := p.Server
			if !strings.Contains(cidr, "/") {
				if strings.Contains(cidr, ":") {
					cidr += "/128"
				} else {
					cidr += "/32"
				}
			}
			preNodeIPs = append(preNodeIPs, cidr)
		} else {
			preNodeDomains = append(preNodeDomains, p.Server)
		}
		if p.SNI != "" && !isIPAddress(p.SNI) {
			preNodeDomains = append(preNodeDomains, p.SNI)
		}
	}
	preGlobalTarget := resolveGlobalTarget(preValidTargets)
	remoteDNSProxyGroup := foreignGroup
	if isGlobalMode && preGlobalTarget != "" && preGlobalTarget != "DIRECT" && preGlobalTarget != "REJECT" {
		remoteDNSProxyGroup = preGlobalTarget
	}

	// DNS Configuration (Mihomo v1.19+ anti-leak & proxy-server bootstrap)

	dnsPort := net.DNSPort

	if dnsPort == 0 || dnsPort == 1053 {

		dnsPort = 53

	}

	hasCNDomainMRS := isMRSAvailable("./rules/cn_domain.mrs")

	hasCNIPMRS := isMRSAvailable("./rules/cn_ip.mrs")

	hasCNNotDomainMRS := isMRSAvailable("./rules/cn_not_domain.mrs")

	hasGFWMRS := isMRSAvailable("./rules/gfw_domain.mrs")

	hasGeoSiteData := !portableActive && isGeoSiteDataAvailable()
	hasGeoIPData := !portableActive && isGeoIPDataAvailable()

	if portableActive && strings.TrimSpace(slot.RuleBaseURL) == "" {
		hasCNDomainMRS = false
		hasCNIPMRS = false
		hasCNNotDomainMRS = false
		hasGFWMRS = false
	}

	directDNSList := []string{
		"223.5.5.5",
		"119.29.29.29",
	}
	usingDefaultDirectDNS := true
	if len(dns.DirectDNS) > 0 {
		customDirect := make([]string, 0, len(dns.DirectDNS))
		for _, d := range dns.DirectDNS {
			if s := strings.TrimSpace(d); s != "" {
				customDirect = append(customDirect, s)
			}
		}
		if len(customDirect) > 0 {
			directDNSList = customDirect
			usingDefaultDirectDNS = false
		}
	}
	if usingDefaultDirectDNS {
		directDNSList = append(directDNSList, "223.6.6.6", "119.28.28.28")
	}
	for i, d := range directDNSList {
		if !isOverseasDNSEndpoint(d) {
			directDNSList[i] = FormatMihomoDirectDNS(d)
		}
	}

	hasRealProxy := hasUsableProxyNodes(ir)
	hasProxyPath := !isDirectPassthrough && hasRealProxy && remoteDNSProxyGroup != "" && remoteDNSProxyGroup != "DIRECT" && remoteDNSProxyGroup != "REJECT"

	ecsCIDR := ""
	if !portableActive && dns.ECSEnabled {
		if normalizedECS, err := schema.ValidateAndNormalizeECSSubnet(dns.ECSSubnet); err == nil && normalizedECS != "" {
			ecsCIDR = normalizedECS
		}
	}
	if ecsCIDR != "" {
		for i, d := range directDNSList {
			if !isOverseasDNSEndpoint(d) {
				directDNSList[i] = AppendMihomoDNSParams(d, "ecs="+ecsCIDR, "ecs-override=true")
			}
		}
	}

	var fallbackDNSList []string
	if hasProxyPath {
		rawRemote := dns.RemoteDNS
		if len(rawRemote) == 0 {
			rawRemote = dns.FallbackDNS
		}
		if len(rawRemote) > 0 {
			customRemote := make([]string, 0, len(rawRemote))
			for _, d := range rawRemote {
				s := FormatMihomoDoHWithProxy(d, remoteDNSProxyGroup)
				if s != "" {
					customRemote = append(customRemote, s)
				}
			}
			if len(customRemote) > 0 {
				fallbackDNSList = customRemote
			}
		}
		if len(fallbackDNSList) == 0 {
			fallbackDNSList = []string{
				FormatMihomoDoHWithProxy("https://1.1.1.1/dns-query", remoteDNSProxyGroup),
				FormatMihomoDoHWithProxy("https://8.8.8.8/dns-query", remoteDNSProxyGroup),
			}
		}
	} else {
		// Pure-direct or zero-proxy mode: NEVER dial overseas DoH directly or downgrade to plaintext UDP 1.1.1.1:53.
		seenFallback := make(map[string]struct{})
		addFallback := func(ep string) {
			ep = strings.TrimSpace(ep)
			if ep == "" {
				return
			}
			if _, dup := seenFallback[ep]; !dup {
				seenFallback[ep] = struct{}{}
				fallbackDNSList = append(fallbackDNSList, ep)
			}
		}
		addFallback(FormatMihomoDirectDNS("https://dns.alidns.com/dns-query"))
		for _, d := range directDNSList {
			if !isOverseasDNSEndpoint(d) {
				addFallback(FormatMihomoDirectDNS(d))
			}
		}
	}

	dnsPolicy := ResolveDomainDNSPolicy(ir, hasCNDomainMRS)
	cleanFakeIPFilterRules := dnsPolicy.MihomoFakeIPFilterRules

	appendDisableIPv6Param := func(upstreams []string) []string {
		out := make([]string, 0, len(upstreams))
		seen := make(map[string]struct{}, len(upstreams))
		for _, ep := range upstreams {
			wrapped := AppendMihomoDNSParams(ep, "disable-ipv6=true")
			if wrapped == "" {
				continue
			}
			if _, dup := seen[wrapped]; !dup {
				seen[wrapped] = struct{}{}
				out = append(out, wrapped)
			}
		}
		return out
	}
	applyNoAAAAPolicy := func(nsPolicy map[string]any) {
		if nsPolicy == nil || len(dnsPolicy.NoAAAADomains) == 0 {
			return
		}
		noAAAADirectDNS := appendDisableIPv6Param(directDNSList)
		noAAAARemoteDNS := noAAAADirectDNS
		if hasProxyPath && len(fallbackDNSList) > 0 {
			noAAAARemoteDNS = appendDisableIPv6Param(fallbackDNSList)
		}
		for _, d := range dnsPolicy.NoAAAADomesticDomains {
			if len(noAAAADirectDNS) > 0 {
				nsPolicy["+."+d] = noAAAADirectDNS
			}
		}
		for _, d := range dnsPolicy.NoAAAARemoteDomains {
			if len(noAAAARemoteDNS) > 0 {
				nsPolicy["+."+d] = noAAAARemoteDNS
			}
		}
	}

	dnsListenHost := "0.0.0.0"
	effectiveDNSPort := dnsPort
	if slotActive {
		dnsListenHost = "127.0.0.1"
	} else if portableActive {
		dnsListenHost = "127.0.0.1"
		effectiveDNSPort = 1053
	}
	dnsMap := map[string]any{

		"enable": true,

		"cache-algorithm": "arc",

		"cache-size": ResolveMemoryTierProfile().MihomoDNSCacheSize,

		"serve-stale": true,

		"independent-cache": true,

		"prefer-h3": false,

		"strategy": "prefer_ipv4",

		"listen": fmt.Sprintf("%s:%d", dnsListenHost, effectiveDNSPort),

		"ipv6": net.IPv6,

		"default-nameserver": []string{

			"223.5.5.5",

			"119.29.29.29",

			"223.6.6.6",

			"119.28.28.28",
		},

		"proxy-server-nameserver": []string{

			"223.5.5.5",

			"119.29.29.29",

			"223.6.6.6",

			"119.28.28.28",
		},

		"direct-nameserver": directDNSList,
	}

	if isDirectPassthrough || whitelistEmpty {
		// 安全直通暂停或 0 台白名单模式：保持 53 端口在线并关闭 Fake-IP，直接由直连 DNS 返回真实公网 IP
		dnsMap["enhanced-mode"] = "normal"
		dnsMap["nameserver"] = directDNSList
		dnsMap["respect-rules"] = false
		dnsMap["use-hosts"] = true
		dnsMap["use-system-hosts"] = false
		if len(dnsPolicy.NoAAAADomains) > 0 {
			passthroughNSPolicy := map[string]any{}
			applyNoAAAAPolicy(passthroughNSPolicy)
			if len(passthroughNSPolicy) > 0 {
				dnsMap["nameserver-policy"] = passthroughNSPolicy
			}
		}
	} else if isGlobalMode {
		// 全局出站模式：仅豁免局域网/DDNS/引导DNS/代理节点自身域名走真实IP，其余公网域全部返回 Fake-IP 确保旁路静态回指模式无死角走全局出站
		// 注意：fake-ip-filter-mode: rule 时每条规则必须由 formatMihomoFakeIPRealIPRule 转为 <TYPE>,<pattern>,real-ip 格式
		baseGlobalPatterns := []string{
			"*.lan", "*.local", "*.home", "*.internal", "*.home.arpa", "*.localdomain", "localhost",
			"dns.alidns.com", "doh.pub",
		}
		globalFakeIPFilter := make([]string, 0, len(baseGlobalPatterns)+len(BuiltinDDNSDirectDomains)+len(preNodeDomains))
		seenGlobalFilter := make(map[string]struct{}, len(baseGlobalPatterns)+len(BuiltinDDNSDirectDomains)+len(preNodeDomains))
		appendGlobalRealIPRule := func(rawPat string) {
			ruleStr := formatMihomoFakeIPRealIPRule(rawPat)
			if ruleStr == "" {
				return
			}
			if _, ok := seenGlobalFilter[ruleStr]; !ok {
				seenGlobalFilter[ruleStr] = struct{}{}
				globalFakeIPFilter = append(globalFakeIPFilter, ruleStr)
			}
		}
		for _, pat := range baseGlobalPatterns {
			appendGlobalRealIPRule(pat)
		}
		for _, ddns := range BuiltinDDNSDirectDomains {
			appendGlobalRealIPRule(ddns)
		}
		for _, nd := range preNodeDomains {
			appendGlobalRealIPRule(nd)
		}
		dnsMap["enhanced-mode"] = "fake-ip"
		dnsMap["fake-ip-range"] = ResolveCoreFakeIPRange(dns.FakeIPRange, schema.EngineMihomo)
		dnsMap["fake-ip-ttl"] = 1
		dnsMap["fake-ip-filter-mode"] = "rule"
		dnsMap["fake-ip-filter"] = globalFakeIPFilter
		dnsMap["nameserver"] = fallbackDNSList
		dnsMap["respect-rules"] = true
		dnsMap["use-hosts"] = true
		dnsMap["use-system-hosts"] = false
		globalNSPolicy := map[string]any{
			"*.lan":          directDNSList,
			"*.local":        directDNSList,
			"*.home":         directDNSList,
			"*.internal":     directDNSList,
			"*.home.arpa":    directDNSList,
			"*.localdomain":  directDNSList,
			"localhost":      directDNSList,
			"dns.alidns.com": directDNSList,
			"doh.pub":        directDNSList,
		}
		applyNoAAAAPolicy(globalNSPolicy)
		dnsMap["nameserver-policy"] = globalNSPolicy
	} else {
		dnsMap["enhanced-mode"] = "fake-ip"
		dnsMap["fake-ip-range"] = ResolveCoreFakeIPRange(dns.FakeIPRange, schema.EngineMihomo)
		dnsMap["fake-ip-ttl"] = 1
		dnsMap["fake-ip-filter-mode"] = "rule"
		dnsMap["fake-ip-filter"] = cleanFakeIPFilterRules

		applyDomainNSPolicy := func(nsPolicy map[string]any) {
			for _, pat := range dnsPolicy.MihomoDirectNSPolicyDomains {
				nsPolicy[pat] = directDNSList
			}
			for _, pat := range dnsPolicy.MihomoProxyNSPolicyDomains {
				nsPolicy[pat] = fallbackDNSList
			}
			if hasProxyPath {
				for _, pat := range dnsPolicy.MihomoGameProxyNSPolicyDomains {
					nsPolicy[pat] = fallbackDNSList
				}
			}
			applyNoAAAAPolicy(nsPolicy)
		}

		if hasCNDomainMRS {

			nsPolicy := map[string]any{

				"rule-set:cn_domain": directDNSList,

				"+.cn": directDNSList,

				"*.lan": directDNSList,

				"*.local": directDNSList,

				"*.home": directDNSList,

				"*.internal": directDNSList,

				"*.home.arpa": directDNSList,

				"*.localdomain": directDNSList,

				"localhost": directDNSList,
			}

			if hasProxyPath && hasCNNotDomainMRS {

				nsPolicy["rule-set:cn_not_domain_mrs"] = fallbackDNSList

			}

			if hasProxyPath && hasGFWMRS {

				nsPolicy["rule-set:gfw_mrs"] = fallbackDNSList

			}

			applyDomainNSPolicy(nsPolicy)

			dnsMap["nameserver"] = fallbackDNSList

			dnsMap["respect-rules"] = true

			dnsMap["use-hosts"] = true

			dnsMap["use-system-hosts"] = false

			dnsMap["nameserver-policy"] = nsPolicy

		} else {

			dnsMap["nameserver"] = directDNSList

			dnsMap["fallback"] = fallbackDNSList

			dnsMap["respect-rules"] = true

			dnsMap["use-hosts"] = true

			dnsMap["use-system-hosts"] = false

			dnsMap["fallback-filter"] = map[string]any{

				"geoip": hasGeoIPData,

				"geoip-code": "CN",

				"ipcidr": []string{

					"240.0.0.0/4",
				},
			}

			nsPolicy := map[string]any{}
			if hasGeoSiteData {
				nsPolicy["geosite:cn,private"] = directDNSList
				nsPolicy["geosite:cn"] = directDNSList
				nsPolicy["geosite:private"] = directDNSList
				nsPolicy["geosite:geolocation-!cn"] = fallbackDNSList
			} else {
				if hasCNDomainMRS {
					nsPolicy["rule-set:cn_domain"] = directDNSList
				} else {
					nsPolicy["+.cn"] = directDNSList
				}
				if hasCNNotDomainMRS {
					nsPolicy["rule-set:cn_not_domain_mrs"] = fallbackDNSList
				}
			}

			applyDomainNSPolicy(nsPolicy)

			dnsMap["nameserver-policy"] = nsPolicy

		}
	}

	cfg["dns"] = dnsMap

	// Static DNS bootstrap hosts mapping & DNS Rewrite rules

	hostsMap := map[string]any{
		"dns.google": []string{"8.8.8.8", "8.8.4.4"},

		"cloudflare-dns.com": []string{"1.1.1.1", "1.0.0.1"},

		"dns.alidns.com": []string{"223.5.5.5", "223.6.6.6"},

		"doh.pub": []string{"1.12.12.12", "120.53.53.53"},
	}

	if !portableActive {
		hostsMap["probe.test"] = "127.0.0.1"
		hostsMap["probe.internal"] = "127.0.0.1"
		hostsMap[CubexHealthSentinelHost] = CubexHealthSentinelIPv4
		if lanIP := ResolveCubexLocalIPv4(ir.Network.LocalLANIP); lanIP != "" {
			hostsMap[CubexLocalHostname] = lanIP
		}
	}

	if ir.DNSRewriteEnabled {

		for _, rw := range ir.DNSRewrites {

			if rw.Enabled && rw.Domain != "" && rw.Target != "" {

				hostsMap[rw.Domain] = rw.Target

			}

		}

	}

	cfg["hosts"] = hostsMap

	// Build map of disabled or exhausted subscriptions

	disabledSubIDs := make(map[string]bool)

	for _, sub := range ir.Subscriptions {

		if !sub.Enabled || (sub.TotalBytes > 0 && sub.UsedBytes >= sub.TotalBytes) {

			disabledSubIDs[sub.ID] = true

		}

	}

	// Proxies (Preserve RawConfig for VLESS Reality, AnyTLS, Hysteria 2, and TUIC)

	proxiesList := make([]map[string]any, 0, len(ir.Proxies))

	for _, p := range ir.Proxies {

		if p.SubID != "" && disabledSubIDs[p.SubID] {

			continue

		}

		ptype := strings.ToLower(p.Type)

		if ptype == "direct" || ptype == "block" || ptype == "reject" || ptype == "" {

			continue

		}

		if p.Server == "" || p.Port <= 0 || p.Name == "" {

			continue

		}

		if schema.IsInformationalOrInvalidNode(p.Name) {

			continue

		}

		if !net.IPv6 && isProxyIPv6Literal(p) {
			continue
		}

		pMap := make(map[string]any)

		for k, v := range p.RawConfig {

			pMap[k] = v

		}

		if dp := strings.TrimSpace(p.DialerProxy); dp != "" {
			pMap["dialer-proxy"] = dp
		}
		delete(pMap, "detour")

		if pMap["type"] == nil && p.Type != "" {

			pMap["type"] = p.Type

		}

		if p.UUID != "" && pMap["uuid"] == nil {

			pMap["uuid"] = p.UUID

		}

		if p.Password != "" && pMap["password"] == nil && pMap["psk"] == nil {

			pMap["password"] = p.Password

		}

		if p.Cipher != "" && pMap["cipher"] == nil {

			pMap["cipher"] = p.Cipher

		}

		if p.TLS {

			if _, ok := pMap["tls"]; !ok {

				pMap["tls"] = true

			}

			if p.SNI != "" && pMap["servername"] == nil && pMap["sni"] == nil {

				pMap["servername"] = p.SNI

			}

			pMap["skip-cert-verify"] = true // 🛡️ 强制跳过验证，免疫节点多域名证书不匹配断网

			if len(p.ALPN) > 0 && pMap["alpn"] == nil {

				pMap["alpn"] = p.ALPN

			}

		}

		if p.Network != "" && pMap["network"] == nil && pMap["transport"] == nil {

			pMap["network"] = p.Network

		}

		netNorm := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", pMap["network"])))

		if pMap["network"] == nil {

			netNorm = strings.ToLower(strings.TrimSpace(p.Network))

		}

		if netNorm == "grpc" {

			grpcOpts, ok := pMap["grpc-opts"].(map[string]any)

			if !ok {

				grpcOpts = make(map[string]any)

			}

			if p.Path != "" && grpcOpts["grpc-service-name"] == nil {

				grpcOpts["grpc-service-name"] = p.Path

			}

			if sanitized, ok := sanitizeTransportNestedOpts("grpc-opts", grpcOpts); ok {
				pMap["grpc-opts"] = sanitized
			} else {
				pMap["grpc-opts"] = grpcOpts
			}

		} else if netNorm == "ws" {

			wsOpts, ok := pMap["ws-opts"].(map[string]any)

			if !ok {

				wsOpts = make(map[string]any)

			}

			if p.Path != "" && wsOpts["path"] == nil {

				wsOpts["path"] = p.Path

			}

			if sanitized, ok := sanitizeTransportNestedOpts("ws-opts", wsOpts); ok {
				pMap["ws-opts"] = sanitized
			} else {
				pMap["ws-opts"] = wsOpts
			}

		} else if netNorm == "httpupgrade" {

			huOpts, ok := pMap["httpupgrade-opts"].(map[string]any)

			if !ok {

				huOpts = make(map[string]any)

			}

			if p.Path != "" && huOpts["path"] == nil {

				huOpts["path"] = p.Path

			}

			if sanitized, ok := sanitizeTransportNestedOpts("httpupgrade-opts", huOpts); ok {
				pMap["httpupgrade-opts"] = sanitized
			} else {
				pMap["httpupgrade-opts"] = huOpts
			}

		} else if netNorm == "xhttp" || netNorm == "splithttp" {

			pMap["network"] = "xhttp"

			xhOpts, ok := pMap["xhttp-opts"].(map[string]any)

			if !ok {

				xhOpts = make(map[string]any)

			}

			if p.Path != "" && xhOpts["path"] == nil {

				xhOpts["path"] = p.Path

			}

			if sanitized, ok := sanitizeTransportNestedOpts("xhttp-opts", xhOpts); ok {
				pMap["xhttp-opts"] = sanitized
			} else {
				pMap["xhttp-opts"] = xhOpts
			}

		}

		if p.Flow != "" && pMap["flow"] == nil {

			pMap["flow"] = p.Flow

		}

		pMap["name"] = p.Name

		pMap["server"] = p.Server

		pMap["port"] = p.Port

		pMap["udp"] = true

		ptypeLower := strings.ToLower(p.Type)

		if ptypeLower == "vless" || ptypeLower == "vmess" || ptypeLower == "trojan" || ptypeLower == "shadowsocks" || ptypeLower == "ss" {

			// Align with singbox.go: pass through tfo only when explicitly enabled in RawConfig
			// so residential ISP ONTs / legacy routers do not drop TFO SYN packets.
			if tfo, ok := p.RawConfig["tfo"].(bool); ok && tfo {
				pMap["tfo"] = true
			} else {
				delete(pMap, "tfo")
			}

		}

		// Sanitize sing-box / raw config artifacts for Mihomo

		if tlsMap, ok := pMap["tls"].(map[string]any); ok {

			pMap["tls"] = true

			if en, exists := tlsMap["enabled"].(bool); exists && !en {

				delete(pMap, "tls")

			}

			if sni, exists := tlsMap["server_name"].(string); exists && sni != "" {

				pMap["servername"] = sni

			}

			pMap["skip-cert-verify"] = true // 🛡️ 强制跳过证书验证

			if alpn, exists := tlsMap["alpn"].([]any); exists && len(alpn) > 0 {

				pMap["alpn"] = alpn

			}

			if reality, exists := tlsMap["reality"].(map[string]any); exists {

				if rEn, ok := reality["enabled"].(bool); ok && rEn {

					realityOpts := make(map[string]any)

					if pk, ok := reality["public_key"].(string); ok && pk != "" {

						realityOpts["public-key"] = pk

					}

					if sid, ok := reality["short_id"].(string); ok && sid != "" {

						realityOpts["short-id"] = sid

						if spx, ok := reality["spider_x"].(string); ok && spx != "" {
							realityOpts["spider-x"] = spx
						} else if spx, ok := reality["spider-x"].(string); ok && spx != "" {
							realityOpts["spider-x"] = spx
						}

					}

					pMap["reality-opts"] = realityOpts

				}

			}

			if utls, exists := tlsMap["utls"].(map[string]any); exists {

				if fp, ok := utls["fingerprint"].(string); ok && fp != "" {

					pMap["client-fingerprint"] = fp

				}

			}

		} else if _, ok := pMap["tls"].(bool); !ok {

			if p.TLS {

				pMap["tls"] = true

			} else {

				delete(pMap, "tls")

			}

		}

		if transport, ok := pMap["transport"].(map[string]any); ok {

			if tType, ok := transport["type"].(string); ok && tType != "" {

				tNorm := strings.ToLower(strings.TrimSpace(tType))

				if tNorm == "splithttp" {

					tNorm = "xhttp"

				}

				pMap["network"] = tNorm

				switch tNorm {

				case "ws":

					wsOpts := make(map[string]any)

					if path := UnwrapScalarString(transport["path"]); path != "" {

						wsOpts["path"] = path

					}

					if hdrs := normalizeRawStringHeaderMap(transport["headers"]); len(hdrs) > 0 {

						wsOpts["headers"] = hdrs

					}

					pMap["ws-opts"] = wsOpts

				case "grpc":

					grpcOpts := make(map[string]any)

					if sn := UnwrapScalarString(transport["service_name"]); sn != "" {

						grpcOpts["grpc-service-name"] = sn

					}

					pMap["grpc-opts"] = grpcOpts

				case "httpupgrade":

					huOpts := make(map[string]any)

					if path := UnwrapScalarString(transport["path"]); path != "" {

						huOpts["path"] = path

					}

					if host := UnwrapScalarString(transport["host"]); host != "" {

						huOpts["host"] = host

					}

					if hdrs := normalizeRawStringHeaderMap(transport["headers"]); len(hdrs) > 0 {

						huOpts["headers"] = hdrs

					}

					pMap["httpupgrade-opts"] = huOpts

				case "xhttp":

					xhOpts := make(map[string]any)

					if path := UnwrapScalarString(transport["path"]); path != "" {

						xhOpts["path"] = path

					}

					if host := UnwrapScalarString(transport["host"]); host != "" {

						xhOpts["host"] = host

					}

					if mode := UnwrapScalarString(transport["mode"]); mode != "" {

						xhOpts["mode"] = mode

					}

					if hdrs := normalizeRawStringHeaderMap(transport["headers"]); len(hdrs) > 0 {

						xhOpts["headers"] = hdrs

					}

					pMap["xhttp-opts"] = xhOpts

				}

			}

			delete(pMap, "transport")

		}

		// Clean sing-box specific outbounds keys that crash Mihomo

		delete(pMap, "tag")

		delete(pMap, "server_port")

		delete(pMap, "utls")

		delete(pMap, "security")

		// Normalize method to cipher for Mihomo

		if m, ok := pMap["method"].(string); ok && m != "" {

			if _, ok := pMap["cipher"]; !ok || pMap["cipher"] == "" {

				pMap["cipher"] = m

			}

			delete(pMap, "method")

		}

		if p.Cipher != "" {

			if _, ok := pMap["cipher"]; !ok || pMap["cipher"] == "" {

				pMap["cipher"] = p.Cipher

			}

		}

		// Normalize Type for Mihomo (Clash Meta)

		if ptype == "shadowsocks" {

			ptype = "ss"

		} else if ptype == "shadowsocksr" {

			ptype = "ssr"

		} else if ptype == "socks" || ptype == "socks5h" {

			ptype = "socks5"

		} else if ptype == "https" {

			ptype = "http"

			pMap["tls"] = true

		}

		pMap["type"] = ptype

		// Mihomo strict validation fixes

		if ptype == "vmess" {

			if p.UUID == "" {

				continue

			}

			if _, ok := pMap["cipher"]; !ok || pMap["cipher"] == "" {

				pMap["cipher"] = "auto"

			}

			if _, ok := pMap["alterId"]; !ok {

				pMap["alterId"] = 0

			}

		} else if ptype == "vless" {

			if p.UUID == "" {

				continue

			}
			delete(pMap, "alterId")
			if cStr, ok := pMap["cipher"].(string); ok {
				cTrim := strings.TrimSpace(cStr)
				if cTrim == "" || strings.EqualFold(cTrim, "auto") {
					delete(pMap, "cipher")
				}
			}

		} else if ptype == "ss" {

			cipher := ""

			if c, ok := pMap["cipher"].(string); ok && c != "" {

				cipher = strings.ToLower(c)

			} else if p.Cipher != "" {

				cipher = strings.ToLower(p.Cipher)

			}

			if !ValidSSCiphers[cipher] {

				log.Printf("[Compiler] Skipping invalid SS proxy %s: unsupported cipher %s", p.Name, cipher)

				continue

			}

			pMap["cipher"] = cipher

			pwd, _ := pMap["password"].(string)

			if pwd == "" {

				pwd = p.Password

			}

			if pwd == "" {

				log.Printf("[Compiler] Skipping SS proxy %s: missing password", p.Name)

				continue

			}

			if strings.HasPrefix(cipher, "2022-") {

				cleanPwd, ok := CleanSS2022Password(cipher, pwd)

				if !ok {

					log.Printf("[Compiler] Skipping SS-2022 proxy %s: invalid or multi-user password %s", p.Name, pwd)

					continue

				}

				pMap["password"] = cleanPwd

			} else {

				pMap["password"] = pwd

			}

		} else if ptype == "ssr" {

			if m, ok := pMap["method"].(string); ok && m != "" {

				pMap["cipher"] = m

				delete(pMap, "method")

			}

		} else if ptype == "hysteria2" || ptype == "hy2" {

			pMap["type"] = "hysteria2"
			ptype = "hysteria2"

			ports := p.Ports

			if ports == "" && p.RawConfig != nil {

				if pts, ok := p.RawConfig["ports"].(string); ok && pts != "" {

					ports = pts

				} else if mpt, ok := p.RawConfig["mport"].(string); ok && mpt != "" {

					ports = mpt

				}

			}

			if ports != "" {
				if _, mihomoPorts := SanitizePortRange(ports, "-"); mihomoPorts != "" {
					pMap["ports"] = mihomoPorts
					pMap["mport"] = mihomoPorts
					pMap["hop-interval"] = 30
				} else {
					delete(pMap, "ports")
					delete(pMap, "mport")
					delete(pMap, "hop-interval")
				}
			} else {
				delete(pMap, "ports")
				delete(pMap, "mport")
				delete(pMap, "hop-interval")
			}

			// 🛡️ 修复：若 obfs 为 map (如 sing-box 订阅解析出的 {"type":"salamander","password":"..."})，转换为 Mihomo 格式
			if obfsMap, ok := pMap["obfs"].(map[string]any); ok {
				oType, _ := obfsMap["type"].(string)
				oType = strings.TrimSpace(oType)
				if oType != "" {
					pMap["obfs"] = oType
				} else {
					delete(pMap, "obfs")
				}
				if oPwd, ok := obfsMap["password"].(string); ok && strings.TrimSpace(oPwd) != "" {
					pMap["obfs-password"] = strings.TrimSpace(oPwd)
				}
			}
			if obfsPass, ok := pMap["obfs-password"].(string); !ok || strings.TrimSpace(obfsPass) == "" {
				if altPass, ok := pMap["obfs_password"].(string); ok && strings.TrimSpace(altPass) != "" {
					pMap["obfs-password"] = strings.TrimSpace(altPass)
					delete(pMap, "obfs_password")
				}
			}
			// 🛡️ 防护：obfs 为 "none"（忽略大小写）或缺少非空 obfs-password 时移除 obfs 与 obfs-password，防止劣质订阅报错中断启动
			obfsType, _ := pMap["obfs"].(string)
			obfsType = strings.TrimSpace(obfsType)
			obfsPass, _ := pMap["obfs-password"].(string)
			obfsPass = strings.TrimSpace(obfsPass)
			if obfsType == "" || strings.EqualFold(obfsType, "none") || obfsPass == "" {
				delete(pMap, "obfs")
				delete(pMap, "obfs-password")
				delete(pMap, "obfs_password")
			} else {
				pMap["obfs"] = obfsType
				pMap["obfs-password"] = obfsPass
			}

		} else if ptype == "anytls" {

			pMap["type"] = "anytls"

			if pwd, ok := pMap["password"].(string); !ok || pwd == "" {
				pMap["password"] = p.Password
			}

			sni := p.SNI
			if sni == "" {
				if s, ok := pMap["sni"].(string); ok && s != "" {
					sni = s
				} else if s, ok := pMap["servername"].(string); ok && s != "" {
					sni = s
				}
			}
			if sni != "" {
				pMap["sni"] = sni
			}
			delete(pMap, "servername")

			if len(p.ALPN) > 0 && pMap["alpn"] == nil {
				pMap["alpn"] = p.ALPN
			}
			explicitSkipSet := false
			explicitSkipVal := false
			if p.RawConfig != nil {
				if rawVal, has := p.RawConfig["skip-cert-verify"]; has {
					if b, ok := rawVal.(bool); ok {
						explicitSkipSet = true
						explicitSkipVal = b
					}
				}
			}
			if p.SkipCertVerify {
				pMap["skip-cert-verify"] = true
			} else if explicitSkipSet {
				pMap["skip-cert-verify"] = explicitSkipVal
			}
			pMap["udp"] = true
			if _, ok := pMap["client-fingerprint"]; !ok && p.RawConfig != nil {
				if fp, ok := p.RawConfig["client-fingerprint"].(string); ok && fp != "" {
					pMap["client-fingerprint"] = fp
				}
			}

		} else if ptype == "snell" {

			pMap["type"] = "snell"

			if psk, ok := pMap["psk"].(string); !ok || psk == "" {

				if pwd, ok := pMap["password"].(string); ok && pwd != "" {

					pMap["psk"] = pwd

				} else if p.Password != "" {

					pMap["psk"] = p.Password

				}

			}

			delete(pMap, "password")

			delete(pMap, "udp_over_tcp")

			if _, ok := pMap["version"]; !ok {

				pMap["version"] = 6

			}

		} else if ptype == "socks5" || ptype == "http" {

			delete(pMap, "version")

			if u, ok := pMap["username"].(string); !ok || strings.TrimSpace(u) == "" {
				if p.RawConfig != nil {
					if ru, ok := p.RawConfig["username"].(string); ok && strings.TrimSpace(ru) != "" {
						pMap["username"] = strings.TrimSpace(ru)
					}
				}
			}

			if pwd, ok := pMap["password"].(string); !ok || pwd == "" {
				if p.Password != "" {
					pMap["password"] = p.Password
				}
			}

			if ptype == "socks5" {
				if _, ok := pMap["udp"]; !ok {
					pMap["udp"] = true
				}
			} else if p.TLS {
				pMap["tls"] = true
				if p.SNI != "" {
					pMap["sni"] = p.SNI
				}
				if p.SkipCertVerify {
					pMap["skip-cert-verify"] = true
				}
			}

		}

		// Filter out protocols that Mihomo cannot parse to avoid daemon abort

		switch ptype {

		case "ss", "ssr", "vmess", "vless", "trojan", "socks5", "http", "snell", "wireguard", "tuic", "hysteria", "hysteria2", "anytls":

			proxiesList = append(proxiesList, pMap)

		default:

			// Unsupported protocol in Mihomo - safely skip

			continue

		}

	}

	cfg["proxies"] = proxiesList

	// Build set of all known valid target names (proxies + group names)

	validTargets := make(map[string]bool)

	validTargets["DIRECT"] = true

	validTargets["REJECT"] = true

	validTargets["COMPATIBLE"] = true

	validTargets["PASS"] = true

	for _, p := range ir.Proxies {
		if p.Disabled && strings.TrimSpace(p.Name) != "" {
			disabledNodes[strings.TrimSpace(p.Name)] = true
		}
	}

	for _, p := range proxiesList {

		if name, ok := p["name"].(string); ok {

			validTargets[name] = true

		}

	}

	for _, g := range ir.Groups {

		validTargets[g.Name] = true

	}

	subNameByID := make(map[string]string, len(ir.Subscriptions))
	for _, s := range ir.Subscriptions {
		if s.ID != "" && s.Name != "" {
			subNameByID[s.ID] = s.Name
		}
	}
	proxySubByName := make(map[string]string, len(ir.Proxies))
	for _, pr := range ir.Proxies {
		if pr.Name != "" && pr.SubID != "" {
			proxySubByName[pr.Name] = pr.SubID
		}
	}
	proxyByName := make(map[string]schema.ProxyNode, len(ir.Proxies))
	for _, pr := range ir.Proxies {
		if pr.Name != "" {
			proxyByName[pr.Name] = pr
		}
	}
	mhNodeDialer := make(map[string]string)
	for _, pMap := range proxiesList {
		pName, _ := pMap["name"].(string)
		subID := proxySubByName[pName]
		pr := proxyByName[pName]
		explicitDP := strings.TrimSpace(pr.DialerProxy)
		if explicitDP != "" {
			pMap["dialer-proxy"] = explicitDP
		}
		for _, field := range []string{"dialer-proxy", "underlying-proxy"} {
			if rawRef, exists := pMap[field]; exists && rawRef != nil {
				rawStr := strings.TrimSpace(fmt.Sprintf("%v", rawRef))
				resolved, remapped, ok := ResolveDialerProxyTarget(pName, subID, rawStr, subNameByID, validTargets)
				if !ok || schema.IsReservedChainTarget(resolved) {
					delete(pMap, field)
					if rawStr != "" {
						log.Printf("⚠️ [Mihomo] 节点 [%s] 的前置链式目标 %s=%q 不存在或不可链路化，已自动剥离以防内核启动失败", pName, field, rawStr)
					}
				} else {
					if remapped {
						pMap[field] = resolved
					}
					if _, hasEdge := mhNodeDialer[pName]; !hasEdge {
						mhNodeDialer[pName] = resolved
					}
				}
			}
		}
	}

	// Proxy Groups

	groupsList := make([]map[string]any, 0, len(ir.Groups))

	for _, g := range ir.Groups {

		gType := g.Type

		if gType == "select" {

			gType = "select"

		} else if gType == "urltest" {

			gType = "url-test"

		} else if gType == "loadbalance" {

			gType = "load-balance"

		}

		proxies := make([]string, 0, len(g.Proxies))

		for _, p := range g.Proxies {

			if p != g.Name && validTargets[p] && !schema.IsInformationalOrInvalidNode(p) {

				proxies = append(proxies, p)

			}

		}

		if len(proxies) == 0 {

			// Multi-active disaster fallback: borrow healthy proxy nodes if this group's nodes were unsupported in Mihomo (e.g. AnyTLS)

			if g.Name != "🎯 国内流量" && g.Name != "Apple 服务" && g.Name != "Microsoft" {

				for _, p := range proxiesList {

					if n, ok := p["name"].(string); ok && n != "" && n != g.Name {

						proxies = append(proxies, n)

						if len(proxies) >= 10 {

							break

						}

					}

				}

			}

			if len(proxies) == 0 {

				proxies = append(proxies, "DIRECT")

			}

		}

		// Health-tiered + quality sort proxies for url-test/fallback so healthy & dedicated lines sit at index 0
		// while preserving 1-3ms LAN/cascade nodes, STANDBY nodes, and all-dead exemption.
		if gType == "url-test" || gType == "fallback" {
			schema.SortNodeNamesByHealthAndQuality(proxies, ir.Proxies)
		}

		// Guarantee 🎯 国内流量 defaults to DIRECT at index 0 unless explicitly overridden
		if g.Name == "🎯 国内流量" && (g.Now == "" || strings.EqualFold(g.Now, "DIRECT")) {
			reordered := []string{"DIRECT"}
			for _, p := range proxies {
				if !strings.EqualFold(p, "DIRECT") {
					reordered = append(reordered, p)
				}
			}
			proxies = reordered
		} else if gType != "url-test" && gType != "fallback" && g.Now != "" && validTargets[g.Now] && !schema.IsInformationalOrInvalidNode(g.Now) {
			reordered := []string{g.Now}
			for _, p := range proxies {
				if p != g.Now {
					reordered = append(reordered, p)
				}
			}
			proxies = reordered
		}

		gMap := map[string]any{

			"name": g.Name,

			"type": gType,

			"proxies": proxies,
		}

		if gType == "url-test" || gType == "fallback" || gType == "load-balance" {

			gMap["url"] = g.URL

			if gMap["url"] == nil || gMap["url"] == "" {

				gMap["url"] = "https://www.gstatic.com/generate_204"

			}

			// Health-check interval: load-balance defaults to 120s to prevent provider rate-limits; url-test/fallback default to 60s

			if gType == "load-balance" {

				if g.Interval > 0 {

					gMap["interval"] = g.Interval

				} else {

					gMap["interval"] = 120 // ⚡ 负载均衡优选 120s 巡检间隔，保护上游节点防封

				}

				strategy := g.Strategy

				if strategy == "" {

					strategy = "consistent-hashing" // ⚡ 负载均衡采用一致性哈希，故障隔离与低延迟节点分配，杜绝频繁漂移

				}

				gMap["strategy"] = strategy

			} else {

				if g.Interval > 0 {

					gMap["interval"] = g.Interval

				} else {

					gMap["interval"] = 60 // ⚡ 60秒快速巡检

				}

			}

			gMap["lazy"] = false

			// 单节点健康检测默认超时统一为 5 秒 (5000ms)，避免跨境长链路或公网轻度抖动误判

			if g.Timeout > 0 {

				gMap["timeout"] = g.Timeout

			} else {

				gMap["timeout"] = 5000

			}

			gMap["max-failed"] = 2

			gMap["expected-status"] = "204"

			if g.Tolerance > 0 {

				gMap["tolerance"] = g.Tolerance

			} else if gType == "url-test" {

				gMap["tolerance"] = 50

			}

			gMap["interrupt-exist-connections"] = false

		}

		groupsList = append(groupsList, gMap)

	}

	if !portableActive {
		probeSlotMembers := make([]string, 0, len(proxiesList)+1)
		if foreignGroup != "" && foreignGroup != "DIRECT" && foreignGroup != "REJECT" && validTargets[foreignGroup] {
			probeSlotMembers = append(probeSlotMembers, foreignGroup)
		}
		for _, p := range proxiesList {
			if name, ok := p["name"].(string); ok && name != "" && name != foreignGroup {
				probeSlotMembers = append(probeSlotMembers, name)
			}
		}
		if len(probeSlotMembers) == 0 {
			probeSlotMembers = append(probeSlotMembers, "DIRECT")
		}
		groupsList = append(groupsList, map[string]any{
			"name":    schema.ProbeSlotGroupName,
			"type":    "select",
			"proxies": probeSlotMembers,
		})
		validTargets[schema.ProbeSlotGroupName] = true
	}

	finalGlobalTarget := resolveGlobalTarget(validTargets)
	if isGlobalMode && !portableActive && !validTargets["GLOBAL"] {
		globalMembers := make([]string, 0, len(proxiesList)+4)
		seenGM := make(map[string]struct{})
		addGM := func(name string) {
			if name == "" || name == schema.ProbeSlotGroupName {
				return
			}
			if _, ok := seenGM[name]; !ok {
				seenGM[name] = struct{}{}
				globalMembers = append(globalMembers, name)
			}
		}
		addGM(finalGlobalTarget)
		addGM(foreignGroup)
		for _, g := range ir.Groups {
			if !g.Disabled && g.Name != "DIRECT" && g.Name != "REJECT" && g.Name != "🎯 国内流量" && g.Name != "🎯 全球直连" && g.Name != "🛑 广告拦截" {
				addGM(g.Name)
			}
		}
		for _, p := range proxiesList {
			if name, ok := p["name"].(string); ok {
				addGM(name)
			}
		}
		addGM("DIRECT")
		groupsList = append(groupsList, map[string]any{
			"name":    "GLOBAL",
			"type":    "select",
			"proxies": globalMembers,
		})
		validTargets["GLOBAL"] = true
	}

		cfg["proxy-groups"] = groupsList

	if len(mhNodeDialer) > 0 {
		mhGroupMembers := make(map[string][]string, len(groupsList))
		for _, gMap := range groupsList {
			gName, _ := gMap["name"].(string)
			if gName == "" {
				continue
			}
			if members, ok := gMap["proxies"].([]string); ok {
				mhGroupMembers[gName] = members
			}
		}
		if strippedCycles := BreakDialerCycles(mhNodeDialer, mhGroupMembers); len(strippedCycles) > 0 {
			for _, pMap := range proxiesList {
				pName, _ := pMap["name"].(string)
				if oldHop, bad := strippedCycles[pName]; bad {
					delete(pMap, "dialer-proxy")
					delete(pMap, "underlying-proxy")
					log.Printf("⚠️ [Mihomo] 检测到链式代理环路，已自动剥离节点 [%s] 的前置中转 %q", pName, oldHop)
				}
			}
		}
	}

	// 217heidai MRS Adaptive Rule Providers for Mihomo (Full Dual-Engine Coverage)

	ruleProviders := map[string]any{}
	addRuleProvider := func(tag, behavior, localPath string) {
		if !isMRSAvailable(localPath) {
			if !portableActive {
				log.Printf("⚠️ [Mihomo] 本地规则集 %s 缺失，已自动降级跳过引用（建议前往控制台「规则管理」同步规则库）", localPath)
			}
			return
		}
		if portableActive {
			if strings.TrimSpace(slot.RuleBaseURL) == "" {
				return
			}
			if prov, ok := newPortableMihomoRuleProvider(behavior, localPath, slot.RuleBaseURL, slot.ExportToken); ok {
				ruleProviders[tag] = prov
			}
			return
		}
		ruleProviders[tag] = newMihomoMRSProvider(behavior, localPath)
	}
	addRuleProvider("217heidai_ads", "domain", "./rules/ads_domain.mrs")
	addRuleProvider("privacy_domain", "domain", "./rules/privacy_domain.mrs")
	addRuleProvider("cn_domain", "domain", "./rules/cn_domain.mrs")
	addRuleProvider("cn_ip", "ipcidr", "./rules/cn_ip.mrs")

	domesticGroup := "DIRECT"
	if validTargets["🎯 国内流量"] {
		domesticGroup = "🎯 国内流量"
	} else if validTargets["🎯 全球直连"] {
		domesticGroup = "🎯 全球直连"
	}

	aiTargetGroup := MatchAIGroupName(func(name string) bool {
		return validTargets[name]
	})
	if aiTargetGroup == "" {
		aiTargetGroup = foreignGroup
	}

	bizMRSMappings := buildMihomoBizRuleMappings(foreignGroup, domesticGroup, aiTargetGroup)
	for _, m := range bizMRSMappings {
		if isMRSAvailable(m.filename) {
			addRuleProvider(m.tag, m.behavior, m.filename)
		}
	}

	cfg["rule-providers"] = ruleProviders

	// Rules compilation with device policies top-priority prepending

	rulesList := make([]string, 0)

	resolveValidDeviceCIDR := func(rawIP string) (string, bool) {
		ip := strings.TrimSpace(rawIP)
		if ip == "" || ip == "-" {
			return "", false
		}
		if !strings.Contains(ip, "/") {
			if parsed := stdnet.ParseIP(ip); parsed == nil {
				return "", false
			}
			if strings.Contains(ip, ":") {
				return ip + "/128", true
			}
			return ip + "/32", true
		}
		if _, _, err := stdnet.ParseCIDR(ip); err != nil {
			return "", false
		}
		return ip, true
	}

	// 0-Pre. Office / Sensitive Terminal BypassAdblock Top-Priority Rules (before ForceRejectDomains & all adblock filters)
	if !isDirectPassthrough {
		for _, dev := range ir.DevicePolicies {
			if !dev.BypassAdblock && !strings.EqualFold(strings.TrimSpace(dev.SceneTag), "office") {
				continue
			}
			if cidr, ok := resolveValidDeviceCIDR(dev.IP); ok {
				rulesList = append(rulesList, fmt.Sprintf("SRC-IP-CIDR,%s,DIRECT", cidr))
			}
		}
	}

	appendUserOverrideRules := func() {
		if ir.UserOverrides == nil {
			return
		}
		if len(ir.UserOverrides.ForceRejectDomains) > 0 {
			for _, d := range ir.UserOverrides.ForceRejectDomains {
				d = strings.TrimSpace(d)
				if d != "" {
					rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,%s,REJECT", d))
				}
			}
		}
		if len(dnsPolicy.ForceProxyDomains) > 0 {
			proxyTarget := foreignGroup
			if !hasProxyPath || proxyTarget == "" || !validTargets[proxyTarget] {
				proxyTarget = "DIRECT"
			}
			for _, d := range dnsPolicy.ForceProxyDomains {
				rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,%s,%s", d, proxyTarget))
			}
		}
		for _, d := range dnsPolicy.ForceDirectDomains {
			rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,%s,DIRECT", d))
		}
	}

	appendInfraDirect := func() {
		rulesList = append(rulesList,
			"AND,((NETWORK,UDP),(DST-PORT,123)),DIRECT",
			"DST-PORT,123,DIRECT",
			"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
			"IP-CIDR,172.16.0.0/12,DIRECT,no-resolve",
			"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
			"IP-CIDR,127.0.0.0/8,DIRECT,no-resolve",
			"IP-CIDR,169.254.0.0/16,DIRECT,no-resolve",
			"DOMAIN-SUFFIX,pool.ntp.org,DIRECT",
			"DOMAIN-SUFFIX,time.windows.com,DIRECT",
			"DOMAIN-SUFFIX,time.apple.com,DIRECT",
			"DOMAIN-SUFFIX,time.google.com,DIRECT",
			"DOMAIN-SUFFIX,ntp.aliyun.com,DIRECT",
			"DOMAIN-SUFFIX,ntp.tencent.com,DIRECT",
			"DOMAIN-SUFFIX,mikrotik.com,DIRECT",
		)
		if net.IPv6 {
			rulesList = append(rulesList,
				"IP-CIDR6,fc00::/7,DIRECT,no-resolve",
				"IP-CIDR6,fe80::/10,DIRECT,no-resolve",
				"IP-CIDR6,::1/128,DIRECT,no-resolve",
			)
		}
	}

	// 0. User Custom Overrides (non-whitelist mode keeps legacy placement; whitelist mode places them after the source-IP guard)
	if !whitelistActive {
		appendUserOverrideRules()
	}

	// 0.5 Domestic & Overseas DNS IP-CIDR routing rules (prevents bypass/timeout when respect-rules=true)
	seenDirectDNSIP := make(map[string]struct{}, 4)
	addDirectDNSIPRule := func(ip string) {
		if ip == "" {
			return
		}
		if _, dup := seenDirectDNSIP[ip]; dup {
			return
		}
		seenDirectDNSIP[ip] = struct{}{}
		rulesList = append(rulesList, fmt.Sprintf("IP-CIDR,%s/32,DIRECT,no-resolve", ip))
	}
	addDirectDNSIPRule("223.5.5.5")
	addDirectDNSIPRule("223.6.6.6")
	addDirectDNSIPRule("119.29.29.29")
	addDirectDNSIPRule("119.28.28.28")
	addDirectDNSIPRule("1.12.12.12")
	addDirectDNSIPRule("120.53.53.53")
	for _, ep := range directDNSList {
		if !isOverseasDNSEndpoint(ep) {
			addDirectDNSIPRule(extractDNSIPv4Host(ep))
		}
	}
	rulesList = append(rulesList, "DOMAIN,dns.alidns.com,DIRECT", "DOMAIN,doh.pub,DIRECT")
	proxyOverrideSet := make(map[string]struct{}, len(dnsPolicy.ForceProxyDomains))
	for _, pd := range dnsPolicy.ForceProxyDomains {
		proxyOverrideSet[pd] = struct{}{}
	}
	for _, ddns := range BuiltinDDNSDirectDomains {
		if !isCoveredByDomainSet(ddns, proxyOverrideSet) {
			rulesList = append(rulesList, fmt.Sprintf("DOMAIN,%s,DIRECT", ddns))
		}
	}

	if !portableActive && hasProxyPath && validTargets[schema.ProbeSlotGroupName] {
		// 控制面双栈环回隔离规则：仅命中本机 127.0.0.0/8 与 ::1/128 访问抽检端点的 CONNECT 流，零影响局域网客户端
		rulesList = append(rulesList,
			fmt.Sprintf("AND,((SRC-IP-CIDR,127.0.0.0/8,no-resolve),(DOMAIN,speed.cloudflare.com)),%s", schema.ProbeSlotGroupName),
			fmt.Sprintf("AND,((SRC-IP-CIDR,::1/128,no-resolve),(DOMAIN,speed.cloudflare.com)),%s", schema.ProbeSlotGroupName),
			fmt.Sprintf("AND,((SRC-IP-CIDR,127.0.0.0/8,no-resolve),(DOMAIN,cloudflare.com)),%s", schema.ProbeSlotGroupName),
			fmt.Sprintf("AND,((SRC-IP-CIDR,::1/128,no-resolve),(DOMAIN,cloudflare.com)),%s", schema.ProbeSlotGroupName),
		)
	}
	if portableActive {
		// 随身便携模式显式放行全部局域网网段，防止回到家中 Wi-Fi 时发生内网流量回流环路
		for _, lanCIDR := range portableLANBypassCIDRs() {
			rulesList = append(rulesList, fmt.Sprintf("IP-CIDR,%s,DIRECT,no-resolve", lanCIDR))
		}
		if net.IPv6 {
			rulesList = append(rulesList, "IP-CIDR6,fc00::/7,DIRECT,no-resolve", "IP-CIDR6,fe80::/10,DIRECT,no-resolve", "IP-CIDR6,::1/128,DIRECT,no-resolve")
		}
	}

	if hasProxyPath && validTargets[remoteDNSProxyGroup] {
		seenDoHIP := make(map[string]struct{}, 4)
		addDoHIPRule := func(ip string) {
			if ip == "" {
				return
			}
			if _, dup := seenDoHIP[ip]; dup {
				return
			}
			seenDoHIP[ip] = struct{}{}
			rulesList = append(rulesList, fmt.Sprintf("IP-CIDR,%s/32,%s,no-resolve", ip, remoteDNSProxyGroup))
		}
		addDoHIPRule("1.1.1.1")
		addDoHIPRule("8.8.8.8")
		for _, ep := range fallbackDNSList {
			if isOverseasDNSEndpoint(ep) {
				addDoHIPRule(extractDNSIPv4Host(ep))
			}
		}
	}

	if whitelistActive {
		appendInfraDirect()
		if whitelistEmpty {
			rulesList = append(rulesList, "MATCH,DIRECT")
			rulesList = filterMihomoRulesForActiveProviders(rulesList, ruleProviders)
			optEmpty, _ := OptimizeMihomoRules(rulesList)
			prunedEmpty := pruneUnusedMihomoRuleProviders(ruleProviders, dnsMap, optEmpty)
			if len(prunedEmpty) == 0 {
				delete(cfg, "rule-providers")
			} else {
				cfg["rule-providers"] = prunedEmpty
			}
			cfg["rules"] = optEmpty
			return yaml.Marshal(cfg)
		}
		if guardRule := BuildMihomoWhitelistGuardRule(whitelistCIDRs); guardRule != "" {
			rulesList = append(rulesList, guardRule)
		}
		appendUserOverrideRules()
	}

	if isGlobalMode {
		// 全局出站模式（保留 mode: rule 防跳过 rules）：仅豁免直连/办公设备、局域网、NTP、引导 DNS、DDNS 与代理节点自身防自环，其余全量经 globalTarget 出站
		for _, dev := range ir.DevicePolicies {
			if dev.Mode != "bypass" && !dev.BypassAdblock && !strings.EqualFold(strings.TrimSpace(dev.SceneTag), "office") && !(dev.Mode == "node" && strings.EqualFold(strings.TrimSpace(dev.BoundNode), "DIRECT")) {
				continue
			}
			if cidr, ok := resolveValidDeviceCIDR(dev.IP); ok {
				rulesList = append(rulesList, fmt.Sprintf("SRC-IP-CIDR,%s,DIRECT", cidr))
			}
		}
		if !whitelistActive {
			appendInfraDirect()
		}
		seenSelfHost := make(map[string]struct{}, len(preNodeDomains)+len(preNodeIPs))
		for _, nd := range preNodeDomains {
			if _, ok := seenSelfHost["d:"+nd]; !ok {
				seenSelfHost["d:"+nd] = struct{}{}
				rulesList = append(rulesList, fmt.Sprintf("DOMAIN,%s,DIRECT", nd))
			}
		}
		for _, nip := range preNodeIPs {
			if _, ok := seenSelfHost["i:"+nip]; !ok {
				seenSelfHost["i:"+nip] = struct{}{}
				rulesList = append(rulesList, fmt.Sprintf("IP-CIDR,%s,DIRECT,no-resolve", nip))
			}
		}
		globalMatchOut := finalGlobalTarget
		if !validTargets[globalMatchOut] {
			globalMatchOut = "DIRECT"
		}
		rulesList = append(rulesList, fmt.Sprintf("MATCH,%s", globalMatchOut))

		rulesList = filterMihomoRulesForActiveProviders(rulesList, ruleProviders)
		optimizedGlobalRules, _ := OptimizeMihomoRules(rulesList)
		prunedGlobalProviders := pruneUnusedMihomoRuleProviders(ruleProviders, dnsMap, optimizedGlobalRules)
		if len(prunedGlobalProviders) == 0 {
			delete(cfg, "rule-providers")
		} else {
			cfg["rule-providers"] = prunedGlobalProviders
		}
		cfg["rules"] = optimizedGlobalRules
		return yaml.Marshal(cfg)
	}

	// 1. Device Policies (Top Priority)
	for _, dev := range ir.DevicePolicies {
		cidr, ok := resolveValidDeviceCIDR(dev.IP)
		if !ok {
			continue
		}

		if dev.BypassAdblock || strings.EqualFold(strings.TrimSpace(dev.SceneTag), "office") || dev.Mode == "bypass" || (dev.Mode == "node" && strings.EqualFold(strings.TrimSpace(dev.BoundNode), "DIRECT")) {
			rulesList = append(rulesList, fmt.Sprintf("SRC-IP-CIDR,%s,DIRECT", cidr))
		} else if dev.Mode == "node" && strings.TrimSpace(dev.BoundNode) != "" {
			target := strings.TrimSpace(dev.BoundNode)
			if disabledNodes[target] || ((hasRealProxy || hadOrigProxies) && !validTargets[target]) || schema.IsInformationalOrInvalidNode(target) {
				if foreignGroup != "" && validTargets[foreignGroup] {
					target = foreignGroup
				} else {
					target = "DIRECT"
				}
			}
			rulesList = append(rulesList, fmt.Sprintf("SRC-IP-CIDR,%s,%s", cidr, target))
		} else if dev.Mode == "media" {
			target := foreignGroup
			if dev.BoundNode != "" && validTargets[dev.BoundNode] {
				target = dev.BoundNode
			} else if target == "" || !validTargets[target] {
				target = "DIRECT"
			}
			var extraMedia []string
			if ir.FamilyScenes != nil {
				extraMedia = ir.FamilyScenes.CustomMediaDomains
			}
			mediaKeywords, mediaSuffixes := ResolveMediaDomains(extraMedia)
			// 影音/NAS 专属模式：海报刮削/字幕/Docker/GitHub 白名单精准走加速通道
			for _, kw := range mediaKeywords {
				rulesList = append(rulesList, fmt.Sprintf("AND,((SRC-IP-CIDR,%s),(DOMAIN-KEYWORD,%s)),%s", cidr, kw, target))
			}
			for _, suf := range mediaSuffixes {
				rulesList = append(rulesList, fmt.Sprintf("AND,((SRC-IP-CIDR,%s),(DOMAIN-SUFFIX,%s)),%s", cidr, suf, target))
			}
			// 紧随其后：该设备所有其他流量（含 PT/BT 下载、P2P 保种与本地大流量传输）100% 物理直连
			rulesList = append(rulesList, fmt.Sprintf("SRC-IP-CIDR,%s,DIRECT", cidr))
		}

	}

	// 1a. Household Family Scenes (NAS/PT Guard & Gaming Low-Latency)
	if ir.FamilyScenes != nil {
		if ir.FamilyScenes.NASMediaPTGuard {
			rulesList = append(rulesList, "DST-PORT,6881-6889,DIRECT")
			for _, ptDom := range ir.FamilyScenes.CustomPTDomains {
				cleanPT := normalizeBaseDomain(ptDom)
				if cleanPT != "" && !isCoveredByDomainSet(cleanPT, proxyOverrideSet) {
					rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,%s,DIRECT", cleanPT))
				}
			}
		}
		if ir.FamilyScenes.GamingLowLatency {
			gameTarget := "DIRECT"
			if hasProxyPath && validTargets[foreignGroup] {
				gameTarget = foreignGroup
			}
			for _, gIP := range ir.FamilyScenes.GamingDeviceIPs {
				trimmed := strings.TrimSpace(gIP)
				if trimmed == "" || stdnet.ParseIP(trimmed) == nil {
					continue
				}
				gCIDR := trimmed + "/32"
				if strings.Contains(trimmed, ":") {
					gCIDR = trimmed + "/128"
				}
				rulesList = append(rulesList, fmt.Sprintf("AND,((SRC-IP-CIDR,%s),(NETWORK,UDP),(DST-PORT,3478-3479)),DIRECT", gCIDR))
			}
			for _, gs := range BuiltinGameConsoleSuffixes {
				if !isCoveredByDomainSet(gs, proxyOverrideSet) {
					rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,%s,%s", gs, gameTarget))
				}
			}
		}
	}

	// 1b. Domain Filter Whitelist (放行域名 / 优先直连放行，彻底消除误杀)

	for _, d := range ir.AdBlockWhitelist {

		d = strings.TrimSpace(d)

		if d != "" {

			rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,%s,DIRECT", d))

		}

	}

	// 1c. Top-Priority Infrastructure Direct Rules (NTP, Private LAN, RouterOS Cloud - Prevents reboot deadlock)

	rulesList = append(rulesList, "AND,((NETWORK,UDP),(DST-PORT,123)),DIRECT")

	rulesList = append(rulesList, "DST-PORT,123,DIRECT")

	// Note: Omit GEOIP,private,DIRECT as it matches 198.18.0.0/15 (Fake-IP range) and breaks proxy routing

	rulesList = append(rulesList, "IP-CIDR,10.0.0.0/8,DIRECT,no-resolve")

	rulesList = append(rulesList, "IP-CIDR,172.16.0.0/12,DIRECT,no-resolve")

	rulesList = append(rulesList, "IP-CIDR,192.168.0.0/16,DIRECT,no-resolve")

	rulesList = append(rulesList, "IP-CIDR,127.0.0.0/8,DIRECT,no-resolve")

	rulesList = append(rulesList, "IP-CIDR,169.254.0.0/16,DIRECT,no-resolve")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,pool.ntp.org,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,time.windows.com,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,time.apple.com,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,time.google.com,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,ntp.nasa.gov,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,time.nist.gov,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,time.android.com,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,time.cloudflare.com,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,time.aws.com,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,ntp.ubuntu.com,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,ntp.aliyun.com,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,ntp.tencent.com,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,cloud.mikrotik.com,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,routeros.com,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,mikrotik.com,DIRECT")

	// 2. 217heidai MRS High-Performance Interception Rules (Mihomo Adaptive)

	if ir.AdBlockEnabled && !ir.IsGroupRuleRoutingDisabled("🛑 广告拦截") {
		if _, ok := ruleProviders["217heidai_ads"]; ok {
			rulesList = append(rulesList, "RULE-SET,217heidai_ads,REJECT")
		}
		if _, ok := ruleProviders["privacy_domain"]; ok {
			rulesList = append(rulesList, "RULE-SET,privacy_domain,REJECT")
		}
	}

	// Intelligent QUIC Strategy (Smart Fallback / Full Block / Direct Pass-through)
	quicPolicy := ir.Network.QUICPolicy
	if quicPolicy == "" {
		quicPolicy = "direct"
	}

	cnQUICRule := ""
	if hasCNIPMRS {
		cnQUICRule = "AND,((NETWORK,UDP),(OR,((DST-PORT,443),(DST-PORT,8443))),(RULE-SET,cn_ip)),DIRECT"
	} else if hasGeoIPData {
		cnQUICRule = "AND,((NETWORK,UDP),(OR,((DST-PORT,443),(DST-PORT,8443))),(GEOIP,CN)),DIRECT"
	}

	if quicPolicy == "block" {
		if cnQUICRule != "" {
			rulesList = append(rulesList, cnQUICRule)
		}
		rulesList = append(rulesList, "AND,((NETWORK,UDP),(OR,((DST-PORT,443),(DST-PORT,8443)))),REJECT")
	} else if quicPolicy == "smart" {
		if cnQUICRule != "" {
			rulesList = append(rulesList, cnQUICRule)
		}
		if _, ok := ruleProviders["youtube_mrs"]; ok {
			rulesList = append(rulesList, "AND,((NETWORK,UDP),(OR,((DST-PORT,443),(DST-PORT,8443))),(RULE-SET,youtube_mrs)),REJECT")
		} else {
			rulesList = append(rulesList, "AND,((NETWORK,UDP),(OR,((DST-PORT,443),(DST-PORT,8443))),(DOMAIN-SUFFIX,googlevideo.com)),REJECT")
			rulesList = append(rulesList, "AND,((NETWORK,UDP),(OR,((DST-PORT,443),(DST-PORT,8443))),(DOMAIN-SUFFIX,youtube.com)),REJECT")
		}
		if _, ok := ruleProviders["google_mrs"]; ok {
			rulesList = append(rulesList, "AND,((NETWORK,UDP),(OR,((DST-PORT,443),(DST-PORT,8443))),(RULE-SET,google_mrs)),REJECT")
		} else {
			rulesList = append(rulesList, "AND,((NETWORK,UDP),(OR,((DST-PORT,443),(DST-PORT,8443))),(DOMAIN-SUFFIX,google.com)),REJECT")
		}
	}

	// High-Performance Dynamic MRS Business Rules (Dual-Engine Symmetrical RulePruner)

	for _, m := range bizMRSMappings {

		if _, ok := ruleProviders[m.tag]; !ok {
			continue
		}

		// Overseas global rule-sets only apply when a real proxy path is active
		if m.tag == "gfw_mrs" || m.tag == "cn_not_domain_mrs" {
			if !hasProxyPath || !validTargets[foreignGroup] {
				continue
			}
			rulesList = append(rulesList, fmt.Sprintf("RULE-SET,%s,%s", m.tag, foreignGroup))
			continue
		}

		// Domestic ecosystem MRS sets targeting foreignGroup/domesticGroup obey independent rule group toggle
		if ir.IsGroupRuleRoutingDisabled(m.outbound) {
			continue
		}

		// Domestic ecosystem MRS sets are redundant when cn_domain.mrs is active
		if hasCNDomainMRS && m.outbound == domesticGroup {
			continue
		}

		// Generic overseas MRS sets targeting foreignGroup are redundant when gfw_mrs + cn_not_domain_mrs are active
		if m.outbound == foreignGroup && (!hasProxyPath || (hasCNNotDomainMRS && hasGFWMRS)) {
			continue
		}

		if validTargets[m.outbound] {
			rulesList = append(rulesList, fmt.Sprintf("RULE-SET,%s,%s", m.tag, m.outbound))
		} else if hasProxyPath && validTargets[foreignGroup] && !(hasCNNotDomainMRS && hasGFWMRS) {
			rulesList = append(rulesList, fmt.Sprintf("RULE-SET,%s,%s", m.tag, foreignGroup))
		}

	}

	// 2a. YouTube Video Streaming High-Speed Direct Rules

	if validTargets["YouTube"] && !ir.IsGroupRuleRoutingDisabled("YouTube") {

		rulesList = append(rulesList, "DOMAIN-SUFFIX,googlevideo.com,YouTube")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,ytimg.com,YouTube")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,youtube.com,YouTube")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,youtu.be,YouTube")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,ggpht.com,YouTube")

		rulesList = append(rulesList, "DOMAIN-KEYWORD,googlevideo,YouTube")

		rulesList = append(rulesList, "DOMAIN-KEYWORD,sponsorblock,YouTube")

		rulesList = append(rulesList, "DOMAIN,youtubei.googleapis.com,YouTube")

	}

	// High-Priority Line-Speed Benchmark / Speedtest Fast-Path Rule

	// 1. Domestic Line-Speed Benchmark -> DIRECT (精准直连测试真实国内宽带)

	rulesList = append(rulesList, "DOMAIN-SUFFIX,speedtest.cn,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,speedtest5.cn,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,10010.com,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,189.cn,DIRECT")

	rulesList = append(rulesList, "DOMAIN-SUFFIX,10086.cn,DIRECT")

	rulesList = append(rulesList, "DOMAIN,speed.neu.edu.cn,DIRECT")

	rulesList = append(rulesList, "DOMAIN,test.ustc.edu.cn,DIRECT")

	// 2. Overseas Line-Speed Benchmark -> foreignGroup (精准测试真实节点落地吞吐)

	if validTargets[foreignGroup] {

		rulesList = append(rulesList, fmt.Sprintf("DOMAIN,speed.cloudflare.com,%s", foreignGroup))

		rulesList = append(rulesList, fmt.Sprintf("DOMAIN,challenges.cloudflare.com,%s", foreignGroup))

		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,fast.com,%s", foreignGroup))

		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,speedtest.net,%s", foreignGroup))

		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,ooklaserver.net,%s", foreignGroup))

		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,speedtestcustom.com,%s", foreignGroup))

		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,ookla.com,%s", foreignGroup))

	}

	// 2a-2. AI (OpenAI / Claude / Perplexity / Copilot / Grok / LLMs)
	if aiTargetGroup != "" && validTargets[aiTargetGroup] && !ir.IsGroupRuleRoutingDisabled(aiTargetGroup) {
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,openai.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,chatgpt.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,oaistatic.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,oaiusercontent.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,sora.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,claude.ai,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,claude.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,anthropic.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,claudecdn.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,claudecontent.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,perplexity.ai,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,x.ai,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,grok.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,copilot.microsoft.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,sydney.bing.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,mistral.ai,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,poe.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,midjourney.com,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,huggingface.co,%s", aiTargetGroup))
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,civitai.com,%s", aiTargetGroup))
	}

	// 2a-3. Gemini & Antigravity (Google Gemini / Antigravity / AI Studio / DeepMind)

	if validTargets["Gemini & Antigravity"] && !ir.IsGroupRuleRoutingDisabled("Gemini & Antigravity") {

		rulesList = append(rulesList, "DOMAIN,antigravity-unleash.goog,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN,antigravity.dev,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,antigravity.dev,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,antigravity.google,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,antigravity-unleash.goog,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN,generativelanguage.googleapis.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,generativelanguage.googleapis.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN,daily-cloudcode-pa.googleapis.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,daily-cloudcode-pa.googleapis.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN,cloudcode-pa.googleapis.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,cloudcode-pa.googleapis.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN,aiplatform.googleapis.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,aiplatform.googleapis.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN,alkalimakersuite-pa.clients6.google.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,alkalimakersuite-pa.clients6.google.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN,aistudio.google.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,aistudio.google.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN,makersuite.google.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,makersuite.google.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN,bard.google.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,bard.google.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN,gemini.google.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,gemini.google.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN,gemini.google,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,gemini.google,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,ai.studio,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,deepmind.google,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,deepmind.com,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,notebooklm.google,Gemini & Antigravity")

		rulesList = append(rulesList, "DOMAIN-SUFFIX,notebooklm.google.com,Gemini & Antigravity")

	}

	// 2b. High-Speed Business Service Rules (Native Domain-Suffix + MRS-first with GEOSITE fallback only when MRS absent)

	bizRules := sharedMihomoBizRules

	for _, br := range bizRules {

		if validTargets[br.group] && !ir.IsGroupRuleRoutingDisabled(br.group) {

			for _, s := range br.suffixes {

				rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,%s,%s", s, br.group))

			}

			_, hasMRS := ruleProviders[br.mrsTag]

			if br.geosite != "" && !hasMRS && !hasCNDomainMRS && hasGeoSiteData {

				rulesList = append(rulesList, fmt.Sprintf("GEOSITE,%s,%s", br.geosite, br.group))

			}

			if br.group == "Telegram" {

				if _, hasTgIP := ruleProviders["telegram_ip_mrs"]; !hasTgIP && !hasCNIPMRS && hasGeoIPData {

					rulesList = append(rulesList, "GEOIP,telegram,Telegram")

				}

			}

		}

	}

	// 2c. Domestic Direct Routing (China Domain & IP - Prioritized after business strategies)

	cnOutbound := "DIRECT"

	if validTargets["🎯 国内流量"] {

		cnOutbound = "🎯 国内流量"

	}

	if hasCNDomainMRS {
		rulesList = append(rulesList, fmt.Sprintf("RULE-SET,cn_domain,%s", cnOutbound))
	} else if hasGeoSiteData {
		rulesList = append(rulesList, fmt.Sprintf("GEOSITE,cn,%s", cnOutbound))
	} else {
		rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,cn,%s", cnOutbound))
	}

	if hasCNIPMRS {
		rulesList = append(rulesList, fmt.Sprintf("RULE-SET,cn_ip,%s", cnOutbound))
	} else if hasGeoIPData {
		rulesList = append(rulesList, fmt.Sprintf("GEOIP,CN,%s", cnOutbound))
	}

	// 3. Generic Rules

	for _, r := range ir.Rules {

		rType := strings.ToUpper(r.Type)

		target := r.Target
		skipRuleForGroupBypass := false

		for _, g := range ir.Groups {

			if g.Name == target {
				if g.Disabled {
					target = "DIRECT"
				} else if g.RuleDisabled {
					skipRuleForGroupBypass = true
				}
				break
			}

		}
		if skipRuleForGroupBypass || ir.IsGroupRuleRoutingDisabled(target) {
			continue
		}

		if !validTargets[target] {

			if strings.Contains(target, "拦截") || strings.Contains(target, "REJECT") || strings.Contains(target, "BLOCK") {

				target = "REJECT"

			} else if strings.Contains(target, "直连") || strings.Contains(target, "DIRECT") {

				target = "DIRECT"

			} else if validTargets["🌐 国外流量"] {

				target = "🌐 国外流量"

			} else if validTargets["🐟 漏网之鱼"] {

				target = "🐟 漏网之鱼"

			} else {

				target = "DIRECT"

			}

		}

		switch rType {

		case "DOMAIN":

			rulesList = append(rulesList, fmt.Sprintf("DOMAIN,%s,%s", r.Value, target))

		case "DOMAIN_SUFFIX", "DOMAIN-SUFFIX":

			rulesList = append(rulesList, fmt.Sprintf("DOMAIN-SUFFIX,%s,%s", r.Value, target))

		case "DOMAIN_KEYWORD", "DOMAIN-KEYWORD":

			rulesList = append(rulesList, fmt.Sprintf("DOMAIN-KEYWORD,%s,%s", r.Value, target))

		case "GEOSITE":

			val := strings.ToLower(NormalizeGeoRuleValue(r.Value))
			if !IsSafeGeoRuleName(val) {
				continue
			}

			if hasCNDomainMRS {

				switch val {

				case "category-ads-all":

					// AdBlock rules are strictly gated by ir.AdBlockEnabled in section 2 above.

				case "cn":

					// Already emitted by RULE-SET,cn_domain in section 2c

				case "geolocation-!cn":

					if _, ok := ruleProviders["cn_not_domain_mrs"]; ok {

						rulesList = append(rulesList, fmt.Sprintf("RULE-SET,cn_not_domain_mrs,%s", target))

					}

				default:

					matched := false
					altFile := "./rules/" + strings.ReplaceAll(val, "_", "-") + ".mrs"
					expectedFile := "./rules/" + val + ".mrs"

					for _, m := range bizMRSMappings {

						if m.filename == expectedFile || m.filename == altFile {

							if _, ok := ruleProviders[m.tag]; ok {

								rulesList = append(rulesList, fmt.Sprintf("RULE-SET,%s,%s", m.tag, target))

								matched = true

							}

							break

						}

					}

					if !matched {
						candTag := strings.ReplaceAll(val, "-", "_") + "_mrs"
						if _, ok := ruleProviders[val]; ok {
							rulesList = append(rulesList, fmt.Sprintf("RULE-SET,%s,%s", val, target))
							matched = true
						} else if _, ok := ruleProviders[candTag]; ok {
							rulesList = append(rulesList, fmt.Sprintf("RULE-SET,%s,%s", candTag, target))
							matched = true
						}
					}

					if !matched && ShouldLogCompilerStat("RuleSanitizerUnmapped", val) {
						log.Printf("[RuleSanitizer] Skipped unmapped Mihomo GEOSITE rule '%s' (no local .mrs provider)", r.Value)
					}

				}

			} else if hasGeoSiteData {

				rulesList = append(rulesList, fmt.Sprintf("GEOSITE,%s,%s", val, target))

			}

		case "GEOIP":

			val := strings.ToUpper(strings.TrimSpace(r.Value))

			if val == "PRIVATE" {

				// Explicitly omitted: GEOIP,private matches Fake-IP range 198.18.0.0/15 and private CIDRs are emitted in section 1c

			} else if val == "CN" && hasCNIPMRS {

				// Already emitted by RULE-SET,cn_ip in section 2c

			} else if val == "TELEGRAM" {

				if _, ok := ruleProviders["telegram_ip_mrs"]; ok {

					rulesList = append(rulesList, fmt.Sprintf("RULE-SET,telegram_ip_mrs,%s", target))

				} else if !hasCNIPMRS && hasGeoIPData {

					rulesList = append(rulesList, fmt.Sprintf("GEOIP,%s,%s", val, target))

				}

			} else if hasGeoIPData {

				rulesList = append(rulesList, fmt.Sprintf("GEOIP,%s,%s", val, target))

			}

		case "IP_CIDR", "IP-CIDR":

			rulesList = append(rulesList, fmt.Sprintf("IP-CIDR,%s,%s", r.Value, target))

		case "SRC_IP_CIDR", "SRC-IP-CIDR":

			rulesList = append(rulesList, fmt.Sprintf("SRC-IP-CIDR,%s,%s", r.Value, target))

		case "RULE_SET", "RULE-SET":

			rsVal := strings.ToLower(NormalizeGeoRuleValue(r.Value))
			if !IsSafeGeoRuleName(rsVal) {
				continue
			}
			candTag := strings.ReplaceAll(rsVal, "-", "_") + "_mrs"
			if _, ok := ruleProviders[rsVal]; ok {
				rulesList = append(rulesList, fmt.Sprintf("RULE-SET,%s,%s", rsVal, target))
			} else if _, ok := ruleProviders[candTag]; ok {
				rulesList = append(rulesList, fmt.Sprintf("RULE-SET,%s,%s", candTag, target))
			} else if ShouldLogCompilerStat("MihomoUnmappedRuleSet", rsVal) {
				log.Printf("[RuleSanitizer] Skipped unregistered Mihomo RULE-SET '%s'", r.Value)
			}

		case "MATCH", "FINAL":

			rulesList = append(rulesList, fmt.Sprintf("MATCH,%s", target))

		}

	}

	// Fallback MATCH if not present

	hasMatch := false

	for _, r := range rulesList {

		if strings.HasPrefix(r, "MATCH,") {

			hasMatch = true

			break

		}

	}

	if !hasMatch {

		if validTargets["🐟 漏网之鱼"] {

			rulesList = append(rulesList, "MATCH,🐟 漏网之鱼")

		} else {

			rulesList = append(rulesList, "MATCH,DIRECT")

		}

	}

	rulesList = filterMihomoRulesForActiveProviders(rulesList, ruleProviders)

	// Compact Radix Tree Optimization for Mihomo rules
	optimizedRules, stats := OptimizeMihomoRules(rulesList)
	if stats.PrunedCount > 0 && ShouldLogCompilerStat("MihomoRuleOptimizer", fmt.Sprintf("%d:%d->%d", stats.PrunedCount, stats.OriginalCount, stats.OptimizedCount)) {
		log.Printf("[RuleOptimizer] Mihomo Radix Tree pruned %d redundant rules (%.1f%% reduction, %d -> %d)",
			stats.PrunedCount, stats.CompressionPct, stats.OriginalCount, stats.OptimizedCount)
	}

	if ir.Network.QUICPolicy == "block" {
		optimizedRules, _ = InjectQUICDegradationRule(true, optimizedRules, nil)
	}

	if isDirectPassthrough {
		directRules := []string{"MATCH,DIRECT"}
		prunedProviders := pruneUnusedMihomoRuleProviders(ruleProviders, dnsMap, directRules)
		if len(prunedProviders) == 0 {
			delete(cfg, "rule-providers")
		} else {
			cfg["rule-providers"] = prunedProviders
		}
		cfg["rules"] = directRules
		return yaml.Marshal(cfg)
	}

	prunedProviders := pruneUnusedMihomoRuleProviders(ruleProviders, dnsMap, optimizedRules)
	if len(prunedProviders) == 0 {
		delete(cfg, "rule-providers")
	} else {
		cfg["rule-providers"] = prunedProviders
	}
	cfg["rules"] = optimizedRules

	return yaml.Marshal(cfg)

}

var mihomoRuleSetRefRegex = regexp.MustCompile(`RULE-SET,([A-Za-z0-9_.-]+)`)

// pruneUnusedMihomoRuleProviders prunes Mihomo rule-providers that are not referenced by any active rule or DNS policy.
func pruneUnusedMihomoRuleProviders(allProviders map[string]any, dnsMap map[string]any, rules []string) map[string]any {
	if len(allProviders) == 0 {
		return allProviders
	}
	referenced := make(map[string]struct{}, 32)
	for _, r := range rules {
		for _, m := range mihomoRuleSetRefRegex.FindAllStringSubmatch(r, -1) {
			if len(m) >= 2 && m[1] != "" {
				referenced[m[1]] = struct{}{}
			}
		}
	}
	collectDNSRuleSet := func(raw string) {
		for _, m := range mihomoRuleSetRefRegex.FindAllStringSubmatch(raw, -1) {
			if len(m) >= 2 && m[1] != "" {
				referenced[m[1]] = struct{}{}
			}
		}
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if strings.HasPrefix(part, "rule-set:") {
				tag := strings.TrimSpace(strings.TrimPrefix(part, "rule-set:"))
				if tag != "" {
					referenced[tag] = struct{}{}
				}
			}
		}
	}
	if dnsMap != nil {
		if filters, ok := dnsMap["fake-ip-filter"].([]string); ok {
			for _, f := range filters {
				collectDNSRuleSet(f)
			}
		}
		if nsPolicy, ok := dnsMap["nameserver-policy"].(map[string]any); ok {
			for k := range nsPolicy {
				collectDNSRuleSet(k)
			}
		}
	}

	pruned := make(map[string]any, len(referenced))
	for tag, val := range allProviders {
		if _, used := referenced[tag]; used {
			pruned[tag] = val
		}
	}
	if len(allProviders) > len(pruned) && ShouldLogCompilerStat("MihomoRulePruner", fmt.Sprintf("%d->%d", len(allProviders), len(pruned))) {
		log.Printf("[RulePruner] Mihomo rule-providers pruned from %d to %d active sets (saved %d unused .mrs sets from cold deserialization)",
			len(allProviders), len(pruned), len(allProviders)-len(pruned))
	}
	return pruned
}
