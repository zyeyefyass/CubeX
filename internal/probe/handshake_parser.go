package probe

import (
	"net"
	"regexp"
	"strings"
)

var (
	// Mihomo: [TCP] dial 节点选择(HK-01) www.example.com:443 error: i/o timeout
	// or: [TCP] dial HK-01 (example.com:443) error: tls handshake timeout
	reMihomoDialGroupNode = regexp.MustCompile(`dial\s+[^\s(]+\(([^()]+)\)\s+([^\s:]+(?::\d+)?)`)
	reMihomoDialDirect    = regexp.MustCompile(`dial\s+([^\s()]+)\s+\(?([a-zA-Z0-9._-]+:\d+)\)?`)
	// sing-box: outbound/vless[HK-01]: ... connection to example.com:443 ...
	reSingboxOutboundTag = regexp.MustCompile(`outbound/[a-zA-Z0-9_-]+\[([^\]]+)\]`)
	reTargetHostPort     = regexp.MustCompile(`(?:to|dial tcp|connect|for)\s+\(?([a-zA-Z0-9._-]+:\d+)\)?`)
)

func isBuiltinOrIgnoredNode(name string) bool {
	n := strings.ToUpper(strings.TrimSpace(name))
	switch n {
	case "", "DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE", "GLOBAL", "DNS-OUT", "BLOCK", "DNS":
		return true
	default:
		return false
	}
}

func extractTargetHost(hostPort string) string {
	hp := strings.Trim(strings.TrimSpace(hostPort), "()[]\"',;")
	if hp == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(hp); err == nil && h != "" {
		return strings.ToLower(h)
	}
	if idx := strings.LastIndex(hp, ":"); idx > 0 {
		return strings.ToLower(hp[:idx])
	}
	return strings.ToLower(hp)
}

func classifyHandshakeError(lower string) (string, bool) {
	switch {
	case strings.Contains(lower, "tls handshake timeout") || strings.Contains(lower, "handshake timeout"):
		return "TLS握手超时", true
	case strings.Contains(lower, "connection refused"):
		return "节点连接被拒绝", true
	case strings.Contains(lower, "connection reset by peer"):
		return "连接被重置", true
	case strings.Contains(lower, "i/o timeout") || strings.Contains(lower, "context deadline exceeded"):
		return "握手超时", true
	case strings.Contains(lower, "unexpected eof") || strings.Contains(lower, ": eof") || strings.HasSuffix(lower, " eof"):
		return "握手异常中断(EOF)", true
	case strings.Contains(lower, "broken pipe"):
		return "隧道管道断开", true
	default:
		return "", false
	}
}

// ParseCoreHandshakeFailure extracts real business TCP/TLS outbound handshake failures from Mihomo or sing-box logs.
// Explicitly filters out routine browser UDP:443 QUIC fallback probes, health checks, and DNS lookups to avoid false trips.
func ParseCoreHandshakeFailure(engineType, line string) (nodeName, targetHost, errKind string, ok bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return "", "", "", false
	}
	lower := strings.ToLower(trimmed)

	// Exclude health checks, DNS queries, cancellations, and routine UDP:443 QUIC fallback probes
	if strings.Contains(lower, "health check") ||
		strings.Contains(lower, "activate health check") ||
		strings.Contains(lower, "context canceled") ||
		strings.Contains(lower, "operation was canceled") ||
		strings.Contains(lower, "dns-query") ||
		strings.Contains(lower, "exchange") {
		return "", "", "", false
	}
	// Anti-false-positive rule #3: ignore routine browser UDP:443 QUIC probes
	if strings.Contains(lower, "[udp]") ||
		strings.Contains(lower, "dial udp") ||
		strings.Contains(lower, "udp packet") ||
		(strings.Contains(lower, ":443") && (strings.Contains(lower, "quic") || strings.Contains(lower, "udp"))) {
		return "", "", "", false
	}

	errKind, isErr := classifyHandshakeError(lower)
	if !isErr {
		return "", "", "", false
	}

	eng := strings.ToLower(strings.TrimSpace(engineType))
	if eng == "mihomo" || strings.Contains(lower, "[tcp] dial ") || strings.Contains(lower, "dial ") {
		if m := reMihomoDialGroupNode.FindStringSubmatch(trimmed); len(m) == 3 {
			nodeName = strings.TrimSpace(m[1])
			targetHost = extractTargetHost(m[2])
		} else if m := reMihomoDialDirect.FindStringSubmatch(trimmed); len(m) == 3 {
			nodeName = strings.TrimSpace(m[1])
			targetHost = extractTargetHost(m[2])
		}
	}

	if nodeName == "" {
		if m := reSingboxOutboundTag.FindStringSubmatch(trimmed); len(m) == 2 {
			nodeName = strings.TrimSpace(m[1])
			if tm := reTargetHostPort.FindStringSubmatch(trimmed); len(tm) == 2 {
				targetHost = extractTargetHost(tm[1])
			}
		}
	}

	if isBuiltinOrIgnoredNode(nodeName) {
		return "", "", "", false
	}
	if targetHost == "" {
		if tm := reTargetHostPort.FindStringSubmatch(trimmed); len(tm) == 2 {
			targetHost = extractTargetHost(tm[1])
		}
	}
	if targetHost == "" {
		return "", "", "", false
	}
	return nodeName, targetHost, errKind, true
}

// IsUpstreamDNSJitter detects upstream DNS timeout/SERVFAIL anomalies in core logs for blackbox timeline aggregation.
func IsUpstreamDNSJitter(line string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(line))
	if lower == "" || strings.Contains(lower, "context canceled") {
		return "", false
	}
	isDNS := strings.Contains(lower, "dns") || strings.Contains(lower, "nameserver") || strings.Contains(lower, "dns-query") || strings.Contains(lower, "exchange")
	if !isDNS {
		return "", false
	}
	if strings.Contains(lower, "servfail") ||
		strings.Contains(lower, "i/o timeout") ||
		strings.Contains(lower, "context deadline exceeded") {
		return "上游 DNS 解析出现短暂超时或抖动，已自动由备用解析通道兜底", true
	}
	return "", false
}
