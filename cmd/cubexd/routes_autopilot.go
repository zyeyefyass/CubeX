package main

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/zyeyefyass/CubeX/internal/dataplane"
	"github.com/zyeyefyass/CubeX/internal/perf"
	"github.com/zyeyefyass/CubeX/internal/probe"
)

// registerV98Routes registers CubeX v9.8.0 AutoPilot endpoints
func (s *Server) registerV98Routes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/autopilot/status", s.handleAutoPilotStatus)
}

func (s *Server) handleAutoPilotStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	buf := perf.GetBuffer()
	defer perf.PutBuffer(buf)

	var quarantined map[string]int64
	if s.circuitBreaker != nil {
		quarantined = s.circuitBreaker.GetQuarantinedNodes()
	}

	var failOpenRep dataplane.FailOpenStatusReport
	if s.failOpenCtrl != nil {
		failOpenRep = s.failOpenCtrl.GetStatusReport()
	}

	var scavengeCount uint64
	var lastScavenge int64
	var softLimitMiB int64 = 24
	if s.memGuard != nil {
		scavengeCount, lastScavenge = s.memGuard.GetScavengeStats()
		softLimitMiB = s.memGuard.LimitMiB()
	}

	status := map[string]any{
		"autopilot_enabled": true,
		"circuit_breaker": map[string]any{
			"quarantined_nodes": quarantined,
			"quarantined_count": len(quarantined),
		},
		"fail_open": failOpenRep,
		"memory_guard": map[string]any{
			"soft_limit_mib":      softLimitMiB,
			"idle_scavenge_count": scavengeCount,
			"last_scavenge_milli": lastScavenge,
		},
		"timestamp": time.Now().UnixMilli(),
	}

	_ = json.NewEncoder(w).Encode(status)
}

// 确保引用 probe，防止编译警告
var _ = probe.StateClosed
