package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"github.com/zyeyefyass/CubeX/internal/sub"
)

func TestV1022_SingboxSlotCacheDBIsolation(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "Node-US-01", Type: "vless", Server: "203.0.113.10", Port: 443, UUID: "11111111-1111-1111-1111-111111111111", TLS: true},
	}

	optsA := compiler.DefaultSlotOptions("a")
	optsB := compiler.DefaultSlotOptions("b")
	rawA, err := compiler.BuildSingBoxWithSlot(ir, &optsA)
	if err != nil {
		t.Fatalf("BuildSingBoxWithSlot(a) failed: %v", err)
	}
	rawB, err := compiler.BuildSingBoxWithSlot(ir, &optsB)
	if err != nil {
		t.Fatalf("BuildSingBoxWithSlot(b) failed: %v", err)
	}

	strA := string(rawA)
	strB := string(rawB)
	if !strings.Contains(strA, "singbox_cache.slot-a.db") {
		t.Fatalf("slot-a config missing singbox_cache.slot-a.db")
	}
	if !strings.Contains(strB, "singbox_cache.slot-b.db") {
		t.Fatalf("slot-b config missing singbox_cache.slot-b.db")
	}
	if strings.Contains(strA, "singbox_cache.slot-b.db") || strings.Contains(strB, "singbox_cache.slot-a.db") {
		t.Fatalf("slot cache_file paths leaked across slots")
	}

	etcDir := t.TempDir()
	for _, fn := range []string{"singbox_cache.db", "singbox_cache.slot-a.db", "singbox_cache.slot-b.db"} {
		if err := os.WriteFile(filepath.Join(etcDir, fn), []byte("dummy"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	removed := purgeTargetStaleFakeIPCache(etcDir, schema.EngineSingbox)
	if len(removed) != 3 {
		t.Fatalf("expected 3 cache db files purged, got %v", removed)
	}
}

func TestV1022_CoreProcDiagFilteringAndChineseReason(t *testing.T) {
	diag := &coreProcDiag{}
	diag.record("stdout", "FATAL[0001] listen tcp 127.0.0.1:7890: bind: address already in use")
	diag.record("stdout", "INFO[0010] outbound/vless[Node-US-01]: outbound connection to example.org:443")
	diag.record("stderr", "INFO[0011] outbound/direct[DIRECT]: outbound connection to www.gstatic.com:443")

	got := TranslateCoreErrorToChinese(diag.summarize())
	if strings.Contains(got, "www.gstatic.com") {
		t.Fatalf("expected routine outbound connection log filtered out, got: %s", got)
	}
	if !strings.Contains(got, "端口被占用") || !strings.Contains(got, "address already in use") {
		t.Fatalf("expected pure Chinese attribution + original bind error, got: %s", got)
	}
}

func TestV1022_SingboxAndMihomoProtocolSymmetryCheck(t *testing.T) {
	anyNode, err := sub.ParseURILink("anytls://secret-pass@203.0.113.21:443?sni=edge.example.com&alpn=h2,http/1.1&fp=chrome#Node-SG-AnyTLS")
	if err != nil {
		t.Fatalf("ParseURILink(anytls) failed: %v", err)
	}
	hy2Node, err := sub.ParseURILink("hysteria2://hy-pass@203.0.113.22:443?sni=hy.example.com&mport=20000-20050#Node-JP-Hy2")
	if err != nil {
		t.Fatalf("ParseURILink(hysteria2) failed: %v", err)
	}
	vlessNode, err := sub.ParseURILink("vless://22222222-2222-2222-2222-222222222222@203.0.113.23:443?security=reality&sni=cdn.example.net&fp=chrome&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&sid=1a2b&flow=xtls-rprx-vision#Node-US-VLESS")
	if err != nil {
		t.Fatalf("ParseURILink(vless) failed: %v", err)
	}

	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{anyNode, hy2Node, vlessNode}
	sbJSON, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	mhYAML, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}

	sbStr := string(sbJSON)
	mhStr := string(mhYAML)
	if !strings.Contains(sbStr, `"server_ports"`) || !strings.Contains(sbStr, "20000:20050") {
		t.Fatalf("sing-box hysteria2 port hopping missing")
	}
	if !strings.Contains(mhStr, "ports: 20000-20050") {
		t.Fatalf("mihomo hysteria2 port hopping missing")
	}
	if !strings.Contains(sbStr, `"type": "anytls"`) || !strings.Contains(mhStr, "type: anytls") {
		t.Fatalf("anytls outbound symmetry check failed")
	}
	if !strings.Contains(sbStr, `"utls"`) || !strings.Contains(mhStr, "client-fingerprint: chrome") {
		t.Fatalf("uTLS fingerprint symmetry check failed")
	}

	sbBin := filepath.Join("..", "..", "bin", "sing-box.exe")
	etcDir := filepath.Join("..", "..", "etc")
	if _, statErr := os.Stat(sbBin); statErr == nil {
		if _, rulesErr := os.Stat(filepath.Join(etcDir, "rules")); rulesErr == nil {
			tmpDir := t.TempDir()
			cfgPath := filepath.Join(tmpDir, "config.json")
			if err := os.WriteFile(cfgPath, sbJSON, 0600); err != nil {
				t.Fatal(err)
			}
			out, checkErr := exec.Command(sbBin, "check", "-c", cfgPath, "-D", etcDir).CombinedOutput()
			if checkErr != nil {
				t.Fatalf("sing-box check failed: %v (%s)", checkErr, string(out))
			}
			if strings.Contains(strings.ToLower(string(out)), "deprecated") {
				t.Fatalf("sing-box v1.14.8 emitted DEPRECATED warning: %s", string(out))
			}
		}
	}
}
