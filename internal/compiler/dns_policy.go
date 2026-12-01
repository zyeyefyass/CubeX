package compiler

import (
	"net"
	"net/url"
	"strings"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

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
	ForceProxyDomains          []string
	ForceDirectDomains         []string
	MihomoFakeIPFilter         []string
	MihomoDirectNSPolicyDomains []string
	MihomoProxyNSPolicyDomains  []string
	SingboxDirectSuffixes      []string
	SingboxDirectRegexes       []string
	SingboxProxySuffixes       []string
}

func hasUsableProxyNodes(ir *schema.ConfigIR) bool {
	if ir == nil {
		return false
	}
	for _, p := range ir.Proxies {
		if strings.TrimSpace(p.Server) != "" && p.Port > 0 {
			return true
		}
	}
	return false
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

	base := s
	frag := ""
	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		base = s[:idx]
		frag = s[idx+1:]
	}

	var params []string
	hasGroupSeg := false
	hasDisableQtype65 := false
	if frag != "" {
		for _, part := range strings.Split(frag, "&") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if strings.Contains(part, "=") {
				if strings.EqualFold(part, "disable-qtype-65=true") {
					hasDisableQtype65 = true
				}
				params = append(params, part)
			} else {
				hasGroupSeg = true
				params = append(params, part)
			}
		}
	}

	escapedGroup := url.PathEscape(strings.TrimSpace(proxyGroup))
	if !hasGroupSeg && escapedGroup != "" {
		params = append([]string{escapedGroup}, params...)
	}
	if strings.HasPrefix(lower, "https://") && !hasDisableQtype65 {
		params = append(params, "disable-qtype-65=true")
	}
	if len(params) == 0 {
		return base
	}
	return base + "#" + strings.Join(params, "&")
}

// FormatMihomoDirectDNS binds a domestic DNS endpoint explicitly to #DIRECT under respect-rules: true,
// and attaches disable-qtype-65=true for HTTPS DoH endpoints.
func FormatMihomoDirectDNS(rawEndpoint string) string {
	s := strings.TrimSpace(rawEndpoint)
	if s == "" {
		return ""
	}
	base := s
	frag := ""
	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		base = s[:idx]
		frag = s[idx+1:]
	}

	var params []string
	hasGroupSeg := false
	hasDisableQtype65 := false
	if frag != "" {
		for _, part := range strings.Split(frag, "&") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if strings.Contains(part, "=") {
				if strings.EqualFold(part, "disable-qtype-65=true") {
					hasDisableQtype65 = true
				}
				params = append(params, part)
			} else {
				hasGroupSeg = true
				params = append(params, part)
			}
		}
	}

	if !hasGroupSeg {
		params = append([]string{"DIRECT"}, params...)
	}
	if strings.HasPrefix(strings.ToLower(base), "https://") && !hasDisableQtype65 {
		params = append(params, "disable-qtype-65=true")
	}
	if len(params) == 0 {
		return base
	}
	return base + "#" + strings.Join(params, "&")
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

// ResolveDomainDNSPolicy computes the unified DNS & fake-ip-filter policy for both Mihomo and sing-box.
// Priority: ForceProxyDomains > ForceDirectDomains > Builtin PT / FakeIPFilter.
func ResolveDomainDNSPolicy(ir *schema.ConfigIR, hasCNDomainMRS bool) DomainDNSPolicy {
	var policy DomainDNSPolicy
	if ir == nil {
		return policy
	}

	proxySet := make(map[string]struct{})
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

		directSet := make(map[string]struct{})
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
		} else {
			appendFakeIP("geosite:private")
			appendFakeIP("geosite:cn")
		}
		for _, builtin := range schema.BuiltinFakeIPFilterDomains {
			// Skip exact host duplicate when "+.<host>" is already present in BuiltinFakeIPFilterDomains
			if strings.EqualFold(strings.TrimSpace(builtin), "pool.ntp.org") {
				continue
			}
			appendFakeIP(builtin)
		}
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
		addRegex(`^(stun|turn)[0-9]*\.`)
		addRegex(`\.(stun|turn)[0-9]*\.`)
	}
	for _, f := range ir.DNS.FakeIPFilter {
		addPattern(f)
	}
	for _, d := range policy.ForceDirectDomains {
		addPattern(d)
	}

	return policy
}
