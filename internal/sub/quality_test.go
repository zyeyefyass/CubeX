package sub_test

import (
	"math"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
	"github.com/zyeyefyass/CubeX/internal/sub"
)

func assertConserved(t *testing.T, rep sub.SubQualityReport) {
	t.Helper()
	if rep.OnlineNodes+rep.OfflineNodes+rep.UntestedNodes != rep.TotalNodes {
		t.Fatalf("conservation violated: online(%d)+offline(%d)+untested(%d) != total(%d)",
			rep.OnlineNodes, rep.OfflineNodes, rep.UntestedNodes, rep.TotalNodes)
	}
	if rep.TestedNodes != rep.OnlineNodes+rep.OfflineNodes {
		t.Fatalf("tested(%d) != online(%d)+offline(%d)", rep.TestedNodes, rep.OnlineNodes, rep.OfflineNodes)
	}
}

func TestEvaluateQuality_StandbyWhenUnsampled(t *testing.T) {
	nodes := []schema.ProxyNode{
		{Name: "Node-1"},
		{Name: "Node-2"},
		{Name: "Node-3"},
	}
	emptyLatency := make(map[string]int)

	report := sub.EvaluateQuality("sub-1", "Mtice", nodes, emptyLatency)
	assertConserved(t, report)
	if report.State != "STANDBY" {
		t.Fatalf("Expected STANDBY state when unsampled, got: %s", report.State)
	}
	if report.HealthGrade != "待命就绪" {
		t.Fatalf("Expected 待命就绪 grade, got: %s", report.HealthGrade)
	}
	if report.OnlineNodes != 0 || report.OfflineNodes != 0 || report.UntestedNodes != 3 || report.TestedNodes != 0 {
		t.Fatalf("Expected 0 online / 0 offline / 3 untested / 0 tested, got: %+v", report)
	}
	if report.AvailabilityRate != 0 {
		t.Fatalf("Expected 0 availability in standby, got: %f", report.AvailabilityRate)
	}
}

func TestEvaluateQuality_PartialTimeout(t *testing.T) {
	nodes := make([]schema.ProxyNode, 39)
	latencies := make(map[string]int, 39)
	for i := 0; i < 39; i++ {
		name := "Node-" + string(rune('A'+i))
		nodes[i] = schema.ProxyNode{Name: name}
		if i < 14 {
			latencies[name] = 120 + i
		} else if i%2 == 0 {
			latencies[name] = 9999
		} else {
			latencies[name] = 0 // timeout stored as 0
		}
	}

	report := sub.EvaluateQuality("sub-1", "PartialSub", nodes, latencies)
	assertConserved(t, report)
	if report.OnlineNodes != 14 || report.OfflineNodes != 25 || report.UntestedNodes != 0 || report.TestedNodes != 39 {
		t.Fatalf("Expected 14/25/0/39, got: online=%d offline=%d untested=%d tested=%d",
			report.OnlineNodes, report.OfflineNodes, report.UntestedNodes, report.TestedNodes)
	}
	wantRate := (14.0 / 39.0) * 100.0
	if math.Abs(report.AvailabilityRate-wantRate) > 0.01 {
		t.Fatalf("Expected %.2f%% availability, got: %.2f%%", wantRate, report.AvailabilityRate)
	}
	if report.State != "DEGRADED" {
		t.Fatalf("Expected DEGRADED for 35.9%%, got: %s", report.State)
	}
}

func TestEvaluateQuality_MixedTestedAndUntested(t *testing.T) {
	nodes := make([]schema.ProxyNode, 10)
	for i := 0; i < 10; i++ {
		nodes[i] = schema.ProxyNode{Name: "Mixed-" + string(rune('0'+i))}
	}
	latencies := map[string]int{
		"Mixed-0": 50,
		"Mixed-1": 80,
		"Mixed-2": 90,
		"Mixed-3": 9999,
		"Mixed-4": 0,
	}

	report := sub.EvaluateQuality("sub-mix", "MixedSub", nodes, latencies)
	assertConserved(t, report)
	if report.OnlineNodes != 3 || report.OfflineNodes != 2 || report.UntestedNodes != 5 || report.TestedNodes != 5 {
		t.Fatalf("Expected 3/2/5/5, got: online=%d offline=%d untested=%d tested=%d",
			report.OnlineNodes, report.OfflineNodes, report.UntestedNodes, report.TestedNodes)
	}
	if report.AvailabilityRate != 30.0 {
		t.Fatalf("Expected 30.0%% availability (3/10), got: %f", report.AvailabilityRate)
	}
	if report.State != "DEGRADED" {
		t.Fatalf("Expected DEGRADED for 30.0%%, got: %s", report.State)
	}
}

func TestEvaluateQuality_AllHealthy(t *testing.T) {
	nodes := []schema.ProxyNode{
		{Name: "OK-1"},
		{Name: "OK-2"},
		{Name: "OK-3"},
		{Name: "OK-4"},
	}
	latencies := map[string]int{
		"OK-1": 45,
		"OK-2": 55,
		"OK-3": 65,
		"OK-4": 75,
	}

	report := sub.EvaluateQuality("sub-ok", "PerfectSub", nodes, latencies)
	assertConserved(t, report)
	if report.OnlineNodes != 4 || report.OfflineNodes != 0 || report.UntestedNodes != 0 || report.TestedNodes != 4 {
		t.Fatalf("Expected 4/0/0/4, got: %+v", report)
	}
	if report.AvailabilityRate != 100.0 {
		t.Fatalf("Expected 100.0%% availability, got: %f", report.AvailabilityRate)
	}
	if report.State != "HEALTHY" {
		t.Fatalf("Expected HEALTHY, got: %s", report.State)
	}
}
