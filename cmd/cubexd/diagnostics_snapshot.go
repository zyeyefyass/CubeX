package main

import (
	"encoding/json"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"time"

	"github.com/zyeyefyass/CubeX/internal/perf"
	"github.com/zyeyefyass/CubeX/internal/probe"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

const (
	diagnosticsSnapshotVersion   = 2
	minDiagnosticsSaveInterval   = 60 * time.Second
	delayCacheHotTTL             = 30 * time.Minute
	delayCacheDecayCutoff        = 4 * time.Hour
	delayCacheResetStandbyCutoff = 6 * time.Hour
)

// NodeSnapshotV2Record 绑定「节点内容指纹」的延迟与稳定性三维持久化快照
type NodeSnapshotV2Record struct {
	NodeName    string                     `json:"node_name"`
	Fingerprint string                     `json:"fingerprint"`
	Result      NodeDelayResult            `json:"result"`
	TestedAt    time.Time                  `json:"tested_at"`
	EWMA        *probe.NodeEWMA            `json:"ewma,omitempty"`
	Triangle    *probe.NodeTriangleMetrics `json:"triangle,omitempty"`
}

// NodeDiagnosticsSnapshotV2 单文件统一健康快照格式 (data/node_diagnostics.json)
type NodeDiagnosticsSnapshotV2 struct {
	Version int                             `json:"version"`
	SavedAt time.Time                       `json:"saved_at"`
	Records map[string]NodeSnapshotV2Record `json:"records"`
}

func maxDiagnosticsSnapshotEntries() int {
	if perf.DetectTotalRAMMb() < 1024 {
		return 512
	}
	return 1024
}

// applyDiagnosticsTTLDecay 执行四档分段 TTL 衰减：
//   - <30m: 100% 无损继承
//   - 30m~4h: 按距今小时数指数衰减稳定性与三角评分、软化历史连续失败惩罚
//   - 4h~6h: 清空高分与失败历史，回归 STANDBY 待测态
//   - >6h: 彻底淘汰
func applyDiagnosticsTTLDecay(rec *NodeSnapshotV2Record, now time.Time) (keep bool, applyHealth bool) {
	if rec == nil || rec.TestedAt.IsZero() {
		return false, false
	}
	age := now.Sub(rec.TestedAt)
	if age < 0 {
		age = 0
	}
	switch {
	case age < delayCacheHotTTL:
		return true, true
	case age < delayCacheDecayCutoff:
		excessHours := (age - delayCacheHotTTL).Hours()
		factor := math.Exp(-0.35 * excessHours)
		if factor < 0.35 {
			factor = 0.35
		}
		if rec.EWMA != nil {
			ew := *rec.EWMA
			if ew.ConsecutiveFails > 0 {
				ew.ConsecutiveFails = ew.ConsecutiveFails / 2
			}
			ew.StabilityScore = math.Round((35.0+math.Max(0, ew.StabilityScore-35.0)*factor)*10) / 10
			failPenalty := float64(ew.ConsecutiveFails * 200)
			if failPenalty > 3000 {
				failPenalty = 3000
			}
			eff := ew.SRTT + (1.5 * ew.RTTVAR) + failPenalty
			if eff < 1 && ew.SRTT > 0 {
				eff = ew.SRTT
			}
			if eff > 0 {
				ew.EffectiveDelay = int(math.Round(eff))
			}
			if ew.ConsecutiveFails >= 2 || ew.LossRate >= 0.5 {
				ew.Grade = "C 离线/丢包"
			} else if ew.StabilityScore >= 90.0 {
				ew.Grade = "S 极品稳态"
			} else if ew.StabilityScore >= 80.0 {
				ew.Grade = "A+ 优质平稳"
			} else if ew.StabilityScore >= 65.0 {
				ew.Grade = "A 常规可用"
			} else {
				ew.Grade = "B 波动较大"
			}
			rec.EWMA = &ew
		}
		if rec.Triangle != nil {
			tri := *rec.Triangle
			tri.TotalScore = math.Round((55.0+(tri.TotalScore-55.0)*factor)*10) / 10
			rec.Triangle = &tri
		}
		return true, true
	case age < delayCacheResetStandbyCutoff:
		// 4h~6h 窗口：释放历史高分与惩罚，强制回退 STANDBY 待测态
		return false, false
	default:
		return false, false
	}
}

var _ atomic.Bool

func (s *Server) diagnosticsSnapshotPath() string {
	return filepath.Join(s.dataDir(), "node_diagnostics.json")
}

// loadAndApplyHealthSnapshot 在 DaemonBoot 启动内核前加载节点健康快照、校验内容指纹、执行四档 TTL 衰减并水合 IR/EWMA/Triangle 状态
func (s *Server) loadAndApplyHealthSnapshot(ir *schema.ConfigIR) {
	path := s.diagnosticsSnapshotPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}

	now := time.Now()
	var records map[string]NodeSnapshotV2Record
	migratedFromV1 := false

	var v2 NodeDiagnosticsSnapshotV2
	if uErr := json.Unmarshal(raw, &v2); uErr == nil && v2.Version >= diagnosticsSnapshotVersion && v2.Records != nil {
		records = v2.Records
	} else {
		// 平滑兼容升级 v1 格式 (map[string]{result, tested_at})
		var v1 map[string]struct {
			Result   NodeDelayResult `json:"result"`
			TestedAt time.Time       `json:"tested_at"`
		}
		if err1 := json.Unmarshal(raw, &v1); err1 != nil {
			return
		}
		records = make(map[string]NodeSnapshotV2Record, len(v1))
		for k, item := range v1 {
			records[k] = NodeSnapshotV2Record{
				NodeName: k,
				Result:   item.Result,
				TestedAt: item.TestedAt,
			}
		}
		migratedFromV1 = true
	}

	fpByName := make(map[string]string)
	idxByName := make(map[string]int)
	if ir != nil {
		for i := range ir.Proxies {
			p := ir.Proxies[i]
			if p.Name == "" {
				continue
			}
			idxByName[p.Name] = i
			fpByName[p.Name] = schema.ComputeNodeContentFingerprint(p)
		}
	}

	restoredCount := 0
	mismatchedCount := 0
	expiredCount := 0

	s.delayCacheMu.Lock()
	if s.delayCache == nil {
		s.delayCache = make(map[string]delayCacheEntry)
	}
	for name, rec := range records {
		if rec.NodeName == "" {
			rec.NodeName = name
		}
		expectedFP, nodeExistsInIR := fpByName[name]
		if migratedFromV1 && nodeExistsInIR && rec.Fingerprint == "" {
			rec.Fingerprint = expectedFP
		}

		// 若节点仍在配置中但连接参数指纹失配，说明节点已更换 IP/端口/密钥，立即作废旧评分回退 STANDBY
		if nodeExistsInIR && rec.Fingerprint != "" && rec.Fingerprint != expectedFP {
			mismatchedCount++
			if idx, ok := idxByName[name]; ok {
				ir.Proxies[idx].Delay = 0
				ir.Proxies[idx].DelayStatus = ""
				ir.Proxies[idx].DelayText = ""
			}
			continue
		}
		// 如果 v2 快照缺失指纹但节点在 IR 中，也补充严格指纹
		if nodeExistsInIR && rec.Fingerprint == "" {
			rec.Fingerprint = expectedFP
		}

		keep, applyHealth := applyDiagnosticsTTLDecay(&rec, now)
		if !keep || !applyHealth {
			expiredCount++
			if idx, ok := idxByName[name]; ok {
				ir.Proxies[idx].Delay = 0
				ir.Proxies[idx].DelayStatus = ""
				ir.Proxies[idx].DelayText = ""
			}
			continue
		}

		s.setDelayCacheEntryLocked(name, delayCacheEntry{
			result:      rec.Result,
			testedAt:    rec.TestedAt,
			fingerprint: rec.Fingerprint,
		})
		if rec.EWMA != nil && s.ewmaMgr != nil {
			s.ewmaMgr.ImportNodeSnapshot(*rec.EWMA)
		}
		if rec.Triangle != nil && s.triangleEngine != nil {
			s.triangleEngine.ImportNodeSnapshot(name, *rec.Triangle)
		}
		if idx, ok := idxByName[name]; ok {
			ir.Proxies[idx].Delay = rec.Result.Delay
			ir.Proxies[idx].DelayStatus = rec.Result.Status
			ir.Proxies[idx].DelayText = rec.Result.StatusText
		}
		restoredCount++
	}
	s.delayCacheMu.Unlock()

	if ir != nil && len(ir.Proxies) > 0 && (restoredCount > 0 || mismatchedCount > 0 || expiredCount > 0) {
		schema.SyncAllStrategyGroups(ir)
		if s.engMgr != nil {
			s.engMgr.UpdateIR(ir)
		}
	}

	if migratedFromV1 || mismatchedCount > 0 || expiredCount > 0 {
		s.savePersistentDelayCacheForce()
	}

	log.Printf("[Diagnostics] 冷启健康快照水合完成: 恢复=%d (指纹失配作废=%d, 超期回退STANDBY=%d, v1平滑迁移=%v)",
		restoredCount, mismatchedCount, expiredCount, migratedFromV1)
}

// invalidateChangedNodeHealth 在订阅刷新后比对新旧节点指纹：一旦同名节点的服务器、端口或密钥变更，立刻作废其旧高分与延迟缓存回归 STANDBY
func (s *Server) invalidateChangedNodeHealth(ir *schema.ConfigIR) int {
	if ir == nil {
		return 0
	}
	fpByName := make(map[string]string, len(ir.Proxies))
	for _, p := range ir.Proxies {
		if p.Name != "" {
			fpByName[p.Name] = schema.ComputeNodeContentFingerprint(p)
		}
	}

	var purged []string
	s.delayCacheMu.Lock()
	for name, entry := range s.delayCache {
		newFP, exists := fpByName[name]
		if !exists || (entry.fingerprint != "" && entry.fingerprint != newFP) {
			delete(s.delayCache, name)
			purged = append(purged, name)
		}
	}
	s.delayCacheMu.Unlock()

	if len(purged) > 0 {
		for _, name := range purged {
			if s.ewmaMgr != nil {
				s.ewmaMgr.DeleteNode(name)
			}
			if s.triangleEngine != nil {
				s.triangleEngine.DeleteNode(name)
			}
		}
		s.scheduleSavePersistentDelayCache()
		log.Printf("[Diagnostics] 订阅更新指纹校验: 已重置 %d 个参数变更或退场节点的健康缓存为 STANDBY", len(purged))
	}
	return len(purged)
}

func (s *Server) scheduleSavePersistentDelayCache() {
	s.diagnosticsDirty.Store(true)
	s.delaySaveMu.Lock()
	defer s.delaySaveMu.Unlock()
	if s.delaySaveTimer != nil {
		return
	}
	delay := 2 * time.Second
	if !s.lastDiagnosticsSave.IsZero() {
		elapsed := time.Since(s.lastDiagnosticsSave)
		if elapsed < minDiagnosticsSaveInterval {
			delay = minDiagnosticsSaveInterval - elapsed
			if delay < 2*time.Second {
				delay = 2 * time.Second
			}
		}
	}
	s.delaySaveTimer = time.AfterFunc(delay, func() {
		s.delaySaveMu.Lock()
		s.delaySaveTimer = nil
		s.delaySaveMu.Unlock()
		if !s.draining.Load() && s.diagnosticsDirty.Load() {
			s.savePersistentDelayCacheForce()
		}
	})
}

func (s *Server) savePersistentDelayCacheForce() {
	s.diagnosticsDirty.Store(false)

	var fpByName map[string]string
	if s.engMgr != nil {
		if ir := s.engMgr.GetIR(); ir != nil {
			fpByName = make(map[string]string, len(ir.Proxies))
			for _, p := range ir.Proxies {
				if p.Name != "" {
					fpByName[p.Name] = schema.ComputeNodeContentFingerprint(p)
				}
			}
		}
	}

	now := time.Now()
	var ewmaAll map[string]probe.NodeEWMA
	if s.ewmaMgr != nil {
		ewmaAll = s.ewmaMgr.GetAllScores()
	}
	var triAll map[string]probe.NodeTriangleMetrics
	if s.triangleEngine != nil {
		triAll = s.triangleEngine.GetAllScores()
	}

	s.delayCacheMu.RLock()
	recordsList := make([]NodeSnapshotV2Record, 0, len(s.delayCache))
	for name, entry := range s.delayCache {
		if now.Sub(entry.testedAt) >= delayCacheResetStandbyCutoff {
			continue
		}
		fp := entry.fingerprint
		if fp == "" && fpByName != nil {
			fp = fpByName[name]
		}
		rec := NodeSnapshotV2Record{
			NodeName:    name,
			Fingerprint: fp,
			Result:      entry.result,
			TestedAt:    entry.testedAt,
		}
		if ew, ok := ewmaAll[name]; ok && ew.TotalSamples > 0 {
			ewCopy := ew
			rec.EWMA = &ewCopy
		}
		if tri, ok := triAll[name]; ok && tri.LastEvalAt > 0 {
			triCopy := tri
			rec.Triangle = &triCopy
		}
		recordsList = append(recordsList, rec)
	}
	s.delayCacheMu.RUnlock()

	maxCap := maxDiagnosticsSnapshotEntries()
	if len(recordsList) > maxCap {
		sort.Slice(recordsList, func(i, j int) bool {
			return recordsList[i].TestedAt.After(recordsList[j].TestedAt)
		})
		recordsList = recordsList[:maxCap]
	}

	recordsMap := make(map[string]NodeSnapshotV2Record, len(recordsList))
	for _, r := range recordsList {
		recordsMap[r.NodeName] = r
	}

	snap := NodeDiagnosticsSnapshotV2{
		Version: diagnosticsSnapshotVersion,
		SavedAt: now,
		Records: recordsMap,
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return
	}
	if err := schema.WriteFileAtomicSecure(s.diagnosticsSnapshotPath(), data); err == nil {
		s.delaySaveMu.Lock()
		s.lastDiagnosticsSave = now
		s.delaySaveMu.Unlock()
	}
}
