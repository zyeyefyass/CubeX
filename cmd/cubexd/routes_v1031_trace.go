package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/netutil"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

const (
	traceConnectionsMaxLimit = 100
	traceClashTimeout        = 2 * time.Second
	traceLiveMatchTimeout    = 800 * time.Millisecond
	traceDNSTimeout          = 1 * time.Second
)

var (
	fakeIPv4Net = mustParseCIDR("198.18.0.0/15")
	fakeIPv6Net = mustParseCIDR("fc00::/18")
)

func mustParseCIDR(s string) *net.IPNet {
	_, n, _ := net.ParseCIDR(s)
	return n
}

func isFakeIPStr(ipStr string) bool {
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return false
	}
	if fakeIPv4Net != nil && fakeIPv4Net.Contains(ip) {
		return true
	}
	if fakeIPv6Net != nil && fakeIPv6Net.Contains(ip) {
		return true
	}
	return false
}

// normalizeAndValidateRuleTarget sanitizes a domain/URL/IP and rejects injection characters.
func normalizeAndValidateRuleTarget(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("目标域名或 IP 不能为空")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' || r == '\r' || r == '\n' ||
			r == ',' || r == ';' || r == '"' || r == '\'' || r == '`' {
			return "", fmt.Errorf("目标包含非法字符（不允许空白、换行、逗号或引号）")
		}
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" {
			return "", fmt.Errorf("无法解析 URL 中的有效域名或 IP")
		}
		s = u.Hostname()
	} else if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
	if s == "" {
		return "", fmt.Errorf("目标域名或 IP 不能为空")
	}
	if ip := net.ParseIP(s); ip != nil {
		return ip.String(), nil
	}
	if len(s) > 253 {
		return "", fmt.Errorf("域名长度超过 253 字符上限")
	}
	// Strip single wildcard prefix if provided for adblock/override compatibility check
	check := strings.TrimPrefix(strings.TrimPrefix(s, "+."), "*.")
	if check == "" || strings.Contains(check, "..") {
		return "", fmt.Errorf("域名格式不合法")
	}
	for _, lbl := range strings.Split(check, ".") {
		if len(lbl) == 0 || len(lbl) > 63 || strings.HasPrefix(lbl, "-") || strings.HasSuffix(lbl, "-") {
			return "", fmt.Errorf("域名格式不合法")
		}
		for _, ch := range lbl {
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_') {
				return "", fmt.Errorf("域名包含非法字符")
			}
		}
	}
	return s, nil
}

func domainMatchesPattern(domain, pattern string) bool {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	p := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(pattern), "."))
	if d == "" || p == "" {
		return false
	}
	if strings.HasPrefix(p, "+.") || strings.HasPrefix(p, "*.") {
		base := p[2:]
		return d == base || strings.HasSuffix(d, "."+base)
	}
	if strings.HasPrefix(p, ".") {
		base := p[1:]
		return d == base || strings.HasSuffix(d, "."+base)
	}
	if strings.Contains(p, "*") {
		parts := strings.Split(p, "*")
		pos := 0
		for i, part := range parts {
			if part == "" {
				continue
			}
			idx := strings.Index(d[pos:], part)
			if idx < 0 || (i == 0 && idx != 0) {
				return false
			}
			pos += idx + len(part)
		}
		if last := parts[len(parts)-1]; last != "" && !strings.HasSuffix(d, last) {
			return false
		}
		return true
	}
	return d == p || strings.HasSuffix(d, "."+p)
}

// extractChainEndpoints 统一解析双核 Clash API /connections 的 chains 数组：
// 实测 Mihomo v1.19.36 与 sing-box v1.14.13 均为 [leaf_node, ..., top_group]。
func extractChainEndpoints(chains []string) (leafNode, topGroup string) {
	if len(chains) == 0 {
		return "", ""
	}
	leafNode = strings.TrimSpace(chains[0])
	topGroup = strings.TrimSpace(chains[len(chains)-1])
	return leafNode, topGroup
}

type engineConnItem struct {
	ID          string   `json:"id"`
	Host        string   `json:"host"`
	DstIP       string   `json:"dst_ip"`
	DstPort     string   `json:"dst_port"`
	SrcIP       string   `json:"src_ip"`
	SrcPort     string   `json:"src_port,omitempty"`
	Network     string   `json:"network"`
	ConnType    string   `json:"conn_type,omitempty"`
	Rule        string   `json:"rule"`
	RulePayload string   `json:"rule_payload"`
	Outbound    string   `json:"outbound"`
	LeafNode    string   `json:"leaf_node"`
	TopGroup    string   `json:"top_group"`
	Chains      []string `json:"chains"`
	Upload      int64    `json:"upload"`
	Download    int64    `json:"download"`
	Start       string   `json:"start"`
	StartTime   time.Time `json:"-"`
	IsFakeIP    bool     `json:"is_fakeip"`
}

type clashConnectionsSnapshot struct {
	DownloadTotal int64
	UploadTotal   int64
	Items         []engineConnItem
}

func (s *Server) fetchClashConnectionsSnapshot(ctx context.Context, timeout time.Duration) (*clashConnectionsSnapshot, error) {
	clashPort := 9090
	clashSecret := ""
	if s.engMgr != nil {
		if ir := s.engMgr.GetIR(); ir != nil {
			if ir.Network.ClashAPIPort > 0 {
				clashPort = ir.Network.ClashAPIPort
			}
			clashSecret = ir.Network.ClashSecret
		}
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	endpoint := fmt.Sprintf("%s/connections", config.ResolveClashAPIBase(clashPort))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("构造内核连接查询失败")
	}
	if clashSecret != "" {
		req.Header.Set("Authorization", "Bearer "+clashSecret)
	}
	client := s.httpClient
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法读取当前内核活跃连接（内核可能未就绪或已超时）")
	}
	defer netutil.DrainAndCloseBody(resp)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("内核连接接口返回异常状态 HTTP %d", resp.StatusCode)
	}
	var cr struct {
		DownloadTotal int64 `json:"downloadTotal"`
		UploadTotal   int64 `json:"uploadTotal"`
		Connections   []struct {
			ID       string `json:"id"`
			Metadata struct {
				Network         string `json:"network"`
				Type            string `json:"type"`
				SourceIP        string `json:"sourceIP"`
				SourcePort      string `json:"sourcePort"`
				DestinationIP   string `json:"destinationIP"`
				DestinationPort string `json:"destinationPort"`
				Host            string `json:"host"`
			} `json:"metadata"`
			Upload      int64    `json:"upload"`
			Download    int64    `json:"download"`
			Start       string   `json:"start"`
			Chains      []string `json:"chains"`
			Rule        string   `json:"rule"`
			RulePayload string   `json:"rulePayload"`
		} `json:"connections"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&cr); err != nil {
		return nil, fmt.Errorf("解析内核活跃连接数据失败")
	}
	items := make([]engineConnItem, 0, len(cr.Connections))
	for _, c := range cr.Connections {
		leaf, top := extractChainEndpoints(c.Chains)
		var st time.Time
		if c.Start != "" {
			if parsed, pErr := time.Parse(time.RFC3339Nano, c.Start); pErr == nil {
				st = parsed
			}
		}
		items = append(items, engineConnItem{
			ID:          c.ID,
			Host:        c.Metadata.Host,
			DstIP:       c.Metadata.DestinationIP,
			DstPort:     c.Metadata.DestinationPort,
			SrcIP:       c.Metadata.SourceIP,
			SrcPort:     c.Metadata.SourcePort,
			Network:     c.Metadata.Network,
			ConnType:    c.Metadata.Type,
			Rule:        c.Rule,
			RulePayload: c.RulePayload,
			Outbound:    leaf,
			LeafNode:    leaf,
			TopGroup:    top,
			Chains:      c.Chains,
			Upload:      c.Upload,
			Download:    c.Download,
			Start:       c.Start,
			StartTime:   st,
			IsFakeIP:    isFakeIPStr(c.Metadata.DestinationIP),
		})
	}
	return &clashConnectionsSnapshot{
		DownloadTotal: cr.DownloadTotal,
		UploadTotal:   cr.UploadTotal,
		Items:         items,
	}, nil
}

func (s *Server) fetchClashConnectionsRaw(ctx context.Context, timeout time.Duration) ([]engineConnItem, error) {
	snap, err := s.fetchClashConnectionsSnapshot(ctx, timeout)
	if err != nil {
		return nil, err
	}
	return snap.Items, nil
}

func (s *Server) handleEngineConnections(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	limit := traceConnectionsMaxLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			if n < limit {
				limit = n
			}
		}
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	activeEngine := ""
	if s.engMgr != nil {
		activeEngine = string(s.engMgr.GetActiveEngine())
	}
	all, err := s.fetchClashConnectionsRaw(r.Context(), traceClashTimeout)
	if err != nil {
		sendJSON(w, map[string]any{
			"ok":            false,
			"error":         err.Error(),
			"active_engine": activeEngine,
			"connections":   []engineConnItem{},
		})
		return
	}
	filtered := make([]engineConnItem, 0, min(len(all), limit))
	for _, item := range all {
		if q != "" {
			hay := strings.ToLower(item.Host + " " + item.DstIP + " " + item.SrcIP + " " + item.Rule + " " + item.RulePayload + " " + item.Outbound)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, item)
		if len(filtered) >= limit {
			break
		}
	}
	sendJSON(w, map[string]any{
		"ok":            true,
		"active_engine": activeEngine,
		"total":         len(all),
		"count":         len(filtered),
		"connections":   filtered,
	})
}

func (s *Server) handleRulesTrace(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Target   string `json:"target"`
		SourceIP string `json:"source_ip,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": "请求 JSON 格式无效"})
		return
	}
	target, err := normalizeAndValidateRuleTarget(req.Target)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	traceSrcIP := strings.TrimSpace(req.SourceIP)
	if traceSrcIP != "" && net.ParseIP(traceSrcIP) == nil {
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": "来源设备 IP 格式无效"})
		return
	}

	var ir *schema.ConfigIR
	activeEngine := ""
	if s.engMgr != nil {
		ir = s.engMgr.GetIR()
		activeEngine = string(s.engMgr.GetActiveEngine())
	}
	isIP := net.ParseIP(target) != nil
	dnsMode := "fake-ip"
	fakeIPReason := "默认启用 Fake-IP 加速分流"
	matchSource := "core_ruleset"
	matchedRule := ""
	outbound := "由内核规则集决定"
	explanation := "未命中显式自定义覆写，将由当前内核内置规则集（.mrs/.srs）动态匹配，请结合下方实时连接核对实际出口。"
	overridePolicy := "NONE"
	adblockWhitelisted := false
	adblockEnabled := false

	if s.adblockMgr != nil {
		cfg := s.adblockMgr.GetFilterConfig()
		adblockEnabled = cfg.Enabled
		for _, d := range s.adblockMgr.GetWhitelistDomains() {
			if domainMatchesPattern(target, d) {
				adblockWhitelisted = true
				break
			}
		}
	}

	if isIP {
		dnsMode = "direct-ip"
		if isFakeIPStr(target) {
			fakeIPReason = "输入为 Fake-IP 网段地址（198.18.0.0/15 或 fc00::/18）"
		} else {
			fakeIPReason = "输入为物理 IP 地址，无需域名解析"
		}
	}

	if ir != nil {
		wlActive := compiler.IsDeviceWhitelistActive(ir)
		wlCIDRs := compiler.CollectWhitelistDeviceCIDRs(ir)
		srcBlockedByWhitelist := false
		if wlActive && !(ir.Meta.ProxyPaused || ir.Meta.ProxyMode == schema.ModeDirect) {
			if len(wlCIDRs) == 0 {
				srcBlockedByWhitelist = true
			} else if traceSrcIP != "" {
				parsedSrc := net.ParseIP(traceSrcIP)
				if parsedSrc != nil && !parsedSrc.IsLoopback() {
					allowed := false
					for _, c := range wlCIDRs {
						if _, n, pErr := net.ParseCIDR(c); pErr == nil && n.Contains(parsedSrc) {
							allowed = true
							break
						}
					}
					if !allowed {
						srcBlockedByWhitelist = true
					}
				}
			}
		}

		if ir.Meta.ProxyPaused || ir.Meta.ProxyMode == schema.ModeDirect {
			dnsMode = "real-ip"
			fakeIPReason = "当前处于直通模式，关闭 Fake-IP"
			matchSource = "mode_direct"
			matchedRule = "MODE,DIRECT"
			outbound = "DIRECT"
			explanation = "当前处于临时直通/直连模式，所有请求直接返回真实 IP 并直连出站。"
		} else if srcBlockedByWhitelist {
			matchSource = "whitelist_default_direct"
			outbound = "DIRECT"
			if len(wlCIDRs) == 0 {
				dnsMode = "real-ip"
				fakeIPReason = "白名单模式已开启但当前无已放行设备（0 台），关闭 Fake-IP"
				matchedRule = "WHITELIST,EMPTY_DIRECT"
				explanation = "白名单模式生效中：当前未放行任何设备（0 台），全部流量将全员直连保底。"
			} else {
				matchedRule = "WHITELIST,DEFAULT_DIRECT"
				explanation = "白名单模式生效中：该设备未加入代理白名单，实际流量将兜底直连（不会走下列规则集）。"
				if strings.EqualFold(activeEngine, string(schema.EngineSingbox)) {
					dnsMode = "real-ip"
					fakeIPReason = "sing-box 白名单隔离：非白名单设备直连解析真实 IP（若经 dnsmasq 共享缓存仍靠反向池不断网）"
				} else {
					dnsMode = "fake-ip"
					fakeIPReason = "Mihomo 白名单兜底：依赖反向池与 direct-nameserver 还原域名后直连出网"
				}
			}
		} else {
			var ov schema.UserOverrideRules
			if ir.UserOverrides != nil {
				ov = *ir.UserOverrides
			}
			if s.userOverrideMgr != nil {
				spec := s.userOverrideMgr.GetSpec()
				if len(ov.ForceDirectDomains) == 0 && len(spec.ForceDirectDomains) > 0 {
					ov.ForceDirectDomains = spec.ForceDirectDomains
				}
				if len(ov.ForceProxyDomains) == 0 && len(spec.ForceProxyDomains) > 0 {
					ov.ForceProxyDomains = spec.ForceProxyDomains
				}
				if len(ov.ForceRejectDomains) == 0 && len(spec.ForceRejectDomains) > 0 {
					ov.ForceRejectDomains = spec.ForceRejectDomains
				}
			}

			// Evaluate Fake-IP exemption when target is a domain
			if !isIP {
				if !ir.DNS.EnableFakeIP {
					dnsMode = "real-ip"
					fakeIPReason = "全局已关闭 Fake-IP"
				} else {
					for _, d := range ov.ForceProxyDomains {
						if domainMatchesPattern(target, d) {
							dnsMode = "fake-ip"
							fakeIPReason = "命中强制代理覆盖，优先分配 Fake-IP: " + d
							break
						}
					}
					if fakeIPReason == "默认启用 Fake-IP 加速分流" {
						for _, d := range ov.ForceDirectDomains {
							if domainMatchesPattern(target, d) {
								dnsMode = "real-ip"
								fakeIPReason = "命中强制直连覆盖: " + d
								break
							}
						}
					}
					if dnsMode == "fake-ip" && fakeIPReason == "默认启用 Fake-IP 加速分流" && ir.DNS.IsFakeIPBuiltinEnabled() {
						for _, d := range compiler.BuiltinDDNSDirectDomains {
							if domainMatchesPattern(target, d) {
								dnsMode = "real-ip"
								fakeIPReason = "命中内置 DDNS 实 IP 直连白名单: " + d
								break
							}
						}
						if dnsMode == "fake-ip" {
							for _, d := range schema.BuiltinFakeIPFilterDomains {
								if domainMatchesPattern(target, d) {
									dnsMode = "real-ip"
									fakeIPReason = "命中内置 Fake-IP 过滤白名单: " + d
									break
								}
							}
						}
					}
					if dnsMode == "fake-ip" && fakeIPReason == "默认启用 Fake-IP 加速分流" {
						for _, d := range ir.DNS.FakeIPFilter {
							if domainMatchesPattern(target, d) {
								dnsMode = "real-ip"
								fakeIPReason = "命中自定义 Fake-IP 白名单: " + d
								break
							}
						}
					}
				}
			}

			// Routing match priority (honest attribution only)
			for _, d := range ov.ForceRejectDomains {
				if domainMatchesPattern(target, d) {
					matchSource = "user_override"
					overridePolicy = "REJECT"
					matchedRule = "ForceReject:" + d
					outbound = "REJECT"
					explanation = "命中用户强制屏蔽规则，连接将被立即拒绝。"
					break
				}
			}
			if matchSource == "core_ruleset" {
				for _, d := range ov.ForceDirectDomains {
					if domainMatchesPattern(target, d) {
						matchSource = "user_override"
						overridePolicy = "DIRECT"
						matchedRule = "ForceDirect:" + d
						outbound = "DIRECT"
						explanation = "命中用户强制直连规则，流量直接经本地宽带出口发送。"
						break
					}
				}
			}
			if matchSource == "core_ruleset" {
				for _, d := range ov.ForceProxyDomains {
					if domainMatchesPattern(target, d) {
						matchSource = "user_override"
						overridePolicy = "PROXIES"
						matchedRule = "ForceProxy:" + d
						outbound = "PROXIES"
						explanation = "命中用户强制代理规则，流量固定走主代理出口组。"
						break
					}
				}
			}
			if matchSource == "core_ruleset" {
				for _, rule := range ir.Rules {
					rt := strings.ToUpper(strings.TrimSpace(rule.Type))
					if (rt == "DOMAIN" && strings.EqualFold(target, rule.Value)) ||
						(rt == "DOMAIN-SUFFIX" && domainMatchesPattern(target, rule.Value)) ||
						(rt == "DOMAIN-KEYWORD" && rule.Value != "" && strings.Contains(target, strings.ToLower(rule.Value))) {
						matchSource = "custom_rule"
						matchedRule = rt + "," + rule.Value
						outbound = rule.Target
						explanation = "命中 IR 自定义分流规则。"
						break
					}
					if isIP && (rt == "IP-CIDR" || rt == "IP-CIDR6") {
						if _, cidr, err := net.ParseCIDR(rule.Value); err == nil && cidr.Contains(net.ParseIP(target)) {
							matchSource = "custom_rule"
							matchedRule = rt + "," + rule.Value
							outbound = rule.Target
							explanation = "命中 IR 自定义 IP 段分流规则。"
							break
						}
					}
				}
			}
			if matchSource == "core_ruleset" && !isIP {
				for _, d := range compiler.BuiltinDDNSDirectDomains {
					if domainMatchesPattern(target, d) {
						matchSource = "builtin_ddns"
						matchedRule = "DDNS:" + d
						outbound = "DIRECT"
						explanation = "命中内置 DDNS 实 IP 直连规则，确保动态域名始终上报真实公网 IP。"
						break
					}
				}
			}
			if matchSource == "core_ruleset" && ir.Meta.ProxyMode == schema.ModeGlobal {
				matchSource = "mode_global"
				matchedRule = "MATCH,GLOBAL"
				outbound = ir.Meta.GlobalTarget
				if strings.TrimSpace(outbound) == "" {
					outbound = "GLOBAL"
				}
				explanation = "当前处于全局出站模式（保留内网与引导 DNS 直连），该目标默认走全局出口。"
			}
		}
	}

	// Best-effort live DNS check (1s timeout)
	resolvedIPs := []string{}
	resolvedIsFakeIP := false
	if !isIP {
		dCtx, dCancel := context.WithTimeout(r.Context(), traceDNSTimeout)
		if ips, lErr := net.DefaultResolver.LookupHost(dCtx, target); lErr == nil {
			for i, ip := range ips {
				if i >= 4 {
					break
				}
				resolvedIPs = append(resolvedIPs, ip)
				if isFakeIPStr(ip) {
					resolvedIsFakeIP = true
				}
			}
		}
		dCancel()
	} else {
		resolvedIPs = append(resolvedIPs, target)
		resolvedIsFakeIP = isFakeIPStr(target)
	}

	// Best-effort live connection match (800ms timeout)
	var liveMatch *engineConnItem
	if conns, cErr := s.fetchClashConnectionsRaw(r.Context(), traceLiveMatchTimeout); cErr == nil {
		for i := range conns {
			c := conns[i]
			if strings.EqualFold(c.Host, target) || c.DstIP == target || (c.Host != "" && domainMatchesPattern(c.Host, target)) {
				cp := c
				liveMatch = &cp
				break
			}
		}
	}

	noAAAAActive := false
	if ir != nil && !isIP {
		for _, d := range ir.DNS.NoAAAADomains {
			if domainMatchesPattern(target, d) {
				noAAAAActive = true
				fakeIPReason += " · 已屏蔽 IPv6 (AAAA)"
				break
			}
		}
	}

	sendJSON(w, map[string]any{
		"ok":                  true,
		"target":              target,
		"source_ip":           traceSrcIP,
		"is_ip":               isIP,
		"active_engine":       activeEngine,
		"dns_mode":            dnsMode,
		"no_aaaa_active":      noAAAAActive,
		"fakeip_reason":       fakeIPReason,
		"resolved_ips":        resolvedIPs,
		"resolved_is_fakeip":  resolvedIsFakeIP,
		"match_source":        matchSource,
		"matched_rule":        matchedRule,
		"outbound":            outbound,
		"explanation":         explanation,
		"override_policy":     overridePolicy,
		"adblock_enabled":     adblockEnabled,
		"adblock_whitelisted": adblockWhitelisted,
		"live_match":          liveMatch,
	})
}
