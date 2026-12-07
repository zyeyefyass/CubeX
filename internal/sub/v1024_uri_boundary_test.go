package sub

import "testing"

func TestV1024_SocksAndHTTPProxyURIParsing(t *testing.T) {
	cases := []struct {
		name     string
		link     string
		wantType string
		wantHost string
		wantPort int
		wantUser string
		wantPass string
		wantTLS  bool
	}{
		{
			name:     "local socks5 no auth",
			link:     "socks5://127.0.0.1:35230#LocalClient",
			wantType: "socks5",
			wantHost: "127.0.0.1",
			wantPort: 35230,
		},
		{
			name:     "socks base64 credentials",
			link:     "socks://dXNlcjE6cGFzczE=@198.51.100.20:1080#SocksB64",
			wantType: "socks5",
			wantHost: "198.51.100.20",
			wantPort: 1080,
			wantUser: "user1",
			wantPass: "pass1",
		},
		{
			name:     "socks5h plain credentials",
			link:     "socks5h://alice:s3cr3t@proxy.example.net:1081#Socks5h",
			wantType: "socks5",
			wantHost: "proxy.example.net",
			wantPort: 1081,
			wantUser: "alice",
			wantPass: "s3cr3t",
		},
		{
			name:     "http local mixed port",
			link:     "http://127.0.0.1:35230#HTTPMixed",
			wantType: "http",
			wantHost: "127.0.0.1",
			wantPort: 35230,
		},
		{
			name:     "https proxy with sni and insecure",
			link:     "https://bob:pw@203.0.113.45:8443/?sni=edge.example.com&insecure=1#HTTPSProxy",
			wantType: "http",
			wantHost: "203.0.113.45",
			wantPort: 8443,
			wantUser: "bob",
			wantPass: "pw",
			wantTLS:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node, err := ParseURILink(tc.link)
			if err != nil {
				t.Fatalf("ParseURILink(%q) unexpected error: %v", tc.link, err)
			}
			if node.Type != tc.wantType || node.Server != tc.wantHost || node.Port != tc.wantPort {
				t.Fatalf("got (%s %s:%d), want (%s %s:%d)", node.Type, node.Server, node.Port, tc.wantType, tc.wantHost, tc.wantPort)
			}
			if tc.wantUser != "" {
				gotU, _ := node.RawConfig["username"].(string)
				if gotU != tc.wantUser {
					t.Fatalf("got username=%q want %q", gotU, tc.wantUser)
				}
			}
			if tc.wantPass != "" && node.Password != tc.wantPass {
				t.Fatalf("got password=%q want %q", node.Password, tc.wantPass)
			}
			if node.TLS != tc.wantTLS {
				t.Fatalf("got TLS=%v want %v", node.TLS, tc.wantTLS)
			}
		})
	}
}

func TestV1024_SubscriptionURLStrictAntiConfusionBoundary(t *testing.T) {
	nonProxyURLs := []string{
		"https://example.com/api/v1/client/subscribe?token=abc123",
		"https://sub.example.com:8443/api/v1/client/subscribe?token=xyz",
		"http://sub.example.com:2053/sub/abc",
		"https://example.com",
		"http://example.com/clash.yaml",
		"http://198.51.100.10:8080/?token=sub123",
		"socks5://missing-port.example.com",
	}

	for _, raw := range nonProxyURLs {
		node, err := ParseURILink(raw)
		if err == nil && node.Type != "" {
			t.Fatalf("URL %q must NOT parse as proxy node, but parsed as %+v", raw, node)
		}
	}
}
