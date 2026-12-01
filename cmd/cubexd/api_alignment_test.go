package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

func buildDummyCoreBin(t *testing.T, outPath, outputLine string) {
	t.Helper()
	srcDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "main.go")
	code := "package main\nimport \"fmt\"\nfunc main() { fmt.Println(" + strconvQuote(outputLine) + ") }\n"
	if err := os.WriteFile(srcFile, []byte(code), 0644); err != nil {
		t.Fatalf("write dummy core src: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	cmd := exec.Command("go", "build", "-o", outPath, srcFile)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build dummy core binary %s failed: %v\n%s", outPath, err, string(out))
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestStatusEndpoints_LiveCoreVersionsAndPrunedRoutes(t *testing.T) {
	workDir := t.TempDir()
	// Seed older static meta.json so we prove live binary version takes precedence
	if err := os.WriteFile(filepath.Join(workDir, "meta.json"), []byte(`{"core_versions":{"sing_box":"v1.14.0","mihomo":"v1.19.0"}}`), 0644); err != nil {
		t.Fatalf("write meta.json: %v", err)
	}

	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	sbBin := filepath.Join(workDir, "bin", "sing-box"+ext)
	mhBin := filepath.Join(workDir, "bin", "mihomo"+ext)
	buildDummyCoreBin(t, sbBin, "sing-box version 1.14.7")
	buildDummyCoreBin(t, mhBin, "Mihomo Meta v1.19.34 linux amd64")

	ir := schema.NewDefaultIR()
	engMgr := engine.NewManager(workDir, ir)
	rosMgr := ros.NewManager(workDir)
	defer rosMgr.Close()
	themeMgr, err := themes.NewManagerFromWorkDir(workDir)
	if err != nil {
		t.Fatalf("NewManagerFromWorkDir: %v", err)
	}

	srv := &Server{
		workDir:    workDir,
		engMgr:     engMgr,
		hostMgr:    host.NewManager(workDir),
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

	for _, statusPath := range []string{"/api/status", "/api/v1/status", "/api/v1/system/status"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, statusPath, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", statusPath, rec.Code)
		}
		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode %s: %v", statusPath, err)
		}
		cvs, ok := payload["core_versions"].(map[string]any)
		if !ok {
			t.Fatalf("%s missing core_versions object: %+v", statusPath, payload["core_versions"])
		}
		if cvs["sing_box"] != "v1.14.7" || cvs["mihomo"] != "v1.19.34" {
			t.Fatalf("%s expected live core_versions {v1.14.7, v1.19.34}, got %+v", statusPath, cvs)
		}
	}

	// Simulate online upgrade of sing-box binary to v1.14.8 (mtime changes -> cache auto-invalidates)
	buildDummyCoreBin(t, sbBin, "sing-box version 1.14.8")
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(sbBin, future, future)

	recUp := httptest.NewRecorder()
	mux.ServeHTTP(recUp, httptest.NewRequest(http.MethodGet, "/api/v1/system/status", nil))
	var payloadUp map[string]any
	_ = json.Unmarshal(recUp.Body.Bytes(), &payloadUp)
	cvsUp := payloadUp["core_versions"].(map[string]any)
	if cvsUp["sing_box"] != "v1.14.8" {
		t.Fatalf("expected upgraded live sing_box v1.14.8 without stale meta.json, got %+v", cvsUp)
	}

	// Verify pruned dead routes return 404
	for _, deadRoute := range []string{
		"/api/themes",
		"/api/v1/network/adaptive-slicing/sample",
		"/api/v1/network/multipath-bonding/toggle",
		"/api/v1/dns/ecs-dispatcher/toggle",
		"/api/v1/security/zerotrust/toggle",
		"/api/v1/security/guardian/isolate",
		"/api/v1/netstack/wifi/qos/toggle",
		"/api/v1/network/udp-racing/mss",
		"/api/v1/network/quic-passthrough/toggle",
		"/api/v1/network/multiwan-racing/toggle",
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, deadRoute, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected pruned dead route %s to return 404, got %d", deadRoute, rec.Code)
		}
	}

	// Verify SSE /api/v1/telemetry/stream disconnects cleanly
	ctx, cancel := context.WithCancel(context.Background())
	sseReq := httptest.NewRequest(http.MethodGet, "/api/v1/telemetry/stream", nil).WithContext(ctx)
	sseRec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		mux.ServeHTTP(sseRec, sseReq)
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(1 * time.Second):
		t.Fatal("/api/v1/telemetry/stream did not exit on client disconnect")
	}
}
