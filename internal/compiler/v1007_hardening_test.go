package compiler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1007_LegacyFakeIPRangeDualCoreSplit(t *testing.T) {
	for _, legacy := range []string{"", "198.18.0.0/15", "198.18.0.1/16", "198.18.0.0/16"} {
		if got := ResolveCoreFakeIPRange(legacy, schema.EngineMihomo); got != "198.18.0.0/16" {
			t.Fatalf("ResolveCoreFakeIPRange(%q, mihomo) = %q, want 198.18.0.0/16", legacy, got)
		}
		if got := ResolveCoreFakeIPRange(legacy, schema.EngineSingbox); got != "198.19.0.0/16" {
			t.Fatalf("ResolveCoreFakeIPRange(%q, singbox) = %q, want 198.19.0.0/16", legacy, got)
		}
	}
	if got := ResolveCoreFakeIPRange("198.20.0.0/16", schema.EngineSingbox); got != "198.20.0.0/16" {
		t.Fatalf("explicit custom CIDR should be preserved, got %q", got)
	}
}

func TestV1007_NTPDirectWhitelistAndSingboxHardening(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.DNS.FakeIPRange = "198.18.0.1/16"
	ir.Proxies = []schema.ProxyNode{
		{
			Name:   "vless-test",
			Type:   "vless",
			Server: "example.com",
			Port:   443,
			UUID:   "11111111-2222-3333-4444-555555555555",
			TLS:    true,
			SNI:    "example.com",
		},
		{
			Name:     "hy2-obfs",
			Type:     "hysteria2",
			Server:   "hy2.example.com",
			Port:     443,
			Password: "secret",
			TLS:      true,
			SNI:      "hy2.example.com",
			RawConfig: map[string]any{
				"obfs":          "salamander",
				"obfs-password": "obfs-pass-123",
			},
		},
		{
			Name:     "hy2-empty-obfs",
			Type:     "hysteria2",
			Server:   "hy2b.example.com",
			Port:     443,
			Password: "secret",
			TLS:      true,
			SNI:      "hy2b.example.com",
			RawConfig: map[string]any{
				"obfs": "salamander",
			},
		},
	}

	mhBytes, err := BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	mhStr := string(mhBytes)
	for _, want := range []string{"ntp.nasa.gov", "time.nist.gov", "time.android.com"} {
		if !strings.Contains(mhStr, want) {
			t.Fatalf("Mihomo config missing NTP direct filter %q", want)
		}
	}

	sbBytes, err := BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	sbStr := string(sbBytes)
	if !strings.Contains(sbStr, `"inet4_range": "198.19.0.0/16"`) {
		t.Fatalf("sing-box should split legacy 198.18.0.1/16 into 198.19.0.0/16")
	}
	for _, want := range []string{"ntp.nasa.gov", "time.nist.gov", "time.android.com"} {
		if !strings.Contains(sbStr, want) {
			t.Fatalf("sing-box config missing NTP direct suffix %q", want)
		}
	}

	var parsed map[string]any
	if err := json.Unmarshal(sbBytes, &parsed); err != nil {
		t.Fatalf("invalid sing-box JSON: %v", err)
	}
	outbounds, _ := parsed["outbounds"].([]any)
	foundVLESS, foundHy2Obfs, foundHy2Empty := false, false, false
	for _, item := range outbounds {
		m, _ := item.(map[string]any)
		switch m["tag"] {
		case "vless-test":
			foundVLESS = true
			if _, hasMPTCP := m["tcp_multi_path"]; hasMPTCP {
				t.Fatal("vless outbound must not enable tcp_multi_path unconditionally")
			}
			if _, hasTFO := m["tcp_fast_open"]; hasTFO {
				t.Fatal("vless outbound must not enable tcp_fast_open unconditionally")
			}
			tlsMap, _ := m["tls"].(map[string]any)
			if tlsMap["handshake_timeout"] != "8s" {
				t.Fatalf("expected tls.handshake_timeout=8s, got %v", tlsMap["handshake_timeout"])
			}
		case "hy2-obfs":
			foundHy2Obfs = true
			obfsMap, _ := m["obfs"].(map[string]any)
			if obfsMap["type"] != "salamander" || obfsMap["password"] != "obfs-pass-123" {
				t.Fatalf("unexpected hy2 obfs map: %+v", obfsMap)
			}
		case "hy2-empty-obfs":
			foundHy2Empty = true
			if _, hasObfs := m["obfs"]; hasObfs {
				t.Fatalf("hy2 without obfs-password must omit obfs block to satisfy sing-box v1.14 check")
			}
		}
	}
	if !foundVLESS || !foundHy2Obfs || !foundHy2Empty {
		t.Fatalf("missing expected outbounds: vless=%v hy2Obfs=%v hy2Empty=%v", foundVLESS, foundHy2Obfs, foundHy2Empty)
	}
}
