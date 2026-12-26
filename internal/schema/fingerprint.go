package schema

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// ComputeNodeContentFingerprint computes a deterministic 24-hex SHA-256 fingerprint
// over a proxy node's effective connection identity (protocol, server, port(s), transport,
// TLS/SNI, and core credentials/keys) while deliberately ignoring mutable display fields
// like Name or measured latency. Whenever an upstream subscription modifies a node's server,
// port, UUID, password, or transport parameters under the same node name, the fingerprint
// changes immediately and stale health scores are invalidated back to STANDBY.
func ComputeNodeContentFingerprint(p ProxyNode) string {
	b := strings.Builder{}
	b.Grow(192)

	writeKV := func(k, v string) {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(v)
		b.WriteByte('|')
	}

	writeKV("type", strings.ToLower(strings.TrimSpace(p.Type)))
	writeKV("server", strings.ToLower(strings.TrimSpace(p.Server)))
	writeKV("port", fmt.Sprintf("%d", p.Port))
	writeKV("ports", strings.TrimSpace(p.Ports))
	writeKV("uuid", strings.TrimSpace(p.UUID))
	writeKV("pwd", strings.TrimSpace(p.Password))
	writeKV("cipher", strings.ToLower(strings.TrimSpace(p.Cipher)))
	writeKV("tls", fmt.Sprintf("%t", p.TLS))
	writeKV("sni", strings.ToLower(strings.TrimSpace(p.SNI)))
	writeKV("net", strings.ToLower(strings.TrimSpace(p.Network)))
	writeKV("path", strings.TrimSpace(p.Path))
	writeKV("flow", strings.TrimSpace(p.Flow))
	writeKV("cc", strings.ToLower(strings.TrimSpace(p.Congestion)))
	if len(p.ALPN) > 0 {
		writeKV("alpn", strings.Join(p.ALPN, ","))
	}
	if dp := strings.TrimSpace(p.DialerProxy); dp != "" {
		writeKV("dialer_proxy", dp)
	}

	if len(p.RawConfig) > 0 {
		extractRaw := func(key string) {
			v, ok := p.RawConfig[key]
			if !ok || v == nil {
				return
			}
			switch tv := v.(type) {
			case string:
				if s := strings.TrimSpace(tv); s != "" {
					writeKV("raw."+key, s)
				}
			case map[string]any:
				subKeys := make([]string, 0, len(tv))
				for sk := range tv {
					subKeys = append(subKeys, sk)
				}
				sort.Strings(subKeys)
				for _, sk := range subKeys {
					writeKV("raw."+key+"."+sk, fmt.Sprint(tv[sk]))
				}
			default:
				writeKV("raw."+key, fmt.Sprint(tv))
			}
		}
		for _, k := range []string{
			"ports", "mport", "hop-interval",
			"public-key", "short-id", "reality-opts",
			"ws-opts", "grpc-opts", "h2-opts",
			"service-name", "host", "servername",
			"client-fingerprint", "fingerprint",
			"obfs", "obfs-password", "psk", "version",
			"alterId", "packet-encoding", "packet_encoding",
			"username", "tls", "skip-cert-verify",
		} {
			extractRaw(k)
		}
	}

	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:12])
}
