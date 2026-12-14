package openwrt

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func startMockKeyboardInteractiveSSHServer(t *testing.T, expectedPassword string, probeOutput string) (host string, port int, closeFn func()) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa generate: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}

	cfg := &ssh.ServerConfig{
		// Explicitly do NOT set PasswordCallback to ensure KeyboardInteractive is exercised.
		KeyboardInteractiveCallback: func(conn ssh.ConnMetadata, client ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			answers, qErr := client(conn.User(), "", []string{"Password: "}, []bool{false})
			if qErr != nil {
				return nil, qErr
			}
			if len(answers) != 1 || answers[0] != expectedPassword {
				return nil, fmt.Errorf("bad keyboard-interactive password")
			}
			return nil, nil
		},
	}
	cfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	go func() {
		for {
			c, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, chans, reqs, hErr := ssh.NewServerConn(conn, cfg)
				if hErr != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for newChan := range chans {
					if newChan.ChannelType() != "session" {
						_ = newChan.Reject(ssh.UnknownChannelType, "unknown")
						continue
					}
					ch, sReqs, err := newChan.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range sReqs {
							if req.Type == "exec" {
								if req.WantReply {
									_ = req.Reply(true, nil)
								}
								_, _ = ch.Write([]byte(probeOutput))
								var exitStatus [4]byte
								binary.BigEndian.PutUint32(exitStatus[:], 0)
								_, _ = ch.SendRequest("exit-status", false, exitStatus[:])
								return
							}
							if req.WantReply {
								_ = req.Reply(false, nil)
							}
						}
					}()
				}
			}(c)
		}
	}()

	h, pStr, _ := net.SplitHostPort(ln.Addr().String())
	pInt, _ := strconv.Atoi(pStr)
	return h, pInt, func() { _ = ln.Close() }
}

func TestOpenWrtProbe_KeyboardInteractiveAndCustomDistro(t *testing.T) {
	// Simulate OpenWrt 25.12 / custom fork (e.g. OprX_oR) where DISTRIB_DESCRIPTION lacks "OpenWrt" literal,
	// yet uci + fw4 + system board JSON prove it is an OpenWrt derivative.
	customOut := strings.Join([]string{
		"DISTRIB_ID='CustomFork'\nDISTRIB_DESCRIPTION='OprX_oR 25.12-custom'\nCUBEX_HAS_UCI=1",
		"6.6.73",
		"router-gw",
		"MemTotal:        524288 kB\nMemFree:         262144 kB",
		"firewall4",
		`{"release":{"description":"OprX_oR 25.12 r28000"}}`,
	}, "\n---SPLIT---\n")

	host, port, shutdown := startMockKeyboardInteractiveSSHServer(t, "pass1234", customOut)
	defer shutdown()

	cli := NewClient(Config{
		Host:     host,
		Port:     port,
		User:     "root",
		Password: "pass1234",
	})

	info, err := cli.probeViaSSH()
	if err != nil {
		t.Fatalf("expected custom OpenWrt fork with KeyboardInteractive SSH to succeed, got: %v", err)
	}
	if !strings.Contains(info.Release, "OprX_oR") {
		t.Fatalf("expected Release parsed from ubus/distro, got %q", info.Release)
	}
	if info.FirewallVer != "firewall4" || info.Hostname != "router-gw" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestOpenWrtProbe_RejectsNonOpenWrtLinux(t *testing.T) {
	nonOwrtOut := strings.Join([]string{
		"NAME=\"Debian GNU/Linux\"\nPRETTY_NAME=\"Debian GNU/Linux 12\"",
		"6.1.0-amd64",
		"debian-box",
		"MemTotal:        1048576 kB",
		"firewall3",
		"",
	}, "\n---SPLIT---\n")

	host, port, shutdown := startMockKeyboardInteractiveSSHServer(t, "pass1234", nonOwrtOut)
	defer shutdown()

	cli := NewClient(Config{
		Host:     host,
		Port:     port,
		User:     "root",
		Password: "pass1234",
	})

	if _, err := cli.probeViaSSH(); err == nil || !strings.Contains(err.Error(), "not an OpenWrt system") {
		t.Fatalf("expected non-OpenWrt Linux host rejected, got err=%v", err)
	}
}
