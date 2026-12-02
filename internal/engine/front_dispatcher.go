package engine

import (
	"encoding/binary"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zyeyefyass/CubeX/internal/netutil"
)

// FrontDispatcher 由 cubexd 常驻托管宿主机外部 :53 (UDP+TCP)、:7890 (Mixed TCP) 与 :9090 (Clash API TCP) 监听套接字，
// 通过原子上游指针实现 Make-Before-Break 零断流热切：存量长连接继续在旧槽排空，新连接毫秒级切换至新槽，彻底消除 address already in use。
type FrontDispatcher struct {
	mu      sync.Mutex
	started bool
	closed  bool

	dnsUDPConn *net.UDPConn
	dnsTCPList net.Listener
	mixedList  net.Listener
	clashList  net.Listener

	dnsUpstream   atomic.Pointer[string]
	mixedUpstream atomic.Pointer[string]
	clashUpstream atomic.Pointer[string]

	// 低内存退避切核期间开启微缓冲重试（<=300ms），保证 :53 DNS 零超时
	fallbackBuffering atomic.Bool

	stopCh chan struct{}
}

// NewFrontDispatcher 创建一个尚未绑定的前置分派器实例
func NewFrontDispatcher() *FrontDispatcher {
	return &FrontDispatcher{
		stopCh: make(chan struct{}),
	}
}

// StartWithAddrs 绑定指定的外部监听地址（生产为 :53 / :7890 / :9090，单测可使用 127.0.0.1:0）
func (d *FrontDispatcher) StartWithAddrs(dnsAddr, mixedAddr, clashAddr string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.started {
		return nil
	}
	if d.closed {
		d.stopCh = make(chan struct{})
		d.closed = false
	}

	var udpConn *net.UDPConn
	var dnsTCP, mixedLn, clashLn net.Listener
	cleanup := func() {
		if udpConn != nil {
			_ = udpConn.Close()
		}
		if dnsTCP != nil {
			_ = dnsTCP.Close()
		}
		if mixedLn != nil {
			_ = mixedLn.Close()
		}
		if clashLn != nil {
			_ = clashLn.Close()
		}
	}

	if dnsAddr != "" {
		uAddr, err := net.ResolveUDPAddr("udp", dnsAddr)
		if err != nil {
			return err
		}
		udpConn, err = net.ListenUDP("udp", uAddr)
		if err != nil {
			return err
		}
		dnsTCP, err = net.Listen("tcp", udpConn.LocalAddr().String())
		if err != nil {
			cleanup()
			return err
		}
	}
	if mixedAddr != "" {
		var err error
		mixedLn, err = net.Listen("tcp", mixedAddr)
		if err != nil {
			cleanup()
			return err
		}
	}
	if clashAddr != "" {
		var err error
		clashLn, err = net.Listen("tcp", clashAddr)
		if err != nil {
			cleanup()
			return err
		}
	}

	d.dnsUDPConn = udpConn
	d.dnsTCPList = dnsTCP
	d.mixedList = mixedLn
	d.clashList = clashLn
	d.started = true

	if d.dnsUDPConn != nil {
		netutil.SafeGo("FrontDNSUDP", d.serveDNSUDP)
	}
	if d.dnsTCPList != nil {
		netutil.SafeGo("FrontDNSTCP", func() { d.serveTCPForward(d.dnsTCPList, &d.dnsUpstream, "dns-tcp") })
	}
	if d.mixedList != nil {
		netutil.SafeGo("FrontMixedTCP", func() { d.serveTCPForward(d.mixedList, &d.mixedUpstream, "mixed") })
	}
	if d.clashList != nil {
		netutil.SafeGo("FrontClashTCP", func() { d.serveTCPForward(d.clashList, &d.clashUpstream, "clash-api") })
	}
	return nil
}

// IsStarted 返回前置分派器是否已成功绑定并运行
func (d *FrontDispatcher) IsStarted() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.started && !d.closed
}

// SetUpstreams 原子切换 DNS / Mixed / ClashAPI 内部槽位上游目标（纳秒级无锁生效）
func (d *FrontDispatcher) SetUpstreams(dnsAddr, mixedAddr, clashAddr string) {
	if d == nil {
		return
	}
	if dnsAddr != "" {
		s := dnsAddr
		d.dnsUpstream.Store(&s)
	}
	if mixedAddr != "" {
		s := mixedAddr
		d.mixedUpstream.Store(&s)
	}
	if clashAddr != "" {
		s := clashAddr
		d.clashUpstream.Store(&s)
	}
}

// SetFallbackBuffering 在低内存退避停旧启新瞬间开启/关闭 <=300ms 微缓冲重试
func (d *FrontDispatcher) SetFallbackBuffering(active bool) {
	if d == nil {
		return
	}
	d.fallbackBuffering.Store(active)
}

// LocalAddrs 返回实际监听地址（供单测与日志观测）
func (d *FrontDispatcher) LocalAddrs() (dnsAddr, mixedAddr, clashAddr string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.dnsUDPConn != nil {
		dnsAddr = d.dnsUDPConn.LocalAddr().String()
	}
	if d.mixedList != nil {
		mixedAddr = d.mixedList.Addr().String()
	}
	if d.clashList != nil {
		clashAddr = d.clashList.Addr().String()
	}
	return
}

// Close 优雅关闭所有前置监听套接字
func (d *FrontDispatcher) Close() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	d.closed = true
	d.started = false
	close(d.stopCh)
	if d.dnsUDPConn != nil {
		_ = d.dnsUDPConn.Close()
		d.dnsUDPConn = nil
	}
	if d.dnsTCPList != nil {
		_ = d.dnsTCPList.Close()
		d.dnsTCPList = nil
	}
	if d.mixedList != nil {
		_ = d.mixedList.Close()
		d.mixedList = nil
	}
	if d.clashList != nil {
		_ = d.clashList.Close()
		d.clashList = nil
	}
}

func (d *FrontDispatcher) serveDNSUDP() {
	buf := make([]byte, 4096)
	for {
		n, clientAddr, err := d.dnsUDPConn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-d.stopCh:
				return
			default:
				if strings.Contains(err.Error(), "use of closed network connection") {
					return
				}
				continue
			}
		}
		if n < 12 {
			continue
		}
		pkt := make([]byte, n)
		copy(pkt, buf[:n])
		go d.forwardDNSUDPPacket(pkt, clientAddr)
	}
}

func (d *FrontDispatcher) forwardDNSUDPPacket(pkt []byte, clientAddr *net.UDPAddr) {
	const maxMicroBufferWait = 300 * time.Millisecond
	deadline := time.Now().Add(maxMicroBufferWait)
	for {
		ptr := d.dnsUpstream.Load()
		upstream := ""
		if ptr != nil {
			upstream = *ptr
		}
		if upstream != "" {
			readTimeout := 1500 * time.Millisecond
			if d.fallbackBuffering.Load() {
				readTimeout = 80 * time.Millisecond
			}
			resp, err := exchangeUDPOnce(upstream, pkt, readTimeout)
			if err == nil && len(resp) >= 12 {
				_, _ = d.dnsUDPConn.WriteToUDP(resp, clientAddr)
				return
			}
		}
		// 若处于低内存微缓冲期或上游瞬态拒绝，在 300ms 预算内重试最新原子上游
		if time.Now().After(deadline) {
			return
		}
		if !d.fallbackBuffering.Load() && upstream != "" && time.Now().Add(180*time.Millisecond).After(deadline) {
			// 非退避模式也保留短促重试以覆盖亚毫秒切流抖动
		}
		select {
		case <-d.stopCh:
			return
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func exchangeUDPOnce(upstream string, req []byte, timeout time.Duration) ([]byte, error) {
	conn, err := net.DialTimeout("udp", upstream, 250*time.Millisecond)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write(req); err != nil {
		return nil, err
	}
	resp := make([]byte, 4096)
	n, err := conn.Read(resp)
	if err != nil {
		return nil, err
	}
	return resp[:n], nil
}

func (d *FrontDispatcher) serveTCPForward(ln net.Listener, upstreamPtr *atomic.Pointer[string], label string) {
	for {
		clientConn, err := ln.Accept()
		if err != nil {
			select {
			case <-d.stopCh:
				return
			default:
				if strings.Contains(err.Error(), "use of closed network connection") {
					return
				}
				continue
			}
		}
		go d.proxyTCPConn(clientConn, upstreamPtr, label)
	}
}

func (d *FrontDispatcher) proxyTCPConn(clientConn net.Conn, upstreamPtr *atomic.Pointer[string], label string) {
	defer clientConn.Close()
	var upstreamConn net.Conn
	var dialErr error
	deadline := time.Now().Add(300 * time.Millisecond)

	for {
		ptr := upstreamPtr.Load()
		target := ""
		if ptr != nil {
			target = *ptr
		}
		if target != "" {
			upstreamConn, dialErr = net.DialTimeout("tcp", target, 250*time.Millisecond)
			if dialErr == nil {
				break
			}
		}
		if time.Now().After(deadline) {
			return
		}
		select {
		case <-d.stopCh:
			return
		case <-time.After(25 * time.Millisecond):
		}
	}
	defer upstreamConn.Close()

	// Linux 下两个 *net.TCPConn 之间 io.Copy 自动触发零拷贝 splice(2)，存量连接独立生命周期随旧槽自然排空
	done := make(chan struct{}, 2)
	netutil.SafeGo("FrontTCPCopyUp", func() {
		_, _ = io.Copy(upstreamConn, clientConn)
		if tc, ok := upstreamConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	})
	netutil.SafeGo("FrontTCPCopyDown", func() {
		_, _ = io.Copy(clientConn, upstreamConn)
		if tc, ok := clientConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	})
	<-done
	<-done
	_ = label
}

// probeInternalDNS 向内部槽位 DNS 端口发送标准最小 DNS 查询（localhost. A），校验内核 DNS 引擎已就绪可答复
func probeInternalDNS(addr string, timeout time.Duration) bool {
	if strings.TrimSpace(addr) == "" {
		return false
	}
	// 构造最小 RFC1035 查询: ID=0x4358, RD=1, QDCOUNT=1, QNAME="localhost.", QTYPE=A(1), QCLASS=IN(1)
	pkt := make([]byte, 0, 32)
	hdr := make([]byte, 12)
	binary.BigEndian.PutUint16(hdr[0:2], 0x4358)
	binary.BigEndian.PutUint16(hdr[2:4], 0x0100)
	binary.BigEndian.PutUint16(hdr[4:6], 1)
	pkt = append(pkt, hdr...)
	pkt = append(pkt, 9)
	pkt = append(pkt, []byte("localhost")...)
	pkt = append(pkt, 0, 0, 1, 0, 1)

	resp, err := exchangeUDPOnce(addr, pkt, timeout)
	if err != nil || len(resp) < 12 {
		return false
	}
	if binary.BigEndian.Uint16(resp[0:2]) != 0x4358 {
		return false
	}
	// QR bit (0x8000) must be set
	if binary.BigEndian.Uint16(resp[2:4])&0x8000 == 0 {
		return false
	}
	return true
}

// logFrontDispatcherReady 输出前置分派器就绪摘要
func logFrontDispatcherReady(dnsAddr, mixedAddr, clashAddr string) {
	log.Printf("⚡ [MBB FrontDispatcher] 常驻前置零断流分派器就绪: DNS=%s, Mixed=%s, ClashAPI=%s", dnsAddr, mixedAddr, clashAddr)
}
