package compiler

import (
	"net"
	"strings"

	"github.com/zyeyefyass/CubeX/internal/netenv"
)

// CubexLocalHostname is the zero-IP local hostname exposed via lightweight mDNS and built-in DNS hosts.
const CubexLocalHostname = "cubex.local"

// CubexHealthSentinelHost is the end-to-end synthetic DNS health sentinel hostname
// served strictly by the live proxy core on port 53 to detect data-plane false-alive blackholes.
const CubexHealthSentinelHost = "health.cubex.local"

// CubexHealthSentinelIPv4 is the deterministic loopback A record returned by health.cubex.local.
const CubexHealthSentinelIPv4 = "127.0.20.26"

// BuiltinDDNSDirectDomains lists DDNS update APIs and domestic public-IP detection endpoints
// that must bypass Fake-IP and route strictly via DIRECT so RouterOS / fnOS / Synology / ddns-go
// always report the household's real broadband public IP.
var BuiltinDDNSDirectDomains = []string{
	"alidns.aliyuncs.com",
	"dnsapi.cn",
	"api.dnspod.cn",
	"ddns.oray.com",
	"phddns60.oray.net",
	"members.3322.org",
	"ip.3322.net",
	"myip.ipip.net",
	"4.ipw.cn",
	"6.ipw.cn",
	"test.ipw.cn",
	"ddns.synology.com",
	"checkip.synology.com",
	"checkipv6.synology.com",
	"cloud.mikrotik.com",
	"cloud2.mikrotik.com",
}

// BuiltinMediaKeywords lists domain keywords accelerated for NAS / Media mode devices.
var BuiltinMediaKeywords = []string{
	"tmdb",
	"themoviedb",
	"opensubtitles",
	"subscene",
	"fanart",
	"trakt",
}

// BuiltinMediaSuffixes lists metadata scraping, subtitle, and container/plugin registry suffixes
// accelerated for NAS / Media mode devices while keeping all PT/BT/bulk downloads strictly DIRECT.
var BuiltinMediaSuffixes = []string{
	"themoviedb.org",
	"tmdb.org",
	"thetvdb.com",
	"omdbapi.com",
	"opensubtitles.org",
	"opensubtitles.com",
	"fanart.tv",
	"trakt.tv",
	"plex.tv",
	"emby.media",
	"jellyfin.org",
	"bgm.tv",
	"bangumi.tv",
	"anidb.net",
	"musicbrainz.org",
	"docker.io",
	"docker.com",
	"ghcr.io",
	"github.com",
	"githubusercontent.com",
}

// BuiltinGameConsoleSuffixes lists core console online matchmaking / NAT / lobby domains
// prioritized under the Household Gaming Low-Latency scene.
var BuiltinGameConsoleSuffixes = []string{
	"playstation.net",
	"playstation.com",
	"nintendo.net",
	"nintendo.com",
	"xboxlive.com",
	"steampowered.com",
	"steamcontent.com",
	"epicgames.com",
	"battle.net",
	"riotgames.com",
}

// ResolveMediaDomains merges built-in media scraping suffixes with optional user custom domains.
func ResolveMediaDomains(extraSuffixes []string) (keywords []string, suffixes []string) {
	keywords = append([]string(nil), BuiltinMediaKeywords...)
	seen := make(map[string]struct{}, len(BuiltinMediaSuffixes)+len(extraSuffixes))
	for _, s := range BuiltinMediaSuffixes {
		clean := normalizeBaseDomain(s)
		if clean == "" {
			continue
		}
		if _, dup := seen[clean]; !dup {
			seen[clean] = struct{}{}
			suffixes = append(suffixes, clean)
		}
	}
	for _, raw := range extraSuffixes {
		clean := normalizeBaseDomain(raw)
		if clean == "" {
			continue
		}
		if _, dup := seen[clean]; !dup {
			seen[clean] = struct{}{}
			suffixes = append(suffixes, clean)
		}
	}
	return keywords, suffixes
}

// IsValidLANIPv4 reports whether ipStr is a valid non-loopback, non-unspecified, non-FakeIP IPv4 address.
func IsValidLANIPv4(ipStr string) bool {
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return false
	}
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	if v4.IsLoopback() || v4.IsUnspecified() || v4.IsMulticast() || v4.IsLinkLocalUnicast() || v4.IsLinkLocalMulticast() {
		return false
	}
	// Reject Fake-IP supernet 198.18.0.0/15 (198.18.x.x & 198.19.x.x)
	if v4[0] == 198 && (v4[1] == 18 || v4[1] == 19) {
		return false
	}
	return true
}

// ResolveCubexLocalIPv4 resolves the authoritative LAN IPv4 address to bind for cubex.local.
// Never returns loopback (127.x.x.x), 0.0.0.0, or Fake-IP (198.18.0.0/15) addresses.
func ResolveCubexLocalIPv4(explicitIP string) string {
	if IsValidLANIPv4(explicitIP) {
		return strings.TrimSpace(explicitIP)
	}
	topo := netenv.DetectHostTopology("", "")
	if IsValidLANIPv4(topo.LocalIP) {
		return strings.TrimSpace(topo.LocalIP)
	}
	return ""
}
