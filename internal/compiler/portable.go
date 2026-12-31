package compiler

import (
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

// PortableCompileOptions 定义随身同源便携配置编译参数（零污染家庭网关持久化 IR）。
type PortableCompileOptions struct {
	RuleBaseURL string // 同源规则服务基址，例如 "http://192.168.1.10:2026" 或 "https://home.example.com"
	ExportToken string // 同源规则鉴权 Token（将写入 /sub/rules/<file>?token=...）
}

// BuildMihomoPortable 编译供随身设备（手机/笔记本）导入的便携同源 Mihomo YAML 配置。
func BuildMihomoPortable(ir *schema.ConfigIR, opts PortableCompileOptions) ([]byte, error) {
	return BuildMihomoWithSlot(ir, &SlotCompileOptions{
		PortableMode: true,
		RuleBaseURL:  strings.TrimSpace(opts.RuleBaseURL),
		ExportToken:  strings.TrimSpace(opts.ExportToken),
	})
}

// BuildSingBoxPortable 编译供随身设备导入的便携同源 sing-box v1.14+ JSON 配置。
func BuildSingBoxPortable(ir *schema.ConfigIR, opts PortableCompileOptions) ([]byte, error) {
	return BuildSingBoxWithResolvConfAndSlot(ir, "", nil, "", &SlotCompileOptions{
		PortableMode: true,
		RuleBaseURL:  strings.TrimSpace(opts.RuleBaseURL),
		ExportToken:  strings.TrimSpace(opts.ExportToken),
	})
}

// IsLocalLoopbackOrPrivateHost 判断节点地址是否为本机回环、未指定或私网/链路本地地址（仅在家庭局域网内可达）。
func IsLocalLoopbackOrPrivateHost(host string) bool {
	h := strings.TrimSpace(host)
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	if idx := strings.LastIndex(h, "%"); idx > 0 {
		h = h[:idx]
	}
	if h == "" {
		return true
	}
	lh := strings.ToLower(h)
	if lh == "localhost" || strings.HasSuffix(lh, ".localhost") || strings.HasSuffix(lh, ".lan") || strings.HasSuffix(lh, ".local") || strings.HasSuffix(lh, ".internal") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
			return true
		}
		// 198.18.0.0/15 Fake-IP supernet
		if v4 := ip.To4(); v4 != nil && v4[0] == 198 && (v4[1] == 18 || v4[1] == 19) {
			return true
		}
	}
	return false
}

// CountPortableFilteredProxies 统计便携导出保留的公网可用节点数与因本机/内网级联被剔除的节点数。
func CountPortableFilteredProxies(ir *schema.ConfigIR) (usableCount int, filteredLocalCount int) {
	if ir == nil {
		return 0, 0
	}
	disabledSubs := make(map[string]bool)
	for _, s := range ir.Subscriptions {
		if !s.Enabled {
			disabledSubs[s.ID] = true
		}
	}
	for _, p := range ir.Proxies {
		pt := strings.ToLower(strings.TrimSpace(p.Type))
		if pt == "" || pt == "direct" || pt == "block" || pt == "reject" {
			continue
		}
		if p.Disabled || (p.SubID != "" && disabledSubs[p.SubID]) {
			continue
		}
		if p.Server == "" || p.Port <= 0 || p.Name == "" || schema.IsInformationalOrInvalidNode(p.Name) {
			continue
		}
		if IsLocalLoopbackOrPrivateHost(p.Server) {
			filteredLocalCount++
			continue
		}
		usableCount++
	}
	return usableCount, filteredLocalCount
}

// FilterProxiesForPortable 返回剔除本机回环与内网私网节点后的便携节点切片。
func FilterProxiesForPortable(proxies []schema.ProxyNode) ([]schema.ProxyNode, map[string]bool) {
	removed := make(map[string]bool)
	out := make([]schema.ProxyNode, 0, len(proxies))
	for _, p := range proxies {
		pt := strings.ToLower(strings.TrimSpace(p.Type))
		if pt == "" || pt == "direct" || pt == "block" || pt == "reject" {
			out = append(out, p)
			continue
		}
		if p.Disabled || IsLocalLoopbackOrPrivateHost(p.Server) {
			if p.Name != "" {
				removed[p.Name] = true
			}
			continue
		}
		out = append(out, p)
	}
	// 第二遍清理依赖已被剔除前置节点或自相环路/保留目标的链式代理引用，防止悬空 detour/dialer-proxy
	clearChainFields := func(p *schema.ProxyNode) {
		p.DialerProxy = ""
		if p.RawConfig != nil {
			delete(p.RawConfig, "dialer-proxy")
			delete(p.RawConfig, "underlying-proxy")
			delete(p.RawConfig, "detour")
		}
	}
	for i := range out {
		target := schema.ExtractProxyDialerTarget(out[i])
		if target == "" {
			continue
		}
		if removed[target] || schema.IsReservedChainTarget(target) || target == out[i].Name {
			clearChainFields(&out[i])
		}
	}
	return out, removed
}

func isPrivateOrLocalDNSEndpoint(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return true
	}
	if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
		return IsLocalLoopbackOrPrivateHost(u.Hostname())
	}
	host := s
	if h, _, err := net.SplitHostPort(s); err == nil && h != "" {
		host = h
	}
	return IsLocalLoopbackOrPrivateHost(host)
}

// prepareIRForPortable 在只读克隆的 IR 上剔除网关绑定、本机回环节点与私网 DNS 强依赖。
func prepareIRForPortable(ir *schema.ConfigIR) {
	if ir == nil {
		return
	}
	filtered, _ := FilterProxiesForPortable(ir.Proxies)
	ir.Proxies = filtered
	ir.Groups = ReconcilePolicyGroups(ir.Groups, ir.Proxies)

	// 清空家庭局域网设备策略、白名单家庭场景、本地 DNS 重写、本机运营商 ECS 子网与内网 IP 锚点
	ir.DevicePolicies = nil
	ir.FamilyScenes = nil
	ir.DNSRewrites = nil
	ir.DNSRewriteEnabled = false
	ir.DNS.ECSEnabled = false
	ir.DNS.ECSSubnet = ""
	ir.Network.LocalLANIP = ""
	ir.Network.ForwarderExemptIPs = nil
	ir.Network.RouteAllTraffic = false
	ir.Network.AllowLAN = false
	ir.Network.TunInterface = ""

	// 过滤 DirectDNS 中的内网路由器/回环地址，保证漫游到 4G/5G 时可独立解析
	cleanDirect := make([]string, 0, len(ir.DNS.DirectDNS))
	for _, ep := range ir.DNS.DirectDNS {
		if !isPrivateOrLocalDNSEndpoint(ep) {
			cleanDirect = append(cleanDirect, ep)
		}
	}
	if len(cleanDirect) == 0 {
		cleanDirect = []string{"223.5.5.5", "119.29.29.29"}
	}
	ir.DNS.DirectDNS = cleanDirect

	// 过滤 RemoteDNS / FallbackDNS 中的内网地址，确保纯公网加密解析
	cleanRemote := make([]string, 0, len(ir.DNS.RemoteDNS))
	for _, ep := range ir.DNS.RemoteDNS {
		if !isPrivateOrLocalDNSEndpoint(ep) {
			cleanRemote = append(cleanRemote, ep)
		}
	}
	if len(cleanRemote) == 0 {
		cleanRemote = []string{"https://1.1.1.1/dns-query", "https://8.8.8.8/dns-query"}
	}
	ir.DNS.RemoteDNS = cleanRemote

	cleanFallback := make([]string, 0, len(ir.DNS.FallbackDNS))
	for _, ep := range ir.DNS.FallbackDNS {
		if !isPrivateOrLocalDNSEndpoint(ep) {
			cleanFallback = append(cleanFallback, ep)
		}
	}
	if len(cleanFallback) == 0 {
		cleanFallback = []string{"https://cloudflare-dns.com/dns-query"}
	}
	ir.DNS.FallbackDNS = cleanFallback
}

func buildPortableRuleURL(ruleBaseURL, localPath, exportToken string) string {
	base := strings.TrimRight(strings.TrimSpace(ruleBaseURL), "/")
	if base == "" {
		return ""
	}
	fname := filepath.Base(localPath)
	u := base + "/sub/rules/" + url.PathEscape(fname)
	if tok := strings.TrimSpace(exportToken); tok != "" {
		u += "?token=" + url.QueryEscape(tok)
	}
	return u
}

func newPortableMihomoRuleProvider(behavior, localPath, ruleBaseURL, exportToken string) (map[string]any, bool) {
	ruleURL := buildPortableRuleURL(ruleBaseURL, localPath, exportToken)
	if ruleURL == "" {
		return nil, false
	}
	return map[string]any{
		"type":     "http",
		"behavior": behavior,
		"format":   "mrs",
		"url":      ruleURL,
		"path":     "./ruleset/" + filepath.Base(localPath),
		"interval": 86400,
	}, true
}

func newPortableSingboxRemoteSRS(tag, localPath, ruleBaseURL, exportToken string) (map[string]any, bool) {
	ruleURL := buildPortableRuleURL(ruleBaseURL, localPath, exportToken)
	if ruleURL == "" {
		return nil, false
	}
	return map[string]any{
		"tag":             tag,
		"type":            "remote",
		"format":          "binary",
		"url":             ruleURL,
		"download_detour": "direct",
		"update_interval": "24h",
	}, true
}

var portableRuleSetExtractRe = regexp.MustCompile(`RULE-SET,([A-Za-z0-9_.-]+)`)

func filterMihomoRulesForActiveProviders(rules []string, providers map[string]any) []string {
	out := make([]string, 0, len(rules))
	for _, r := range rules {
		matches := portableRuleSetExtractRe.FindAllStringSubmatch(r, -1)
		if len(matches) > 0 {
			missing := false
			for _, m := range matches {
				if len(m) >= 2 {
					if _, ok := providers[m[1]]; !ok {
						missing = true
						break
					}
				}
			}
			if missing {
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

func filterSingboxRulesForActiveSets(rules []map[string]any, activeSetTags map[string]struct{}) []map[string]any {
	out := make([]map[string]any, 0, len(rules))
	var checkRuleHasMissingSet func(r map[string]any) bool
	checkRuleHasMissingSet = func(r map[string]any) bool {
		if rsVal, has := r["rule_set"]; has {
			var tags []string
			switch v := rsVal.(type) {
			case string:
				tags = []string{v}
			case []string:
				tags = v
			case []any:
				for _, it := range v {
					if s, ok := it.(string); ok {
						tags = append(tags, s)
					}
				}
			}
			for _, t := range tags {
				if _, ok := activeSetTags[t]; !ok {
					return true
				}
			}
		}
		if subRules, ok := r["rules"].([]map[string]any); ok {
			for _, sub := range subRules {
				if checkRuleHasMissingSet(sub) {
					return true
				}
			}
		} else if subAny, ok := r["rules"].([]any); ok {
			for _, it := range subAny {
				if sub, ok := it.(map[string]any); ok {
					if checkRuleHasMissingSet(sub) {
						return true
					}
				}
			}
		}
		return false
	}
	for _, r := range rules {
		if checkRuleHasMissingSet(r) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// portableLANBypassCIDRs 返回便携配置用于绕过家庭 Wi-Fi 私有网段、防止回环的 IPv4 CIDR 列表。
func portableLANBypassCIDRs() []string {
	return []string{
		"10.0.0.0/8",
		"100.64.0.0/10",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"224.0.0.0/4",
	}
}
