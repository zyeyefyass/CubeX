package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/adblock"
	"github.com/zyeyefyass/CubeX/internal/diagnostics"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/host"
	"github.com/zyeyefyass/CubeX/internal/mcp"
	"github.com/zyeyefyass/CubeX/internal/ros"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"github.com/zyeyefyass/CubeX/internal/sub"
	"github.com/zyeyefyass/CubeX/internal/themes"
)

func TestV1018_DiagnosticExportIncludesLocalIPForward(t *testing.T) {
	workDir := t.TempDir()
	ir := schema.NewDefaultIR()
	engMgr := engine.NewManager(workDir, ir)
	rosMgr := ros.NewManager(workDir)
	defer rosMgr.Close()
	hostMgr := host.NewManager(workDir)
	themeMgr, err := themes.NewManagerFromWorkDir(workDir)
	if err != nil {
		t.Fatalf("NewManagerFromWorkDir: %v", err)
	}

	srv := &Server{
		workDir:    workDir,
		engMgr:     engMgr,
		hostMgr:    hostMgr,
		rosMgr:     rosMgr,
		subCenter:  sub.NewCenter(engMgr.GetIR),
		adblockMgr: adblock.NewManager("http://127.0.0.1:9090"),
		diagEngine: diagnostics.NewEngine(),
		themeMgr:   themeMgr,
		httpClient: &http.Client{Timeout: 2 * time.Second},
		logBuffer:  NewRingLogBuffer(16),
	}
	srv.mcpServer = mcp.NewServer(srv, version)

	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/system/diagnose/export?mode=json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/system/diagnose/export?mode=json returned %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode diagnostic payload: %v", err)
	}

	wantIPForward := hostMgr.DetectLocalHostInfo().IPForward
	for _, key := range []string{"host", "local_host"} {
		sec, ok := payload[key].(map[string]any)
		if !ok {
			t.Fatalf("expected %s object in diagnostic export payload", key)
		}
		got, hasKey := sec["ip_forward"].(bool)
		if !hasKey {
			t.Fatalf("expected %s.ip_forward boolean field in diagnostic export payload, got %#v", key, sec)
		}
		if got != wantIPForward {
			t.Fatalf("expected %s.ip_forward=%v, got %v", key, wantIPForward, got)
		}
	}
}
