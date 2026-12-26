package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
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
	"github.com/zyeyefyass/CubeX/internal/security"
	"github.com/zyeyefyass/CubeX/internal/sub"
	"github.com/zyeyefyass/CubeX/internal/themes"
)

func TestV1017_SecurityAuditEmits7thHostLinkageItem(t *testing.T) {
	// Mock iKuai server returning empty static_rt so InspectRouting reports WARN (Score=85)
	mockIKuai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "test_sess_v1017", Path: "/"})
			_, _ = w.Write([]byte(`{"Result":10000,"ErrMsg":"Success","sess_key":"test_sess_v1017"}`))
			return
		}
		if r.URL.Path == "/Action/call" {
			_, _ = w.Write([]byte(`{"Result":30000,"ErrMsg":"Success","Data":{"data":[]}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer mockIKuai.Close()

	u, err := url.Parse(mockIKuai.URL)
	if err != nil {
		t.Fatalf("parse mock url: %v", err)
	}
	portNum, _ := strconv.Atoi(u.Port())

	workDir := t.TempDir()
	ir := schema.NewDefaultIR()
	engMgr := engine.NewManager(workDir, ir)
	rosMgr := ros.NewManager(workDir)
	defer rosMgr.Close()
	hostMgr := host.NewManager(workDir)
	_ = hostMgr.SaveConfig(host.HostConfig{
		Enabled:      true,
		PlatformType: "ikuai",
		Host:         u.Hostname(),
		Port:         portNum,
		User:         "admin",
		Password:     "test123",
	})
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
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/security/radar", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/security/radar returned %d: %s", rec.Code, rec.Body.String())
	}

	var report security.SecurityAuditReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode audit report: %v", err)
	}
	if len(report.Items) != 7 {
		t.Fatalf("expected 7 security audit items (6 core + host_router_linkage), got %d", len(report.Items))
	}
	last := report.Items[len(report.Items)-1]
	if last.ID != "host_router_linkage" {
		t.Fatalf("expected 7th item id host_router_linkage, got %q", last.ID)
	}
	if last.Status != security.StatusWarn || last.Score != 85 {
		t.Fatalf("expected 7th item WARN/85, got %s/%d", last.Status, last.Score)
	}
	if !report.CanAutoRemediate || report.TotalScore != 85 {
		t.Fatalf("expected TotalScore=85 and CanAutoRemediate=true, got score=%d can=%v", report.TotalScore, report.CanAutoRemediate)
	}
}

func TestV1017_GeoUpdateAsyncSingleflightDetached(t *testing.T) {
	// Serve format-valid mock payloads quickly so async update verifies magic + sha256 in milliseconds without external traffic.
	srsPayload := append([]byte("SRS\x03"), make([]byte, 128)...)
	mrsPayload := append([]byte{0x28, 0xB5, 0x2F, 0xFD}, make([]byte, 128)...)
	datPayload := make([]byte, 68*1024)
	datPayload[0] = 0x0A
	datSum := sha256.Sum256(datPayload)
	datSHA := hex.EncodeToString(datSum[:]) + "  geoip.dat\n"
	metaPayload := make([]byte, 68*1024)
	copy(metaPayload[len(metaPayload)-20:], []byte("\xAB\xCD\xEFMaxMind.com"))
	metaSum := sha256.Sum256(metaPayload)
	metaSHA := hex.EncodeToString(metaSum[:]) + "  geoip.metadb\n"

	mockCDN := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.ToLower(r.URL.Path)
		switch {
		case strings.HasSuffix(p, ".yaml"):
			_, _ = w.Write([]byte("# Version: 20261227\n# Blocked domains: 1000\npayload:\n"))
		case strings.HasSuffix(p, "geoip.metadb.sha256sum"):
			_, _ = w.Write([]byte(metaSHA))
		case strings.HasSuffix(p, ".sha256sum"):
			_, _ = w.Write([]byte(datSHA))
		case strings.HasSuffix(p, ".srs"):
			_, _ = w.Write(srsPayload)
		case strings.HasSuffix(p, ".mrs"):
			_, _ = w.Write(mrsPayload)
		case strings.HasSuffix(p, ".metadb"):
			_, _ = w.Write(metaPayload)
		default:
			_, _ = w.Write(datPayload)
		}
	}))
	defer mockCDN.Close()

	workDir := t.TempDir()
	t.Setenv("CUBEX_CONFIG_DIR", filepath.Join(workDir, "etc"))

	ir := schema.NewDefaultIR()
	engMgr := engine.NewManager(workDir, ir)
	rosMgr := ros.NewManager(workDir)
	defer rosMgr.Close()
	rosMgr.SetURLOptimizer(func(raw string) string {
		if idx := strings.LastIndex(raw, "/"); idx >= 0 {
			return mockCDN.URL + raw[idx:]
		}
		return mockCDN.URL + "/dummy.srs"
	})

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

	rec1 := httptest.NewRecorder()
	mux.ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, "/api/v1/upgrade/geodata?async=1", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/upgrade/geodata?async=1 failed: %d %s", rec1.Code, rec1.Body.String())
	}
	var startResp map[string]any
	if err := json.Unmarshal(rec1.Body.Bytes(), &startResp); err != nil {
		t.Fatalf("decode async start resp: %v", err)
	}
	if startResp["status"] != "running" || startResp["is_updating"] != true {
		t.Fatalf("expected running async start resp, got %#v", startResp)
	}

	// Second concurrent trigger must report already_running=true (singleflight protection)
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/api/v1/upgrade/geodata?async=1", nil))
	var dupResp map[string]any
	if err := json.Unmarshal(rec2.Body.Bytes(), &dupResp); err != nil {
		t.Fatalf("decode dup resp: %v", err)
	}
	if dupResp["status"] != "running" {
		t.Fatalf("expected running status on duplicate POST, got %#v", dupResp)
	}

	// Wait briefly until background Geo job completes
	deadline := time.Now().Add(10 * time.Second)
	var finalStatus ros.GeoDataStatus
	for time.Now().Before(deadline) {
		getRec := httptest.NewRecorder()
		mux.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/api/v1/upgrade/geodata", nil))
		if err := json.Unmarshal(getRec.Body.Bytes(), &finalStatus); err != nil {
			t.Fatalf("decode GET /api/v1/upgrade/geodata: %v", err)
		}
		if !finalStatus.IsUpdating {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if finalStatus.IsUpdating {
		t.Fatalf("expected async Geo update to finish within deadline")
	}
	if !finalStatus.LastSuccess || finalStatus.LastResult == nil || finalStatus.LastResult.FilesUpdated == 0 {
		t.Fatalf("expected successful GeoDataStatus last_result, got err=%q res=%#v", finalStatus.LastError, finalStatus.LastResult)
	}
}
