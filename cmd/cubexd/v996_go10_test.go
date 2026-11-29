package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/adblock"
	"github.com/zyeyefyass/CubeX/internal/diagnostics"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/host"
	"github.com/zyeyefyass/CubeX/internal/ros"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"github.com/zyeyefyass/CubeX/internal/themes"
)

func TestServer_NonDefaultPortsAndDynamicWorkDir(t *testing.T) {
	// Ensure no env override masks IR ports
	t.Setenv("CUBEX_CLASH_API", "")
	t.Setenv("CUBEX_MIXED_ADDR", "")

	var flushCalled atomic.Bool
	clashTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/connections":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"downloadTotal":1024,"uploadTotal":512,"connections":[{}]}`))
		case "/cache/fakeip/flush":
			if r.Method == http.MethodPost {
				flushCalled.Store(true)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer clashTS.Close()

	clashParsed, err := url.Parse(clashTS.URL)
	if err != nil {
		t.Fatalf("parse clash url: %v", err)
	}
	_, clashPortStr, _ := net.SplitHostPort(clashParsed.Host)
	clashPort, _ := strconv.Atoi(clashPortStr)

	mixedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mixed port: %v", err)
	}
	defer mixedLn.Close()
	_, mixedPortStr, _ := net.SplitHostPort(mixedLn.Addr().String())
	mixedPort, _ := strconv.Atoi(mixedPortStr)

	workDir := t.TempDir()
	// Seed custom meta.json and wallpaper under dynamic workDir
	if err := os.WriteFile(filepath.Join(workDir, "meta.json"), []byte(`{"core_versions":{"sing_box":"v1.99.1","mihomo":"v1.99.2"}}`), 0644); err != nil {
		t.Fatalf("write meta.json: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(workDir, "data", "wallpapers"), 0755); err != nil {
		t.Fatalf("mkdir wallpapers: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "data", "wallpapers", "bg-tab-overview.webp"), []byte("RIFFtest"), 0644); err != nil {
		t.Fatalf("write wallpaper: %v", err)
	}

	ir := schema.NewDefaultIR()
	ir.Network.ClashAPIPort = clashPort
	ir.Network.MixedPort = mixedPort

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
		adblockMgr: adblock.NewManager(clashTS.URL),
		diagEngine: diagnostics.NewEngine(),
		themeMgr:   themeMgr,
		httpClient: clashTS.Client(),
		logBuffer:  NewRingLogBuffer(10),
	}

	// 1. Verify Server port helpers resolve non-9090 / non-7890 ports
	if gotBase, _ := srv.resolveClashAPIBaseAndSecret(); gotBase != clashTS.URL {
		t.Fatalf("resolveClashAPIBaseAndSecret = %q, want %q", gotBase, clashTS.URL)
	}
	if gotAddr := srv.resolveMixedProxyAddr(); gotAddr != mixedLn.Addr().String() {
		t.Fatalf("resolveMixedProxyAddr = %q, want %q", gotAddr, mixedLn.Addr().String())
	}
	if gotURL := srv.resolveMixedProxyURL(); gotURL != "http://"+mixedLn.Addr().String() {
		t.Fatalf("resolveMixedProxyURL = %q, want http://%s", gotURL, mixedLn.Addr().String())
	}

	// 2. Verify handleDiagnosticsHeal hits dynamic non-9090 Clash API port
	healRec := httptest.NewRecorder()
	srv.handleDiagnosticsHeal(healRec, httptest.NewRequest(http.MethodPost, "/api/v1/diagnostics/heal", nil))
	if healRec.Code != http.StatusOK {
		t.Fatalf("handleDiagnosticsHeal status = %d", healRec.Code)
	}
	if !flushCalled.Load() {
		t.Fatalf("expected handleDiagnosticsHeal to flush fakeip on dynamic port %d", clashPort)
	}

	// 3. Verify handleSystemDiagnoseExport probes non-9090 and non-7890 ports
	diagRec := httptest.NewRecorder()
	srv.handleSystemDiagnoseExport(diagRec, httptest.NewRequest(http.MethodGet, "/api/v1/system/diagnose-export", nil))
	if diagRec.Code != http.StatusOK {
		t.Fatalf("handleSystemDiagnoseExport status = %d", diagRec.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(diagRec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode diagnose-export: %v", err)
	}
	engStatus := payload["engine"].(map[string]any)
	probes := engStatus["health_probes"].(map[string]any)
	if ok, _ := probes["clash_api_9090"].(bool); !ok {
		t.Fatalf("expected clash_api probe on port %d to succeed", clashPort)
	}
	if ok, _ := probes["mixed_7890"].(bool); !ok {
		t.Fatalf("expected mixed proxy probe on port %d to succeed", mixedPort)
	}

	// 4. Verify buildCapabilitiesPayload reads meta.json from dynamic workDir
	caps := srv.buildCapabilitiesPayload(ir)
	coreVers := caps["core_versions"].(map[string]string)
	if coreVers["sing_box"] != "v1.99.1" || coreVers["mihomo"] != "v1.99.2" {
		t.Fatalf("unexpected core_versions from workDir/meta.json: %+v", coreVers)
	}

	// 5. Verify theme asset resolves from dynamic workDir/data/wallpapers
	assetPath, err := themeMgr.GetThemeAsset(themes.LegacyThemeID, "bg-tab-overview.webp")
	if err != nil || assetPath != filepath.Join(workDir, "data", "wallpapers", "bg-tab-overview.webp") {
		t.Fatalf("unexpected dynamic wallpaper path: %q err=%v", assetPath, err)
	}
}
