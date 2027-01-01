package compiler

import (
	"fmt"
	stdnet "net"
	"os"
	"sort"
	"strings"

	"github.com/zyeyefyass/CubeX/internal/netenv"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

// IsDeviceWhitelistActive reports whether strict device-whitelist mode (NewDevicesDefaultDirect) is active.
func IsDeviceWhitelistActive(ir *schema.ConfigIR) bool {
	return ir != nil && ir.FamilyScenes != nil && ir.FamilyScenes.NewDevicesDefaultDirect
}

// normalizeDeviceCIDR validates a device IP or CIDR and returns canonical CIDR notation.
func normalizeDeviceCIDR(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "-" {
		return "", false
	}
	if strings.Contains(s, "/") {
		_, network, err := stdnet.ParseCIDR(s)
		if err != nil || network == nil {
			return "", false
		}
		return network.String(), true
	}
	ip := stdnet.ParseIP(s)
	if ip == nil || ip.IsUnspecified() {
		return "", false
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String() + "/32", true
	}
	return ip.String() + "/128", true
}

// IsDevicePolicyWhitelisted reports whether a persisted device policy is explicitly allowed to use proxy rules
// when NewDevicesDefaultDirect (whitelist mode) is enabled.
func IsDevicePolicyWhitelisted(dev schema.DevicePolicy) bool {
	if _, ok := normalizeDeviceCIDR(dev.IP); !ok {
		return false
	}
	if dev.BypassAdblock || strings.EqualFold(strings.TrimSpace(dev.SceneTag), "office") {
		return false
	}
	mode := strings.ToLower(strings.TrimSpace(dev.Mode))
	switch mode {
	case "proxy", "media":
		return true
	case "node":
		bound := strings.TrimSpace(dev.BoundNode)
		return bound == "" || !strings.EqualFold(bound, "DIRECT")
	default:
		return false
	}
}

// CollectWhitelistDeviceCIDRs returns sorted, deduplicated canonical CIDRs for devices explicitly permitted
// to enter proxy rules under whitelist mode. Does NOT include loopback CIDRs.
func CollectWhitelistDeviceCIDRs(ir *schema.ConfigIR) []string {
	if ir == nil || len(ir.DevicePolicies) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(ir.DevicePolicies))
	out := make([]string, 0, len(ir.DevicePolicies))
	for _, dev := range ir.DevicePolicies {
		if !IsDevicePolicyWhitelisted(dev) {
			continue
		}
		if cidr, ok := normalizeDeviceCIDR(dev.IP); ok {
			if _, dup := seen[cidr]; !dup {
				seen[cidr] = struct{}{}
				out = append(out, cidr)
			}
		}
		for _, rawV6 := range dev.IPv6s {
			if v6CIDR, ok := schema.NormalizeAllowedIPv6CIDR(rawV6); ok {
				if _, dup := seen[v6CIDR]; !dup {
					seen[v6CIDR] = struct{}{}
					out = append(out, v6CIDR)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// AppendLoopbackCIDRs merges IPv4 and IPv6 loopback CIDRs into a CIDR slice without duplicates.
func AppendLoopbackCIDRs(cidrs []string) []string {
	out := make([]string, 0, len(cidrs)+2)
	seen := make(map[string]struct{}, len(cidrs)+2)
	add := func(c string) {
		if _, dup := seen[c]; !dup {
			seen[c] = struct{}{}
			out = append(out, c)
		}
	}
	for _, c := range cidrs {
		if c != "" {
			add(c)
		}
	}
	add("127.0.0.0/8")
	add("::1/128")
	return out
}

// CollectDNSForwarderExemptCIDRs collects source CIDRs that forward shared DNS queries on behalf of LAN clients
// (loopback, default gateway, OpenWrt Macvlan SHIM_IP, and configured companion router host IP).
func CollectDNSForwarderExemptCIDRs(ir *schema.ConfigIR, gatewayIP string) []string {
	seen := make(map[string]struct{}, 8)
	out := make([]string, 0, 8)
	addRaw := func(raw string) {
		cidr, ok := normalizeDeviceCIDR(raw)
		if !ok {
			return
		}
		if _, dup := seen[cidr]; dup {
			return
		}
		seen[cidr] = struct{}{}
		out = append(out, cidr)
	}
	addRaw("127.0.0.0/8")
	addRaw("::1/128")

	gw := strings.TrimSpace(gatewayIP)
	if gw == "" {
		gw = strings.TrimSpace(netenv.DetectHostTopology("", "").GatewayIP)
	}
	if gw != "" {
		addRaw(gw)
	}
	if shim := strings.TrimSpace(os.Getenv("CUBEX_OPENWRT_SHIM_IP")); shim != "" {
		addRaw(shim)
	}
	if routerIP := strings.TrimSpace(os.Getenv("CUBEX_OPENWRT_ROUTER_IP")); routerIP != "" {
		addRaw(routerIP)
	}
	if ir != nil {
		for _, ip := range ir.Network.ForwarderExemptIPs {
			addRaw(ip)
		}
	}
	return out
}

// BuildMihomoWhitelistGuardRule constructs a Mihomo route rule that sends every non-whitelisted source IP to DIRECT.
// Returns "" when deviceCIDRs is empty (caller must emit MATCH,DIRECT safe fallback instead of OR,()).
func BuildMihomoWhitelistGuardRule(deviceCIDRs []string) string {
	if len(deviceCIDRs) == 0 {
		return ""
	}
	if len(deviceCIDRs) == 1 {
		return fmt.Sprintf("NOT,((SRC-IP-CIDR,%s,no-resolve)),DIRECT", deviceCIDRs[0])
	}
	parts := make([]string, 0, len(deviceCIDRs))
	for _, c := range deviceCIDRs {
		parts = append(parts, fmt.Sprintf("(SRC-IP-CIDR,%s,no-resolve)", c))
	}
	return fmt.Sprintf("NOT,((OR,(%s))),DIRECT", strings.Join(parts, ","))
}
