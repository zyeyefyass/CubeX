package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zyeyefyass/CubeX/internal/backup"
	"github.com/zyeyefyass/CubeX/internal/clashapi"
	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/diagnostics"
	"github.com/zyeyefyass/CubeX/internal/netutil"
	"github.com/zyeyefyass/CubeX/internal/perf"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

type threeLightProbeConfig struct {
	DomesticTargets    []string
	ProxyAddr          string
	MixedPort          int
	ProxyProbeURL      string
	DNSAddr            string
	FakeIPTestDomain   string
	ProbeTimeout       time.Duration
	HostForwardChecker func(context.Context) diagnostics.TransparentForwardStatus
}

type threeLightConnResult struct {
	OK        bool   `json:"ok"`
	LatencyMs int    `json:"latency_ms"`
	Detail    string `json:"detail"`
}

type threeLightDNSResult struct {
	OK         bool   `json:"ok"`
	ResolvedIP string `json:"resolved_ip"`
	Detail     string `json:"detail"`
}

type threeLightTransparentResult struct {
	OK             bool     `json:"ok"`
	MixedPort      int      `json:"mixed_port"`
	MixedPortOK    bool     `json:"mixed_port_ok"`
	FakeIPOK       bool     `json:"fakeip_ok"`
	AsymmetricRisk bool     `json:"asymmetric_risk"`
	RiskReasons    []string `json:"risk_reasons,omitempty"`
	Detail         string   `json:"detail"`
}

// ActiveNodeRate holds real-time upload/download throughput in bytes/sec for a single outbound node.
type ActiveNodeRate struct {
	UpBps   int64 `json:"up_bps"`
	DownBps int64 `json:"down_bps"`
}

type connRateSample struct {
	Upload   int64
	Download int64
}

type activeRateTracker struct {
	mu           sync.Mutex
	prevConns    map[string]connRateSample
	lastSampleAt time.Time
}

func newActiveRateTracker() *activeRateTracker {
	return &activeRateTracker{
		prevConns: make(map[string]connRateSample),
	}
}

func (s *Server) registerV994Routes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/config/fakeip-filter", s.handleConfigFakeIPFilter)
	mux.HandleFunc("/api/v1/diagnostics/three-light-check", s.handleThreeLightCheck)
	mux.HandleFunc("/api/v1/diagnostics/privacy-bundle", s.handlePrivacyDiagnosticBundle)
	mux.HandleFunc("/api/v1/system/backup/export", s.handleSystemBackupExport)
	mux.HandleFunc("/api/v1/system/backup/import", s.handleSystemBackupImport)
	mux.HandleFunc("/api/v1/system/backup/v2/export", s.handleSystemBackupV2Export)
	mux.HandleFunc("/api/v1/system/backup/v2/import", s.handleSystemBackupV2Import)
	mux.HandleFunc("/api/v1/proxy/active-rates", s.handleProxyActiveRates)
}

// --------------------------------------------------------------------------
// API 1: Fake-IP Compatible Whitelist Management
// --------------------------------------------------------------------------

var publicIPv4ExtractRe = regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`)

// probePublicIPv4Slash24 performs a strict direct (no-proxy) short-timeout lookup
// of the WAN egress public IPv4 and sanitizes it into a /24 CIDR for domestic DNS ECS.
func probePublicIPv4Slash24(ctx context.Context) (string, error) {
	tr := &http.Transport{
		Proxy:               nil,
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: 1200 * time.Millisecond,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr,
		Timeout:   1500 * time.Millisecond,
	}
	endpoints := []string{
		"https://4.ipw.cn",
		"http://members.3322.org/dyndns/getip",
		"https://myip.ipip.net",
	}
	for _, ep := range endpoints {
		cCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		req, reqErr := http.NewRequestWithContext(cCtx, http.MethodGet, ep, nil)
		if reqErr != nil {
			cancel()
			continue
		}
		req.Header.Set("User-Agent", "CubeX-ECS-Probe/1.0")
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			continue
		}
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		_ = resp.Body.Close()
		cancel()
		if resp.StatusCode != http.StatusOK {
			continue
		}
		for _, cand := range publicIPv4ExtractRe.FindAllString(string(bodyBytes), 4) {
			if cidr, normErr := schema.ValidateAndNormalizeECSSubnet(cand); normErr == nil && cidr != "" {
				return cidr, nil
			}
		}
	}
	return "", fmt.Errorf("公网出口 IP 探测超时或离线，请手动填写公网 IPv4 /24 子网")
}

func (s *Server) handleConfigFakeIPFilter(w http.ResponseWriter, r *http.Request) {
	if s.engMgr == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		sendJSON(w, map[string]any{"error": "engine manager not initialized"})
		return
	}
	ir := s.engMgr.GetIR()
	if ir == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		sendJSON(w, map[string]any{"error": "IR not initialized"})
		return
	}

	switch r.Method {
	case http.MethodGet:
		custom := make([]string, len(ir.DNS.FakeIPFilter))
		copy(custom, ir.DNS.FakeIPFilter)
		noAAAA := make([]string, len(ir.DNS.NoAAAADomains))
		copy(noAAAA, ir.DNS.NoAAAADomains)
		sendJSON(w, map[string]any{
			"builtin_enabled": ir.DNS.IsFakeIPBuiltinEnabled(),
			"builtin_count":   schema.BuiltinFakeIPFilterCount(),
			"custom_domains":  custom,
			"no_aaaa_domains": noAAAA,
			"ecs_enabled":     ir.DNS.ECSEnabled,
			"ecs_subnet":      ir.DNS.ECSSubnet,
		})
		return

	case http.MethodPost:
		var req struct {
			BuiltinEnabled *bool     `json:"builtin_enabled"`
			CustomDomains  *[]string `json:"custom_domains"`
			NoAAAADomains  *[]string `json:"no_aaaa_domains"`
			ECSEnabled     *bool     `json:"ecs_enabled"`
			ECSSubnet      *string   `json:"ecs_subnet"`
			AutoDetectECS  bool      `json:"auto_detect_ecs"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			sendJSON(w, map[string]any{"error": "invalid json: " + err.Error()})
			return
		}

		nextFilters := append([]string(nil), ir.DNS.FakeIPFilter...)
		if req.CustomDomains != nil {
			normalized, err := schema.NormalizeFakeIPDomains(*req.CustomDomains)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				sendJSON(w, map[string]any{"error": err.Error()})
				return
			}
			nextFilters = normalized
		}

		nextNoAAAA := append([]string(nil), ir.DNS.NoAAAADomains...)
		if req.NoAAAADomains != nil {
			cleanNoAAAA, err := schema.NormalizeNoAAAADomains(*req.NoAAAADomains)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				sendJSON(w, map[string]any{"error": err.Error()})
				return
			}
			nextNoAAAA = cleanNoAAAA
		}

		nextECSEnabled := ir.DNS.ECSEnabled
		if req.ECSEnabled != nil {
			nextECSEnabled = *req.ECSEnabled
		}
		nextECSSubnet := ir.DNS.ECSSubnet
		if req.AutoDetectECS {
			detected, err := probePublicIPv4Slash24(r.Context())
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				sendJSON(w, map[string]any{"error": err.Error()})
				return
			}
			nextECSSubnet = detected
		} else if req.ECSSubnet != nil {
			normSubnet, err := schema.ValidateAndNormalizeECSSubnet(*req.ECSSubnet)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				sendJSON(w, map[string]any{"error": err.Error()})
				return
			}
			nextECSSubnet = normSubnet
		}

		if nextECSEnabled && strings.TrimSpace(nextECSSubnet) == "" {
			w.WriteHeader(http.StatusBadRequest)
			sendJSON(w, map[string]any{"error": "启用国内 ECS 优化前，请先填写公网 IPv4 /24 子网或点击自动识别"})
			return
		}

		builtinEnabled := ir.DNS.IsFakeIPBuiltinEnabled()
		if req.BuiltinEnabled != nil {
			builtinEnabled = *req.BuiltinEnabled
		}
		ir.DNS.SetFakeIPBuiltinEnabled(builtinEnabled)
		ir.DNS.FakeIPFilter = nextFilters
		ir.DNS.NoAAAADomains = nextNoAAAA
		ir.DNS.ECSEnabled = nextECSEnabled
		ir.DNS.ECSSubnet = nextECSSubnet
		ir.UpdatedAt = time.Now()

		if err := s.engMgr.UpdateIRWithErr(ir); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			sendJSON(w, map[string]any{"error": "failed to persist IR: " + err.Error()})
			return
		}
		s.UpdateIRAndReload(ir, 50*time.Millisecond)

		if s.logBuffer != nil {
			s.logBuffer.Add("INFO", "DNS", fmt.Sprintf("DNS 策略已更新 (builtin=%v, custom=%d, no_aaaa=%d, ecs=%v/%s)",
				builtinEnabled, len(nextFilters), len(nextNoAAAA), nextECSEnabled, nextECSSubnet))
		}

		sendJSON(w, map[string]any{
			"builtin_enabled": builtinEnabled,
			"builtin_count":   schema.BuiltinFakeIPFilterCount(),
			"custom_domains":  nextFilters,
			"no_aaaa_domains": nextNoAAAA,
			"ecs_enabled":     nextECSEnabled,
			"ecs_subnet":      nextECSSubnet,
		})
		return

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
}

// --------------------------------------------------------------------------
// API 2: Three-Light One-Click Connectivity Check
// --------------------------------------------------------------------------

func (s *Server) handleThreeLightCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var ir *schema.ConfigIR
	var activeEngine schema.EngineType
	if s.engMgr != nil {
		ir = s.engMgr.GetIR()
		activeEngine = s.engMgr.GetActiveEngine()
	}
	if activeEngine == "" && ir != nil {
		activeEngine = ir.Meta.ActiveEngine
	}
	activeEngine = schema.NormalizeEngineType(activeEngine)

	cfg := s.resolveThreeLightConfig(ir)

	rawFakeIPRange := config.DefaultFakeIPRange
	if ir != nil && strings.TrimSpace(ir.DNS.FakeIPRange) != "" {
		rawFakeIPRange = strings.TrimSpace(ir.DNS.FakeIPRange)
	}
	fakeIPCIDR := compiler.ResolveCoreFakeIPRange(rawFakeIPRange, activeEngine)

	// Cap total end-to-end probe duration strictly within 3–4 seconds even when all probes time out.
	probeTimeout := cfg.ProbeTimeout
	if probeTimeout <= 0 || probeTimeout > 2500*time.Millisecond {
		probeTimeout = 2000 * time.Millisecond
	}
	totalBudget := 3500 * time.Millisecond
	checkCtx, cancel := context.WithTimeout(r.Context(), totalBudget)
	defer cancel()

	hostChecker := diagnostics.CheckTransparentForwarding
	if cfg.HostForwardChecker != nil {
		hostChecker = cfg.HostForwardChecker
	}

	var (
		domesticRes threeLightConnResult
		proxyRes    threeLightConnResult
		dnsRes      threeLightDNSResult
		hostRisk    diagnostics.TransparentForwardStatus
		wg          sync.WaitGroup
	)

	wg.Add(4)
	SafeGo("ThreeLightDomesticProbe", func() {
		defer wg.Done()
		domesticRes = probeDomesticReachabilityCtx(checkCtx, cfg.DomesticTargets, probeTimeout)
	})
	SafeGo("ThreeLightProxyProbe", func() {
		defer wg.Done()
		proxyRes = probeProxyReachabilityCtx(checkCtx, cfg.ProxyAddr, cfg.ProxyProbeURL, probeTimeout)
	})
	SafeGo("ThreeLightFakeIPDNSProbe", func() {
		defer wg.Done()
		dnsRes = probeFakeIPDNSResolutionCtx(checkCtx, cfg.DNSAddr, cfg.FakeIPTestDomain, fakeIPCIDR, probeTimeout)
	})
	SafeGo("ThreeLightTransparentHostProbe", func() {
		defer wg.Done()
		hostRisk = hostChecker(checkCtx)
	})
	wg.Wait()

	dualProxyHint := detectDualProxyHint(r)
	transparentRes, diagnosis := buildThreeLightDiagnosis(cfg.MixedPort, activeEngine, fakeIPCIDR, proxyRes, dnsRes, hostRisk, dualProxyHint)

	sendJSON(w, map[string]any{
		"domestic":             domesticRes,
		"proxy":                proxyRes,
		"fakeip_dns":           dnsRes,
		"dual_proxy_hint":      dualProxyHint,
		"mixed_port":           cfg.MixedPort,
		"active_engine":        string(activeEngine),
		"expected_fakeip_cidr": fakeIPCIDR,
		"transparent":          transparentRes,
		"diagnosis":            diagnosis,
	})
}

func engineDisplayLabel(eng schema.EngineType) string {
	switch schema.NormalizeEngineType(eng) {
	case schema.EngineSingbox:
		return "sing-box"
	case schema.EngineMihomo:
		return "Mihomo"
	default:
		if strings.TrimSpace(string(eng)) == "" {
			return "当前内核"
		}
		return string(eng)
	}
}

func buildThreeLightDiagnosis(
	mixedPort int,
	activeEngine schema.EngineType,
	fakeIPCIDR string,
	proxyRes threeLightConnResult,
	dnsRes threeLightDNSResult,
	hostRisk diagnostics.TransparentForwardStatus,
	dualProxyHint bool,
) (threeLightTransparentResult, string) {
	riskReasons := append([]string(nil), hostRisk.Reasons...)
	if dualProxyHint {
		riskReasons = append(riskReasons, "检测到请求头或环境变量存在双重代理（HTTP_PROXY/HTTPS_PROXY/Via），可能干扰透明转发验收")
	}
	asymmetricRisk := hostRisk.AsymmetricRisk || dualProxyHint
	coreLabel := engineDisplayLabel(activeEngine)

	tr := threeLightTransparentResult{
		OK:             proxyRes.OK && dnsRes.OK && !hostRisk.AsymmetricRisk,
		MixedPort:      mixedPort,
		MixedPortOK:    proxyRes.OK,
		FakeIPOK:       dnsRes.OK,
		AsymmetricRisk: asymmetricRisk,
		RiskReasons:    riskReasons,
	}

	var diagnosis string
	switch {
	case proxyRes.OK && !dnsRes.OK && hostRisk.AsymmetricRisk:
		diagnosis = fmt.Sprintf(
			"本机混合代理端口 :%d 出口畅通，但 Fake-IP DNS 解析异常（%s）且宿主机透明转发存在非对称/转发风险（%s）。说明代理节点本身可用，但局域网设备走透明网关时会出现网页打不开或回包被丢弃，请检查 53 端口冲突、%s Fake-IP 网段（预期 %s）并按体检诊断卡修复转发参数。",
			mixedPort, dnsRes.Detail, strings.Join(hostRisk.Reasons, "；"), coreLabel, fakeIPCIDR,
		)
	case proxyRes.OK && !dnsRes.OK:
		diagnosis = fmt.Sprintf(
			"本机混合代理端口 :%d 出口畅通，但透明代理 Fake-IP DNS 映射异常（%s）。说明代理节点与出口线路本身正常，问题出在本机 DNS 未返回 %s 预期 Fake-IP 网段（%s）或 53 端口回环超时，请检查 53 端口占用与 /etc/resolv.conf 配置。",
			mixedPort, dnsRes.Detail, coreLabel, fakeIPCIDR,
		)
	case proxyRes.OK && asymmetricRisk:
		diagnosis = fmt.Sprintf(
			"本机混合代理端口 :%d 与 Fake-IP 均正常，但检测到透明转发或非对称路由风险（%s）。手动挂 :%d 代理可正常国际跨境访问，但局域网设备走旁路透明网关时可能偶发断流或打不开网页，请按风险提示核对宿主机网络参数。",
			mixedPort, strings.Join(riskReasons, "；"), mixedPort,
		)
	case proxyRes.OK:
		tr.Detail = fmt.Sprintf("本机混合端口 :%d、%s Fake-IP（%s）及宿主机透明转发环境均校验正常", mixedPort, coreLabel, fakeIPCIDR)
		return tr, ""
	default:
		diagnosis = fmt.Sprintf("本机混合代理端口 :%d 出口探测未通过（%s），请先检查代理节点可用性与策略组选择。", mixedPort, proxyRes.Detail)
		if !dnsRes.OK {
			diagnosis += fmt.Sprintf(" 同时 Fake-IP DNS 存在异常（%s）。", dnsRes.Detail)
		}
		if asymmetricRisk {
			diagnosis += fmt.Sprintf(" 另检测到透明转发风险（%s）。", strings.Join(riskReasons, "；"))
		}
	}

	tr.Detail = diagnosis
	return tr, diagnosis
}

func (s *Server) resolveThreeLightConfig(ir *schema.ConfigIR) threeLightProbeConfig {
	irMixedPort := 0
	dnsPort := 53
	if ir != nil {
		if ir.Network.MixedPort > 0 {
			irMixedPort = ir.Network.MixedPort
		}
		if ir.Network.DNSPort > 0 {
			dnsPort = ir.Network.DNSPort
		}
	}

	proxyAddr := config.ResolveMixedProxyAddr(irMixedPort)
	mixedPort := irMixedPort
	if _, pStr, err := net.SplitHostPort(proxyAddr); err == nil {
		if p, convErr := strconv.Atoi(pStr); convErr == nil && p > 0 {
			mixedPort = p
		}
	}
	if mixedPort <= 0 {
		mixedPort = 7890
	}

	cfg := threeLightProbeConfig{
		DomesticTargets:  []string{"223.5.5.5:53", "119.29.29.29:53"},
		ProxyAddr:        proxyAddr,
		MixedPort:        mixedPort,
		ProxyProbeURL:    "",
		DNSAddr:          fmt.Sprintf("127.0.0.1:%d", dnsPort),
		FakeIPTestDomain: "www.google.com",
		ProbeTimeout:     2 * time.Second,
	}

	if s.threeLightCfg != nil {
		if len(s.threeLightCfg.DomesticTargets) > 0 {
			cfg.DomesticTargets = append([]string(nil), s.threeLightCfg.DomesticTargets...)
		}
		if s.threeLightCfg.MixedPort > 0 {
			cfg.MixedPort = s.threeLightCfg.MixedPort
			if s.threeLightCfg.ProxyAddr == "" {
				cfg.ProxyAddr = fmt.Sprintf("127.0.0.1:%d", s.threeLightCfg.MixedPort)
			}
		}
		if s.threeLightCfg.ProxyAddr != "" {
			cfg.ProxyAddr = s.threeLightCfg.ProxyAddr
		}
		if s.threeLightCfg.ProxyProbeURL != "" {
			cfg.ProxyProbeURL = s.threeLightCfg.ProxyProbeURL
		}
		if s.threeLightCfg.DNSAddr != "" {
			cfg.DNSAddr = s.threeLightCfg.DNSAddr
		}
		if s.threeLightCfg.FakeIPTestDomain != "" {
			cfg.FakeIPTestDomain = s.threeLightCfg.FakeIPTestDomain
		}
		if s.threeLightCfg.ProbeTimeout > 0 {
			cfg.ProbeTimeout = s.threeLightCfg.ProbeTimeout
		}
		if s.threeLightCfg.HostForwardChecker != nil {
			cfg.HostForwardChecker = s.threeLightCfg.HostForwardChecker
		}
	}
	return cfg
}

func probeDomesticReachability(targets []string, timeout time.Duration) threeLightConnResult {
	return probeDomesticReachabilityCtx(context.Background(), targets, timeout)
}

func probeDomesticReachabilityCtx(ctx context.Context, targets []string, timeout time.Duration) threeLightConnResult {
	if len(targets) == 0 {
		return threeLightConnResult{OK: false, Detail: "未配置国内直连探针目标"}
	}
	if timeout <= 0 {
		timeout = 1500 * time.Millisecond
	}
	// Dial domestic targets concurrently so multiple unreachable endpoints still finish within a single timeout budget.
	pCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	type dialOutcome struct {
		target  string
		elapsed int
		err     error
	}
	ch := make(chan dialOutcome, len(targets))
	dialer := &net.Dialer{Timeout: timeout}
	for _, target := range targets {
		tgt := target
		SafeGo("ThreeLightDomesticDial", func() {
			start := time.Now()
			conn, err := dialer.DialContext(pCtx, "tcp", tgt)
			elapsed := int(time.Since(start).Milliseconds())
			if err == nil {
				_ = conn.Close()
				if elapsed <= 0 {
					elapsed = 1
				}
			}
			ch <- dialOutcome{target: tgt, elapsed: elapsed, err: err}
		})
	}

	var lastErr error
	for i := 0; i < len(targets); i++ {
		select {
		case res := <-ch:
			if res.err == nil {
				return threeLightConnResult{
					OK:        true,
					LatencyMs: res.elapsed,
					Detail:    fmt.Sprintf("国内直连正常 (%s, %dms)", res.target, res.elapsed),
				}
			}
			lastErr = res.err
		case <-pCtx.Done():
			lastErr = pCtx.Err()
			i = len(targets) // exit loop
		}
	}
	detail := "国内直连超时或不可达"
	if lastErr != nil {
		detail = fmt.Sprintf("国内直连不可达: %v", lastErr)
	}
	return threeLightConnResult{OK: false, LatencyMs: 0, Detail: detail}
}

func probeProxyReachability(proxyAddr, probeURL string, timeout time.Duration) threeLightConnResult {
	return probeProxyReachabilityCtx(context.Background(), proxyAddr, probeURL, timeout)
}

func probeProxyReachabilityCtx(ctx context.Context, proxyAddr, probeURL string, timeout time.Duration) threeLightConnResult {
	targets := defaultThreeLightProxyProbeURLs()
	if strings.TrimSpace(probeURL) != "" {
		targets = []string{strings.TrimSpace(probeURL)}
	}
	return probeProxyTargetsCtx(ctx, proxyAddr, targets, timeout)
}

func probeProxyTargetsCtx(ctx context.Context, proxyAddr string, targets []string, timeout time.Duration) threeLightConnResult {
	if len(targets) == 0 {
		targets = defaultThreeLightProxyProbeURLs()
	}
	if timeout <= 0 {
		timeout = 2000 * time.Millisecond
	}
	if strings.TrimSpace(proxyAddr) == "" {
		return threeLightConnResult{OK: false, Detail: "本地代理地址未配置"}
	}
	proxyURL, err := url.Parse("http://" + strings.TrimPrefix(strings.TrimPrefix(proxyAddr, "http://"), "https://"))
	if err != nil {
		return threeLightConnResult{OK: false, Detail: "本地代理地址无效: " + err.Error()}
	}

	tr := &http.Transport{
		Proxy:                 http.ProxyURL(proxyURL),
		DialContext:           (&net.Dialer{Timeout: timeout}).DialContext,
		ResponseHeaderTimeout: timeout,
		DisableKeepAlives:     true,
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}

	var saw403 bool
	var lastStatus int
	var lastErr error
	var totalElapsed int
	const probeUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

	for _, targetURL := range targets {
		perTimeout := timeout
		if len(targets) > 1 {
			perTimeout = timeout / time.Duration(len(targets))
			if perTimeout < 700*time.Millisecond {
				perTimeout = 700 * time.Millisecond
			}
		}
		pCtx, cancel := context.WithTimeout(ctx, perTimeout)
		req, err := http.NewRequestWithContext(pCtx, http.MethodGet, targetURL, nil)
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", probeUserAgent)

		start := time.Now()
		resp, err := client.Do(req)
		elapsed := int(time.Since(start).Milliseconds())
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		netutil.DrainAndCloseBody(resp)
		totalElapsed += elapsed

		if resp.StatusCode >= 200 && resp.StatusCode < 400 {
			if elapsed <= 0 {
				elapsed = 1
			}
			detail := fmt.Sprintf("代理链路连通正常 (%s, HTTP %d, %dms)", proxyAddr, resp.StatusCode, elapsed)
			if saw403 {
				detail = fmt.Sprintf("代理链路连通正常（主/备探针通过；部分 CDN 探针存在 403 风控拦截，不影响常规访问，%s, HTTP %d, %dms）", proxyAddr, resp.StatusCode, elapsed)
			}
			return threeLightConnResult{
				OK:        true,
				LatencyMs: elapsed,
				Detail:    detail,
			}
		}
		lastStatus = resp.StatusCode
		if resp.StatusCode == http.StatusForbidden {
			saw403 = true
		}
	}

	if lastStatus > 0 {
		if totalElapsed <= 0 {
			totalElapsed = 1
		}
		return threeLightConnResult{
			OK:        false,
			LatencyMs: totalElapsed,
			Detail:    fmt.Sprintf("代理节点返回异常状态 HTTP %d", lastStatus),
		}
	}
	if lastErr != nil {
		return threeLightConnResult{
			OK:        false,
			LatencyMs: 0,
			Detail:    fmt.Sprintf("代理出口探针失败 (%s): %v", proxyAddr, lastErr),
		}
	}
	return threeLightConnResult{OK: false, LatencyMs: 0, Detail: "代理出口探针未响应"}
}

func defaultThreeLightProxyProbeURLs() []string {
	return []string{
		"https://www.gstatic.com/generate_204",
		"http://connectivitycheck.gstatic.com/generate_204",
		"http://cp.cloudflare.com/generate_204",
	}
}

func probeFakeIPDNSResolution(dnsAddr, domain, fakeIPCIDR string, timeout time.Duration) threeLightDNSResult {
	return probeFakeIPDNSResolutionCtx(context.Background(), dnsAddr, domain, fakeIPCIDR, timeout)
}

func probeFakeIPDNSResolutionCtx(ctx context.Context, dnsAddr, domain, fakeIPCIDR string, timeout time.Duration) threeLightDNSResult {
	if timeout <= 0 {
		timeout = 1500 * time.Millisecond
	}
	_, fakeNet, err := net.ParseCIDR(fakeIPCIDR)
	if err != nil {
		_, fakeNet, _ = net.ParseCIDR(config.DefaultFakeIPRange)
	}

	ipStr, err := queryDNSARecordCtx(ctx, dnsAddr, domain, timeout)
	if err != nil {
		return threeLightDNSResult{
			OK:         false,
			ResolvedIP: "",
			Detail:     fmt.Sprintf("本地 DNS 解析失败 (%s): %v", dnsAddr, err),
		}
	}

	parsed := net.ParseIP(ipStr)
	if parsed != nil && fakeNet != nil && fakeNet.Contains(parsed) {
		return threeLightDNSResult{
			OK:         true,
			ResolvedIP: ipStr,
			Detail:     fmt.Sprintf("Fake-IP DNS 映射正常 (%s -> %s)", domain, ipStr),
		}
	}

	return threeLightDNSResult{
		OK:         false,
		ResolvedIP: ipStr,
		Detail:     fmt.Sprintf("DNS 解析未命中 Fake-IP 网段 %s (%s -> %s)", fakeIPCIDR, domain, ipStr),
	}
}

func buildDNSAQuery(domain string) ([]byte, error) {
	domain = strings.TrimSuffix(strings.TrimSpace(domain), ".")
	if domain == "" {
		return nil, fmt.Errorf("empty dns domain")
	}
	buf := make([]byte, 0, 64)
	// Header: ID=0x4358, Flags=0x0100 (RD=1), QDCOUNT=1
	buf = append(buf, 0x43, 0x58, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00)
	for _, label := range strings.Split(domain, ".") {
		if len(label) == 0 || len(label) > 63 {
			return nil, fmt.Errorf("invalid dns label %q", label)
		}
		buf = append(buf, byte(len(label)))
		buf = append(buf, label...)
	}
	buf = append(buf, 0x00, 0x00, 0x01, 0x00, 0x01) // QTYPE=A, QCLASS=IN
	return buf, nil
}

func skipDNSName(pkt []byte, offset int) (int, bool) {
	for offset < len(pkt) {
		length := int(pkt[offset])
		if length == 0 {
			return offset + 1, true
		}
		if length&0xC0 == 0xC0 {
			if offset+1 >= len(pkt) {
				return 0, false
			}
			return offset + 2, true
		}
		offset += 1 + length
	}
	return 0, false
}

func parseDNSARecordResponse(pkt []byte) (string, error) {
	if len(pkt) < 12 {
		return "", fmt.Errorf("truncated dns header")
	}
	qdCount := int(binary.BigEndian.Uint16(pkt[4:6]))
	anCount := int(binary.BigEndian.Uint16(pkt[6:8]))
	if anCount == 0 {
		return "", fmt.Errorf("no answer records in dns response")
	}

	offset := 12
	for i := 0; i < qdCount; i++ {
		next, ok := skipDNSName(pkt, offset)
		if !ok || next+4 > len(pkt) {
			return "", fmt.Errorf("malformed dns question")
		}
		offset = next + 4
	}

	for i := 0; i < anCount; i++ {
		next, ok := skipDNSName(pkt, offset)
		if !ok || next+10 > len(pkt) {
			return "", fmt.Errorf("malformed dns answer")
		}
		rtype := binary.BigEndian.Uint16(pkt[next : next+2])
		rdLen := int(binary.BigEndian.Uint16(pkt[next+8 : next+10]))
		rdataStart := next + 10
		if rdataStart+rdLen > len(pkt) {
			return "", fmt.Errorf("truncated dns rdata")
		}
		if rtype == 1 && rdLen == 4 {
			return net.IPv4(pkt[rdataStart], pkt[rdataStart+1], pkt[rdataStart+2], pkt[rdataStart+3]).String(), nil
		}
		offset = rdataStart + rdLen
	}
	return "", fmt.Errorf("no A record found in dns answer")
}

func queryDNSARecord(dnsAddr, domain string, timeout time.Duration) (string, error) {
	return queryDNSARecordCtx(context.Background(), dnsAddr, domain, timeout)
}

func queryDNSARecordCtx(ctx context.Context, dnsAddr, domain string, timeout time.Duration) (string, error) {
	query, err := buildDNSAQuery(domain)
	if err != nil {
		return "", err
	}
	pCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(pCtx, "udp", dnsAddr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if dl, ok := pCtx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}

	if _, err := conn.Write(query); err != nil {
		return "", err
	}
	resp := make([]byte, 1024)
	n, err := conn.Read(resp)
	if err != nil {
		return "", err
	}
	return parseDNSARecordResponse(resp[:n])
}

func detectDualProxyHint(r *http.Request) bool {
	if r != nil {
		for _, hdr := range []string{"Via", "Proxy-Connection", "Forwarded", "X-Forwarded-For"} {
			if strings.TrimSpace(r.Header.Get(hdr)) != "" {
				return true
			}
		}
	}
	for _, envKey := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		if strings.TrimSpace(os.Getenv(envKey)) != "" {
			return true
		}
	}
	return false
}

// --------------------------------------------------------------------------
// API 3: Configuration Backup & Restore (.tar.gz Migration Bundle)
// --------------------------------------------------------------------------

func (s *Server) handleSystemBackupExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var buf bytes.Buffer
	if err := backup.ExportConfigTarGz(s.workDir, &buf); err != nil {
		http.Error(w, "failed to export backup archive: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="cubex-config-backup.tar.gz"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(buf.Bytes())
	}
}

func (s *Server) handleSystemBackupImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, backup.MaxBackupUploadBytes)

	var stream io.Reader
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(backup.MaxBackupUploadBytes); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			sendJSON(w, map[string]any{"ok": false, "error": "invalid multipart upload: " + err.Error()})
			return
		}
		var file io.ReadCloser
		var err error
		for _, field := range []string{"file", "backup", "package"} {
			file, _, err = r.FormFile(field)
			if err == nil {
				break
			}
		}
		if err != nil && r.MultipartForm != nil {
			for _, files := range r.MultipartForm.File {
				if len(files) > 0 {
					file, err = files[0].Open()
					break
				}
			}
		}
		if err != nil || file == nil {
			w.WriteHeader(http.StatusBadRequest)
			sendJSON(w, map[string]any{"ok": false, "error": "missing backup file in multipart form"})
			return
		}
		defer file.Close()
		stream = file
	} else {
		stream = r.Body
	}

	restoredItems, err := backup.ImportConfigTarGz(s.workDir, stream, backup.MaxBackupUploadBytes)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// Reload IR and subsystems if config.ir.json was restored
	hasIR := false
	for _, item := range restoredItems {
		if item == "config.ir.json" {
			hasIR = true
			break
		}
	}
	if hasIR && s.engMgr != nil {
		irPath := filepath.Join(s.dataDir(), "config.ir.json")
		if raw, rErr := os.ReadFile(irPath); rErr == nil {
			var restoredIR schema.ConfigIR
			if json.Unmarshal(raw, &restoredIR) == nil {
				restoredIR.NormalizeDefaults()
				schema.SyncAllStrategyGroups(&restoredIR)
				if uErr := s.engMgr.UpdateIRWithErr(&restoredIR); uErr == nil {
					s.UpdateIRAndReload(s.engMgr.GetIR(), 50*time.Millisecond)
				}
			}
		}
	}
	if s.devMgr != nil {
		s.devMgr.Reload()
	}
	if s.logBuffer != nil {
		s.logBuffer.Add("INFO", "BACKUP", fmt.Sprintf("轻量迁移包原子恢复完成，共还原 %d 个核心配置文件", len(restoredItems)))
	}

	sendJSON(w, map[string]any{
		"ok":             true,
		"restored_items": restoredItems,
	})
}

func (s *Server) handlePrivacyDiagnosticBundle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	memSnap := s.getLiveMemorySnapshot()
	in := backup.PrivacyBundleInput{
		DataDir:     s.dataDir(),
		Version:     version,
		AppVmRSSMB:  memSnap.appVmRSS,
		CoreVmRSSMB: memSnap.coreVmRSS,
		TotalRAMMB:  int(perf.DetectTotalRAMMb()),
	}
	if s.engMgr != nil {
		in.ActiveEngine = string(s.engMgr.GetActiveEngine())
		if ir := s.engMgr.GetIR(); ir != nil {
			in.ProxyMode = string(ir.Meta.ProxyMode)
			if ir.DNS.EnableFakeIP {
				in.DNSMode = "fake-ip"
			} else {
				in.DNSMode = "real-ip"
			}
			caps := s.buildCapabilitiesPayload(ir)
			if cv, ok := caps["core_versions"].(map[string]string); ok {
				in.CoreVersions = cv
			} else if cvAny, ok := caps["core_versions"].(map[string]any); ok {
				m := make(map[string]string, len(cvAny))
				for k, v := range cvAny {
					m[k] = fmt.Sprintf("%v", v)
				}
				in.CoreVersions = m
			}
		}
	}
	if s.webhookMgr != nil {
		mc := s.webhookMgr.GetMaskedConfig()
		in.WebhookEnabled = mc.Enabled
		in.WebhookHasSec = mc.HasSecret
		in.WebhookCooldown = mc.CooldownMinutes
		in.WebhookRecords = len(s.webhookMgr.GetHistory())
	}
	if s.logBuffer != nil {
		rawLogs := s.logBuffer.GetLogs(40)
		in.RecentLogs = make([]backup.PrivacyLogEntry, 0, len(rawLogs))
		for _, entry := range rawLogs {
			in.RecentLogs = append(in.RecentLogs, backup.PrivacyLogEntry{
				Time:    entry.Timestamp,
				Level:   entry.Level,
				Source:  entry.Module,
				Message: entry.Message,
			})
		}
	}
	if s.rosMgr != nil {
		if cfg := s.rosMgr.GetConfig(); cfg != nil {
			in.ExtraSecrets = append(in.ExtraSecrets, cfg["host"], cfg["user"], cfg["password"])
		}
	}

	raw, _, err := backup.BuildPrivacyDiagnosticBundle(in)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	filename := fmt.Sprintf("cubex-privacy-diagnostics-%s-%s.json", time.Now().Format("20060102-150405"), version)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) handleSystemBackupV2Export(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Passphrase       string `json:"passphrase"`
		IncludeHostCreds bool   `json:"include_host_creds"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req)
	}

	bundle, err := backup.ExportPortableBackup(s.dataDir(), version, req.Passphrase, req.IncludeHostCreds)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	raw, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		sendJSON(w, map[string]any{"ok": false, "error": "序列化备份文件失败: " + err.Error()})
		return
	}

	modeTag := "share"
	if bundle.Encrypted {
		modeTag = "enc"
	}
	filename := fmt.Sprintf("cubex-backup-%s-%s-%s.cubex-backup.json", time.Now().Format("20060102-150405"), version, modeTag)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) handleSystemBackupV2Import(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, backup.MaxPortableBackupBytes+1024*64)
	var rawJSON []byte
	var passphrase string

	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(backup.MaxPortableBackupBytes); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			sendJSON(w, map[string]any{"ok": false, "error": "上传内容超过 8 MiB 或格式无效: " + err.Error()})
			return
		}
		passphrase = r.FormValue("passphrase")
		var file io.ReadCloser
		var err error
		for _, field := range []string{"file", "backup", "package"} {
			file, _, err = r.FormFile(field)
			if err == nil {
				break
			}
		}
		if err != nil && r.MultipartForm != nil {
			for _, files := range r.MultipartForm.File {
				if len(files) > 0 {
					file, err = files[0].Open()
					break
				}
			}
		}
		if err != nil || file == nil {
			w.WriteHeader(http.StatusBadRequest)
			sendJSON(w, map[string]any{"ok": false, "error": "未检测到 .cubex-backup.json 备份文件"})
			return
		}
		defer file.Close()
		rawJSON, err = io.ReadAll(io.LimitReader(file, backup.MaxPortableBackupBytes+1))
		if err != nil || len(rawJSON) > backup.MaxPortableBackupBytes {
			w.WriteHeader(http.StatusBadRequest)
			sendJSON(w, map[string]any{"ok": false, "error": "备份文件读取失败或超过 8 MiB 限制"})
			return
		}
	} else {
		body, err := io.ReadAll(io.LimitReader(r.Body, backup.MaxPortableBackupBytes+1))
		if err != nil || len(body) > backup.MaxPortableBackupBytes {
			w.WriteHeader(http.StatusBadRequest)
			sendJSON(w, map[string]any{"ok": false, "error": "请求体积超过 8 MiB 安全限制"})
			return
		}
		var env struct {
			Passphrase string          `json:"passphrase"`
			Backup     json.RawMessage `json:"backup"`
			BackupJSON string          `json:"backup_json"`
			Format     string          `json:"format"`
		}
		if json.Unmarshal(body, &env) == nil && (len(bytes.TrimSpace(env.Backup)) > 0 || strings.TrimSpace(env.BackupJSON) != "") {
			passphrase = env.Passphrase
			if len(bytes.TrimSpace(env.Backup)) > 0 {
				rawJSON = env.Backup
			} else {
				rawJSON = []byte(env.BackupJSON)
			}
		} else {
			rawJSON = body
			passphrase = strings.TrimSpace(r.Header.Get("X-Backup-Passphrase"))
		}
	}

	var prevIR *schema.ConfigIR
	if s.engMgr != nil {
		if cur := s.engMgr.GetIR(); cur != nil {
			prevIR = cur.Clone()
		}
	}

	result, err := backup.ImportPortableBackup(s.dataDir(), rawJSON, passphrase, func(restoredIR *schema.ConfigIR) error {
		if restoredIR != nil && s.engMgr != nil {
			if err := s.engMgr.DryRunValidateIR(restoredIR); err != nil {
				return err
			}
			if err := s.engMgr.UpdateIRWithErr(restoredIR); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if prevIR != nil && s.engMgr != nil {
			_ = s.engMgr.UpdateIRWithErr(prevIR)
		}
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	if s.engMgr != nil {
		if curIR := s.engMgr.GetIR(); curIR != nil {
			s.UpdateIRAndReload(curIR, 50*time.Millisecond)
		}
	}
	if s.devMgr != nil {
		s.devMgr.Reload()
	}
	if s.webhookMgr != nil {
		s.webhookMgr.Reload()
	}
	if s.logBuffer != nil {
		s.logBuffer.Add("INFO", "BACKUP", fmt.Sprintf("v2 迁移恢复成功（来源架构:%s -> 当前:%s，文件:%d 项）", result.SourceArch, result.TargetArch, len(result.RestoredItems)))
	}

	sendJSON(w, map[string]any{
		"ok":                 true,
		"restored_items":     result.RestoredItems,
		"source_arch":        result.SourceArch,
		"target_arch":        result.TargetArch,
		"arch_normalized":    result.ArchNormalized,
		"encrypted":          result.Encrypted,
		"desensitized":       result.Desensitized,
		"include_host_creds": result.IncludeHostCreds,
	})
}

// --------------------------------------------------------------------------
// API 4: Active Outbound Node Real-Time Rates Aggregation
// --------------------------------------------------------------------------

func (s *Server) handleProxyActiveRates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	emptyResp := func() {
		sendJSON(w, map[string]any{
			"active_node_rates": map[string]ActiveNodeRate{},
		})
	}

	if s.engMgr == nil {
		emptyResp()
		return
	}

	ir := s.engMgr.GetIR()
	clashPort := 9090
	clashSecret := ""
	if ir != nil {
		if ir.Network.ClashAPIPort > 0 {
			clashPort = ir.Network.ClashAPIPort
		}
		clashSecret = ir.Network.ClashSecret
	}

	clashBase := config.ResolveClashAPIBase(clashPort)
	apiClient := clashapi.NewClient(clashBase, clashSecret, netutil.NewBoundedHTTPClient(800*time.Millisecond))

	ctx, cancel := context.WithTimeout(r.Context(), 800*time.Millisecond)
	defer cancel()

	connsResp, err := apiClient.GetConnections(ctx)
	if err != nil || connsResp == nil {
		emptyResp()
		return
	}

	s.activeRateOnce.Do(func() {
		if s.activeRateTracker == nil {
			s.activeRateTracker = newActiveRateTracker()
		}
	})
	rates := s.activeRateTracker.Compute(connsResp.Connections, ir, time.Now())
	sendJSON(w, map[string]any{
		"active_node_rates": rates,
	})
}

func isBuiltInOutboundName(name string) bool {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "", "DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE", "GLOBAL", "BLOCK", "DNS-OUT":
		return true
	}
	return false
}

func resolveConnectionOutboundNode(chains []string, proxySet, groupSet map[string]bool) string {
	if len(chains) == 0 {
		return ""
	}
	// First pass: exact match against known physical proxy nodes in IR
	for _, c := range chains {
		c = strings.TrimSpace(c)
		if isBuiltInOutboundName(c) {
			continue
		}
		if proxySet[c] {
			return c
		}
	}
	// Second pass: pick first chain element that is neither a built-in nor a strategy group
	for _, c := range chains {
		c = strings.TrimSpace(c)
		if isBuiltInOutboundName(c) || groupSet[c] {
			continue
		}
		return c
	}
	return ""
}

func (t *activeRateTracker) Compute(conns []clashapi.ConnectionEntry, ir *schema.ConfigIR, now time.Time) map[string]ActiveNodeRate {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.prevConns == nil {
		t.prevConns = make(map[string]connRateSample)
	}

	proxySet := make(map[string]bool)
	groupSet := make(map[string]bool)
	if ir != nil {
		for _, p := range ir.Proxies {
			if !isBuiltInOutboundName(p.Name) {
				proxySet[p.Name] = true
			}
		}
		for _, g := range ir.Groups {
			if g.Name != "" {
				groupSet[g.Name] = true
			}
		}
	}

	hasPrevTick := !t.lastSampleAt.IsZero()
	dt := now.Sub(t.lastSampleAt).Seconds()
	if !hasPrevTick || dt < 0.05 {
		dt = 1.0
	}

	nextPrev := make(map[string]connRateSample, len(conns))
	rates := make(map[string]ActiveNodeRate)

	for _, c := range conns {
		if c.ID == "" {
			continue
		}
		node := resolveConnectionOutboundNode(c.Chains, proxySet, groupSet)
		if node == "" {
			continue
		}

		nextPrev[c.ID] = connRateSample{
			Upload:   c.Upload,
			Download: c.Download,
		}

		var dUp, dDown int64
		if prev, ok := t.prevConns[c.ID]; ok {
			if c.Upload > prev.Upload {
				dUp = c.Upload - prev.Upload
			}
			if c.Download > prev.Download {
				dDown = c.Download - prev.Download
			}
		} else if hasPrevTick {
			if c.Upload > 0 {
				dUp = c.Upload
			}
			if c.Download > 0 {
				dDown = c.Download
			}
		} else if !c.Start.IsZero() {
			if age := now.Sub(c.Start); age >= 100*time.Millisecond && age <= 120*time.Second {
				cur := rates[node]
				cur.UpBps += int64(float64(c.Upload) / age.Seconds())
				cur.DownBps += int64(float64(c.Download) / age.Seconds())
				rates[node] = cur
				continue
			}
		}

		cur := rates[node]
		cur.UpBps += int64(float64(dUp) / dt)
		cur.DownBps += int64(float64(dDown) / dt)
		rates[node] = cur
	}

	t.prevConns = nextPrev
	t.lastSampleAt = now
	return rates
}
