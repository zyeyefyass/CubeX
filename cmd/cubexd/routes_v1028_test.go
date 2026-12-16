package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func TestV1028_CapabilitiesAndSummarizeTimelineErr(t *testing.T) {
	// 1. Verify summarizeTimelineErr error attribution
	cases := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "missing CoreBinaryError",
			err:  &engine.CoreBinaryError{BinName: "mihomo", Reason: "目标内核二进制缺失", Missing: true},
			want: "目标内核二进制缺失，已保持原内核继续运行",
		},
		{
			name: "incompatible CoreBinaryError",
			err:  &engine.CoreBinaryError{BinName: "sing-box", Reason: "目标内核二进制架构不兼容", Incompatible: true},
			want: "目标内核架构或系统不兼容，已保持原内核继续运行",
		},
		{
			name: "exec file not found",
			err:  errors.New(`exec: "mihomo": executable file not found in $PATH`),
			want: "目标内核二进制缺失，已保持原内核继续运行",
		},
		{
			name: "exec format error",
			err:  errors.New(`fork/exec /app/bin/sing-box: exec format error`),
			want: "目标内核架构或系统不兼容，已保持原内核继续运行",
		},
		{
			name: "dry-run rule error remains config error",
			err:  errors.New(`dry-run failed: rule set not found: geosite-cn`),
			want: "配置校验未通过",
		},
	}
	for _, tc := range cases {
		got := summarizeTimelineErr(tc.err)
		if !strings.Contains(got, tc.want) {
			t.Fatalf("%s: summarizeTimelineErr=%q, want substring %q", tc.name, got, tc.want)
		}
	}

	// 2. Verify GET /api/v1/system/capabilities endpoint reflects core_binaries_ready accurately
	workDir := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	sbBin := filepath.Join(workDir, "bin", "sing-box"+ext)
	buildDummyCoreBin(t, sbBin, "sing-box version 1.14.9")
	t.Setenv("PATH", t.TempDir())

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

	recMissing := httptest.NewRecorder()
	mux.ServeHTTP(recMissing, httptest.NewRequest(http.MethodGet, "/api/v1/system/capabilities", nil))
	if recMissing.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/system/capabilities code=%d, want 200", recMissing.Code)
	}
	var payloadMissing map[string]any
	if err := json.Unmarshal(recMissing.Body.Bytes(), &payloadMissing); err != nil {
		t.Fatal(err)
	}
	capsMissing, _ := payloadMissing["capabilities"].(map[string]any)
	if capsMissing["singbox_binary_ready"] != true || capsMissing["core_binaries_ready"] != false {
		t.Fatalf("expected singbox_binary_ready=true & core_binaries_ready=false when mihomo missing, got %+v", capsMissing)
	}

	// Now add mihomo binary and confirm core_binaries_ready flips to true
	mhBin := filepath.Join(workDir, "bin", "mihomo"+ext)
	if err := os.MkdirAll(filepath.Dir(mhBin), 0755); err == nil {
		if b, rErr := os.ReadFile(sbBin); rErr == nil {
			_ = os.WriteFile(mhBin, b, 0755)
		}
	}

	recReady := httptest.NewRecorder()
	mux.ServeHTTP(recReady, httptest.NewRequest(http.MethodGet, "/api/v1/system/capabilities", nil))
	var payloadReady map[string]any
	if err := json.Unmarshal(recReady.Body.Bytes(), &payloadReady); err != nil {
		t.Fatal(err)
	}
	capsReady, _ := payloadReady["capabilities"].(map[string]any)
	if capsReady["core_binaries_ready"] != true || capsReady["mihomo_binary_ready"] != true {
		t.Fatalf("expected core_binaries_ready=true when both binaries present, got %+v", capsReady)
	}
}
