package schema

import "testing"

func TestV1022_NodeContentFingerprintDeterminismAndSensitivity(t *testing.T) {
	base := ProxyNode{
		Name:     "Node-US-01",
		Type:     "vless",
		Server:   "203.0.113.10",
		Port:     443,
		UUID:     "11111111-2222-3333-4444-555555555555",
		TLS:      true,
		SNI:      "cdn.example.com",
		Network:  "ws",
		Path:     "/stream",
		Flow:     "xtls-rprx-vision",
		Delay:    42,
		SubID:    "sub_1",
		RawConfig: map[string]any{
			"reality-opts": map[string]any{
				"public-key": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
				"short-id":   "ab12",
			},
		},
	}

	fp1 := ComputeNodeContentFingerprint(base)
	if len(fp1) != 24 {
		t.Fatalf("expected 24-hex fingerprint, got %q (len=%d)", fp1, len(fp1))
	}

	// Mutable display/telemetry fields MUST NOT change content fingerprint
	renamed := base
	renamed.Name = "Node-US-01 (Renamed)"
	renamed.Delay = 199
	renamed.DelayStatus = "ok"
	renamed.DelayText = "正常"
	if fp2 := ComputeNodeContentFingerprint(renamed); fp2 != fp1 {
		t.Fatalf("display/delay changes mutated fingerprint: %s != %s", fp2, fp1)
	}

	// Mutating Server, Port, UUID, SNI, Network, Path, or Reality PublicKey MUST invalidate fingerprint
	variants := []struct {
		label string
		mut   func(*ProxyNode)
	}{
		{"server", func(p *ProxyNode) { p.Server = "203.0.113.99" }},
		{"port", func(p *ProxyNode) { p.Port = 8443 }},
		{"ports", func(p *ProxyNode) { p.Ports = "20000:30000" }},
		{"uuid", func(p *ProxyNode) { p.UUID = "99999999-2222-3333-4444-555555555555" }},
		{"sni", func(p *ProxyNode) { p.SNI = "alt.example.net" }},
		{"network", func(p *ProxyNode) { p.Network = "grpc" }},
		{"path", func(p *ProxyNode) { p.Path = "/v2" }},
		{"reality_pubkey", func(p *ProxyNode) {
			p.RawConfig = map[string]any{
				"reality-opts": map[string]any{
					"public-key": "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB",
					"short-id":   "ab12",
				},
			}
		}},
	}
	for _, tc := range variants {
		cp := base
		tc.mut(&cp)
		if fpMut := ComputeNodeContentFingerprint(cp); fpMut == fp1 {
			t.Fatalf("mutating %s kept identical fingerprint %s", tc.label, fpMut)
		}
	}
}
