package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFlightRecorderRingBuffer(t *testing.T) {
	rec := NewFlightRecorder()

	// 写入超过容量（256）的条目，验证定长环形缓冲区的无溢出循环覆盖
	totalWrites := 300
	for i := 1; i <= totalWrites; i++ {
		rec.Record(CatEngineSwitch, "INFO", "switch test", int64(i))
	}

	snaps := rec.Snapshot(10)
	if len(snaps) != 10 {
		t.Fatalf("expected 10 items, got %d", len(snaps))
	}

	// 倒序检查：最新的应该在最前（seq 应该是 300）
	if snaps[0].Seq != uint64(totalWrites) {
		t.Errorf("expected latest seq %d, got %d", totalWrites, snaps[0].Seq)
	}
	if snaps[0].CostMs != int64(totalWrites) {
		t.Errorf("expected cost_ms %d, got %d", totalWrites, snaps[0].CostMs)
	}

	// 导出全量快照，最多应该只有 RingBufferCapacity (256)
	allSnaps := rec.Snapshot(0)
	if len(allSnaps) != RingBufferCapacity {
		t.Errorf("expected capacity %d, got %d", RingBufferCapacity, len(allSnaps))
	}
}

func TestSSEBroadcasterZeroClients(t *testing.T) {
	b := NewSSEBroadcaster()
	// 无客户端连接时应立即安全返回，0 序列化开销
	b.BroadcastPayload("test_event", map[string]string{"foo": "bar"})
}

func TestLKGConfigGuard(t *testing.T) {
	dir := t.TempDir()
	activePath := filepath.Join(dir, "config.active.json")
	lkgPath := filepath.Join(dir, "config.lkg.json")
	rec := NewFlightRecorder()

	guard := NewLKGConfigGuard(activePath, lkgPath, rec)

	goodData := []byte(`{"version":"good"}`)
	if err := guard.PromoteAfterStable(goodData); err != nil {
		t.Fatalf("promote failed: %v", err)
	}

	// 验证 LKG 文件落盘
	readLKG, err := os.ReadFile(lkgPath)
	if err != nil || string(readLKG) != string(goodData) {
		t.Fatalf("expected LKG data %s, got %s (err: %v)", string(goodData), string(readLKG), err)
	}

	// 模拟 active 文件损坏并触发回退
	badData := []byte(`{"corrupted"}`)
	_ = os.WriteFile(activePath, badData, 0644)

	restored, err := guard.FallbackToLKG()
	if err != nil {
		t.Fatalf("fallback failed: %v", err)
	}
	if string(restored) != string(goodData) {
		t.Errorf("expected restored data %s, got %s", string(goodData), string(restored))
	}

	// 检查黑匣子是否记录了 CRIT 事件
	snaps := rec.Snapshot(5)
	if len(snaps) < 2 {
		t.Fatalf("expected at least 2 flight events, got %d", len(snaps))
	}
	if snaps[0].Level != "CRIT" || snaps[0].Category != CatConfigLKG {
		t.Errorf("expected CRIT CONFIG_LKG event, got %+v", snaps[0])
	}
}

func TestSSEBroadcasterDisconnectZeroLeak(t *testing.T) {
	b := NewSSEBroadcaster()
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/telemetry/stream", nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		defer close(done)
		b.ServeHTTP(rec, req)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for b.ClientCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := b.ClientCount(); got != 1 {
		cancel()
		t.Fatalf("expected 1 active SSE subscriber, got %d", got)
	}

	b.BroadcastPayload("metrics", map[string]any{"up": 128})
	time.Sleep(15 * time.Millisecond)

	// Simulate client disconnect: ServeHTTP must exit promptly and clean up subscriber + channel
	cancel()
	select {
	case <-done:
	case <-time.After(1 * time.Second):
		t.Fatal("SSE ServeHTTP leaked goroutine after client context cancellation")
	}

	if got := b.ClientCount(); got != 0 {
		t.Fatalf("expected 0 SSE subscribers after disconnect, got %d", got)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "event: connected") || !strings.Contains(body, "event: metrics") {
		t.Fatalf("unexpected SSE stream body: %q", body)
	}

	// Verify CloseAll is idempotent and safe after client cleanup
	b.CloseAll()
	b.CloseAll()
}

func TestV1013_Timeline24HClampFoldingAndWarnCritCounts(t *testing.T) {
	rec := NewFlightRecorderWithCapacity(256, 256)

	// 1. Interleaved WARN events within 60s across last 5 slots should fold cleanly
	rec.Record(CatDNSJitter, "WARN", "DNS 波动 #1", 120)
	rec.Record(CatEngineSwitch, "INFO", "双核热切 Mihomo -> sing-box", 800)
	rec.Record(CatDNSJitter, "WARN", "DNS 波动 #2", 140)
	rec.Record(CatConfigLKG, "CRIT", "核心配置异常已回滚至保底存档", 250)

	snap := rec.Timeline24H(24, "all", 999)
	if snap.Total24h != 3 {
		t.Fatalf("expected 3 folded events (DNS WARN folded across interleaved INFO), got %d", snap.Total24h)
	}
	if snap.Warn24h != 1 || snap.Crit24h != 1 {
		t.Fatalf("expected warn_24h=1 crit_24h=1, got warn=%d crit=%d", snap.Warn24h, snap.Crit24h)
	}
	if !strings.Contains(snap.Headline, "严重告警") {
		t.Fatalf("expected honest CRIT headline, got %q", snap.Headline)
	}

	// Verify repeat_count incremented on folded DNS jitter event
	foundFolded := false
	for _, ev := range snap.Events {
		if ev.Category == CatDNSJitter && ev.RepeatCount == 2 {
			foundFolded = true
		}
	}
	if !foundFolded {
		t.Fatalf("expected folded DNS jitter event with repeat_count=2, got %+v", snap.Events)
	}

	// 2. Verify limit > cap clamps to cap (not 100!)
	recLarge := NewFlightRecorderWithCapacity(256, 256)
	for i := 0; i < 150; i++ {
		recLarge.Record(CatEngineSwitch, "INFO", "常规热切验证", 500)
	}
	fullSnap := recLarge.Timeline24H(24, "all", 512)
	if len(fullSnap.Events) != 150 {
		t.Fatalf("expected limit>cap clamped to cap returning all 150 events (not 100), got %d", len(fullSnap.Events))
	}

	// 3. Verify expired events (>24h ago) naturally age out of warn_24h / crit_24h
	recAge := NewFlightRecorderWithCapacity(64, 256)
	recAge.Record(CatConfigLKG, "CRIT", "25 小时前的旧告警", 100)
	recAge.mu.Lock()
	recAge.ring[0].Timestamp = time.Now().Add(-25 * time.Hour).UnixMilli()
	recAge.mu.Unlock()
	ageSnap := recAge.Timeline24H(24, "all", 64)
	if ageSnap.Total24h != 0 || ageSnap.Warn24h != 0 || ageSnap.Crit24h != 0 {
		t.Fatalf("expected aged-out CRIT event to decay to 0, got total=%d warn=%d crit=%d", ageSnap.Total24h, ageSnap.Warn24h, ageSnap.Crit24h)
	}
}
