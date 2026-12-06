package main

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/probe"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1022_HealthSnapshotTTLDecayAndFingerprintInvalidation(t *testing.T) {
	dir := t.TempDir()

	pHot := schema.ProxyNode{Name: "Node-HK-Fast", Type: "vless", Server: "203.0.113.10", Port: 443, UUID: "aaaa-1"}
	pDecay := schema.ProxyNode{Name: "Node-SG-Decay", Type: "vless", Server: "203.0.113.11", Port: 443, UUID: "aaaa-2"}
	pStandby := schema.ProxyNode{Name: "Node-JP-StandbyReset", Type: "vless", Server: "203.0.113.12", Port: 443, UUID: "aaaa-3"}
	pEvict := schema.ProxyNode{Name: "Node-US-Evicted", Type: "vless", Server: "203.0.113.13", Port: 443, UUID: "aaaa-4"}
	pMismatch := schema.ProxyNode{Name: "Node-TW-PortChanged", Type: "vless", Server: "203.0.113.14", Port: 8443, UUID: "aaaa-5"}

	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{pStandby, pHot, pDecay, pEvict, pMismatch}
	schema.SyncAllStrategyGroups(ir)

	engMgr := engine.NewManager(dir, ir)
	srv := &Server{
		workDir:        dir,
		engMgr:         engMgr,
		ewmaMgr:        probe.NewEWMAManager(),
		triangleEngine: probe.NewTriangleEngine(0.40, 0.30, 0.30),
		delayCache:     make(map[string]delayCacheEntry),
		delaySFGroup:   make(map[string]*delayFlightCall),
		stopCh:         make(chan struct{}),
	}

	now := time.Now()
	pOldBeforePortChange := pMismatch
	pOldBeforePortChange.Port = 443

	snap := NodeDiagnosticsSnapshotV2{
		Version: diagnosticsSnapshotVersion,
		SavedAt: now,
		Records: map[string]NodeSnapshotV2Record{
			pHot.Name: {
				NodeName:    pHot.Name,
				Fingerprint: schema.ComputeNodeContentFingerprint(pHot),
				Result:      NodeDelayResult{Delay: 25, Status: "ok", StatusText: "正常"},
				TestedAt:    now.Add(-10 * time.Minute),
				EWMA:        &probe.NodeEWMA{NodeName: pHot.Name, SRTT: 25, EffectiveDelay: 28, StabilityScore: 95, TotalSamples: 5, LastSampleAt: now.Add(-10 * time.Minute)},
				Triangle:    &probe.NodeTriangleMetrics{TotalScore: 92, LastEvalAt: now.Unix()},
			},
			pDecay.Name: {
				NodeName:    pDecay.Name,
				Fingerprint: schema.ComputeNodeContentFingerprint(pDecay),
				Result:      NodeDelayResult{Delay: 55, Status: "ok", StatusText: "正常"},
				TestedAt:    now.Add(-2 * time.Hour),
				EWMA:        &probe.NodeEWMA{NodeName: pDecay.Name, SRTT: 55, EffectiveDelay: 460, ConsecutiveFails: 4, StabilityScore: 90, TotalSamples: 5, LastSampleAt: now.Add(-2 * time.Hour)},
				Triangle:    &probe.NodeTriangleMetrics{TotalScore: 88, LastEvalAt: now.Unix()},
			},
			pStandby.Name: {
				NodeName:    pStandby.Name,
				Fingerprint: schema.ComputeNodeContentFingerprint(pStandby),
				Result:      NodeDelayResult{Delay: 18, Status: "ok", StatusText: "正常"},
				TestedAt:    now.Add(-5 * time.Hour),
				EWMA:        &probe.NodeEWMA{NodeName: pStandby.Name, SRTT: 18, EffectiveDelay: 20, StabilityScore: 98, TotalSamples: 10},
			},
			pEvict.Name: {
				NodeName:    pEvict.Name,
				Fingerprint: schema.ComputeNodeContentFingerprint(pEvict),
				Result:      NodeDelayResult{Delay: 15, Status: "ok", StatusText: "正常"},
				TestedAt:    now.Add(-7 * time.Hour),
			},
			pMismatch.Name: {
				NodeName:    pMismatch.Name,
				Fingerprint: schema.ComputeNodeContentFingerprint(pOldBeforePortChange),
				Result:      NodeDelayResult{Delay: 20, Status: "ok", StatusText: "正常"},
				TestedAt:    now.Add(-5 * time.Minute),
				EWMA:        &probe.NodeEWMA{NodeName: pMismatch.Name, SRTT: 20, StabilityScore: 96, TotalSamples: 8},
			},
		},
	}

	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(srv.dataDir(), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srv.diagnosticsSnapshotPath(), raw, 0600); err != nil {
		t.Fatal(err)
	}

	srv.loadAndApplyHealthSnapshot(ir)

	// 1. <30m hot node restored losslessly
	if ew, ok := srv.ewmaMgr.GetNodeSnapshot(pHot.Name); !ok || ew.StabilityScore != 95 {
		t.Fatalf("expected <30m hot node restored with score 95, got ok=%v score=%v", ok, ew.StabilityScore)
	}
	// 2. 30m~4h decayed node score drops & ConsecutiveFails softened (4 -> 2)
	ewDecay, ok := srv.ewmaMgr.GetNodeSnapshot(pDecay.Name)
	if !ok {
		t.Fatalf("expected 2h node retained after TTL decay")
	}
	if ewDecay.StabilityScore >= 90 || ewDecay.ConsecutiveFails != 2 {
		t.Fatalf("expected decayed StabilityScore < 90 and ConsecutiveFails == 2, got score=%v fails=%d", ewDecay.StabilityScore, ewDecay.ConsecutiveFails)
	}
	// 3. 4h~6h and >6h reverted to STANDBY / evicted
	if _, ok := srv.ewmaMgr.GetNodeSnapshot(pStandby.Name); ok {
		t.Fatalf("expected 5h node health reset back to STANDBY")
	}
	srv.delayCacheMu.RLock()
	_, evictInCache := srv.delayCache[pEvict.Name]
	_, mismatchInCache := srv.delayCache[pMismatch.Name]
	srv.delayCacheMu.RUnlock()
	if evictInCache || mismatchInCache {
		t.Fatalf("expected >6h evicted=%v and fingerprint-mismatched=%v cleared from cache", evictInCache, mismatchInCache)
	}

	// 4. Pre-boot IR hydration put healthy Tier-0 Node-HK-Fast ahead of STANDBY Node-JP-StandbyReset in auto group
	for _, g := range ir.Groups {
		if g.Name == "⚡ 自动优选" || g.Type == "urltest" {
			if len(g.Proxies) >= 2 {
				posHot, posStandby := -1, -1
				for idx, pn := range g.Proxies {
					if pn == pHot.Name {
						posHot = idx
					}
					if pn == pStandby.Name {
						posStandby = idx
					}
				}
				if posHot >= 0 && posStandby >= 0 && posHot > posStandby {
					t.Fatalf("expected Tier-0 %s ranked ahead of STANDBY %s, got order %v", pHot.Name, pStandby.Name, g.Proxies)
				}
			}
		}
	}

	// 5. Subscription update fingerprint invalidation test
	srv.delayCacheMu.Lock()
	srv.delayCache[pHot.Name] = delayCacheEntry{
		result:      NodeDelayResult{Delay: 25, Status: "ok"},
		testedAt:    now,
		fingerprint: schema.ComputeNodeContentFingerprint(pHot),
	}
	srv.delayCacheMu.Unlock()
	irUpdated := schema.NewDefaultIR()
	pHotNew := pHot
	pHotNew.Port = 9443
	irUpdated.Proxies = []schema.ProxyNode{pHotNew, pDecay}
	if invalidated := srv.invalidateChangedNodeHealth(irUpdated); invalidated != 1 {
		t.Fatalf("expected 1 invalidated node after port change, got %d", invalidated)
	}
	if _, ok := srv.ewmaMgr.GetNodeSnapshot(pHot.Name); ok {
		t.Fatalf("expected EWMA wiped after subscription updated node port")
	}
}

func TestV1022_LegacyV1SnapshotSmoothMigration(t *testing.T) {
	dir := t.TempDir()
	ir := schema.NewDefaultIR()
	node := schema.ProxyNode{Name: "Node-SG-V1", Type: "trojan", Server: "203.0.113.55", Port: 443, Password: "pwd"}
	ir.Proxies = []schema.ProxyNode{node}

	srv := &Server{
		workDir:        dir,
		engMgr:         engine.NewManager(dir, ir),
		ewmaMgr:        probe.NewEWMAManager(),
		triangleEngine: probe.NewTriangleEngine(0.40, 0.30, 0.30),
		delayCache:     make(map[string]delayCacheEntry),
		stopCh:         make(chan struct{}),
	}
	if err := os.MkdirAll(srv.dataDir(), 0755); err != nil {
		t.Fatal(err)
	}
	v1Raw := map[string]any{
		node.Name: map[string]any{
			"result":    map[string]any{"delay": 33, "status": "ok", "status_text": "正常"},
			"tested_at": time.Now().Add(-5 * time.Minute),
		},
	}
	b, _ := json.Marshal(v1Raw)
	if err := os.WriteFile(srv.diagnosticsSnapshotPath(), b, 0600); err != nil {
		t.Fatal(err)
	}

	srv.loadAndApplyHealthSnapshot(ir)
	if ir.Proxies[0].Delay != 33 {
		t.Fatalf("expected migrated node delay 33ms on cold start IR, got %d", ir.Proxies[0].Delay)
	}

	migratedBytes, err := os.ReadFile(srv.diagnosticsSnapshotPath())
	if err != nil {
		t.Fatal(err)
	}
	var v2 NodeDiagnosticsSnapshotV2
	if err := json.Unmarshal(migratedBytes, &v2); err != nil || v2.Version != 2 {
		t.Fatalf("expected node_diagnostics.json migrated cleanly to v2, got err=%v ver=%d", err, v2.Version)
	}
}
