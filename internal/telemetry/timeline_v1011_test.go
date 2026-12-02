package telemetry

import (
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestV1011_AdaptiveRingCapacityAndMemoryBudget(t *testing.T) {
	if got := RingCapacityForRAM(256); got != 256 {
		t.Fatalf("256MB tier expected cap 256, got %d", got)
	}
	if got := RingCapacityForRAM(512); got != 256 {
		t.Fatalf("512MB tier expected cap 256, got %d", got)
	}
	if got := RingCapacityForRAM(1024); got != 512 {
		t.Fatalf("1GB tier expected cap 512, got %d", got)
	}
	if got := RingCapacityForRAM(4096); got != 1024 {
		t.Fatalf("4GB tier expected cap 1024, got %d", got)
	}

	// Verify worst-case memory footprint stays well under 1.5MB (1024 * (struct + 160B string))
	maxCap := RingCapacityForRAM(8192)
	worstCaseBytes := maxCap * (int(unsafe.Sizeof(FlightEvent{})) + maxSummaryBytes + 32)
	if worstCaseBytes > 1500*1024 {
		t.Fatalf("worst-case memory budget exceeded 1.5MB: %d bytes", worstCaseBytes)
	}
}

func TestV1011_Timeline24HFoldingFilteringAndTruncation(t *testing.T) {
	rec := NewFlightRecorderWithCapacity(256, 256)

	// 1. Burst folding within 60s
	rec.Record(CatDNSJitter, "WARN", "上游 DNS 解析出现短暂超时或抖动，已自动由备用解析通道兜底", 0)
	rec.Record(CatDNSJitter, "WARN", "上游 DNS 解析出现短暂超时或抖动，已自动由备用解析通道兜底", 0)
	rec.Record(CatDNSJitter, "WARN", "上游 DNS 解析出现短暂超时或抖动，已自动由备用解析通道兜底", 0)

	// 2. Distinct categories & long UTF-8 summary truncation
	longMsg := strings.Repeat("家庭网络平稳运行无异常", 30)
	rec.Record(CatEngineSwitch, "INFO", longMsg, 210)
	rec.Record(CatDoctorFix, "INFO", "体检一键代修完成，已自动修复 2 项网络配置", 0)

	// 3. Inject an expired (>24h old) event directly into ring to test 24h cutoff
	snapAll := rec.Timeline24H(24, "all", 50)
	if snapAll.Total24h != 3 {
		t.Fatalf("expected 3 folded events (3 jitter collapsed into 1 + 2 distinct), got %d", snapAll.Total24h)
	}
	if snapAll.Counts["dns_jitter"] != 1 || snapAll.Counts["engine_switch"] != 1 || snapAll.Counts["doctor_fix"] != 1 {
		t.Fatalf("unexpected category counts: %+v", snapAll.Counts)
	}
	if snapAll.Events[2].RepeatCount != 3 {
		t.Fatalf("expected DNS jitter repeat_count=3, got %d", snapAll.Events[2].RepeatCount)
	}
	if len(snapAll.Events[1].Summary) > maxSummaryBytes+4 {
		t.Fatalf("long summary not truncated: len=%d", len(snapAll.Events[1].Summary))
	}

	// Verify filtered query
	snapDNS := rec.Timeline24H(24, "dns_jitter", 50)
	if len(snapDNS.Events) != 1 || snapDNS.Events[0].Group != "dns_jitter" {
		t.Fatalf("expected 1 dns_jitter event, got %+v", snapDNS.Events)
	}

	// Verify >24h old events are excluded
	rec.mu.Lock()
	oldIdx := (rec.head - 3 + rec.cap) % rec.cap
	rec.ring[oldIdx].Timestamp = time.Now().Add(-25 * time.Hour).UnixMilli()
	rec.mu.Unlock()
	snapAfterExpire := rec.Timeline24H(24, "all", 50)
	if snapAfterExpire.Total24h != 2 {
		t.Fatalf("expected 24h cutoff to exclude 25h-old event (remaining 2), got %d", snapAfterExpire.Total24h)
	}
}
