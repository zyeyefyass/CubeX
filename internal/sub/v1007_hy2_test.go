package sub

import "testing"

func TestV1007_ParseHysteria2ExtendedParams(t *testing.T) {
	uri := "hysteria2://my-pass@hy2.example.com:8443/?sni=sni.example.com&insecure=1&obfs=salamander&obfs-password=obfs-sec&alpn=h3,h2&pinSHA256=sha256/abcdef123456&mport=20000-30000#hy2-node"
	nodes, err := ParseSubscription([]byte(uri))
	if err != nil {
		t.Fatalf("ParseContent failed: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	n := nodes[0]
	if n.Type != "hysteria2" || n.Password != "my-pass" || n.SNI != "sni.example.com" || !n.SkipCertVerify {
		t.Fatalf("unexpected base fields: %+v", n)
	}
	if n.Ports != "20000-30000" {
		t.Fatalf("expected ports 20000-30000, got %q", n.Ports)
	}
	if len(n.ALPN) != 2 || n.ALPN[0] != "h3" || n.ALPN[1] != "h2" {
		t.Fatalf("unexpected ALPN: %+v", n.ALPN)
	}
	if n.RawConfig["obfs"] != "salamander" || n.RawConfig["obfs-password"] != "obfs-sec" {
		t.Fatalf("missing obfs fields in RawConfig: %+v", n.RawConfig)
	}
	if n.RawConfig["fingerprint"] != "sha256/abcdef123456" {
		t.Fatalf("missing pinSHA256 fingerprint in RawConfig: %+v", n.RawConfig)
	}
}
