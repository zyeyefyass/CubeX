package compiler_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func TestSanitizeNodeRawConfigNestedTransports(t *testing.T) {
	raw := map[string]any{
		"name":    []any{"Dirty-WS-Node"},
		"type":    "vless",
		"server":  []string{" 198.51.100.10 "},
		"port":    []any{"443"},
		"network": []any{"ws"},
		"ws-opts": map[string]any{
			"path": []any{"/ws-dirty"},
			"headers": map[string]any{
				"host":       []any{"lower.example.com"},
				"Host":       []any{"canonical.example.com"},
				"User-Agent": []string{"CustomUA/1.0"},
			},
		},
		"httpupgrade-opts": map[string]any{
			"path": []any{"/upgrade"},
			"host": []any{"hu.example.com"},
			"headers": map[string]any{
				"Host": []any{"hu-hdr.example.com"},
			},
		},
		"xhttp-opts": map[string]any{
			"path": []any{"/xhttp"},
			"host": []any{"xh.example.com"},
			"mode": []any{"auto"},
		},
		"grpc-opts": map[string]any{
			"grpc-service-name": []any{"grpc.Service"},
		},
		"reality-opts": map[string]any{
			"public-key": []any{"pubkey123"},
			"short-id":   []any{"ab12"},
			"spider-x":   []any{"/"},
		},
		"h2-opts": map[string]any{
			"host": "h2.example.com",
			"path": []any{"/h2"},
		},
		"http-opts": map[string]any{
			"method": []any{"GET"},
			"path":   "/http-path",
			"headers": map[string]any{
				"host": []any{"http.example.com"},
			},
		},
	}

	clean := compiler.SanitizeNodeRawConfig(raw)

	wsOpts := clean["ws-opts"].(map[string]any)
	if wsOpts["path"] != "/ws-dirty" {
		t.Fatalf("expected scalar ws path, got %#v", wsOpts["path"])
	}
	wsHeaders := wsOpts["headers"].(map[string]any)
	if wsHeaders["Host"] != "canonical.example.com" {
		t.Fatalf("expected canonical Host string, got %#v", wsHeaders["Host"])
	}
	if _, dup := wsHeaders["host"]; dup {
		t.Fatalf("expected lowercase host key deduplicated into Host, got %#v", wsHeaders)
	}
	if wsHeaders["User-Agent"] != "CustomUA/1.0" {
		t.Fatalf("expected scalar User-Agent, got %#v", wsHeaders["User-Agent"])
	}

	huOpts := clean["httpupgrade-opts"].(map[string]any)
	if huOpts["host"] != "hu.example.com" || huOpts["path"] != "/upgrade" {
		t.Fatalf("expected scalar httpupgrade fields, got %#v", huOpts)
	}

	xhOpts := clean["xhttp-opts"].(map[string]any)
	if xhOpts["mode"] != "auto" || xhOpts["host"] != "xh.example.com" {
		t.Fatalf("expected scalar xhttp fields, got %#v", xhOpts)
	}

	grpcOpts := clean["grpc-opts"].(map[string]any)
	if grpcOpts["grpc-service-name"] != "grpc.Service" {
		t.Fatalf("expected scalar grpc service name, got %#v", grpcOpts)
	}

	realityOpts := clean["reality-opts"].(map[string]any)
	if realityOpts["public-key"] != "pubkey123" || realityOpts["short-id"] != "ab12" {
		t.Fatalf("expected scalar reality-opts fields, got %#v", realityOpts)
	}

	// Preserve []string semantics for h2-opts.host and http-opts
	h2Opts := clean["h2-opts"].(map[string]any)
	h2Hosts, ok := h2Opts["host"].([]string)
	if !ok || len(h2Hosts) != 1 || h2Hosts[0] != "h2.example.com" {
		t.Fatalf("expected h2-opts.host preserved as []string, got %#v", h2Opts["host"])
	}
	httpOpts := clean["http-opts"].(map[string]any)
	if httpOpts["method"] != "GET" {
		t.Fatalf("expected scalar http method, got %#v", httpOpts["method"])
	}
	httpPaths, ok := httpOpts["path"].([]string)
	if !ok || len(httpPaths) != 1 || httpPaths[0] != "/http-path" {
		t.Fatalf("expected http-opts.path preserved as []string, got %#v", httpOpts["path"])
	}
	httpHdrs := httpOpts["headers"].(map[string]any)
	httpHosts, ok := httpHdrs["Host"].([]string)
	if !ok || len(httpHosts) != 1 || httpHosts[0] != "http.example.com" {
		t.Fatalf("expected http-opts.headers.Host as []string, got %#v", httpHdrs["Host"])
	}
}

func TestDualCoreCompileHandlesArrayWSHeadersHost(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{
			Name:    "Issue21-WS-ArrayHost",
			Type:    "vmess",
			Server:  "198.51.100.20",
			Port:    443,
			UUID:    "11111111-2222-3333-4444-555555555555",
			Network: "ws",
			Path:    "/cdn-ws",
			TLS:     true,
			RawConfig: map[string]any{
				"name":    "Issue21-WS-ArrayHost",
				"type":    "vmess",
				"server":  "198.51.100.20",
				"port":    443,
				"uuid":    "11111111-2222-3333-4444-555555555555",
				"alterId": 0,
				"cipher":  "auto",
				"network": "ws",
				"tls":     true,
				"ws-opts": map[string]any{
					"path": []any{"/cdn-ws"},
					"headers": map[string]any{
						"Host": []any{"ws.example.com"},
					},
				},
			},
		},
		{
			Name:    "Issue21-HTTPUpgrade-ArrayHost",
			Type:    "vless",
			Server:  "198.51.100.21",
			Port:    443,
			UUID:    "11111111-2222-3333-4444-555555555556",
			Network: "httpupgrade",
			Path:    "/hu",
			TLS:     true,
			RawConfig: map[string]any{
				"name":    "Issue21-HTTPUpgrade-ArrayHost",
				"type":    "vless",
				"server":  "198.51.100.21",
				"port":    443,
				"uuid":    "11111111-2222-3333-4444-555555555556",
				"network": "httpupgrade",
				"tls":     true,
				"httpupgrade-opts": map[string]any{
					"path": []any{"/hu"},
					"host": []any{"hu.example.com"},
					"headers": map[string]any{
						"host": []any{"hu-hdr.example.com"},
					},
				},
			},
		},
	}

	// 1. Mihomo compilation must produce string Host, never YAML sequence
	mhYAML, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhDoc map[string]any
	if err := yaml.Unmarshal(mhYAML, &mhDoc); err != nil {
		t.Fatalf("unmarshal Mihomo YAML: %v", err)
	}
	proxies, _ := mhDoc["proxies"].([]any)
	if len(proxies) < 2 {
		t.Fatalf("expected 2 Mihomo proxies, got %d", len(proxies))
	}
	p0 := proxies[0].(map[string]any)
	wsOpts := p0["ws-opts"].(map[string]any)
	wsHdrs := wsOpts["headers"].(map[string]any)
	hostStr, ok := wsHdrs["Host"].(string)
	if !ok || hostStr != "ws.example.com" {
		t.Fatalf("Mihomo ws-opts.headers.Host must be scalar string ws.example.com, got %#v", wsHdrs["Host"])
	}

	// 2. sing-box compilation must produce clean string "ws.example.com", never "[ws.example.com]"
	sbJSON, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	if strings.Contains(string(sbJSON), "[ws.example.com]") || strings.Contains(string(sbJSON), "[hu.example.com]") {
		t.Fatalf("sing-box output contains Go slice stringification artifact: %s", string(sbJSON))
	}
	var sbDoc map[string]any
	if err := json.Unmarshal(sbJSON, &sbDoc); err != nil {
		t.Fatalf("unmarshal sing-box JSON: %v", err)
	}
	outbounds, _ := sbDoc["outbounds"].([]any)
	foundWS := false
	foundHU := false
	for _, rawOB := range outbounds {
		ob, _ := rawOB.(map[string]any)
		switch ob["tag"] {
		case "Issue21-WS-ArrayHost":
			tr := ob["transport"].(map[string]any)
			hdrs := tr["headers"].(map[string]any)
			if hdrs["Host"] != "ws.example.com" || tr["path"] != "/cdn-ws" {
				t.Fatalf("unexpected sing-box WS transport: %#v", tr)
			}
			foundWS = true
		case "Issue21-HTTPUpgrade-ArrayHost":
			tr := ob["transport"].(map[string]any)
			hdrs := tr["headers"].(map[string]any)
			if tr["host"] != "hu.example.com" || hdrs["Host"] != "hu-hdr.example.com" {
				t.Fatalf("unexpected sing-box httpupgrade transport: %#v", tr)
			}
			foundHU = true
		}
	}
	if !foundWS || !foundHU {
		t.Fatalf("expected both test nodes in sing-box outbounds, foundWS=%v foundHU=%v", foundWS, foundHU)
	}
}
