package engine

import (
	"encoding/binary"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestDecideMBBStrategy_MemoryTiers(t *testing.T) {
	t.Setenv("CUBEX_MBB_DRAIN_SEC", "")

	sHigh := decideMBBStrategy(1024, 600)
	if !sHigh.Parallel || sHigh.DrainDuration != 25*time.Second {
		t.Fatalf("expected 1024MB -> parallel 25s drain, got %+v", sHigh)
	}

	sMidOK := decideMBBStrategy(384, 150)
	if !sMidOK.Parallel || sMidOK.DrainDuration != 8*time.Second {
		t.Fatalf("expected 384MB/150MB avail -> parallel 8s drain, got %+v", sMidOK)
	}

	sMidLow := decideMBBStrategy(384, 90)
	if sMidLow.Parallel {
		t.Fatalf("expected 384MB/90MB avail -> fallback non-parallel, got %+v", sMidLow)
	}

	s256 := decideMBBStrategy(256, 180)
	if s256.Parallel {
		t.Fatalf("expected <=256MB -> fallback non-parallel for 0 OOM, got %+v", s256)
	}
}

func startMockUDPResponder(t *testing.T, replyTag byte) (string, func()) {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("mock udp listen: %v", err)
	}
	stop := make(chan struct{})
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				select {
				case <-stop:
					return
				default:
					return
				}
			}
			if n < 12 {
				continue
			}
			resp := make([]byte, n+1)
			copy(resp, buf[:n])
			// Set QR response bit
			binary.BigEndian.PutUint16(resp[2:4], 0x8180)
			resp[n] = replyTag
			_, _ = conn.WriteToUDP(resp, addr)
		}
	}()
	return conn.LocalAddr().String(), func() {
		close(stop)
		_ = conn.Close()
	}
}

func startMockTCPServer(t *testing.T, prefix byte) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("mock tcp listen: %v", err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 64)
				for {
					n, err := conn.Read(buf)
					if err != nil {
						return
					}
					out := append([]byte{prefix}, buf[:n]...)
					_, _ = conn.Write(out)
				}
			}(c)
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close() }
}

func TestFrontDispatcher_AtomicDNSSwitchAndLongLivedTCPDrain(t *testing.T) {
	dnsA, closeDNSA := startMockUDPResponder(t, 'A')
	defer closeDNSA()
	dnsB, closeDNSB := startMockUDPResponder(t, 'B')
	defer closeDNSB()

	tcpA, closeTCPA := startMockTCPServer(t, 'A')
	defer closeTCPA()
	tcpB, closeTCPB := startMockTCPServer(t, 'B')
	defer closeTCPB()

	disp := NewFrontDispatcher()
	if err := disp.StartWithAddrs("127.0.0.1:0", "127.0.0.1:0", "127.0.0.1:0"); err != nil {
		t.Fatalf("FrontDispatcher start failed: %v", err)
	}
	defer disp.Close()

	disp.SetUpstreams(dnsA, tcpA, tcpA)
	frontDNS, frontMixed, _ := disp.LocalAddrs()

	// 1. Open a long-lived TCP stream on MixedPort while pointing to slot A
	longConn, err := net.DialTimeout("tcp", frontMixed, time.Second)
	if err != nil {
		t.Fatalf("dial frontMixed: %v", err)
	}
	defer longConn.Close()
	_, _ = longConn.Write([]byte("hi"))
	buf := make([]byte, 16)
	n, err := longConn.Read(buf)
	if err != nil || string(buf[:n]) != "Ahi" {
		t.Fatalf("expected slot A echo 'Ahi', got %q err=%v", string(buf[:n]), err)
	}

	// 2. Verify DNS goes to A, then atomically flip upstream to B!
	if !probeInternalDNS(frontDNS, time.Second) {
		t.Fatalf("DNS probe through FrontDispatcher to slot A failed")
	}
	disp.SetUpstreams(dnsB, tcpB, tcpB)

	// 3. Long-lived TCP connection MUST remain alive on draining slot A (ZERO disconnect!)
	_, _ = longConn.Write([]byte("2"))
	n, err = longConn.Read(buf)
	if err != nil || string(buf[:n]) != "A2" {
		t.Fatalf("existing TCP connection broke or corrupted after atomic flip: got %q err=%v", string(buf[:n]), err)
	}

	// 4. New TCP connection MUST route immediately to slot B!
	newConn, err := net.DialTimeout("tcp", frontMixed, time.Second)
	if err != nil {
		t.Fatalf("dial new frontMixed: %v", err)
	}
	defer newConn.Close()
	_, _ = newConn.Write([]byte("new"))
	n, err = newConn.Read(buf)
	if err != nil || string(buf[:n]) != "Bnew" {
		t.Fatalf("new TCP connection should hit slot B ('Bnew'), got %q err=%v", string(buf[:n]), err)
	}

	// 5. Micro-buffer retry test (<=300ms): point DNS to dead port, enable fallback buffering, then restore within 120ms
	disp.SetFallbackBuffering(true)
	disp.SetUpstreams("127.0.0.1:1", tcpB, tcpB)
	var restored atomic.Bool
	go func() {
		time.Sleep(110 * time.Millisecond)
		disp.SetUpstreams(dnsB, tcpB, tcpB)
		restored.Store(true)
	}()
	if !probeInternalDNS(frontDNS, time.Second) {
		t.Fatalf("DNS micro-buffer retry failed during brief fallback cutover (restored=%v)", restored.Load())
	}
	disp.SetFallbackBuffering(false)
	_ = io.EOF
}
