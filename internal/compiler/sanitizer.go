package compiler

import (
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

var (
	compilerStatMu       sync.Mutex
	compilerStatThrottle = make(map[string]compilerStatThrottleEntry)
)

type compilerStatThrottleEntry struct {
	sig    string
	logged time.Time
}

// ShouldLogCompilerStat 对高频编译统计日志按 {tag, signature} 进行 60s 指纹去重节流，
// 防止后台预热或异常重连期间反复打印同一摘要撑爆 OpenRC 日志文件。
func ShouldLogCompilerStat(tag, signature string) bool {
	now := time.Now()
	compilerStatMu.Lock()
	defer compilerStatMu.Unlock()

	if prev, ok := compilerStatThrottle[tag]; ok {
		if prev.sig == signature && now.Sub(prev.logged) < 60*time.Second {
			return false
		}
	}
	if len(compilerStatThrottle) >= 32 {
		for k, v := range compilerStatThrottle {
			if now.Sub(v.logged) >= 60*time.Second || len(compilerStatThrottle) >= 32 {
				delete(compilerStatThrottle, k)
				if len(compilerStatThrottle) < 32 {
					break
				}
			}
		}
	}
	compilerStatThrottle[tag] = compilerStatThrottleEntry{sig: signature, logged: now}
	return true
}

// NormalizeGeoRuleValue 剥离第三方导入或自定义规则中的 rule-set:/geosite:/geoip: 前缀，
// 防止编译器将前缀原样拼入 GEOSITE/rule_set 指令导致 Mihomo / sing-box 校验崩溃。
func NormalizeGeoRuleValue(raw string) string {
	val := strings.TrimSpace(raw)
	for {
		lower := strings.ToLower(val)
		switch {
		case strings.HasPrefix(lower, "rule-set:"):
			val = strings.TrimSpace(val[len("rule-set:"):])
		case strings.HasPrefix(lower, "ruleset:"):
			val = strings.TrimSpace(val[len("ruleset:"):])
		case strings.HasPrefix(lower, "geosite:"):
			val = strings.TrimSpace(val[len("geosite:"):])
		case strings.HasPrefix(lower, "geoip:"):
			val = strings.TrimSpace(val[len("geoip:"):])
		default:
			return val
		}
	}
}

// IsSafeGeoRuleName 校验规范化后的规则集名是否安全（不含冒号、空白、路径斜杠或控制字符）。
func IsSafeGeoRuleName(val string) bool {
	if val == "" {
		return false
	}
	return !strings.ContainsAny(val, ": \t\r\n/\\")
}

// SanitizeIR runs a fault-tolerant sandbox cleaning pipeline over the IR.
// It detects, cleans, and discards any illegal, corrupt, or broken third-party rules and proxy entries,
// logging clear warnings and guaranteeing that dirty subscription data will never block or crash
// dual-engine (Mihomo × sing-box) compilation.
func SanitizeIR(ir *schema.ConfigIR) {
	if ir == nil {
		return
	}

	// 1. Sanitize Rules
	cleanRules := make([]schema.Rule, 0, len(ir.Rules))
	for _, r := range ir.Rules {
		trimmedVal := strings.TrimSpace(r.Value)
		if trimmedVal == "" {
			log.Printf("[RuleSanitizer] Dropped empty rule for target: %s", r.Target)
			continue
		}

		rType := strings.ToLower(strings.TrimSpace(r.Type))
		isValid := true

		switch rType {
		case "ip_cidr", "ip-cidr", "src_ip_cidr", "src-ip-cidr":
			// Must be valid CIDR notation or valid single IP
			if !strings.Contains(trimmedVal, "/") {
				if net.ParseIP(trimmedVal) == nil {
					log.Printf("[RuleSanitizer] Dropped malformed IP/CIDR rule: %s (type=%s)", trimmedVal, rType)
					isValid = false
				}
			} else {
				if _, _, err := net.ParseCIDR(trimmedVal); err != nil {
					log.Printf("[RuleSanitizer] Dropped invalid CIDR rule: %s (err=%v)", trimmedVal, err)
					isValid = false
				}
			}

		case "port", "src_port", "src-port":
			if strings.Contains(trimmedVal, "-") || strings.Contains(trimmedVal, ":") {
				// Port range
				parts := strings.FieldsFunc(trimmedVal, func(c rune) bool { return c == '-' || c == ':' })
				if len(parts) != 2 {
					log.Printf("[RuleSanitizer] Dropped invalid port range: %s", trimmedVal)
					isValid = false
				} else {
					p1, e1 := strconv.Atoi(strings.TrimSpace(parts[0]))
					p2, e2 := strconv.Atoi(strings.TrimSpace(parts[1]))
					if e1 != nil || e2 != nil || p1 <= 0 || p2 <= 0 || p1 > 65535 || p2 > 65535 || p1 > p2 {
						log.Printf("[RuleSanitizer] Dropped out-of-range port range: %s", trimmedVal)
						isValid = false
					}
				}
			} else {
				p, err := strconv.Atoi(trimmedVal)
				if err != nil || p <= 0 || p > 65535 {
					log.Printf("[RuleSanitizer] Dropped invalid port number: %s", trimmedVal)
					isValid = false
				}
			}

		case "domain", "domain_suffix", "domain-suffix", "domain_keyword", "domain-keyword":
			// Domain must not contain whitespace, unprintable characters, or invalid symbols
			if strings.ContainsAny(trimmedVal, " \t\r\n/\\@!#$%^&*()=+~`\"'<>?") {
				log.Printf("[RuleSanitizer] Dropped invalid domain syntax: %s", trimmedVal)
				isValid = false
			}
		case "geosite", "geoip", "rule_set", "rule-set":
			trimmedVal = NormalizeGeoRuleValue(trimmedVal)
			if !IsSafeGeoRuleName(trimmedVal) {
				log.Printf("[RuleSanitizer] Dropped malformed geo/rule-set rule: %s (type=%s)", r.Value, rType)
				isValid = false
			}
		}

		if isValid {
			r.Value = trimmedVal
			cleanRules = append(cleanRules, r)
		}
	}
	ir.Rules = cleanRules

	// 2. Sanitize Proxies
	ir.Proxies = sanitizeAndDeduplicateNodesWithIR(ir.Proxies, ir)
	if !ir.Network.IPv6 {
		ir.Proxies = FilterIPv6LiteralNodes(ir.Proxies)
	}

	// 2b. Auto-extract AI compliant nodes and inject/update "AI 专线" group
	var validProxyNames []string
	for _, p := range ir.Proxies {
		if p.Name != "" && !schema.IsInformationalOrInvalidNode(p.Name) {
			validProxyNames = append(validProxyNames, p.Name)
		}
	}
	ir.Groups = UpsertAICompliantGroup(ir.Groups, validProxyNames)

	// 3. Reconcile Policy Groups (Clean dangling references & guard against empty outbounds)
	ir.Groups = ReconcilePolicyGroups(ir.Groups, ir.Proxies)

	// 4. Sanitize DNS (Anti-Recursive DNS Deadlock Guard)
	SanitizeDNS(&ir.DNS)
}

// collectPreSanitizeDeviceTargetState captures original proxy presence and disabled node names
// before SanitizeIR strips disabled/filtered nodes, so DevicePolicy.BoundNode cannot dangle.
func collectPreSanitizeDeviceTargetState(ir *schema.ConfigIR) (bool, map[string]bool) {
	disabled := make(map[string]bool)
	if ir == nil {
		return false, disabled
	}
	hadOrig := false
	for _, p := range ir.Proxies {
		name := strings.TrimSpace(p.Name)
		if p.Disabled {
			hadOrig = true
			if name != "" {
				disabled[name] = true
				if strings.HasPrefix(name, "[") {
					if idx := strings.Index(name, "] "); idx > 0 && idx+2 < len(name) {
						disabled[strings.TrimSpace(name[idx+2:])] = true
					}
				}
			}
			continue
		}
		if strings.TrimSpace(p.Server) != "" || p.Port > 0 {
			hadOrig = true
		}
	}
	return hadOrig, disabled
}

// ReconcilePolicyGroups 联动清洗所有策略组中的节点引用：
// 1. 移除已被 SanitizeAndDeduplicateNodes 剔除的脏节点/伪节点名称悬空引用
// 2. 剔除单个策略组内部的重复节点引用
// 3. 若某策略组清洗后无任何有效节点，自动注入 "DIRECT" 兜底，严防 sing-box / Mihomo 启动崩溃
func ReconcilePolicyGroups(groups []schema.StrategyGroup, validNodes []schema.ProxyNode) []schema.StrategyGroup {
	validSet := make(map[string]struct{}, len(validNodes)+len(groups)+6)
	for _, n := range validNodes {
		validSet[n.Name] = struct{}{}
	}
	// 允许策略组互相嵌套引用及内置关键字
	for _, g := range groups {
		validSet[g.Name] = struct{}{}
	}
	for _, builtin := range []string{"DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE"} {
		validSet[builtin] = struct{}{}
	}

	cleanedGroups := make([]schema.StrategyGroup, 0, len(groups))
	for _, g := range groups {
		seenInGroup := make(map[string]struct{}, len(g.Proxies))
		kept := make([]string, 0, len(g.Proxies))

		for _, member := range g.Proxies {
			if _, ok := validSet[member]; !ok {
				continue // 剔除已被净化的脏节点悬空引用
			}
			if _, dup := seenInGroup[member]; dup {
				continue
			}
			seenInGroup[member] = struct{}{}
			kept = append(kept, member)
		}

		// 空池防崩兜底：若该组所有节点均被净化剔除，强制挂入 DIRECT 保证内核 100% 能启动
		if len(kept) == 0 {
			kept = []string{"DIRECT"}
		}
		g.Proxies = kept

		// 如果当前选中的 Now 节点已被剔除，自愈回退到第一个有效节点
		if g.Now != "" {
			if _, ok := validSet[g.Now]; !ok {
				g.Now = kept[0]
			}
		}

		cleanedGroups = append(cleanedGroups, g)
	}

	return cleanedGroups
}

// IsIPv6LiteralHost reports whether host is a pure IPv6 literal address
// (ignoring optional brackets and zone IDs, and excluding IPv4-mapped IPv6).
func IsIPv6LiteralHost(host string) bool {
	h := strings.TrimSpace(host)
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	if idx := strings.IndexByte(h, '%'); idx != -1 {
		h = h[:idx]
	}
	if h == "" {
		return false
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.To4() == nil
}

func isProxyIPv6Literal(p schema.ProxyNode) bool {
	if IsIPv6LiteralHost(p.Server) {
		return true
	}
	if p.RawConfig != nil {
		if rawSrv, ok := p.RawConfig["server"].(string); ok && IsIPv6LiteralHost(rawSrv) {
			return true
		}
	}
	return false
}

// FilterIPv6LiteralNodes drops proxy nodes whose server address is a pure IPv6 literal
// when IPv6 is disabled, preventing "ip version error" dial loops.
func FilterIPv6LiteralNodes(nodes []schema.ProxyNode) []schema.ProxyNode {
	filtered := make([]schema.ProxyNode, 0, len(nodes))
	dropped := 0
	for _, p := range nodes {
		if isProxyIPv6Literal(p) {
			dropped++
			continue
		}
		filtered = append(filtered, p)
	}
	if dropped > 0 && ShouldLogCompilerStat("IPv6Guard", strconv.Itoa(dropped)) {
		log.Printf("[IPv6Guard] IPv6 disabled: filtered %d pure IPv6 literal proxy node(s)", dropped)
	}
	return filtered
}

// SanitizeAndDeduplicateNodes filters out airport pseudo-nodes (remaining traffic, expiration, website URLs),
// drops invalid servers, and deduplicates node names.
func SanitizeAndDeduplicateNodes(nodes []schema.ProxyNode) []schema.ProxyNode {
	return sanitizeAndDeduplicateNodesWithIR(nodes, nil)
}

func isAllowedLocalCustomUpstream(p schema.ProxyNode, ir *schema.ConfigIR) bool {
	if p.SubID != "custom" {
		return false
	}
	ptype := strings.ToLower(strings.TrimSpace(p.Type))
	switch ptype {
	case "socks", "socks5", "socks5h", "http", "https":
	default:
		return false
	}
	if ir != nil {
		if p.Port == ir.Network.MixedPort || p.Port == ir.Network.TProxyPort ||
			p.Port == ir.Network.RedirPort || p.Port == ir.Network.DNSPort ||
			p.Port == ir.Network.ClashAPIPort {
			return false
		}
	}
	return true
}

func sanitizeAndDeduplicateNodesWithIR(nodes []schema.ProxyNode, ir *schema.ConfigIR) []schema.ProxyNode {
	cleanProxies := make([]schema.ProxyNode, 0, len(nodes))
	nameSet := make(map[string]bool)

	for _, p := range nodes {
		if p.Disabled {
			continue
		}
		p.Name = strings.TrimSpace(p.Name)
		p.Server = strings.TrimSpace(p.Server)

		// 1. Filter out informational or invalid notices (e.g. 剩余流量, 到期时间, 官网)
		if schema.IsInformationalOrInvalidNode(p.Name) {
			log.Printf("[NodeSanitizer] Dropped pseudo/notice node: %q", p.Name)
			continue
		}

		// 🛡️ Guard against stringified array in Server (e.g. "[1.2.3.4 5.6.7.8]")
		if strings.HasPrefix(p.Server, "[") && strings.HasSuffix(p.Server, "]") {
			// Check if it's a valid IPv6 literal like "[2001:db8::1]"
			rawHost := strings.Trim(p.Server, "[]")
			if net.ParseIP(rawHost) == nil {
				// Not a valid IPv6, it's a stringified slice from bad subscription!
				fields := strings.Fields(rawHost)
				if len(fields) > 0 {
					p.Server = strings.TrimSpace(fields[0])
					log.Printf("[ProxySanitizer] Recovered array-polluted server host for %q -> %s", p.Name, p.Server)
				}
			}
		}

		// Sanitize RawConfig if present
		if len(p.RawConfig) > 0 {
			p.RawConfig = SanitizeNodeRawConfig(p.RawConfig)
		}

		if p.Name == "" || p.Server == "" || p.Port <= 0 || p.Port > 65535 {
			log.Printf("[ProxySanitizer] Dropped invalid proxy (name=%q, server=%q, port=%d)", p.Name, p.Server, p.Port)
			continue
		}

		// Server must not contain invalid URI characters or spaces
		if strings.ContainsAny(p.Server, " \t\r\n/\\") {
			log.Printf("[ProxySanitizer] Dropped proxy with malformed server host: %q (%s)", p.Name, p.Server)
			continue
		}

		// Loopback or dummy servers disguised as proxies (exempt explicit custom local SOCKS5/HTTP upstream on non-self ports)
		if p.Server == "0.0.0.0" || ((p.Server == "127.0.0.1" || strings.ToLower(p.Server) == "localhost") && !isAllowedLocalCustomUpstream(p, ir)) {
			log.Printf("[ProxySanitizer] Dropped loopback dummy server: %q (%s)", p.Name, p.Server)
			continue
		}

		// Prevent duplicate proxy names which break sing-box outbounds tag uniqueness
		originalName := p.Name
		counter := 1
		for nameSet[p.Name] {
			counter++
			p.Name = originalName + " " + strconv.Itoa(counter)
		}
		nameSet[p.Name] = true

		cleanProxies = append(cleanProxies, p)
	}
	return cleanProxies
}

// UnwrapScalarString extracts a trimmed scalar string from string, []string, []any, or scalar primitives.
// Maps are ignored so Go map formatting never leaks into engine configs.
func UnwrapScalarString(v any) string {
	switch val := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(val)
	case []string:
		for _, item := range val {
			if s := strings.TrimSpace(item); s != "" {
				return s
			}
		}
		return ""
	case []any:
		for _, item := range val {
			if s := UnwrapScalarString(item); s != "" {
				return s
			}
		}
		return ""
	case map[string]any, map[string]string, map[any]any:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", val))
	}
}

// NormalizeStringSlice preserves slice semantics for fields that genuinely accept []string (e.g. h2-opts.host, http-opts.path).
func NormalizeStringSlice(v any) []string {
	switch val := v.(type) {
	case nil:
		return nil
	case []string:
		out := make([]string, 0, len(val))
		for _, item := range val {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(val))
		for _, item := range val {
			if s := UnwrapScalarString(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		if s := UnwrapScalarString(v); s != "" {
			return []string{s}
		}
		return nil
	}
}

func toStringKeyMap(v any) (map[string]any, bool) {
	switch m := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(m))
		for k, val := range m {
			out[k] = val
		}
		return out, true
	case map[string]string:
		out := make(map[string]any, len(m))
		for k, val := range m {
			out[k] = val
		}
		return out, true
	case map[any]any:
		out := make(map[string]any, len(m))
		for k, val := range m {
			if ks := strings.TrimSpace(fmt.Sprintf("%v", k)); ks != "" {
				out[ks] = val
			}
		}
		return out, true
	default:
		return nil, false
	}
}

// NormalizeStringHeaderMap flattens header values (including scalar slices like ["example.com"])
// into clean strings and deduplicates case-variant Host keys to canonical "Host".
func NormalizeStringHeaderMap(rawHeaders any) map[string]string {
	src, ok := toStringKeyMap(rawHeaders)
	if !ok || len(src) == 0 {
		return nil
	}
	out := make(map[string]string, len(src))
	exactHostVal := ""
	foldHostVal := ""
	for k, v := range src {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		val := UnwrapScalarString(v)
		if val == "" {
			continue
		}
		if strings.EqualFold(key, "Host") {
			if key == "Host" {
				exactHostVal = val
			} else if foldHostVal == "" {
				foldHostVal = val
			}
			continue
		}
		out[key] = val
	}
	if exactHostVal != "" {
		out["Host"] = exactHostVal
	} else if foldHostVal != "" {
		out["Host"] = foldHostVal
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeRawStringHeaderMap(rawHeaders any) map[string]any {
	norm := NormalizeStringHeaderMap(rawHeaders)
	if len(norm) == 0 {
		return nil
	}
	out := make(map[string]any, len(norm))
	for k, v := range norm {
		out[k] = v
	}
	return out
}

func normalizeHTTPHeaderSliceMap(rawHeaders any) map[string]any {
	src, ok := toStringKeyMap(rawHeaders)
	if !ok || len(src) == 0 {
		return nil
	}
	out := make(map[string]any, len(src))
	var exactHost, foldHost []string
	for k, v := range src {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		vals := NormalizeStringSlice(v)
		if len(vals) == 0 {
			continue
		}
		if strings.EqualFold(key, "Host") {
			if key == "Host" {
				exactHost = vals
			} else if len(foldHost) == 0 {
				foldHost = vals
			}
			continue
		}
		out[key] = vals
	}
	if len(exactHost) > 0 {
		out["Host"] = exactHost
	} else if len(foldHost) > 0 {
		out["Host"] = foldHost
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeScalarFieldsInMap(m map[string]any, keys ...string) {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			if s := UnwrapScalarString(v); s != "" {
				m[k] = s
			} else {
				delete(m, k)
			}
		}
	}
}

func sanitizeTransportNestedOpts(sectionKey string, rawVal any) (any, bool) {
	m, ok := toStringKeyMap(rawVal)
	if !ok {
		return nil, false
	}
	switch sectionKey {
	case "ws-opts", "httpupgrade-opts", "xhttp-opts", "transport":
		sanitizeScalarFieldsInMap(m, "path", "host", "service-name", "service_name", "grpc-service-name", "mode", "early-data-header-name", "type", "sni", "server_name")
		if hdrRaw, exists := m["headers"]; exists {
			if norm := normalizeRawStringHeaderMap(hdrRaw); len(norm) > 0 {
				m["headers"] = norm
			} else {
				delete(m, "headers")
			}
		}
	case "grpc-opts":
		sanitizeScalarFieldsInMap(m, "grpc-service-name", "service-name", "service_name")
	case "reality-opts":
		sanitizeScalarFieldsInMap(m, "public-key", "public_key", "short-id", "short_id", "spider-x", "spider_x")
	case "h2-opts":
		sanitizeScalarFieldsInMap(m, "path")
		if hostRaw, exists := m["host"]; exists {
			if hosts := NormalizeStringSlice(hostRaw); len(hosts) > 0 {
				m["host"] = hosts
			} else {
				delete(m, "host")
			}
		}
	case "http-opts":
		sanitizeScalarFieldsInMap(m, "method")
		if pathRaw, exists := m["path"]; exists {
			if paths := NormalizeStringSlice(pathRaw); len(paths) > 0 {
				m["path"] = paths
			} else {
				delete(m, "path")
			}
		}
		if hdrRaw, exists := m["headers"]; exists {
			if norm := normalizeHTTPHeaderSliceMap(hdrRaw); len(norm) > 0 {
				m["headers"] = norm
			} else {
				delete(m, "headers")
			}
		}
	}
	return m, true
}

// SanitizeNodeRawConfig cleans and normalizes raw map keys from third-party airport subscriptions,
// strictly guaranteeing that scalar fields (server, port, password, uuid, type) and nested transport headers are never arrays.
func SanitizeNodeRawConfig(raw map[string]any) map[string]any {
	cleaned := make(map[string]any, len(raw))
	for k, v := range raw {
		if v == nil {
			continue
		}
		// String scalar fields: if slice, unwrap first element
		switch k {
		case "server", "name", "tag", "type", "password", "uuid", "cipher", "method", "network", "flow", "sni", "servername":
			if s := UnwrapScalarString(v); s != "" {
				cleaned[k] = s
			}
		case "ws-opts", "httpupgrade-opts", "xhttp-opts", "grpc-opts", "reality-opts", "h2-opts", "http-opts", "transport":
			if sanitized, ok := sanitizeTransportNestedOpts(k, v); ok {
				cleaned[k] = sanitized
			}
		case "port", "server_port":
			switch val := v.(type) {
			case int:
				cleaned[k] = val
			case float64:
				cleaned[k] = int(val)
			case string:
				if p, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
					cleaned[k] = p
				}
			case []any:
				if len(val) > 0 && val[0] != nil {
					if p, err := strconv.Atoi(fmt.Sprintf("%v", val[0])); err == nil {
						cleaned[k] = p
					}
				}
			case []int:
				if len(val) > 0 {
					cleaned[k] = val[0]
				}
			default:
				cleaned[k] = v
			}
		default:
			cleaned[k] = v
		}
	}
	return cleaned
}

// IsLoopbackOrDeadlockDNS checks whether a DNS address is a loopback, unspecified,
// systemd-resolved, or recursive deadlock address that could cause engine query deadlocks.
func IsLoopbackOrDeadlockDNS(addr string) bool {
	raw := strings.TrimSpace(addr)
	if raw == "" {
		return true
	}
	// Strip protocol prefixes like udp://, tcp://, tls://, https://, quic://, h3://
	if idx := strings.Index(raw, "://"); idx != -1 {
		raw = raw[idx+3:]
	}
	// Strip path component for DoH/DoQ (e.g. 1.1.1.1/dns-query)
	if idx := strings.Index(raw, "/"); idx != -1 {
		raw = raw[:idx]
	}
	// Strip port if present
	host := raw
	if h, _, err := net.SplitHostPort(raw); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))

	if host == "localhost" || host == "localhost.localdomain" || host == "0.0.0.0" || host == "::" {
		return true
	}

	ip := net.ParseIP(host)
	if ip != nil {
		if ip.IsLoopback() || ip.IsUnspecified() {
			return true
		}
		// Check for 127.0.0.0/8
		if ip4 := ip.To4(); ip4 != nil {
			if ip4[0] == 127 || ip4[0] == 0 {
				return true
			}
		}
	}
	return false
}

// ResolveDialerProxyTarget resolves dialer-proxy / underlying-proxy / detour references safely.
// If rawTarget matches an entry in validTargets directly, it is kept.
// Otherwise if the node belongs to a subscription, it attempts to remap "[<SubName>] <rawTarget>".
// Self-references and dangling targets return ok=false so callers can strip them and avoid core boot aborts.
func ResolveDialerProxyTarget(nodeName, subID, rawTarget string, subNameByID map[string]string, validTargets map[string]bool) (resolved string, remapped bool, ok bool) {
	t := strings.TrimSpace(rawTarget)
	if t == "" || t == nodeName || schema.IsReservedChainTarget(t) {
		return "", t != "", false
	}
	if validTargets[t] {
		return t, false, true
	}
	if subID != "" {
		if subName := strings.TrimSpace(subNameByID[subID]); subName != "" {
			prefixed := fmt.Sprintf("[%s] %s", subName, t)
			if prefixed != nodeName && validTargets[prefixed] {
				return prefixed, true, true
			}
		}
	}
	return "", true, false
}

// BreakDialerCycles scans the compiled outbound graph (node -> dialer target + group -> members)
// and deterministically strips any DialerProxy/detour edge that creates a direct or cross-group cycle.
func BreakDialerCycles(nodeDialer map[string]string, groupMembers map[string][]string) map[string]string {
	stripped := make(map[string]string)
	if len(nodeDialer) == 0 {
		return stripped
	}

	for {
		color := make(map[string]int, len(nodeDialer)+len(groupMembers))
		stack := make([]string, 0, 16)
		brokeOne := false

		var dfs func(u string) bool
		dfs = func(u string) bool {
			color[u] = 1
			stack = append(stack, u)
			var nexts []string
			if t := nodeDialer[u]; t != "" {
				nexts = []string{t}
			} else if members, ok := groupMembers[u]; ok {
				nexts = members
			}
			for _, v := range nexts {
				if schema.IsReservedChainTarget(v) {
					continue
				}
				if color[v] == 1 {
					// Find a node in the cycle slice (stack[idx:]) that owns a DialerProxy edge and strip it.
					startIdx := 0
					for idx, item := range stack {
						if item == v {
							startIdx = idx
							break
						}
					}
					offender := ""
					for idx := len(stack) - 1; idx >= startIdx; idx-- {
						if _, hasEdge := nodeDialer[stack[idx]]; hasEdge {
							offender = stack[idx]
							break
						}
					}
					if offender != "" {
						stripped[offender] = nodeDialer[offender]
						delete(nodeDialer, offender)
						brokeOne = true
						return true
					}
				} else if color[v] == 0 {
					if dfs(v) {
						return true
					}
				}
			}
			stack = stack[:len(stack)-1]
			color[u] = 2
			return false
		}

		for nodeName := range nodeDialer {
			if color[nodeName] == 0 && dfs(nodeName) {
				break
			}
		}
		if !brokeOne {
			break
		}
	}
	return stripped
}

// SanitizePortRange validates and normalizes Hysteria2 / multi-port hopping specs (e.g. "20000-40000,443"),
// strictly enforcing 1 <= start <= end <= 65535 per segment to defend Mihomo v1.19.36+ range.go against strconv.ErrRange aborts.
// Returns sanitized segments formatted with sep ("-" for Mihomo, ":" for sing-box) and their comma-joined string.
func SanitizePortRange(raw, sep string) ([]string, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, ""
	}
	if sep != "-" && sep != ":" {
		sep = "-"
	}

	parts := strings.Split(trimmed, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	appendSeg := func(seg string) {
		if seg == "" {
			return
		}
		if _, dup := seen[seg]; dup {
			return
		}
		seen[seg] = struct{}{}
		out = append(out, seg)
	}

	for _, part := range parts {
		item := strings.TrimSpace(part)
		if item == "" {
			continue
		}
		norm := strings.ReplaceAll(item, ":", "-")
		if strings.Contains(norm, "-") {
			bounds := strings.Split(norm, "-")
			if len(bounds) != 2 {
				continue
			}
			startPort, err1 := strconv.Atoi(strings.TrimSpace(bounds[0]))
			endPort, err2 := strconv.Atoi(strings.TrimSpace(bounds[1]))
			if err1 != nil || err2 != nil {
				continue
			}
			if startPort < 1 || endPort > 65535 || startPort > endPort {
				continue
			}
			if startPort == endPort {
				if sep == ":" {
					appendSeg(fmt.Sprintf("%d:%d", startPort, endPort))
				} else {
					appendSeg(strconv.Itoa(startPort))
				}
			} else {
				appendSeg(fmt.Sprintf("%d%s%d", startPort, sep, endPort))
			}
			continue
		}
		singlePort, err := strconv.Atoi(item)
		if err != nil || singlePort < 1 || singlePort > 65535 {
			continue
		}
		if sep == ":" {
			appendSeg(fmt.Sprintf("%d:%d", singlePort, singlePort))
		} else {
			appendSeg(strconv.Itoa(singlePort))
		}
	}

	if len(out) == 0 {
		return nil, ""
	}
	return out, strings.Join(out, ",")
}

// SanitizeDNS scrubs loopback, unspecified, and deadlocking recursive DNS servers
// from DirectDNS, RemoteDNS, and FallbackDNS, auto-recovering with resilient defaults.
func SanitizeDNS(dns *schema.DNSConfig) {
	if dns == nil {
		return
	}

	sanitizeList := func(list []string, defaultList []string, label string) []string {
		clean := make([]string, 0, len(list))
		for _, addr := range list {
			t := strings.TrimSpace(addr)
			if t == "" {
				continue
			}
			if IsLoopbackOrDeadlockDNS(t) {
				log.Printf("[DNSLoopbackGuard] Dropped loopback/deadlock DNS upstream (%s): %s", label, t)
				continue
			}
			clean = append(clean, t)
		}
		if len(clean) == 0 {
			clean = append(clean, defaultList...)
		}
		return clean
	}

	dns.DirectDNS = sanitizeList(dns.DirectDNS, []string{"223.5.5.5", "119.29.29.29"}, "DirectDNS")
	dns.RemoteDNS = sanitizeList(dns.RemoteDNS, []string{"tls://1.1.1.1", "tls://8.8.8.8"}, "RemoteDNS")
	dns.FallbackDNS = sanitizeList(dns.FallbackDNS, []string{"tls://1.1.1.1", "tls://8.8.8.8"}, "FallbackDNS")
}
