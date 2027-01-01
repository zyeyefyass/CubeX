package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zyeyefyass/CubeX/internal/clashapi"
	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/device"
	"github.com/zyeyefyass/CubeX/internal/netutil"
	"github.com/zyeyefyass/CubeX/internal/probe"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

// IPPerspectiveCache holds 1-hour cached IP perspective results (Gemini 4.0 requirement)
type ipPerspectiveEntry struct {
	data      map[string]any
	expiresAt time.Time
}

var (
	ipPerspectiveMu    sync.RWMutex
	ipPerspectiveCache = make(map[string]ipPerspectiveEntry)

	overrideReloadMu    sync.Mutex
	overrideReloadTimer *time.Timer
)

// registerV97Routes registers all CubeX v9.7.0 core upgrade endpoints
func (s *Server) registerV97Routes(mux *http.ServeMux) {
	// 1. Stable Triangle Node Score Engine
	mux.HandleFunc("/api/v1/config/proxies/triangle-scores", s.handleProxyTriangleScores)
	mux.HandleFunc("/api/v1/config/proxies/burst-speedtest", s.handleProxyBurstSpeedtest)

	// 2. Target-Aware Smart Failover / TTFB Routing

	// 3. Dynamic Filter Group Boolean Matching (ALL / OR / AND)

	// 4. Three-Level Connections Tree & Non-Destructive Override
	mux.HandleFunc("/api/v1/telemetry/connections", s.handleTelemetryConnectionsTree)
	mux.HandleFunc("/api/v1/engine/connections", s.handleEngineConnections)
	mux.HandleFunc("/api/v1/rules/override-target", s.handleRuleOverrideTarget)
	mux.HandleFunc("/api/v1/rules/user-overrides/target", s.handleRuleOverrideTarget)

	// 5. Four-Quadrant IP Quality & Residential Risk Perspective
	mux.HandleFunc("/api/v1/config/proxies/ip-perspective", s.handleProxyIPPerspective)
}

// --------------------------------------------------------------------------
// 1. Stable Triangle Score Engine Handlers
// --------------------------------------------------------------------------

// collectProtectedProxyNames returns proxy names referenced by chained proxies
// (both relay targets and landing nodes) or explicit per-device node bindings.
func collectProtectedProxyNames(ir *schema.ConfigIR) map[string]bool {
	if ir == nil {
		return nil
	}
	protected := make(map[string]bool)
	for _, p := range ir.Proxies {
		if t := schema.ExtractProxyDialerTarget(p); t != "" {
			protected[t] = true
			if p.Name != "" {
				protected[p.Name] = true
			}
		}
	}
	for _, d := range ir.DevicePolicies {
		if strings.EqualFold(strings.TrimSpace(d.Mode), "node") {
			if b := strings.TrimSpace(d.BoundNode); b != "" {
				protected[b] = true
			}
		}
	}
	return protected
}

func (s *Server) handleProxyTriangleScores(w http.ResponseWriter, r *http.Request) {
	if s.triangleEngine == nil {
		sendJSON(w, map[string]any{"ok": false, "error": "triangle engine not initialized"})
		return
	}

	ir := s.engMgr.GetIR()
	if ir == nil {
		sendJSON(w, map[string]any{"ok": false, "error": "IR not available"})
		return
	}

	targetNode := strings.TrimSpace(r.URL.Query().Get("node"))
	protected := collectProtectedProxyNames(ir)

	// Seed latest delay cache into triangle engine if delay is available
	s.delayCacheMu.RLock()
	for node, entry := range s.delayCache {
		if entry.result.Delay > 0 && entry.result.Delay < 9999 {
			s.triangleEngine.RecordLatency(node, entry.result.Delay)
		}
	}
	s.delayCacheMu.RUnlock()

	wLat, wJit, wBw := s.triangleEngine.GetWeights()
	weights := map[string]any{
		"latency":   int(wLat * 100),
		"jitter":    int(wJit * 100),
		"bandwidth": int(wBw * 100),
	}

	if targetNode != "" {
		stat := s.triangleEngine.EvaluateCompositeScore(targetNode, s.circuitBreaker, protected[targetNode])
		sendJSON(w, map[string]any{
			"ok":      true,
			"weights": weights,
			"node":    targetNode,
			"stat":    stat,
		})
		return
	}

	allScores := s.triangleEngine.GetAllScores()
	for name := range allScores {
		allScores[name] = s.triangleEngine.EvaluateCompositeScore(name, s.circuitBreaker, protected[name])
	}

	// Ensure all current proxies are represented in result
	for _, p := range ir.Proxies {
		if _, exists := allScores[p.Name]; !exists {
			allScores[p.Name] = s.triangleEngine.EvaluateCompositeScore(p.Name, s.circuitBreaker, protected[p.Name])
		}
	}

	sendJSON(w, map[string]any{
		"ok":      true,
		"weights": weights,
		"count":   len(allScores),
		"scores":  allScores,
	})
}

const maxGroupBandwidthTopN = 3

var burstSpeedtestPayloadURLs = []string{
	"https://speed.cloudflare.com/__down?bytes=2097152",
	"http://speed.cloudflare.com/__down?bytes=2097152",
}

func (s *Server) ensureBandwidthProber() *probe.BandwidthProber {
	if s.bandwidthProber != nil {
		return s.bandwidthProber
	}
	s.bandwidthInitOnce.Do(func() {
		if s.bandwidthProber == nil {
			s.bandwidthProber = probe.NewBandwidthProber(probe.DefaultQuotaConfig)
		}
	})
	return s.bandwidthProber
}

func (s *Server) resolveProbeSlotRestoreTarget(ir *schema.ConfigIR) string {
	if ir != nil {
		for _, g := range ir.Groups {
			if g.Name == "🌐 国外流量" || g.Name == "🚀 国外" || g.Name == "PROXY" || g.Name == "🐟 漏网之鱼" {
				return g.Name
			}
		}
		for _, g := range ir.Groups {
			if !g.Disabled && g.Name != "DIRECT" && g.Name != "REJECT" && g.Name != "🎯 全球直连" && g.Name != "🛑 广告拦截" && g.Name != schema.ProbeSlotGroupName {
				return g.Name
			}
		}
		if ir.Meta.ActiveEngine == schema.EngineSingbox {
			return "direct"
		}
	}
	return "DIRECT"
}

func (s *Server) probeSingleNodeBandwidth(
	ctx context.Context,
	ir *schema.ConfigIR,
	targetNode schema.ProxyNode,
	probeDelay int,
	forceRefresh bool,
) (*probe.BandwidthResult, int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	clashPort := 9090
	mixedPort := 7890
	clashSecret := ""
	if ir != nil {
		if ir.Network.ClashAPIPort > 0 {
			clashPort = ir.Network.ClashAPIPort
		}
		if ir.Network.MixedPort > 0 {
			mixedPort = ir.Network.MixedPort
		}
		clashSecret = ir.Network.ClashSecret
	}

	prober := s.ensureBandwidthProber()
	fp := schema.ComputeNodeContentFingerprint(targetNode)
	cacheKey := targetNode.Name + "@" + fp
	proxyURLStr := config.ResolveMixedProxyURL(mixedPort)

	if !forceRefresh {
		if cached, ok := prober.PeekCache(cacheKey); ok {
			return cached, mixedPort, nil
		}
	}

	s.bandwidthProbeMu.Lock()
	defer s.bandwidthProbeMu.Unlock()

	if !forceRefresh {
		if cached, ok := prober.PeekCache(cacheKey); ok {
			return cached, mixedPort, nil
		}
	}

	clashClient := clashapi.NewClient(config.ResolveClashAPIBase(clashPort), clashSecret, nil)
	restoreTarget := s.resolveProbeSlotRestoreTarget(ir)

	swCtx, swCancel := context.WithTimeout(ctx, 2*time.Second)
	_ = clashClient.SwitchProxy(swCtx, schema.ProbeSlotGroupName, targetNode.Name)
	swCancel()

	// 无论正常完成、取消或发生异常，defer 强制复位 cubex-probe-slot（使用独立后台上下文防止前端断连导致复位失效）
	defer func() {
		resetCtx, resetCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = clashClient.SwitchProxy(resetCtx, schema.ProbeSlotGroupName, restoreTarget)
		resetCancel()
	}()

	var lastErr error
	for _, burstCDNURL := range burstSpeedtestPayloadURLs {
		if ctx.Err() != nil {
			return nil, mixedPort, ctx.Err()
		}
		nodeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		res, pErr := prober.ProbeWithKey(nodeCtx, cacheKey, proxyURLStr, burstCDNURL, forceRefresh)
		cancel()
		if pErr == nil && res != nil && res.BytesSampled > 0 {
			if s.triangleEngine != nil {
				if probeDelay > 0 {
					s.triangleEngine.RecordLatency(targetNode.Name, probeDelay)
				}
				s.triangleEngine.RecordPassiveTraffic(targetNode.Name, uint64(res.BytesSampled), res.DurationMs)
				s.triangleEngine.RecordActiveBandwidthSample(targetNode.Name, res.ThroughputMbps, uint64(res.BytesSampled))
			}
			ipPerspectiveMu.Lock()
			delete(ipPerspectiveCache, targetNode.Name)
			ipPerspectiveMu.Unlock()
			return res, mixedPort, nil
		}
		lastErr = pErr
		if errors.Is(pErr, probe.ErrQuotaExceeded) || ctx.Err() != nil {
			break
		}
	}

	if lastErr == nil {
		lastErr = errors.New("吞吐抽检未收到有效数据流")
	}
	return nil, mixedPort, lastErr
}

// handleProxyBurstSpeedtest executes a quota-guarded micro burst test (<= 2MB) strictly through BandwidthProber
// without fabricating synthetic bandwidth when 0 bytes are transferred.
func (s *Server) handleProxyBurstSpeedtest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Node string `json:"node"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	nodeName := strings.TrimSpace(req.Node)
	if nodeName == "" {
		nodeName = strings.TrimSpace(r.URL.Query().Get("node"))
	}
	if nodeName == "" {
		sendJSON(w, map[string]any{"ok": false, "error": "missing node parameter"})
		return
	}

	ir := s.engMgr.GetIR()
	clashPort := 9090
	mixedPort := 7890
	clashSecret := ""
	if ir != nil {
		if ir.Network.ClashAPIPort > 0 {
			clashPort = ir.Network.ClashAPIPort
		}
		if ir.Network.MixedPort > 0 {
			mixedPort = ir.Network.MixedPort
		}
		clashSecret = ir.Network.ClashSecret
	}

	targetNode := schema.ProxyNode{Name: nodeName}
	if ir != nil {
		for _, p := range ir.Proxies {
			if p.Name == nodeName {
				targetNode = p
				break
			}
		}
	}

	if targetNode.Disabled {
		sendJSON(w, map[string]any{
			"ok":     false,
			"error":  "该节点已禁用，请先启用后再进行吞吐抽检",
			"status": "disabled",
		})
		return
	}

	prober := s.ensureBandwidthProber()
	probeRes := s.testNodeRealDelayFresh(targetNode, clashPort, clashSecret)
	probeDelay := probeRes.Delay
	if probeDelay > 0 && s.triangleEngine != nil {
		s.triangleEngine.RecordLatency(nodeName, probeDelay)
	}

	var transferredBytes int64
	var burstDurationMs int64
	var speedMbps float64
	var testErr error

	if probeDelay > 0 {
		bwRes, usedMixedPort, bErr := s.probeSingleNodeBandwidth(r.Context(), ir, targetNode, probeDelay, true)
		mixedPort = usedMixedPort
		if bErr != nil {
			testErr = bErr
		} else if bwRes != nil {
			transferredBytes = bwRes.BytesSampled
			burstDurationMs = bwRes.DurationMs
			speedMbps = bwRes.ThroughputMbps
		}
	}

	usedQuota, limitQuota := prober.GetDailyUsage()
	if errors.Is(testErr, probe.ErrQuotaExceeded) {
		sendJSON(w, map[string]any{
			"ok":                false,
			"quota_exceeded":    true,
			"error":             fmt.Sprintf("24 小时带宽抽检流量已达 %d MiB 安全上限，已触发省流熔断保护", limitQuota/(1024*1024)),
			"node":              nodeName,
			"delay_ms":          probeDelay,
			"bytes":             0,
			"duration_ms":       0,
			"speed_mbps":        0,
			"daily_used_bytes":  usedQuota,
			"daily_limit_bytes": limitQuota,
		})
		return
	}

	newStat := probe.NodeTriangleMetrics{}
	if s.triangleEngine != nil {
		newStat = s.triangleEngine.GetNodeScore(nodeName)
	}
	if transferredBytes > 0 {
		s.scheduleSavePersistentDelayCache()
	}

	if s.logBuffer != nil {
		s.logBuffer.Add("INFO", "TRIANGLE_BURST", fmt.Sprintf("单节点闪电抽检完成 [%s]: 耗时=%dms, 传输=%d字节 (≤2MB限流), 实测速率=%.2fMbps, 新综合分=%.1f",
			nodeName, burstDurationMs, transferredBytes, speedMbps, newStat.TotalScore))
	}

	runtime.GC()
	debug.FreeOSMemory()

	respPayload := map[string]any{
		"ok":                true,
		"node":              nodeName,
		"delay_ms":          probeDelay,
		"bytes":             transferredBytes,
		"duration_ms":       burstDurationMs,
		"speed_mbps":        speedMbps,
		"new_stat":          newStat,
		"mixed_port":        mixedPort,
		"daily_used_bytes":  usedQuota,
		"daily_limit_bytes": limitQuota,
	}
	if testErr != nil && transferredBytes == 0 {
		respPayload["warning"] = testErr.Error()
	}
	sendJSON(w, respPayload)
}

type groupBandwidthNodeResult struct {
	Node           string  `json:"node"`
	DelayMs        int     `json:"delay_ms"`
	BytesSampled   int64   `json:"bytes_sampled"`
	DurationMs     int64   `json:"duration_ms"`
	ThroughputMbps float64 `json:"throughput_mbps"`
	SpeedGrade     string  `json:"speed_grade,omitempty"`
	Cached         bool    `json:"cached,omitempty"`
	TriangleScore  float64 `json:"triangle_score,omitempty"`
	Error          string  `json:"error,omitempty"`
}

func (s *Server) collectGroupTopBandwidthCandidates(ir *schema.ConfigIR, groupName string) []schema.ProxyNode {
	if ir == nil || groupName == "" {
		return nil
	}
	proxyByName := make(map[string]schema.ProxyNode, len(ir.Proxies))
	for _, p := range ir.Proxies {
		if p.Name != "" {
			proxyByName[p.Name] = p
		}
	}
	groupByName := make(map[string]schema.StrategyGroup, len(ir.Groups))
	for _, g := range ir.Groups {
		if g.Name != "" {
			groupByName[g.Name] = g
		}
	}

	visitedGroups := make(map[string]bool)
	seenNodes := make(map[string]bool)
	var collected []schema.ProxyNode

	var walkGroup func(name string, depth int)
	walkGroup = func(name string, depth int) {
		if depth > 4 || name == "" {
			return
		}
		if g, isGrp := groupByName[name]; isGrp {
			if visitedGroups[name] {
				return
			}
			visitedGroups[name] = true
			for _, member := range g.Proxies {
				walkGroup(member, depth+1)
			}
			return
		}
		if p, ok := proxyByName[name]; ok && !seenNodes[name] {
			seenNodes[name] = true
			if p.Disabled || p.Type == "direct" || p.Type == "block" || p.Type == "reject" || isSelfLoopbackProxyTarget(p, ir.Network.ClashAPIPort, ir) {
				return
			}
			collected = append(collected, p)
		}
	}
	walkGroup(groupName, 0)

	type candidateRank struct {
		node  schema.ProxyNode
		score int
	}
	healthy := make([]candidateRank, 0, len(collected))
	standby := make([]schema.ProxyNode, 0)
	var ewmaScores map[string]probe.NodeEWMA
	if s.ewmaMgr != nil {
		ewmaScores = s.ewmaMgr.GetAllScores()
	}

	for _, p := range collected {
		st := strings.ToLower(strings.TrimSpace(p.DelayStatus))
		isOK := p.Delay > 0 && (st == "" || st == "ok" || st == "ok_tcp_fallback")
		if isOK {
			eff := p.Delay
			if ew, exists := ewmaScores[p.Name]; exists && ew.EffectiveDelay > 0 && ew.ConsecutiveFails == 0 {
				eff = ew.EffectiveDelay
			}
			healthy = append(healthy, candidateRank{node: p, score: eff})
		} else if p.Delay == 0 && st == "" {
			standby = append(standby, p)
		}
	}

	// 若尚未做过任何延迟测速（全部处于 STANDBY），仅对前 6 个待测节点做轻量 204 预探寻可用候选
	if len(healthy) == 0 && len(standby) > 0 && ir.Network.ClashAPIPort > 0 {
		limitProbe := len(standby)
		if limitProbe > 6 {
			limitProbe = 6
		}
		for _, p := range standby[:limitProbe] {
			res := s.testNodeRealDelayWithOpts(p, ir.Network.ClashAPIPort, ir.Network.ClashSecret, false)
			if res.Delay > 0 && (res.Status == "" || res.Status == "ok" || res.Status == "ok_tcp_fallback") {
				p.Delay = res.Delay
				p.DelayStatus = res.Status
				healthy = append(healthy, candidateRank{node: p, score: res.Delay})
			}
		}
	}

	sort.SliceStable(healthy, func(i, j int) bool {
		if healthy[i].score != healthy[j].score {
			return healthy[i].score < healthy[j].score
		}
		return healthy[i].node.Name < healthy[j].node.Name
	})

	outLen := len(healthy)
	if outLen > maxGroupBandwidthTopN {
		outLen = maxGroupBandwidthTopN
	}
	out := make([]schema.ProxyNode, 0, outLen)
	for i := 0; i < outLen; i++ {
		out = append(out, healthy[i].node)
	}
	return out
}

// handleGroupBandwidthProbe handles GET (daily quota query) and POST (serial Top-3 micro-chunk throughput sampling)
// for a single strategy group via /api/v1/probe/group-bandwidth.
func (s *Server) handleGroupBandwidthProbe(w http.ResponseWriter, r *http.Request) {
	prober := s.ensureBandwidthProber()
	if r.Method == http.MethodGet {
		used, limit := prober.GetDailyUsage()
		sendJSON(w, map[string]any{
			"ok":                true,
			"daily_used_bytes":  used,
			"daily_limit_bytes": limit,
			"max_chunk_bytes":   probe.DefaultQuotaConfig.MaxChunkBytes,
			"max_nodes":         maxGroupBandwidthTopN,
		})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Group string `json:"group"`
		Force bool   `json:"force"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, map[string]any{"ok": false, "error": "请求参数格式错误"})
		return
	}
	groupName := strings.TrimSpace(req.Group)
	if groupName == "" || groupName == schema.ProbeSlotGroupName {
		sendJSON(w, map[string]any{"ok": false, "error": "请指定有效的策略组名称"})
		return
	}

	ir := s.engMgr.GetIR()
	if ir == nil {
		sendJSON(w, map[string]any{"ok": false, "error": "配置尚未初始化"})
		return
	}

	candidates := s.collectGroupTopBandwidthCandidates(ir, groupName)
	if len(candidates) == 0 {
		used, limit := prober.GetDailyUsage()
		sendJSON(w, map[string]any{
			"ok":                false,
			"error":             fmt.Sprintf("策略组「%s」当前无可用的健康低延迟候选节点，请先完成延迟测速", groupName),
			"group":             groupName,
			"daily_used_bytes":  used,
			"daily_limit_bytes": limit,
		})
		return
	}

	results := make([]groupBandwidthNodeResult, 0, len(candidates))
	cachedCount := 0
	freshSampledCount := 0
	quotaExceeded := false

	for _, cand := range candidates {
		if r.Context().Err() != nil {
			break
		}
		bwRes, _, bErr := s.probeSingleNodeBandwidth(r.Context(), ir, cand, cand.Delay, req.Force)
		item := groupBandwidthNodeResult{
			Node:    cand.Name,
			DelayMs: cand.Delay,
		}
		if bErr != nil {
			if errors.Is(bErr, probe.ErrQuotaExceeded) {
				quotaExceeded = true
				item.Error = "24 小时抽检配额已达 50 MiB 上限"
				results = append(results, item)
				break
			}
			item.Error = bErr.Error()
		} else if bwRes != nil {
			item.BytesSampled = bwRes.BytesSampled
			item.DurationMs = bwRes.DurationMs
			item.ThroughputMbps = bwRes.ThroughputMbps
			item.SpeedGrade = bwRes.SpeedGrade
			item.Cached = bwRes.Cached
			if bwRes.Cached {
				cachedCount++
			} else {
				freshSampledCount++
			}
		}
		if s.triangleEngine != nil {
			item.TriangleScore = s.triangleEngine.GetNodeScore(cand.Name).TotalScore
		}
		results = append(results, item)
	}

	if freshSampledCount > 0 {
		s.scheduleSavePersistentDelayCache()
		runtime.GC()
		debug.FreeOSMemory()
	}

	usedQuota, limitQuota := prober.GetDailyUsage()
	if s.logBuffer != nil && len(results) > 0 {
		s.logBuffer.Add("INFO", "BW_GROUP_PROBE", fmt.Sprintf("策略组「%s」Top-%d 吞吐抽检完成（新测=%d, 缓存复用=%d, 今日累计=%.1f/%.0f MB）",
			groupName, len(results), freshSampledCount, cachedCount, float64(usedQuota)/(1024*1024), float64(limitQuota)/(1024*1024)))
	}

	sendJSON(w, map[string]any{
		"ok":                !quotaExceeded || freshSampledCount > 0 || cachedCount > 0,
		"group":             groupName,
		"candidates_count":  len(candidates),
		"tested_count":      len(results),
		"cached_count":      cachedCount,
		"fresh_count":       freshSampledCount,
		"quota_exceeded":    quotaExceeded,
		"results":           results,
		"daily_used_bytes":  usedQuota,
		"daily_limit_bytes": limitQuota,
	})
}

// --------------------------------------------------------------------------
// 2. Target-Aware Smart Failover Routing Handlers
// --------------------------------------------------------------------------

// --------------------------------------------------------------------------
// 3. Dynamic Filter Group Boolean Matching (ALL / OR / AND)
// --------------------------------------------------------------------------

// --------------------------------------------------------------------------
// 4. Three-Level Connections Tree & Non-Destructive Override
// --------------------------------------------------------------------------

type formattedConnection struct {
	ID              string    `json:"id"`
	Network         string    `json:"network"`
	Type            string    `json:"type"`
	SourceIP        string    `json:"source_ip"`
	SourcePort      string    `json:"source_port"`
	ClientMAC       string    `json:"client_mac"`
	ClientDevice    string    `json:"client_device"`
	DestinationIP   string    `json:"destination_ip"`
	DestinationPort string    `json:"destination_port"`
	Host            string    `json:"host"`
	LeafNode        string    `json:"leaf_node"`
	TopGroup        string    `json:"top_group"`
	Chains          []string  `json:"chains"`
	Rule            string    `json:"rule"`
	RulePayload     string    `json:"rule_payload"`
	UploadBytes     int64     `json:"upload_bytes"`
	DownloadBytes   int64     `json:"download_bytes"`
	StartTime       time.Time `json:"start_time"`
	DurationSec     int64     `json:"duration_sec"`
	IsOverridden    bool      `json:"is_overridden"`
	OverridePolicy  string    `json:"override_policy"` // DIRECT, PROXIES, REJECT, NONE
	WhitelistDirect bool      `json:"whitelist_direct,omitempty"`
}

func (s *Server) handleTelemetryConnectionsTree(w http.ResponseWriter, r *http.Request) {
	var items []engineConnItem
	var downTotal, upTotal int64
	if snap, err := s.fetchClashConnectionsSnapshot(r.Context(), traceClashTimeout); err == nil && snap != nil {
		items = snap.Items
		downTotal = snap.DownloadTotal
		upTotal = snap.UploadTotal
	}

	// Read UserOverrides for marking override policy
	var overrideSpec compiler.UserOverrideSpec
	if s.userOverrideMgr != nil {
		overrideSpec = s.userOverrideMgr.GetSpec()
	}
	directSet := make(map[string]bool, len(overrideSpec.ForceDirectDomains))
	for _, d := range overrideSpec.ForceDirectDomains {
		directSet[strings.ToLower(d)] = true
	}
	proxySet := make(map[string]bool, len(overrideSpec.ForceProxyDomains))
	for _, d := range overrideSpec.ForceProxyDomains {
		proxySet[strings.ToLower(d)] = true
	}
	rejectSet := make(map[string]bool, len(overrideSpec.ForceRejectDomains))
	for _, d := range overrideSpec.ForceRejectDomains {
		rejectSet[strings.ToLower(d)] = true
	}

	formatted := make([]formattedConnection, 0, len(items))
	now := time.Now()

	// 从当前 IR 动态解析 TUN 网段并预建设备 IP 映射表，避免硬编码前缀与 O(N*M) 重复加锁
	tunCIDR := "172.19.0.1/30"
	if ir := s.engMgr.GetIR(); ir != nil && strings.TrimSpace(ir.Network.TunIPv4) != "" {
		tunCIDR = strings.TrimSpace(ir.Network.TunIPv4)
	}
	_, tunNet, _ := net.ParseCIDR(tunCIDR)

	devByIP := make(map[string]device.Device)
	if s.devMgr != nil {
		for _, dev := range s.devMgr.GetDevices() {
			if dev.IP != "" {
				devByIP[dev.IP] = dev
			}
		}
	}

	for _, c := range items {
		durSec := int64(0)
		if !c.StartTime.IsZero() {
			durSec = int64(now.Sub(c.StartTime).Seconds())
			if durSec < 0 {
				durSec = 0
			}
		}

		// Level 1 primary key: MAC with fallback to SourceIP
		clientMAC := ""
		clientDevice := c.SrcIP
		parsedSrcIP := net.ParseIP(strings.TrimSpace(c.SrcIP))
		if tunNet != nil && parsedSrcIP != nil && tunNet.Contains(parsedSrcIP) {
			clientDevice = "CubeX 旁路由系统 (TUN内部回环)"
			clientMAC = "本机系统"
		} else if c.SrcIP == "127.0.0.1" || c.SrcIP == "::1" {
			clientDevice = "CubeX 控制面服务 (Localhost)"
			clientMAC = "本机系统"
		} else if dev, ok := devByIP[c.SrcIP]; ok {
			if dev.MAC != "" {
				clientMAC = dev.MAC
			}
			if dev.Name != "" {
				clientDevice = dev.Name
			} else if dev.HostName != "" {
				clientDevice = dev.HostName
			}
		}

		hostLower := strings.ToLower(strings.TrimSpace(c.Host))
		isOver := false
		overPolicy := "NONE"

		if hostLower != "" {
			if directSet[hostLower] {
				isOver = true
				overPolicy = "DIRECT"
			} else if proxySet[hostLower] {
				isOver = true
				overPolicy = "PROXIES"
			} else if rejectSet[hostLower] {
				isOver = true
				overPolicy = "REJECT"
			}
		}

		// 修正：实测双核 chains[0] 为实际落地叶节点，chains[len-1] 为顶层策略组
		totalBytes := c.Upload + c.Download
		if totalBytes >= 256*1024 && durSec > 0 && c.LeafNode != "" {
			if c.LeafNode != "DIRECT" && c.LeafNode != "REJECT" && s.triangleEngine != nil {
				s.triangleEngine.RecordPassiveTraffic(c.LeafNode, uint64(totalBytes), durSec*1000)
			}
		}

		formatted = append(formatted, formattedConnection{
			ID:              c.ID,
			Network:         c.Network,
			Type:            c.ConnType,
			SourceIP:        c.SrcIP,
			SourcePort:      c.SrcPort,
			ClientMAC:       clientMAC,
			ClientDevice:    clientDevice,
			DestinationIP:   c.DstIP,
			DestinationPort: c.DstPort,
			Host:            c.Host,
			LeafNode:        c.LeafNode,
			TopGroup:        c.TopGroup,
			Chains:          c.Chains,
			Rule:            c.Rule,
			RulePayload:     c.RulePayload,
			UploadBytes:     c.Upload,
			DownloadBytes:   c.Download,
			StartTime:       c.StartTime,
			DurationSec:     durSec,
			IsOverridden:    isOver,
			OverridePolicy:  overPolicy,
			WhitelistDirect: s.isSrcBlockedByWhitelist(c.SrcIP) && strings.EqualFold(c.TopGroup, "DIRECT"),
		})
	}

	sendJSON(w, map[string]any{
		"ok":             true,
		"count":          len(formatted),
		"download_total": downTotal,
		"upload_total":   upTotal,
		"connections":    formatted,
	})
}

// handleRuleOverrideTarget: Upsert with mutual exclusion & non-destructive hot reload
// [Gemini 4.0 Instruction 2]:
// - Mutually exclusive override: adding to PROXIES removes from DIRECT/REJECT, etc.
// - Soft reload in-memory rules/routes (ir.UserOverrides + SwitchEngine)
// - STRICTLY FORBIDDEN: FlushStaleConnections() or CloseAllConnections()!
func (s *Server) handleRuleOverrideTarget(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.userOverrideMgr == nil {
		sendJSON(w, map[string]any{"ok": false, "error": "user override manager not initialized"})
		return
	}

	var req struct {
		Target   string `json:"target"`
		Outbound string `json:"outbound"` // "PROXIES", "DIRECT", "REJECT", "CLEAR"
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, map[string]any{"ok": false, "error": "invalid json: " + err.Error()})
		return
	}

	target, err := normalizeAndValidateRuleTarget(req.Target)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	outbound := strings.ToUpper(strings.TrimSpace(req.Outbound))

	curSpec := s.userOverrideMgr.GetSpec()

	// Helper to remove target from a slice
	removeTarget := func(list []string, t string) []string {
		out := make([]string, 0, len(list))
		for _, item := range list {
			if strings.ToLower(strings.TrimSpace(item)) != t {
				out = append(out, item)
			}
		}
		return out
	}

	// Always clear target from existing lists first (Mutual Exclusion)
	curSpec.ForceDirectDomains = removeTarget(curSpec.ForceDirectDomains, target)
	curSpec.ForceProxyDomains = removeTarget(curSpec.ForceProxyDomains, target)
	curSpec.ForceRejectDomains = removeTarget(curSpec.ForceRejectDomains, target)

	// Upsert to chosen outbound policy
	switch outbound {
	case "DIRECT":
		curSpec.ForceDirectDomains = append(curSpec.ForceDirectDomains, target)
	case "PROXIES":
		curSpec.ForceProxyDomains = append(curSpec.ForceProxyDomains, target)
	case "REJECT":
		curSpec.ForceRejectDomains = append(curSpec.ForceRejectDomains, target)
	case "CLEAR":
		// Already removed above
	default:
		sendJSON(w, map[string]any{"ok": false, "error": "unsupported outbound policy: " + outbound})
		return
	}

	if err := s.userOverrideMgr.UpdateSpec(curSpec); err != nil {
		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// Update IR UserOverrides
	cleanSpec := s.userOverrideMgr.GetSpec()
	if s.engMgr != nil {
		if ir := s.engMgr.GetIR(); ir != nil {
			ir.UserOverrides = &schema.UserOverrideRules{
				ForceDirectDomains: cleanSpec.ForceDirectDomains,
				ForceProxyDomains:  cleanSpec.ForceProxyDomains,
				ForceRejectDomains: cleanSpec.ForceRejectDomains,
			}
			s.engMgr.UpdateIR(ir)
		}
	}

	// Non-destructive soft reload (NO connection drops, NO TUN restart)
	// Uses 150ms debounce and explicit OS memory reclamation to keep RSS <= 20MB
	overrideReloadMu.Lock()
	if overrideReloadTimer != nil {
		overrideReloadTimer.Stop()
	}
	overrideReloadTimer = time.AfterFunc(150*time.Millisecond, func() {
		if s.engMgr != nil {
			_, _ = s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine())
			runtime.GC()
			debug.FreeOSMemory()
		}
	})
	overrideReloadMu.Unlock()

	s.logBuffer.Add("INFO", "USER_OVERRIDE", fmt.Sprintf("一键改分流 (Upsert置顶+无损软重载): 目标 [%s] -> %s (现有长连接零震荡)", target, outbound))

	sendJSON(w, map[string]any{
		"ok":       true,
		"target":   target,
		"outbound": outbound,
		"spec":     cleanSpec,
	})
}

// --------------------------------------------------------------------------
// 5. Four-Quadrant IP Quality & Residential Risk Perspective
// --------------------------------------------------------------------------

// plainTextRegionFromCode converts ISO country code to plain Chinese text (zero flag emojis).
var plainTextRegionMap = map[string]string{
	"HK": "中国香港", "TW": "中国台湾", "MO": "中国澳门", "CN": "中国内地",
	"JP": "日本", "SG": "新加坡", "US": "美国", "KR": "韩国",
	"GB": "英国", "UK": "英国", "DE": "德国", "FR": "法国", "NL": "荷兰",
	"CA": "加拿大", "AU": "澳大利亚", "RU": "俄罗斯", "IN": "印度", "MY": "马来西亚",
	"TH": "泰国", "VN": "越南", "PH": "菲律宾", "ID": "印度尼西亚", "TR": "土耳其",
}

func plainTextRegionFromCode(code string) string {
	c := strings.ToUpper(strings.TrimSpace(code))
	if name, ok := plainTextRegionMap[c]; ok {
		return name
	}
	if c == "" {
		return "未探测"
	}
	return c
}

type perspectiveUnlockTarget struct {
	Label string
	URL   string
}

var perspectiveUnlockTargets = []perspectiveUnlockTarget{
	{Label: "OpenAI API", URL: "https://api.openai.com/v1/models"},
	{Label: "Claude", URL: "https://claude.ai/"},
	{Label: "Gemini", URL: "https://gemini.google.com/"},
	{Label: "YouTube", URL: "https://www.youtube.com/generate_204"},
	{Label: "Netflix", URL: "https://www.netflix.com/title/80018499"},
}

const (
	perspectiveProbeTimeout = 5 * time.Second
	perspectiveMaxBodyBytes = 64 * 1024
)

func isDisallowedProbeHost(host string) bool {
	h := strings.Trim(strings.TrimSpace(host), "[]")
	if h == "" {
		return true
	}
	lh := strings.ToLower(h)
	if lh == "localhost" || strings.HasSuffix(lh, ".localhost") || strings.HasSuffix(lh, ".local") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
	}
	return false
}

func (s *Server) runNodePerspectiveProbe(ctx context.Context, ir *schema.ConfigIR, targetNode *schema.ProxyNode) (exitIP, loc, colo string, unlock []map[string]any, probeErr string) {
	if ir == nil || targetNode == nil {
		return "", "", "", nil, "节点不存在或尚未保存"
	}
	if isDisallowedProbeHost(targetNode.Server) {
		return "", "", "", nil, "目标节点地址不支持出口探测（私网/回环/链路本地地址）"
	}

	clashPort := 9090
	mixedPort := 7890
	if ir.Network.ClashAPIPort > 0 {
		clashPort = ir.Network.ClashAPIPort
	}
	if ir.Network.MixedPort > 0 {
		mixedPort = ir.Network.MixedPort
	}

	s.bandwidthProbeMu.Lock()
	defer s.bandwidthProbeMu.Unlock()

	clashClient := clashapi.NewClient(config.ResolveClashAPIBase(clashPort), ir.Network.ClashSecret, nil)
	restoreTarget := s.resolveProbeSlotRestoreTarget(ir)

	swCtx, swCancel := context.WithTimeout(ctx, 2*time.Second)
	swErr := clashClient.SwitchProxy(swCtx, schema.ProbeSlotGroupName, targetNode.Name)
	swCancel()
	if swErr != nil {
		return "", "", "", nil, "切换探测槽位失败，请确认内核已运行且已应用最新配置"
	}

	defer func() {
		resetCtx, resetCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = clashClient.SwitchProxy(resetCtx, schema.ProbeSlotGroupName, restoreTarget)
		resetCancel()
	}()

	proxyURL, err := url.Parse(config.ResolveMixedProxyURL(mixedPort))
	if err != nil {
		return "", "", "", nil, "本地混合代理地址无效"
	}
	probeClient := &http.Client{
		Transport: &http.Transport{
			Proxy:               http.ProxyURL(proxyURL),
			DisableKeepAlives:   true,
			TLSHandshakeTimeout: 4 * time.Second,
		},
		Timeout: perspectiveProbeTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 2 || (req.URL.Scheme != "http" && req.URL.Scheme != "https") || isDisallowedProbeHost(req.URL.Hostname()) {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}

	// 1. Exit IP / region probe via cloudflare.com/cdn-cgi/trace
	tCtx, tCancel := context.WithTimeout(ctx, perspectiveProbeTimeout)
	tReq, _ := http.NewRequestWithContext(tCtx, http.MethodGet, chainExitTraceURL, nil)
	tResp, tErr := probeClient.Do(tReq)
	if tErr == nil {
		raw, _ := io.ReadAll(io.LimitReader(tResp.Body, perspectiveMaxBodyBytes))
		netutil.DrainAndCloseBody(tResp)
		if tResp.StatusCode == http.StatusOK {
			exitIP, loc, colo = parseCloudflareTrace(string(raw))
		} else {
			probeErr = fmt.Sprintf("出口端点返回 HTTP %d", tResp.StatusCode)
		}
	} else {
		probeErr = "出口探测超时或连接失败"
	}
	tCancel()

	// 2. Lightweight AI / streaming reachability checks (bounded <= 5s, <= 64 KiB, zero credential headers)
	unlock = make([]map[string]any, len(perspectiveUnlockTargets))
	var wg sync.WaitGroup
	for i, tgt := range perspectiveUnlockTargets {
		idx, target := i, tgt
		wg.Add(1)
		SafeGo("PerspectiveUnlockProbe", func() {
			defer wg.Done()
			start := time.Now()
			rCtx, rCancel := context.WithTimeout(ctx, perspectiveProbeTimeout)
			defer rCancel()
			req, reqErr := http.NewRequestWithContext(rCtx, http.MethodGet, target.URL, nil)
			if reqErr != nil {
				unlock[idx] = map[string]any{"name": target.Label, "status": "error", "detail": "请求无效", "latency_ms": 0}
				return
			}
			resp, doErr := probeClient.Do(req)
			lat := time.Since(start).Milliseconds()
			if doErr != nil {
				unlock[idx] = map[string]any{"name": target.Label, "status": "fail", "detail": "超时/不可达", "latency_ms": lat}
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, perspectiveMaxBodyBytes))
			netutil.DrainAndCloseBody(resp)
			code := resp.StatusCode
			st := "reachable"
			detail := fmt.Sprintf("可达 (HTTP %d)", code)
			switch {
			case code == http.StatusForbidden || code == http.StatusUnavailableForLegalReasons:
				st = "restricted"
				detail = fmt.Sprintf("受限 (HTTP %d)", code)
			case code == http.StatusUnauthorized && target.Label == "OpenAI API":
				// Unauthenticated /v1/models returning 401 confirms API endpoint is reachable without region block.
				st = "reachable"
				detail = "可达 (401 需密钥)"
			case code >= 500:
				st = "restricted"
				detail = fmt.Sprintf("异常 (HTTP %d)", code)
			}
			unlock[idx] = map[string]any{"name": target.Label, "status": st, "detail": detail, "latency_ms": lat}
		})
	}
	wg.Wait()
	return exitIP, loc, colo, unlock, probeErr
}

// handleProxyIPPerspective returns honest telemetry & on-demand real exit/reachability probe results.
// Never synthesizes fake ISP/ASN, fake fraudScore, or fake streaming claims from node names.
func (s *Server) handleProxyIPPerspective(w http.ResponseWriter, r *http.Request) {
	nodeName := strings.TrimSpace(r.URL.Query().Get("node"))
	if nodeName == "" {
		sendJSON(w, map[string]any{"ok": false, "error": "missing node parameter"})
		return
	}

	doProbe := r.URL.Query().Get("probe") == "1" || r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("force") == "1"
	if !doProbe {
		ipPerspectiveMu.RLock()
		cached, found := ipPerspectiveCache[nodeName]
		ipPerspectiveMu.RUnlock()
		if found && time.Now().Before(cached.expiresAt) {
			sendJSON(w, cached.data)
			return
		}
	}

	var ir *schema.ConfigIR
	if s.engMgr != nil {
		ir = s.engMgr.GetIR()
	}
	protected := collectProtectedProxyNames(ir)

	// Quadrant 1: Real composite score (TriangleEngine + CircuitBreaker)
	stat := probe.NodeTriangleMetrics{
		TotalScore:   75.0,
		Grade:        "A 优质推荐",
		CircuitState: "closed",
		ProtectedRef: protected[nodeName],
	}
	if s.triangleEngine != nil {
		s.delayCacheMu.RLock()
		if entry, ok := s.delayCache[nodeName]; ok && entry.result.Delay > 0 && entry.result.Delay < 9999 {
			s.triangleEngine.RecordLatency(nodeName, entry.result.Delay)
		}
		s.delayCacheMu.RUnlock()
		stat = s.triangleEngine.EvaluateCompositeScore(nodeName, s.circuitBreaker, protected[nodeName])
	}

	// Quadrant 2: Real passive/active throughput
	bwMbps := float64(stat.PeakBandwidthKbps) / 1000.0
	unmeasured := stat.SampledBytes == 0

	// Quadrant 3 & 4: Honest "未探测" defaults unless explicitly probed via cubex-probe-slot
	probed := false
	exitIP := ""
	region := "未探测"
	regionCode := ""
	colo := ""
	asn := "未探测"
	isp := "未探测"
	ipType := "未探测"
	trustLevel := "未探测"
	var fraudScore any = nil
	riskFlags := []string{}
	unlockChecks := []map[string]any{}
	probeError := ""
	probedAt := ""

	if doProbe {
		var targetNode *schema.ProxyNode
		if ir != nil {
			for i := range ir.Proxies {
				if ir.Proxies[i].Name == nodeName {
					cp := ir.Proxies[i]
					targetNode = &cp
					break
				}
			}
		}
		if targetNode == nil {
			w.WriteHeader(http.StatusNotFound)
			sendJSON(w, map[string]any{"ok": false, "error": "请先保存节点后再执行真实探测"})
			return
		}
		// Enforce 10s per-node cooldown
		now := time.Now()
		s.chainExitMu.Lock()
		if s.chainExitLastAt == nil {
			s.chainExitLastAt = make(map[string]time.Time)
		}
		if last, ok := s.chainExitLastAt[nodeName]; ok && now.Sub(last) < chainExitCooldown {
			waitSec := int((chainExitCooldown - now.Sub(last)).Seconds() + 0.9)
			s.chainExitMu.Unlock()
			w.WriteHeader(http.StatusTooManyRequests)
			sendJSON(w, map[string]any{"ok": false, "error": fmt.Sprintf("探测过于频繁，请 %d 秒后再试", waitSec)})
			return
		}
		s.chainExitLastAt[nodeName] = now
		s.chainExitMu.Unlock()

		var loc string
		exitIP, loc, colo, unlockChecks, probeError = s.runNodePerspectiveProbe(r.Context(), ir, targetNode)
		if exitIP != "" || loc != "" {
			probed = true
			regionCode = loc
			region = plainTextRegionFromCode(loc)
			probedAt = time.Now().Format(time.RFC3339)
		}
	}

	result := map[string]any{
		"ok":     true,
		"node":   nodeName,
		"probed": probed,
		"quadrant_1_latency": map[string]any{
			"latency_median_ms": stat.MedianDelayMs,
			"jitter_avg_ms":     stat.MeanJitterMs,
			"stability_grade":   stat.Grade,
			"samples":           stat.DelayCount,
			"circuit_state":     stat.CircuitState,
			"degraded":          stat.Degraded,
			"degrade_reason":    stat.DegradeReason,
			"protected_ref":     stat.ProtectedRef,
		},
		"quadrant_2_bandwidth": map[string]any{
			"bandwidth_mbps": bwMbps,
			"unmeasured":     unmeasured,
			"burst_ready":    true,
		},
		"quadrant_3_asn": map[string]any{
			"probed":       probed,
			"exit_ip":      exitIP,
			"region":       region,
			"country_code": regionCode,
			"colo":         colo,
			"asn":          asn,
			"isp":          isp,
			"probed_at":    probedAt,
		},
		"quadrant_4_cleanliness": map[string]any{
			"probed":      false,
			"ip_type":     ipType,
			"fraud_score": fraudScore,
			"trust_level": trustLevel,
			"risk_flags":  riskFlags,
		},
		"unlock_checks": unlockChecks,
		"probe_error":   probeError,
		"overall_score": stat.TotalScore,
	}

	if probed {
		ipPerspectiveMu.Lock()
		ipPerspectiveCache[nodeName] = ipPerspectiveEntry{
			data:      result,
			expiresAt: time.Now().Add(1 * time.Hour),
		}
		ipPerspectiveMu.Unlock()
	}

	sendJSON(w, result)
}

// chainExitTraceURL 为控制面经由 cubex-probe-slot 环回隔离规则进行的纯文本出口快检端点
const (
	chainExitTraceURL     = "https://cloudflare.com/cdn-cgi/trace"
	chainExitCooldown     = 10 * time.Second
	chainExitProbeTimeout = 6 * time.Second
	chainExitMaxBodyBytes = 4096
)

func parseCloudflareTrace(body string) (ip, loc, colo string) {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "ip=") {
			ip = strings.TrimSpace(strings.TrimPrefix(line, "ip="))
		} else if strings.HasPrefix(line, "loc=") {
			loc = strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(line, "loc=")))
		} else if strings.HasPrefix(line, "colo=") {
			colo = strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(line, "colo=")))
		}
	}
	return ip, loc, colo
}

// handleNodeExitQuickCheck 对已保存节点执行单次真实落地快检（复用 cubex-probe-slot，零重启主核）。
func (s *Server) handleNodeExitQuickCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": "请求 JSON 格式无效"})
		return
	}
	nodeName := strings.TrimSpace(req.Name)
	if nodeName == "" {
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": "请先保存节点后再测试"})
		return
	}
	if s.engMgr == nil {
		sendJSON(w, map[string]any{"ok": false, "error": "引擎控制器未就绪"})
		return
	}
	ir := s.engMgr.GetIR()
	if ir == nil {
		sendJSON(w, map[string]any{"ok": false, "error": "配置尚未加载"})
		return
	}
	var targetNode *schema.ProxyNode
	for i := range ir.Proxies {
		if ir.Proxies[i].Name == nodeName {
			cp := ir.Proxies[i]
			targetNode = &cp
			break
		}
	}
	if targetNode == nil {
		w.WriteHeader(http.StatusNotFound)
		sendJSON(w, map[string]any{"ok": false, "error": "请先保存节点后再测试"})
		return
	}
	// SSRF 护栏：拦截回环/链路本地/未指定地址
	if host := strings.TrimSpace(targetNode.Server); host != "" {
		if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
			if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
				w.WriteHeader(http.StatusBadRequest)
				sendJSON(w, map[string]any{"ok": false, "error": "目标节点地址不支持出口探测（回环/链路本地地址）"})
				return
			}
		}
	}

	// 10s 单节点冷却防滥用
	now := time.Now()
	s.chainExitMu.Lock()
	if s.chainExitLastAt == nil {
		s.chainExitLastAt = make(map[string]time.Time)
	}
	if last, ok := s.chainExitLastAt[nodeName]; ok && now.Sub(last) < chainExitCooldown {
		waitSec := int((chainExitCooldown - now.Sub(last)).Seconds() + 0.9)
		s.chainExitMu.Unlock()
		w.WriteHeader(http.StatusTooManyRequests)
		sendJSON(w, map[string]any{"ok": false, "error": fmt.Sprintf("操作过于频繁，请 %d 秒后再试", waitSec)})
		return
	}
	s.chainExitLastAt[nodeName] = now
	s.chainExitMu.Unlock()

	clashPort := 9090
	mixedPort := 7890
	clashSecret := ""
	if ir.Network.ClashAPIPort > 0 {
		clashPort = ir.Network.ClashAPIPort
	}
	if ir.Network.MixedPort > 0 {
		mixedPort = ir.Network.MixedPort
	}
	clashSecret = ir.Network.ClashSecret

	// 与带宽抽检共用互斥锁，严格序列化访问 cubex-probe-slot
	s.bandwidthProbeMu.Lock()
	defer s.bandwidthProbeMu.Unlock()

	clashClient := clashapi.NewClient(config.ResolveClashAPIBase(clashPort), clashSecret, nil)
	restoreTarget := s.resolveProbeSlotRestoreTarget(ir)

	swCtx, swCancel := context.WithTimeout(r.Context(), 2*time.Second)
	swErr := clashClient.SwitchProxy(swCtx, schema.ProbeSlotGroupName, targetNode.Name)
	swCancel()
	if swErr != nil {
		sendJSON(w, map[string]any{"ok": false, "error": "切换探测槽位失败，请确认内核已运行且已应用最新配置"})
		return
	}

	// 无论成功、超时或客户端断连，强制使用独立后台上下文复位探测槽
	defer func() {
		resetCtx, resetCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = clashClient.SwitchProxy(resetCtx, schema.ProbeSlotGroupName, restoreTarget)
		resetCancel()
	}()

	proxyURL, err := url.Parse(config.ResolveMixedProxyURL(mixedPort))
	if err != nil {
		sendJSON(w, map[string]any{"ok": false, "error": "本地混合代理地址无效"})
		return
	}
	probeClient := &http.Client{
		Transport: &http.Transport{
			Proxy:               http.ProxyURL(proxyURL),
			DisableKeepAlives:   true,
			TLSHandshakeTimeout: 4 * time.Second,
		},
		Timeout: chainExitProbeTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	start := time.Now()
	pCtx, pCancel := context.WithTimeout(r.Context(), chainExitProbeTimeout)
	defer pCancel()
	pReq, _ := http.NewRequestWithContext(pCtx, http.MethodGet, chainExitTraceURL, nil)
	resp, doErr := probeClient.Do(pReq)
	rttMs := time.Since(start).Milliseconds()
	if doErr != nil {
		sendJSON(w, map[string]any{
			"ok":         false,
			"name":       nodeName,
			"latency_ms": rttMs,
			"error":      "落地连通失败或超时（请检查前置中转与落地节点参数）",
		})
		return
	}
	defer netutil.DrainAndCloseBody(resp)
	rawBytes, _ := io.ReadAll(io.LimitReader(resp.Body, chainExitMaxBodyBytes))
	if resp.StatusCode != http.StatusOK {
		sendJSON(w, map[string]any{
			"ok":         false,
			"name":       nodeName,
			"latency_ms": rttMs,
			"error":      fmt.Sprintf("出口探测端点返回 HTTP %d", resp.StatusCode),
		})
		return
	}
	exitIP, loc, colo := parseCloudflareTrace(string(rawBytes))
	if loc == "" && exitIP == "" {
		sendJSON(w, map[string]any{
			"ok":         false,
			"name":       nodeName,
			"latency_ms": rttMs,
			"error":      "未能解析出口地区信息",
		})
		return
	}
	sendJSON(w, map[string]any{
		"ok":         true,
		"name":       nodeName,
		"exit_ip":    exitIP,
		"loc":        loc,
		"colo":       colo,
		"latency_ms": rttMs,
	})
}
