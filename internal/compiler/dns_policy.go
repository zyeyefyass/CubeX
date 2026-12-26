package compiler

import (
	"net"
	"net/url"
	"strings"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

const (
	// DefaultFakeIPSupernet is the /15 route-address supernet routed by host gateways (198.18.0.0/15).
	DefaultFakeIPSupernet = "198.18.0.0/15"
	// MihomoDefaultFakeIPRange allocates Mihomo Fake-IPs strictly from the lower /16 half.
	MihomoDefaultFakeIPRange = "198.18.0.0/16"
	// SingboxDefaultFakeIPRange allocates sing-box Fake-IPs strictly from the upper /16 half.
	SingboxDefaultFakeIPRange = "198.19.0.0/16"
)

// ResolveCoreFakeIPRange splits the default 198.18.0.0/15 supernet (as well as legacy v9.x defaults
// like 198.18.0.1/16 or 198.18.0.0/16) into two non-overlapping /16 pools
// (Mihomo: 198.18.0.0/16, sing-box: 198.19.0.0/16) so hot-swapping cores can never collide on stale
// client Fake-IP mappings (e.g. github.com mapping to an Apple cert after switching cores).
// Explicit custom non-default CIDRs configured in IR are preserved verbatim.
func ResolveCoreFakeIPRange(configured string, engine schema.EngineType) string {
	trimmed := strings.TrimSpace(configured)
	if trimmed == "" || trimmed == DefaultFakeIPSupernet || trimmed == "198.18.0.1/16" || trimmed == MihomoDefaultFakeIPRange {
		if schema.NormalizeEngineType(engine) == schema.EngineSingbox {
			return SingboxDefaultFakeIPRange
		}
		return MihomoDefaultFakeIPRange
	}
	return trimmed
}

// BuiltinPTDirectDomains lists built-in PT tracker domains that must resolve via domestic direct DNS
// and populate Mihomo nameserver-policy unless explicitly overridden by ForceProxyDomains.
var BuiltinPTDirectDomains = []string{
	"m-team.cc",
	"chdbits.co",
	"hdchina.org",
	"ourbits.club",
	"springsunday.net",
	"audiences.me",
	"pterclub.com",
	"keepfrds.com",
	"opencd.cc",
	"totheglory.im",
	"hdsky.me",
}

// DomainDNSPolicy holds the single-source-of-truth domain/DNS resolution policy shared by Mihomo and sing-box.
// Precedence is strictly enforced: ForceProxyDomains > ForceDirectDomains > Builtin PT / FakeIPFilter.
type DomainDNSPolicy struct {
	ForceProxyDomains              []string
	ForceDirectDomains             []string
	GameProxySuffixes              []string
	MihomoFakeIPFilter             []string
	MihomoFakeIPFilterRules        []string
	MihomoDirectNSPolicyDomains    []string
	MihomoProxyNSPolicyDomains     []string
	MihomoGameProxyNSPolicyDomains []string
	NoAAAADomains                  []string
	NoAAAADomesticDomains          []string
	NoAAAARemoteDomains            []string
	SingboxDirectSuffixes          []string
	SingboxDirectRegexes           []string
	SingboxProxySuffixes           []string
}

func hasUsableProxyNodes(ir *schema.ConfigIR) bool {
	if ir == nil {
		return false
	}
	for _, p := range ir.Proxies {
		if p.Disabled || strings.EqualFold(p.Type, "direct") || strings.EqualFold(p.Type, "block") || strings.EqualFold(p.Type, "reject") {
			continue
		}
		if strings.TrimSpace(p.Server) != "" && p.Port > 0 {
			return true
		}
	}
	return false
}

// AppendMihomoDNSParams merges key=value fragment options onto a Mihomo DNS endpoint URL,
// strictly ensuring a single '#' delimiter followed by '&'-joined tokens (never emitting double '#').
func AppendMihomoDNSParams(rawURL string, extraKV ...string) string {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return ""
	}
	base := s
	frag := ""
	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		base = s[:idx]
		frag = strings.ReplaceAll(s[idx+1:], "#", "&")
	}

	var groupSeg string
	kvOrder := make([]string, 0, 4)
	kvMap := make(map[string]string, 4)
	addToken := func(tok string) {
		t := strings.TrimSpace(tok)
		if t == "" {
			return
		}
		if eqIdx := strings.IndexByte(t, '='); eqIdx > 0 {
			k := strings.TrimSpace(t[:eqIdx])
			v := strings.TrimSpace(t[eqIdx+1:])
			if k == "" {
				return
			}
			lk := strings.ToLower(k)
			if _, exists := kvMap[lk]; !exists {
				kvOrder = append(kvOrder, lk)
			}
			kvMap[lk] = k + "=" + v
		} else if groupSeg == "" {
			groupSeg = t
		}
	}

	if frag != "" {
		for _, part := range strings.Split(frag, "&") {
			addToken(part)
		}
	}
	for _, extra := range extraKV {
		addToken(extra)
	}

	params := make([]string, 0, len(kvOrder)+1)
	if groupSeg != "" {
		params = append(params, groupSeg)
	}
	for _, lk := range kvOrder {
		if pair := kvMap[lk]; pair != "" {
			params = append(params, pair)
		}
	}
	if len(params) == 0 {
		return base
	}
	return base + "#" + strings.Join(params, "&")
}

// FormatMihomoDoHWithProxy binds a Mihomo encrypted DNS endpoint to proxyGroup using RFC-3986 path escaping
// (url.PathEscape) so spaces become %20 rather than '+' (which causes Mihomo "interface not found" errors).
func FormatMihomoDoHWithProxy(rawURL, proxyGroup string) string {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	isEncrypted := strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "tls://") ||
		strings.HasPrefix(lower, "quic://") ||
		strings.HasPrefix(lower, "h3://") ||
		strings.HasPrefix(lower, "tcp://")
	if !isEncrypted {
		return s
	}

	var extras []string
	if escapedGroup := url.PathEscape(strings.TrimSpace(proxyGroup)); escapedGroup != "" {
		if !strings.Contains(s, "#") || strings.Contains(strings.SplitN(s, "#", 2)[1], "=") && !hasNonKVFragmentSeg(s) {
			extras = append(extras, escapedGroup)
		}
	}
	if strings.HasPrefix(lower, "https://") {
		extras = append(extras, "disable-qtype-65=true")
	}
	return AppendMihomoDNSParams(s, extras...)
}

func hasNonKVFragmentSeg(rawURL string) bool {
	idx := strings.IndexByte(rawURL, '#')
	if idx < 0 {
		return false
	}
	frag := strings.ReplaceAll(rawURL[idx+1:], "#", "&")
	for _, part := range strings.Split(frag, "&") {
		p := strings.TrimSpace(part)
		if p != "" && !strings.Contains(p, "=") {
			return true
		}
	}
	return false
}

// FormatMihomoDirectDNS binds a domestic DNS endpoint explicitly to #DIRECT under respect-rules: true,
// and attaches disable-qtype-65=true for HTTPS DoH endpoints.
func FormatMihomoDirectDNS(rawEndpoint string) string {
	s := strings.TrimSpace(rawEndpoint)
	if s == "" {
		return ""
	}
	base := s
	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		base = s[:idx]
	}
	var extras []string
	if !hasNonKVFragmentSeg(s) {
		extras = append(extras, "DIRECT")
	}
	if strings.HasPrefix(strings.ToLower(base), "https://") {
		extras = append(extras, "disable-qtype-65=true")
	}
	return AppendMihomoDNSParams(s, extras...)
}

func isOverseasDNSEndpoint(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	host := extractDNSHost(s)
	switch strings.ToLower(host) {
	case "1.1.1.1", "1.0.0.1", "8.8.8.8", "8.8.4.4", "9.9.9.9", "149.112.112.112",
		"cloudflare-dns.com", "one.one.one.one", "dns.google", "dns.quad9.net":
		return true
	}
	return false
}

func extractDNSHost(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		s = s[:idx]
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	if h, _, err := net.SplitHostPort(s); err == nil && h != "" {
		return h
	}
	return s
}

func extractDNSIPv4Host(raw string) string {
	host := extractDNSHost(raw)
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() == nil {
		return ""
	}
	return ip.To4().String()
}

func normalizeBaseDomain(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "+.")
	s = strings.TrimPrefix(s, "*.")
	s = strings.TrimPrefix(s, ".")
	s = strings.TrimSuffix(s, ".")
	return s
}

func isCoveredByDomainSet(candidate string, set map[string]struct{}) bool {
	if len(set) == 0 {
		return false
	}
	cand := normalizeBaseDomain(candidate)
	if cand == "" {
		return false
	}
	if _, ok := set[cand]; ok {
		return true
	}
	for d := range set {
		if strings.HasSuffix(cand, "."+d) {
			return true
		}
	}
	return false
}

// isParentOfAnyInDomainSet reports whether a multi-label candidate domain (e.g. "keepfrds.com")
// is a parent domain of any entry in set (e.g. "pt.keepfrds.com").
// Single-label TLDs such as "cn" or "local" are excluded so broad bypass rules are never stripped.
func isParentOfAnyInDomainSet(candidate string, set map[string]struct{}) bool {
	if len(set) == 0 {
		return false
	}
	cand := normalizeBaseDomain(candidate)
	if cand == "" || !strings.Contains(cand, ".") {
		return false
	}
	suffix := "." + cand
	for d := range set {
		if strings.HasSuffix(d, suffix) {
			return true
		}
	}
	return false
}

// formatMihomoFakeIPRealIPRule converts a legacy fake-ip-filter pattern into a Mihomo
// `fake-ip-filter-mode: rule` real-ip rule so ForceProxyDomains can strictly precede RULE-SET,cn_domain.
func formatMihomoFakeIPRealIPRule(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "rule-set:") {
		tag := strings.TrimSpace(trimmed[len("rule-set:"):])
		if tag == "" {
			return ""
		}
		return "RULE-SET," + tag + ",real-ip"
	}
	if strings.HasPrefix(lower, "geosite:") {
		tag := strings.TrimSpace(trimmed[len("geosite:"):])
		if tag == "" {
			return ""
		}
		return "GEOSITE," + tag + ",real-ip"
	}
	if strings.Contains(trimmed, "*") {
		return "DOMAIN-WILDCARD," + trimmed + ",real-ip"
	}
	if strings.HasPrefix(trimmed, "+.") {
		rest := strings.TrimPrefix(trimmed, "+.")
		if rest == "" {
			return ""
		}
		return "DOMAIN-SUFFIX," + rest + ",real-ip"
	}
	if strings.HasPrefix(trimmed, ".") {
		rest := strings.TrimPrefix(trimmed, ".")
		if rest == "" {
			return ""
		}
		return "DOMAIN-SUFFIX," + rest + ",real-ip"
	}
	return "DOMAIN," + trimmed + ",real-ip"
}

// ResolveDomainDNSPolicy computes the unified DNS & fake-ip-filter policy for both Mihomo and sing-box.
// Priority: ForceProxyDomains > ForceDirectDomains > Builtin PT / FakeIPFilter.
func ResolveDomainDNSPolicy(ir *schema.ConfigIR, hasCNDomainMRS bool) DomainDNSPolicy {
	var policy DomainDNSPolicy
	if ir == nil {
		return policy
	}

	proxySet := make(map[string]struct{})
	directSet := make(map[string]struct{})
	if ir.UserOverrides != nil {
		for _, raw := range ir.UserOverrides.ForceProxyDomains {
			d := normalizeBaseDomain(raw)
			if d == "" {
				continue
			}
			if _, dup := proxySet[d]; !dup {
				proxySet[d] = struct{}{}
				policy.ForceProxyDomains = append(policy.ForceProxyDomains, d)
				policy.SingboxProxySuffixes = append(policy.SingboxProxySuffixes, d)
				policy.MihomoProxyNSPolicyDomains = append(policy.MihomoProxyNSPolicyDomains, "+."+d)
			}
		}

		for _, raw := range ir.UserOverrides.ForceDirectDomains {
			d := normalizeBaseDomain(raw)
			if d == "" || isCoveredByDomainSet(d, proxySet) {
				continue
			}
			if _, dup := directSet[d]; !dup {
				directSet[d] = struct{}{}
				policy.ForceDirectDomains = append(policy.ForceDirectDomains, d)
			}
		}
	}

	// When GamingLowLatency + proxy path are active, keep game console domains (and their stun/turn subdomains)
	// inside Fake-IP / proxy DNS rather than letting global stun.*/turn.* real-ip filters split media from control plane.
	if ir.FamilyScenes != nil && ir.FamilyScenes.GamingLowLatency && !ir.Meta.ProxyPaused && ir.Meta.ProxyMode != schema.ModeDirect && hasUsableProxyNodes(ir) {
		seenGame := make(map[string]struct{}, len(BuiltinGameConsoleSuffixes))
		for _, raw := range BuiltinGameConsoleSuffixes {
			gs := normalizeBaseDomain(raw)
			if gs == "" || isCoveredByDomainSet(gs, directSet) {
				continue
			}
			if _, dup := seenGame[gs]; dup {
				continue
			}
			seenGame[gs] = struct{}{}
			policy.GameProxySuffixes = append(policy.GameProxySuffixes, gs)
			policy.MihomoGameProxyNSPolicyDomains = append(policy.MihomoGameProxyNSPolicyDomains, "+."+gs)
		}
	}

	// Mihomo Fake-IP filter (with ForceProxyDomains strictly exempted & redundant duplicates pruned)
	seenFakeIP := make(map[string]struct{}, len(schema.BuiltinFakeIPFilterDomains)+len(ir.DNS.FakeIPFilter)+16)
	appendFakeIP := func(item string) {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			return
		}
		lower := strings.ToLower(trimmed)
		if !strings.HasPrefix(lower, "geosite:") && !strings.HasPrefix(lower, "rule-set:") && !strings.Contains(trimmed, "*") {
			if isCoveredByDomainSet(trimmed, proxySet) || isParentOfAnyInDomainSet(trimmed, proxySet) {
				return
			}
		}
		if _, dup := seenFakeIP[lower]; dup {
			return
		}
		seenFakeIP[lower] = struct{}{}
		policy.MihomoFakeIPFilter = append(policy.MihomoFakeIPFilter, trimmed)
	}

	if ir.DNS.IsFakeIPBuiltinEnabled() {
		if hasCNDomainMRS {
			appendFakeIP("rule-set:cn_domain")
		} else if isGeoSiteDataAvailable() {
			appendFakeIP("geosite:private")
			appendFakeIP("geosite:cn")
		} else {
			appendFakeIP("+.cn")
		}
		for _, builtin := range schema.BuiltinFakeIPFilterDomains {
			// Skip exact host duplicate when "+.<host>" is already present in BuiltinFakeIPFilterDomains
			if strings.EqualFold(strings.TrimSpace(builtin), "pool.ntp.org") {
				continue
			}
			appendFakeIP(builtin)
		}
		for _, ddns := range BuiltinDDNSDirectDomains {
			appendFakeIP(ddns)
		}
		appendFakeIP(CubexLocalHostname)
		appendFakeIP(CubexHealthSentinelHost)
	}

	for _, f := range ir.DNS.FakeIPFilter {
		trimmed := strings.TrimSpace(f)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if hasCNDomainMRS && (lower == "geosite:private" || lower == "geosite:cn" || lower == "geosite:geolocation-!cn") {
			continue
		}
		if !hasCNDomainMRS && !isGeoSiteDataAvailable() && strings.HasPrefix(lower, "geosite:") {
			continue
		}
		appendFakeIP(trimmed)
	}

	for _, p := range ir.Proxies {
		if p.Server != "" && net.ParseIP(p.Server) == nil {
			appendFakeIP("+." + p.Server)
		}
	}

	for _, d := range policy.ForceDirectDomains {
		appendFakeIP("+." + d)
	}

	// Build ordered Mihomo `fake-ip-filter-mode: rule` entries:
	//   1. ForceProxyDomains -> fake-ip (strictly overrides RULE-SET,cn_domain and any parent direct domain)
	//   2. Bypass / cn_domain / ForceDirectDomains -> real-ip
	//   3. MATCH,fake-ip
	seenFilterRule := make(map[string]struct{}, len(policy.ForceProxyDomains)+len(policy.MihomoFakeIPFilter)+2)
	appendFilterRule := func(rule string) {
		if rule == "" {
			return
		}
		key := strings.ToLower(rule)
		if _, dup := seenFilterRule[key]; dup {
			return
		}
		seenFilterRule[key] = struct{}{}
		policy.MihomoFakeIPFilterRules = append(policy.MihomoFakeIPFilterRules, rule)
	}
	for _, d := range policy.ForceProxyDomains {
		appendFilterRule("DOMAIN-SUFFIX," + d + ",fake-ip")
	}
	for _, gs := range policy.GameProxySuffixes {
		appendFilterRule("DOMAIN-SUFFIX," + gs + ",fake-ip")
	}
	for _, raw := range policy.MihomoFakeIPFilter {
		appendFilterRule(formatMihomoFakeIPRealIPRule(raw))
	}
	appendFilterRule("MATCH,fake-ip")

	// Mihomo nameserver-policy direct domains: ForceDirectDomains + Builtin PT domains (not overridden by ForceProxyDomains)
	seenNSDirect := make(map[string]struct{})
	appendNSDirect := func(d string) {
		norm := normalizeBaseDomain(d)
		if norm == "" || isCoveredByDomainSet(norm, proxySet) {
			return
		}
		key := "+." + norm
		if _, dup := seenNSDirect[key]; dup {
			return
		}
		seenNSDirect[key] = struct{}{}
		policy.MihomoDirectNSPolicyDomains = append(policy.MihomoDirectNSPolicyDomains, key)
	}
	for _, d := range policy.ForceDirectDomains {
		appendNSDirect(d)
	}
	if ir.DNS.IsFakeIPBuiltinEnabled() {
		for _, pt := range BuiltinPTDirectDomains {
			appendNSDirect(pt)
		}
		for _, ddns := range BuiltinDDNSDirectDomains {
			appendNSDirect(ddns)
		}
	}

	// sing-box direct suffixes & regexes (with ForceProxyDomains strictly exempted)
	seenSuffix := make(map[string]struct{})
	seenRegex := make(map[string]struct{})
	addSuffix := func(s string) {
		if s == "" || isCoveredByDomainSet(s, proxySet) {
			return
		}
		if _, dup := seenSuffix[s]; dup {
			return
		}
		seenSuffix[s] = struct{}{}
		policy.SingboxDirectSuffixes = append(policy.SingboxDirectSuffixes, s)
	}
	addRegex := func(r string) {
		if r == "" {
			return
		}
		if _, dup := seenRegex[r]; dup {
			return
		}
		seenRegex[r] = struct{}{}
		policy.SingboxDirectRegexes = append(policy.SingboxDirectRegexes, r)
	}
	addPattern := func(raw string) {
		clean := strings.TrimSpace(raw)
		if clean == "" {
			return
		}
		lower := strings.ToLower(clean)
		if strings.HasPrefix(lower, "geosite:") || strings.HasPrefix(lower, "rule-set:") {
			return
		}
		clean = strings.TrimPrefix(clean, "+.")
		clean = strings.TrimPrefix(clean, "*.")
		clean = strings.TrimPrefix(clean, ".")
		if clean == "" {
			return
		}
		if strings.Contains(clean, "*") {
			escaped := strings.ReplaceAll(clean, ".", `\.`)
			escaped = strings.ReplaceAll(escaped, "*", `.*`)
			addRegex(`^(?:.*\.)?` + escaped + `$`)
			return
		}
		if clean == "cn" {
			addSuffix(".cn")
			return
		}
		addSuffix(clean)
	}

	if ir.DNS.IsFakeIPBuiltinEnabled() {
		for _, builtin := range schema.BuiltinFakeIPFilterDomains {
			addPattern(builtin)
		}
		for _, ddns := range BuiltinDDNSDirectDomains {
			addPattern(ddns)
		}
		addRegex(`^(stun|turn)[0-9]*\.`)
		addRegex(`\.(stun|turn)[0-9]*\.`)
	}
	for _, f := range ir.DNS.FakeIPFilter {
		addPattern(f)
	}
	for _, d := range policy.ForceDirectDomains {
		addPattern(d)
	}

	if cleanNoAAAA, err := schema.NormalizeNoAAAADomains(ir.DNS.NoAAAADomains); err == nil && len(cleanNoAAAA) > 0 {
		policy.NoAAAADomains = cleanNoAAAA
		domesticFilterSet := make(map[string]struct{}, len(schema.BuiltinFakeIPFilterDomains)+len(policy.ForceDirectDomains)+16)
		for _, fd := range policy.ForceDirectDomains {
			domesticFilterSet[fd] = struct{}{}
		}
		for _, pt := range BuiltinPTDirectDomains {
			domesticFilterSet[normalizeBaseDomain(pt)] = struct{}{}
		}
		for _, ddns := range BuiltinDDNSDirectDomains {
			domesticFilterSet[normalizeBaseDomain(ddns)] = struct{}{}
		}
		for _, builtin := range schema.BuiltinFakeIPFilterDomains {
			if nb := normalizeBaseDomain(builtin); nb != "" && !strings.Contains(nb, "*") {
				domesticFilterSet[nb] = struct{}{}
			}
		}
		for _, d := range cleanNoAAAA {
			if isCoveredByDomainSet(d, proxySet) {
				policy.NoAAAARemoteDomains = append(policy.NoAAAARemoteDomains, d)
			} else if d == "cn" || strings.HasSuffix(d, ".cn") || isCoveredByDomainSet(d, domesticFilterSet) {
				policy.NoAAAADomesticDomains = append(policy.NoAAAADomesticDomains, d)
			} else {
				policy.NoAAAARemoteDomains = append(policy.NoAAAARemoteDomains, d)
			}
		}
	}

	return policy
}
