package main

import (
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/probe"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"github.com/zyeyefyass/CubeX/internal/sub"
)

func TestBuildQualityLatencyMap_PreservesFailedNodesFromEWMA(t *testing.T) {
	ewma := probe.NewEWMAManager()
	srv := &Server{
		delayCache: map[string]delayCacheEntry{
			"SubA-OK-1": {result: NodeDelayResult{Delay: 85, Status: "ok"}, testedAt: time.Now()},
		},
		ewmaMgr: ewma,
	}

	// Simulate timed-out node removed from delayCache but recorded in ewmaMgr
	ewma.RecordSample("SubA-OK-1", 85, true)
	ewma.RecordSample("SubA-Timeout-1", 0, false)
	ewma.RecordSample("SubA-Timeout-2", 0, false)

	latencyMap := srv.buildQualityLatencyMap()

	nodesA := []schema.ProxyNode{
		{Name: "SubA-OK-1", SubID: "sub-a"},
		{Name: "SubA-Timeout-1", SubID: "sub-a"},
		{Name: "SubA-Timeout-2", SubID: "sub-a"},
	}
	repA := sub.EvaluateQuality("sub-a", "SubA", nodesA, latencyMap)
	if repA.OnlineNodes != 1 || repA.OfflineNodes != 2 || repA.UntestedNodes != 0 {
		t.Fatalf("expected 1 online, 2 offline, 0 untested, got %+v", repA)
	}
	if repA.OnlineNodes+repA.OfflineNodes+repA.UntestedNodes != repA.TotalNodes {
		t.Fatalf("conservation violated: %+v", repA)
	}

	// Untested standby subscription remains STANDBY with 0 online / 0 offline / 2 untested
	nodesB := []schema.ProxyNode{
		{Name: "Mtice-1", SubID: "sub-b"},
		{Name: "Mtice-2", SubID: "sub-b"},
	}
	repB := sub.EvaluateQuality("sub-b", "Mtice", nodesB, latencyMap)
	if repB.State != "STANDBY" || repB.OnlineNodes != 0 || repB.OfflineNodes != 0 || repB.UntestedNodes != 2 || repB.AvailabilityRate != 0 {
		t.Fatalf("expected STANDBY 0/0/2/0%%, got %+v", repB)
	}
}
