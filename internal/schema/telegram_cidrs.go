package schema

import (
	"fmt"
	"net"
	"strings"
)

// TelegramOfficialIPv4CIDRs 是 Telegram 官方公布的核心直连数据中心 IPv4 CIDR 列表（单一可信数据源）。
// 用于主路由旁路静态回指联动：当终端使用原生 Telegram 客户端直连内置裸 IP（不走 DNS Fake-IP）时，
// 保证数据包通过主路由静态路由无损牵引至 CubeX 旁路内核。
var TelegramOfficialIPv4CIDRs = []string{
	"91.105.192.0/23",
	"91.108.4.0/22",
	"91.108.8.0/22",
	"91.108.12.0/22",
	"91.108.16.0/22",
	"91.108.20.0/22",
	"91.108.56.0/22",
	"149.154.160.0/20",
	"185.76.151.0/24",
}

// TelegramOfficialIPv6CIDRs 是 Telegram 官方公布的核心直连数据中心 IPv6 CIDR 列表。
// 来源：https://core.telegram.org/resources/cidr.txt （2027-01-02 实时核验固化）。
var TelegramOfficialIPv6CIDRs = []string{
	"2001:b28:f23c::/48",
	"2001:b28:f23d::/48",
	"2001:b28:f23f::/48",
	"2001:67c:4e8::/48",
	"2a0a:f280::/32",
}

// ValidateTelegramCIDRs 校验 Telegram IPv4 CIDR 列表格式合法且无重复项。
func ValidateTelegramCIDRs(cidrs []string) error {
	seen := make(map[string]struct{}, len(cidrs))
	for _, raw := range cidrs {
		c := strings.TrimSpace(raw)
		if c == "" {
			return fmt.Errorf("empty telegram cidr entry")
		}
		ip, ipNet, err := net.ParseCIDR(c)
		if err != nil || ip == nil || ip.To4() == nil || ipNet == nil {
			return fmt.Errorf("invalid ipv4 telegram cidr %q: %v", raw, err)
		}
		norm := ipNet.String()
		if _, dup := seen[norm]; dup {
			return fmt.Errorf("duplicate telegram cidr %q", norm)
		}
		seen[norm] = struct{}{}
	}
	return nil
}

// ValidateTelegramIPv6CIDRs 校验 Telegram IPv6 CIDR 列表格式合法且无重复项。
func ValidateTelegramIPv6CIDRs(cidrs []string) error {
	seen := make(map[string]struct{}, len(cidrs))
	for _, raw := range cidrs {
		c := strings.TrimSpace(raw)
		if c == "" {
			return fmt.Errorf("empty telegram ipv6 cidr entry")
		}
		ip, ipNet, err := net.ParseCIDR(c)
		if err != nil || ip == nil || ip.To4() != nil || ipNet == nil || !strings.Contains(c, ":") {
			return fmt.Errorf("invalid ipv6 telegram cidr %q: %v", raw, err)
		}
		norm := ipNet.String()
		if _, dup := seen[norm]; dup {
			return fmt.Errorf("duplicate telegram ipv6 cidr %q", norm)
		}
		seen[norm] = struct{}{}
	}
	return nil
}
