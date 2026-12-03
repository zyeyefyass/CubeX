package mdns

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zyeyefyass/CubeX/internal/netenv"
)

const (
	// DefaultHostname is the zero-IP local hostname broadcast for CubeX.
	DefaultHostname = "cubex.local"
	mdnsAddrStr     = "224.0.0.251:5353"
	dnsTypeA        = 1
	dnsTypePTR      = 12
	dnsTypeANY      = 255
	dnsClassIN      = 1
	dnsClassCacheFl = 0x8001 // IN + cache-flush bit (RFC 6762)
)

// Status describes the runtime state of the lightweight mDNS responder.
type Status struct {
	Running      bool   `json:"running"`
	Hostname     string `json:"hostname"`
	BoundIP      string `json:"bound_ip"`
	WebPort      int    `json:"web_port"`
	AccessURL    string `json:"access_url"`
	FallbackNote string `json:"fallback_note,omitempty"`
}

// Responder is a zero-dependency, ultra-lightweight mDNS responder (<150KB RAM, 1 goroutine)
// that answers A queries for cubex.local with the dynamically detected valid LAN IPv4.
type Responder struct {
	hostname string
	webPort  int
	ipFunc   func() string

	mu           sync.RWMutex
	running      bool
	fallbackNote string
	cachedIP     string
	cachedAt     time.Time
	cancel       context.CancelFunc
	conn         *net.UDPConn
	answeredCnt  atomic.Uint64
}

// NewResponder creates a lightweight mDNS responder for hostname (defaults to cubex.local).
func NewResponder(hostname string, webPort int, ipFunc func() string) *Responder {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(hostname)), ".")
	if h == "" {
		h = DefaultHostname
	}
	if webPort <= 0 {
		webPort = 2026
	}
	if ipFunc == nil {
		ipFunc = DetectValidLANIPv4
	}
	return &Responder{
		hostname: h,
		webPort:  webPort,
		ipFunc:   ipFunc,
	}
}

// DetectValidLANIPv4 returns the current valid LAN IPv4, strictly excluding loopback,
// link-local, unspecified, multicast, and Fake-IP (198.18.0.0/15) addresses.
func DetectValidLANIPv4() string {
	topo := netenv.DetectHostTopology("", "")
	if IsValidLANIPv4(topo.LocalIP) {
		return strings.TrimSpace(topo.LocalIP)
	}
	return ""
}

// IsValidLANIPv4 checks whether ipStr is a real unicast LAN/host IPv4 suitable for mDNS/DNS A answers.
func IsValidLANIPv4(ipStr string) bool {
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return false
	}
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	if v4.IsLoopback() || v4.IsUnspecified() || v4.IsMulticast() || v4.IsLinkLocalUnicast() || v4.IsLinkLocalMulticast() {
		return false
	}
	if v4[0] == 198 && (v4[1] == 18 || v4[1] == 19) {
		return false
	}
	return true
}

func (r *Responder) currentLANIP() net.IP {
	r.mu.RLock()
	if r.cachedIP != "" && time.Since(r.cachedAt) < 30*time.Second {
		ip := net.ParseIP(r.cachedIP).To4()
		r.mu.RUnlock()
		return ip
	}
	r.mu.RUnlock()

	raw := strings.TrimSpace(r.ipFunc())
	if !IsValidLANIPv4(raw) {
		return nil
	}
	ip := net.ParseIP(raw).To4()
	if ip == nil {
		return nil
	}

	r.mu.Lock()
	r.cachedIP = ip.String()
	r.cachedAt = time.Now()
	r.mu.Unlock()
	return ip
}

// Start binds 224.0.0.251:5353 and launches a single responder goroutine.
// If port 5353 is unavailable or multicast is restricted, it degrades gracefully
// because built-in DNS hosts still serve cubex.local over port 53.
func detectPreferredMulticastInterface() *net.Interface {
	topo := netenv.DetectHostTopology("", "")
	if ifName := strings.TrimSpace(topo.Interface); ifName != "" {
		if ifi, err := net.InterfaceByName(ifName); err == nil && ifi != nil {
			if (ifi.Flags&net.FlagUp) != 0 && (ifi.Flags&net.FlagMulticast) != 0 && (ifi.Flags&net.FlagLoopback) == 0 {
				return ifi
			}
		}
	}
	return nil
}

func listenMDNSMulticast(mcastAddr *net.UDPAddr) (*net.UDPConn, error) {
	if ifi := detectPreferredMulticastInterface(); ifi != nil {
		if conn, err := net.ListenMulticastUDP("udp4", ifi, mcastAddr); err == nil {
			return conn, nil
		}
	}
	return net.ListenMulticastUDP("udp4", nil, mcastAddr)
}

func (r *Responder) Start(parentCtx context.Context, goRunner func(name string, fn func())) {
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return
	}

	mcastAddr, err := net.ResolveUDPAddr("udp4", mdnsAddrStr)
	if err != nil {
		r.fallbackNote = "mDNS 地址解析失败，已自动由内置 DNS 兜底提供 cubex.local 解析"
		r.mu.Unlock()
		return
	}

	conn, err := listenMDNSMulticast(mcastAddr)
	if err != nil {
		r.fallbackNote = fmt.Sprintf("宿主机 5353 多播端口受限 (%v)，已由内置 DNS 兜底解析 cubex.local", err)
		r.mu.Unlock()
		return
	}

	ctx, cancel := context.WithCancel(parentCtx)
	r.conn = conn
	r.cancel = cancel
	r.running = true
	r.fallbackNote = ""
	r.mu.Unlock()

	run := func() {
		r.serveLoop(ctx, conn, mcastAddr)
	}
	if goRunner != nil {
		goRunner("CubeXmDNSResponder", run)
	} else {
		go run()
	}
}

// Stop closes the mDNS listener gracefully.
func (r *Responder) Stop() {
	r.mu.Lock()
	cancel := r.cancel
	conn := r.conn
	r.running = false
	r.cancel = nil
	r.conn = nil
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
}

// Status returns a lightweight snapshot of the mDNS responder state.
func (r *Responder) Status() Status {
	ip := r.currentLANIP()
	ipStr := ""
	if ip != nil {
		ipStr = ip.String()
	}
	r.mu.RLock()
	running := r.running
	note := r.fallbackNote
	r.mu.RUnlock()

	return Status{
		Running:      running,
		Hostname:     r.hostname,
		BoundIP:      ipStr,
		WebPort:      r.webPort,
		AccessURL:    fmt.Sprintf("http://%s:%d", r.hostname, r.webPort),
		FallbackNote: note,
	}
}

func (r *Responder) serveLoop(ctx context.Context, conn *net.UDPConn, mcastAddr *net.UDPAddr) {
	defer func() {
		r.mu.Lock()
		r.running = false
		r.mu.Unlock()
	}()

	buf := make([]byte, 4096)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			select {
			case <-ctx.Done():
				return
			default:
				return
			}
		}
		if n < 12 {
			continue
		}

		qname, qtype, ok := ParseQuestion(buf[:n])
		if !ok {
			continue
		}
		if !strings.EqualFold(qname, r.hostname) {
			continue
		}
		if qtype != dnsTypeA && qtype != dnsTypeANY {
			continue
		}

		lanIP := r.currentLANIP()
		if lanIP == nil {
			continue
		}

		respPkt, err := BuildAResponse(r.hostname, lanIP, 120)
		if err != nil {
			continue
		}

		// RFC 6762: multicast response to 224.0.0.251:5353; if query requested unicast (or non-5353 port), also reply directly
		_, _ = conn.WriteToUDP(respPkt, mcastAddr)
		if src != nil && src.Port != 5353 {
			_, _ = conn.WriteToUDP(respPkt, src)
		}
		r.answeredCnt.Add(1)
	}
}

// ParseQuestion extracts the first DNS question name & type from an mDNS query packet.
// Returns ok=false for response packets or malformed payloads.
func ParseQuestion(pkt []byte) (qname string, qtype uint16, ok bool) {
	if len(pkt) < 12 {
		return "", 0, false
	}
	flags := binary.BigEndian.Uint16(pkt[2:4])
	if flags&0x8000 != 0 { // QR bit = 1 means response, ignore
		return "", 0, false
	}
	qdcount := binary.BigEndian.Uint16(pkt[4:6])
	if qdcount == 0 {
		return "", 0, false
	}

	pos := 12
	var labels []string
	for pos < len(pkt) {
		l := int(pkt[pos])
		pos++
		if l == 0 {
			break
		}
		// Reject compression pointers in question or truncated labels
		if l&0xC0 != 0 || pos+l > len(pkt) || len(labels) > 16 {
			return "", 0, false
		}
		labels = append(labels, string(pkt[pos:pos+l]))
		pos += l
	}
	if len(labels) == 0 || pos+4 > len(pkt) {
		return "", 0, false
	}
	qtype = binary.BigEndian.Uint16(pkt[pos : pos+2])
	return strings.ToLower(strings.Join(labels, ".")), qtype, true
}

// BuildAResponse encodes a standards-compliant mDNS A-record response packet for hostname -> ipv4.
func BuildAResponse(hostname string, ipv4 net.IP, ttl uint32) ([]byte, error) {
	v4 := ipv4.To4()
	if v4 == nil || !IsValidLANIPv4(v4.String()) {
		return nil, fmt.Errorf("invalid LAN IPv4 for mDNS response: %v", ipv4)
	}
	cleanHost := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(hostname)), ".")
	if cleanHost == "" {
		return nil, fmt.Errorf("empty hostname")
	}
	if ttl == 0 {
		ttl = 120
	}

	var encodedName []byte
	for _, label := range strings.Split(cleanHost, ".") {
		if len(label) == 0 || len(label) > 63 {
			return nil, fmt.Errorf("invalid DNS label in %q", cleanHost)
		}
		encodedName = append(encodedName, byte(len(label)))
		encodedName = append(encodedName, label...)
	}
	encodedName = append(encodedName, 0x00)

	// 12-byte DNS header + encoded name + 10-byte RR header + 4-byte IPv4
	pkt := make([]byte, 0, 12+len(encodedName)+14)
	hdr := make([]byte, 12)
	binary.BigEndian.PutUint16(hdr[0:2], 0)      // Transaction ID = 0 for mDNS
	binary.BigEndian.PutUint16(hdr[2:4], 0x8400) // QR=1, AA=1
	binary.BigEndian.PutUint16(hdr[4:6], 0)      // QDCOUNT=0
	binary.BigEndian.PutUint16(hdr[6:8], 1)      // ANCOUNT=1
	pkt = append(pkt, hdr...)
	pkt = append(pkt, encodedName...)

	rrMeta := make([]byte, 10)
	binary.BigEndian.PutUint16(rrMeta[0:2], dnsTypeA)
	binary.BigEndian.PutUint16(rrMeta[2:4], dnsClassCacheFl)
	binary.BigEndian.PutUint32(rrMeta[4:8], ttl)
	binary.BigEndian.PutUint16(rrMeta[8:10], 4)
	pkt = append(pkt, rrMeta...)
	pkt = append(pkt, v4...)
	return pkt, nil
}
