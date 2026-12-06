package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/probe"
)

func TestV1022_SwitchHistoryHTTPHandler(t *testing.T) {
	ring := probe.NewSwitchHistoryRing(64)
	ring.Record(probe.SwitchEvent{
		Timestamp: time.Now(),
		Group:     "香港高速",
		FromNode:  "Node-HK-01",
		ToNode:    "Node-HK-02",
		Reason:    "等效延迟显著优于原节点",
		Emergency: false,
	})

	srv := &Server{switchHistory: ring}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/probe/switch-history", srv.handleSwitchHistory)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/probe/switch-history?limit=10", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	var payload struct {
		Ok      bool                        `json:"ok"`
		Total   int                         `json:"total"`
		Records []probe.SwitchHistoryRecord `json:"records"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response failed: %v", err)
	}
	if !payload.Ok || payload.Total != 1 || len(payload.Records) != 1 || payload.Records[0].ToNode != "Node-HK-02" {
		t.Fatalf("unexpected switch-history payload: %+v", payload)
	}
}
