package sub_test

import (
	"testing"

	"github.com/zyeyefyass/CubeX/internal/sub"
)

func TestParseSubscriptionSanitizesArrayTransportHeaders(t *testing.T) {
	dirtyYAML := []byte(`proxies:
  - name: Dirty-Sub-WS
    type: vless
    server: 198.51.100.30
    port: 443
    uuid: 11111111-2222-3333-4444-555555555555
    network: ws
    tls: true
    ws-opts:
      path:
        - /edge-ws
      headers:
        Host:
          - edge.example.com
`)
	nodes, err := sub.ParseSubscription(dirtyYAML)
	if err != nil {
		t.Fatalf("ParseSubscription YAML failed: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("expected 1 parsed node, got %d", len(nodes))
	}
	if nodes[0].Path != "/edge-ws" {
		t.Fatalf("expected scalar node.Path /edge-ws, got %q", nodes[0].Path)
	}
	wsOpts := nodes[0].RawConfig["ws-opts"].(map[string]any)
	hdrs := wsOpts["headers"].(map[string]any)
	if hdrs["Host"] != "edge.example.com" {
		t.Fatalf("expected sanitized string Host edge.example.com, got %#v", hdrs["Host"])
	}

	dirtySB := []byte(`{
  "outbounds": [
    {
      "tag": "Dirty-SB-WS",
      "type": "vless",
      "server": "198.51.100.31",
      "server_port": 443,
      "uuid": "11111111-2222-3333-4444-555555555557",
      "transport": {
        "type": "ws",
        "path": ["/sb-ws"],
        "headers": {
          "host": ["sb.example.com"]
        }
      }
    }
  ]
}`)
	sbNodes, err := sub.ParseSubscription(dirtySB)
	if err != nil {
		t.Fatalf("ParseSubscription sing-box JSON failed: %v", err)
	}
	if len(sbNodes) != 1 || sbNodes[0].Path != "/sb-ws" {
		t.Fatalf("unexpected sing-box parsed node: %#v", sbNodes)
	}
	tr := sbNodes[0].RawConfig["transport"].(map[string]any)
	trHdrs := tr["headers"].(map[string]any)
	if trHdrs["Host"] != "sb.example.com" {
		t.Fatalf("expected normalized Host sb.example.com, got %#v", trHdrs["Host"])
	}
}
