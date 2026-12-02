package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/netutil"
	"github.com/zyeyefyass/CubeX/internal/telemetry"
)

// DataplaneHealthSnapshot holds the atomic cached health status of the proxy data plane.
type DataplaneHealthSnapshot struct {
	Status          string `json:"status"` // "ok" or "degraded"
	State           string `json:"state"`  // "healthy", "switching", "degraded", "draining"
	Healthy         bool   `json:"healthy"`
	ActiveEngine    string `json:"active_engine"`
	CoreAlive       bool   `json:"core_alive"`
	ClashAPI        bool   `json:"clash_api"`
	TunReady        bool   `json:"tun_ready"`
	DNSService      bool   `json:"dns_service"`
	DNSSentinel     bool   `json:"dns_sentinel"`
	SentinelDomain  string `json:"sentinel_domain"`
	SentinelIP      string `json:"sentinel_ip"`
	CheckedAt       string `json:"checked_at"`
	FailStreak      int    `json:"fail_streak"`
	SuccessStreak   int    `json:"success_streak"`
	ProbeDurationMs int64  `json:"probe_duration_ms"`
}

// startDataplaneHealthLoop runs an independent background loop (1s interval) with hysteresis filtering
// to maintain an ultra-fast in-memory atomic health cache for /healthz/dataplane.
func (s *Server) startDataplaneHealthLoop(ctx context.Context) {
	// Initialize with a healthy optimistic snapshot on boot
	initSnap := &DataplaneHealthSnapshot{
		Status:         "ok",
		State:          "healthy",
		Healthy:        true,
		ActiveEngine:   string(s.engMgr.GetActiveEngine()),
		CoreAlive:      true,
		ClashAPI:       true,
		TunReady:       true,
		DNSService:     true,
		DNSSentinel:    true,
		SentinelDomain: compiler.CubexHealthSentinelHost,
		SentinelIP:     compiler.CubexHealthSentinelIPv4,
		CheckedAt:      time.Now().Format(time.RFC3339),
		SuccessStreak:  1,
	}
	s.dataplaneSnapshot.Store(initSnap)

	ticker := time.NewTicker(1000 * time.Millisecond)
	defer ticker.Stop()

	httpClient := netutil.NewBoundedHTTPClient(400 * time.Millisecond)

	failStreak := 0
	successStreak := 1
	isHealthy := true
	bootStart := time.Now()
	const bootGrace = 15 * time.Second

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// If server is draining, mark degraded immediately and terminate watcher
			if s.draining.Load() {
				s.dataplaneSnapshot.Store(&DataplaneHealthSnapshot{
					Status:       "degraded",
					State:        "draining",
					Healthy:      false,
					ActiveEngine: string(s.engMgr.GetActiveEngine()),
					CheckedAt:    time.Now().Format(time.RFC3339),
				})
				return
			}

			// During initial cold-boot readiness grace or intentional switching grace, maintain healthy optimistic snapshot
			if s.engMgr != nil && ((!s.engMgr.IsCoreReady() && time.Since(bootStart) < bootGrace) || s.engMgr.IsSwitchingInGracePeriod()) {
				continue
			}

			tStart := time.Now()
			activeEngine := s.engMgr.GetActiveEngine()
			clashPort := 9090
			dnsPort := 53
			if ir := s.engMgr.GetIR(); ir != nil {
				if ir.Network.ClashAPIPort > 0 {
					clashPort = ir.Network.ClashAPIPort
				}
				if ir.Network.DNSPort > 0 {
					dnsPort = ir.Network.DNSPort
				}
			}

			// 1. Verify active core process alive & Clash API responsive
			coreAlive := s.engMgr == nil || (s.engMgr.IsCoreReady() && s.engMgr.GetCurrentProcPID() > 0)
			clashOK := false
			if resp, err := httpClient.Get(fmt.Sprintf("http://127.0.0.1:%d/version", clashPort)); err == nil {
				if resp.StatusCode == http.StatusOK {
					clashOK = true
				}
				netutil.DrainAndCloseBody(resp)
			}

			// 2. Verify TUN interface UP on Linux when TUN mode is enabled
			tunOK := probeTunInterfaceReady(s.engMgr)

			// 3. End-to-End Synthetic DNS Sentinel Probe (health.cubex.local -> 127.0.20.26, strict NOERROR)
			lanIP := getLocalLANIP()
			dnsSentinelOK := probeSyntheticDNSSentinel("127.0.0.1", dnsPort, 80*time.Millisecond)
			if !dnsSentinelOK && dnsPort != 53 {
				dnsSentinelOK = probeSyntheticDNSSentinel("127.0.0.1", 53, 80*time.Millisecond)
			}
			if !dnsSentinelOK && lanIP != "127.0.0.1" {
				dnsSentinelOK = probeSyntheticDNSSentinel(lanIP, dnsPort, 80*time.Millisecond)
				if !dnsSentinelOK && dnsPort != 53 {
					dnsSentinelOK = probeSyntheticDNSSentinel(lanIP, 53, 80*time.Millisecond)
				}
			}
			dnsOK := dnsSentinelOK

			probePass := coreAlive && clashOK && tunOK && dnsSentinelOK
			prevHealthy := isHealthy

			// Hysteresis State Machine:
			// - Transition to Unhealthy requires 2 consecutive probe failures (avoids DNS micro-jitter false alarms)
			// - Transition to Healthy requires 3 consecutive probe successes (ensures rock-solid recovery before failback)
			if probePass {
				failStreak = 0
				successStreak++
				if !isHealthy && successStreak >= 3 {
					isHealthy = true
				}
			} else {
				successStreak = 0
				failStreak++
				if isHealthy && failStreak >= 2 {
					isHealthy = false
				}
			}

			stateStr := "healthy"
			statusStr := "ok"
			if !isHealthy {
				stateStr = "degraded"
				statusStr = "degraded"
			}

			snap := &DataplaneHealthSnapshot{
				Status:          statusStr,
				State:           stateStr,
				Healthy:         isHealthy,
				ActiveEngine:    string(activeEngine),
				CoreAlive:       coreAlive,
				ClashAPI:        clashOK,
				TunReady:        tunOK,
				DNSService:      dnsOK,
				DNSSentinel:     dnsSentinelOK,
				SentinelDomain:  compiler.CubexHealthSentinelHost,
				SentinelIP:      compiler.CubexHealthSentinelIPv4,
				CheckedAt:       time.Now().Format(time.RFC3339),
				FailStreak:      failStreak,
				SuccessStreak:   successStreak,
				ProbeDurationMs: time.Since(tStart).Milliseconds(),
			}
			s.dataplaneSnapshot.Store(snap)

			// State transition hook: record human-readable blackbox timeline & trigger iKuai Fail-Open escape/restore
			if prevHealthy != isHealthy {
				s.onDataplaneHealthTransition(isHealthy, snap)
			}
		}
	}
}

// healthzDataplaneHandler returns an HTTP handler for /healthz/dataplane.
// Microsecond in-memory atomic read with intentional switching grace period protection.
func (s *Server) healthzDataplaneHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if s.draining.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":    "draining",
				"state":     "draining",
				"healthy":   false,
				"dataplane": "unhealthy",
				"reason":    "server is draining",
			})
			return
		}

		// 1. 计划内切核宽限态 (Grace Period): 在主动热切换 1500ms 窗口内返回 200 OK + switching，杜绝 Netwatch 误熔断
		if s.engMgr != nil && s.engMgr.IsSwitchingInGracePeriod() {
			w.WriteHeader(http.StatusOK)
			activeEngine := ""
			if s.engMgr != nil {
				activeEngine = string(s.engMgr.GetActiveEngine())
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":        "ok",
				"state":         "switching",
				"healthy":       true,
				"active_engine": activeEngine,
				"notice":        "planned core hot-swap in progress (grace period protected)",
				"checked_at":    time.Now().Format(time.RFC3339),
			})
			return
		}

		// 2. 微秒级非阻塞读取后台独立协程维护的原子快照 (杜绝高频轮询打爆本地 DNS 与 goroutine 堆积)
		snap := s.dataplaneSnapshot.Load()
		if snap == nil {
			activeEngine := ""
			if s.engMgr != nil {
				activeEngine = string(s.engMgr.GetActiveEngine())
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":        "ok",
				"state":         "starting",
				"healthy":       true,
				"active_engine": activeEngine,
				"checked_at":    time.Now().Format(time.RFC3339),
			})
			return
		}

		if snap.Healthy {
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(snap)
	}
}

// probeDNSLiveness actively sends a DNS A query packet to 127.0.0.1:dnsPort and waits for a valid DNS reply.
// We query "probe.test", which is resolved in-memory by Fake-IP/core DNS tables without hitting external network,
// guaranteeing true application-level event-loop liveness with 0ms overhead.
// getLocalLANIP finds the first non-loopback, non-tun IPv4 address of the host.
func getLocalLANIP() string {
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, addr := range addrs {
				if ipnet, ok := addr.(*net.IPNet); ok && !ipnet.IP.IsLoopback() {
					if ip4 := ipnet.IP.To4(); ip4 != nil {
						// Skip internal cubex-tun micro-subnet (172.19.x.x)
						if ip4[0] == 172 && ip4[1] == 19 {
							continue
						}
						return ip4.String()
					}
				}
			}
		}
	}
	return "127.0.0.1"
}

// probeDNSLiveness actively sends a DNS A query packet to the target IP:port and waits for a valid DNS reply.
// We query "probe.test", which is resolved in-memory by Fake-IP/core DNS tables without hitting external network,
// guaranteeing true application-level event-loop liveness with 0ms overhead.
func probeDNSLiveness(ip string, dnsPort int, timeout time.Duration) bool {
	conn, err := net.DialTimeout("udp", fmt.Sprintf("%s:%d", ip, dnsPort), timeout)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	// Minimal DNS A query for "probe.test" (ID 0x1234, RD=1)
	query := []byte{
		0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x05, 'p', 'r', 'o', 'b', 'e', 0x04, 't', 'e', 's', 't', 0x00,
		0x00, 0x01, 0x00, 0x01,
	}
	if _, err := conn.Write(query); err != nil {
		return false
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	return err == nil && n >= 12
}

// buildDNSAQueryPacket constructs a standard UDP DNS A query packet for a dot-separated hostname.
func buildDNSAQueryPacket(txID uint16, hostname string) []byte {
	pkt := make([]byte, 0, 64)
	pkt = append(pkt,
		byte(txID>>8), byte(txID&0xff),
		0x01, 0x00, // RD=1
		0x00, 0x01, // QDCOUNT=1
		0x00, 0x00, // ANCOUNT=0
		0x00, 0x00, // NSCOUNT=0
		0x00, 0x00, // ARCOUNT=0
	)
	for _, label := range strings.Split(strings.TrimSuffix(strings.TrimSpace(hostname), "."), ".") {
		if label == "" || len(label) > 63 {
			continue
		}
		pkt = append(pkt, byte(len(label)))
		pkt = append(pkt, label...)
	}
	pkt = append(pkt, 0x00, 0x00, 0x01, 0x00, 0x01) // QTYPE=A, QCLASS=IN
	return pkt
}

// parseDNSARecordMatches validates QR=1, RCODE=NOERROR, ANCOUNT>=1 and verifies at least one A record equals expectedIP.
func parseDNSARecordMatches(pkt []byte, expectedTxID uint16, expectedIP net.IP) bool {
	ip4 := expectedIP.To4()
	if ip4 == nil || len(pkt) < 12 {
		return false
	}
	gotTxID := uint16(pkt[0])<<8 | uint16(pkt[1])
	if gotTxID != expectedTxID {
		return false
	}
	flags := uint16(pkt[2])<<8 | uint16(pkt[3])
	if flags&0x8000 == 0 { // must be response (QR=1)
		return false
	}
	if flags&0x000f != 0 { // must be NOERROR (RCODE=0)
		return false
	}
	qdCount := int(pkt[4])<<8 | int(pkt[5])
	anCount := int(pkt[6])<<8 | int(pkt[7])
	if anCount < 1 {
		return false
	}

	offset := 12
	skipName := func() bool {
		for offset < len(pkt) {
			l := int(pkt[offset])
			if l == 0 {
				offset++
				return true
			}
			if l&0xc0 == 0xc0 {
				if offset+2 > len(pkt) {
					return false
				}
				offset += 2
				return true
			}
			offset += 1 + l
		}
		return false
	}

	for i := 0; i < qdCount; i++ {
		if !skipName() || offset+4 > len(pkt) {
			return false
		}
		offset += 4
	}
	for i := 0; i < anCount; i++ {
		if !skipName() || offset+10 > len(pkt) {
			return false
		}
		rtype := uint16(pkt[offset])<<8 | uint16(pkt[offset+1])
		rdlen := int(pkt[offset+8])<<8 | int(pkt[offset+9])
		offset += 10
		if offset+rdlen > len(pkt) {
			return false
		}
		if rtype == 1 && rdlen == 4 &&
			pkt[offset] == ip4[0] && pkt[offset+1] == ip4[1] &&
			pkt[offset+2] == ip4[2] && pkt[offset+3] == ip4[3] {
			return true
		}
		offset += rdlen
	}
	return false
}

// probeSyntheticDNSSentinel sends a real DNS A query for health.cubex.local and verifies NOERROR + 127.0.20.26.
func probeSyntheticDNSSentinel(ip string, dnsPort int, timeout time.Duration) bool {
	conn, err := net.DialTimeout("udp", fmt.Sprintf("%s:%d", ip, dnsPort), timeout)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	const txID = 0x2026
	query := buildDNSAQueryPacket(txID, compiler.CubexHealthSentinelHost)
	if _, err := conn.Write(query); err != nil {
		return false
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil || n < 12 {
		return false
	}
	return parseDNSARecordMatches(buf[:n], txID, net.ParseIP(compiler.CubexHealthSentinelIPv4))
}

// probeTunInterfaceReady checks whether the active TUN interface is present and UP on Linux when TUN mode is enabled.
func probeTunInterfaceReady(engMgr *engine.Manager) bool {
	if runtime.GOOS != "linux" || engMgr == nil {
		return true
	}
	ir := engMgr.GetIR()
	if ir == nil || ir.Network.TunInterface == "" {
		return true
	}
	tunName := engMgr.GetActiveTunInterface()
	if tunName == "" {
		return true
	}
	iface, err := net.InterfaceByName(tunName)
	if err != nil {
		return false
	}
	return iface.Flags&net.FlagUp != 0
}

func (s *Server) onDataplaneHealthTransition(nowHealthy bool, snap *DataplaneHealthSnapshot) {
	if nowHealthy {
		summary := fmt.Sprintf("数据面健康哨兵已恢复正常（活跃内核：%s，合成 DNS 探测通过）", snap.ActiveEngine)
		telemetry.GetGlobalFlightRecorder().Record(telemetry.CatHAFailover, "INFO", summary, snap.ProbeDurationMs)
	} else {
		reasons := make([]string, 0, 4)
		if !snap.CoreAlive {
			reasons = append(reasons, "代理内核未就绪")
		}
		if !snap.ClashAPI {
			reasons = append(reasons, "内核接口无响应")
		}
		if !snap.TunReady {
			reasons = append(reasons, "虚拟网卡未就绪")
		}
		if !snap.DNSSentinel {
			reasons = append(reasons, "本地 DNS 哨兵超时")
		}
		reasonText := strings.Join(reasons, "、")
		if reasonText == "" {
			reasonText = "数据面响应异常"
		}
		summary := fmt.Sprintf("检测到数据面假活（%s），已通知主路由切换宽带直连逃生", reasonText)
		telemetry.GetGlobalFlightRecorder().Record(telemetry.CatHAFailover, "CRIT", summary, snap.ProbeDurationMs)
	}

	if s.hostMgr != nil {
		escape := !nowHealthy
		SafeGo("IKuaiFailOpenEscape", func() {
			acted, notice, _, _ := s.hostMgr.SetIKuaiDataplaneEscape(escape)
			if notice != "" {
				lvl := "INFO"
				if escape {
					lvl = "WARN"
				}
				telemetry.GetGlobalFlightRecorder().Record(telemetry.CatHAFailover, lvl, notice, 0)
				if s.logBuffer != nil && (acted || escape) {
					s.logBuffer.Add(lvl, "HA", notice)
				}
			}
		})
	}
}
