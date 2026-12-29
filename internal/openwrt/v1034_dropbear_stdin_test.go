package openwrt

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestV1034_AllSixScriptsUseShSAndStdin(t *testing.T) {
	type call struct {
		cmd   string
		stdin string
	}
	cases := []struct {
		name     string
		preserve bool
		tg       bool
		minLen   int
		invokeFn func(c *Client) error
	}{
		{
			name:     "ApplyBypass_TG_On_DefaultDHCP",
			preserve: false,
			tg:       true,
			minLen:   9001,
			invokeFn: func(c *Client) error {
				_, err := c.ApplyBypass("192.0.2.253")
				return err
			},
		},
		{
			name:     "ApplyBypass_TG_On_PreserveDHCP",
			preserve: true,
			tg:       true,
			minLen:   9001,
			invokeFn: func(c *Client) error {
				_, err := c.ApplyBypass("192.0.2.253")
				return err
			},
		},
		{
			name:     "ApplyFirewall_TG_On",
			preserve: false,
			tg:       true,
			minLen:   7000,
			invokeFn: func(c *Client) error {
				_, err := c.ApplyFirewall()
				return err
			},
		},
		{
			name:     "RemoveBypass",
			preserve: false,
			tg:       true,
			minLen:   3000,
			invokeFn: func(c *Client) error {
				_, err := c.RemoveBypass("223.5.5.5")
				return err
			},
		},
		{
			name:     "ApplyIPv6Hardening",
			preserve: false,
			tg:       true,
			minLen:   500,
			invokeFn: func(c *Client) error {
				_, err := c.ApplyIPv6Hardening()
				return err
			},
		},
		{
			name:     "InspectRouting",
			preserve: false,
			tg:       true,
			minLen:   200,
			invokeFn: func(c *Client) error {
				_, _, _, err := c.InspectRouting("192.0.2.253")
				return err
			},
		},
		{
			name:     "probeViaSSH",
			preserve: false,
			tg:       true,
			minLen:   200,
			invokeFn: func(c *Client) error {
				_, err := c.probeViaSSH()
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tgVal := tc.tg
			var calls []call
			cli := NewClient(Config{
				Host:               "198.51.100.1",
				Port:               22,
				User:               "root",
				Password:           "pw",
				PreserveHostDHCP:   tc.preserve,
				RouteTelegramCIDRs: &tgVal,
			})
			cli.sshExec = func(cmd, stdin string, timeout time.Duration) (string, error) {
				calls = append(calls, call{cmd: cmd, stdin: stdin})
				return "CUBEX_HAS_UCI=1\nFW_MODE:firewall4\nROUTE_OK\nDNS_OK\n---SPLIT---\n6.6\n---SPLIT---\nrouter\n---SPLIT---\nMemTotal: 512000 kB\n---SPLIT---\nfirewall4\n---SPLIT---\n{}", nil
			}
			if err := tc.invokeFn(cli); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(calls) != 1 {
				t.Fatalf("expected 1 ssh call, got %d", len(calls))
			}
			got := calls[0]
			if got.cmd != "sh -s" {
				t.Fatalf("expected cmd='sh -s', got %q (len=%d)", got.cmd, len(got.cmd))
			}
			if !strings.HasSuffix(got.stdin, "\n") {
				t.Fatalf("expected stdin script to end with newline for BusyBox ash safety")
			}
			if len(got.stdin) < tc.minLen {
				t.Fatalf("expected stdin len >= %d, got %d", tc.minLen, len(got.stdin))
			}
			for _, svc := range []string{"/etc/init.d/dnsmasq reload ", "/etc/init.d/cubex-watchdog restart ", "/usr/sbin/mwan3 restart ", "/etc/init.d/firewall reload ", "/etc/init.d/odhcpd restart "} {
				if idx := strings.Index(got.stdin, svc); idx >= 0 {
					lineEnd := strings.IndexByte(got.stdin[idx:], '\n')
					line := got.stdin[idx:]
					if lineEnd >= 0 {
						line = got.stdin[idx : idx+lineEnd]
					}
					if !strings.Contains(line, "</dev/null") {
						t.Fatalf("expected %q to redirect stdin </dev/null, got line: %s", svc, line)
					}
				}
			}
		})
	}
}

func TestV1034_ApplyBypassErrorClassification(t *testing.T) {
	t.Run("EmptyEOFUsesNeutralMessage", func(t *testing.T) {
		cli := NewClient(Config{Host: "198.51.100.1", Port: 22, User: "root", Password: "pw"})
		cli.sshExec = func(cmd, stdin string, timeout time.Duration) (string, error) {
			return "", fmt.Errorf("command execution error: EOF ()")
		}
		_, err := cli.ApplyBypass("192.0.2.253")
		if err == nil {
			t.Fatalf("expected EOF error")
		}
		msg := err.Error()
		if strings.Contains(msg, "Padavan") || strings.Contains(msg, "老毛子") {
			t.Fatalf("expected neutral EOF message without blaming Padavan, got: %s", msg)
		}
		if !strings.Contains(msg, "logread") || !strings.Contains(msg, "sh -s") {
			t.Fatalf("expected logread and sh -s guidance in EOF message, got: %s", msg)
		}
	})

	t.Run("MissingUCIRetainsNonOpenWrtHint", func(t *testing.T) {
		cli := NewClient(Config{Host: "198.51.100.1", Port: 22, User: "root", Password: "pw"})
		cli.sshExec = func(cmd, stdin string, timeout time.Duration) (string, error) {
			return "CUBEX_ERR_NO_UCI: missing uci", fmt.Errorf("exit status 127")
		}
		_, err := cli.ApplyBypass("192.0.2.253")
		if err == nil {
			t.Fatalf("expected missing uci error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "uci") || !strings.Contains(msg, "非标准 OpenWrt") {
			t.Fatalf("expected missing uci non-OpenWrt hint, got: %s", msg)
		}
	})
}

func TestV1034_FetchLANClientsStaysShortExec(t *testing.T) {
	cli := NewClient(Config{Host: "198.51.100.1", Port: 22, User: "root", Password: "pw"})
	var gotCmd, gotStdin string
	cli.sshExec = func(cmd, stdin string, timeout time.Duration) (string, error) {
		gotCmd = cmd
		gotStdin = stdin
		return "---ARP---", nil
	}
	if _, err := cli.FetchLANClients(10); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotCmd == "" || gotStdin != "" {
		t.Fatalf("expected short exec without stdin, got cmd=%q stdin=%q", gotCmd, gotStdin)
	}
}
