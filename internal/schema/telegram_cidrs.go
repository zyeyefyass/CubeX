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

// ValidateTelegramCIDRs 校验 Telegram CIDR 列表格式合法且无重复项。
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
