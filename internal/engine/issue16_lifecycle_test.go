package engine

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestIssue16_StreamLogPipePreservesDNSDiagnosticsAndWritesBoundedLog(t *testing.T) {
	workDir := t.TempDir()
	mgr := &Manager{workDir: workDir}

	type logEntry struct {
		level, module, msg string
	}
	var captured []logEntry
	mgr.SetLogCallback(func(level, module, msg string) {
		captured = append(captured, logEntry{level, module, msg})
	})

	input := strings.Join([]string{
		`time="2026-12-01T00:10:00Z" level=warning msg="[DNS] dial tcp 1.1.1.1:443: i/o timeout"`,
		`time="2026-12-01T00:10:01Z" level=warning msg="doh nameserver https://1.1.1.1/dns-query context deadline exceeded"`,
		`time="2026-12-01T00:10:02Z" level=debug msg="tcp connection context deadline exceeded"`,
	}, "\n") + "\n"

	mgr.streamLogPipe(schema.EngineMihomo, "stderr", strings.NewReader(input))

	if len(captured) != 2 {
		t.Fatalf("expected 2 DNS/DoH diagnostic logs preserved (and 1 generic timeout dropped), got %d: %+v", len(captured), captured)
	}
	for _, c := range captured {
		if c.level != "ERROR" || c.module != "MIHOMO" {
			t.Fatalf("unexpected log classification: %+v", c)
		}
	}

	diagPath := filepath.Join(workDir, "data", "logs", "core-diag.log")
	raw, err := os.ReadFile(diagPath)
	if err != nil {
		t.Fatalf("expected bounded diag log at %s: %v", diagPath, err)
	}
	if !strings.Contains(string(raw), "1.1.1.1:443") || !strings.Contains(string(raw), "dns-query") {
		t.Fatalf("diag log missing expected DoH failure lines:\n%s", string(raw))
	}
}

func TestV10_StreamLogPipeSuppressesDNSCanceledRaceNoise(t *testing.T) {
	workDir := t.TempDir()
	mgr := &Manager{workDir: workDir}

	type logEntry struct {
		level, module, msg string
	}
	var captured []logEntry
	mgr.SetLogCallback(func(level, module, msg string) {
		captured = append(captured, logEntry{level, module, msg})
	})

	input := strings.Join([]string{
		`time="2026-12-01T00:10:00Z" level=warning msg="[DNS] dial tcp 223.5.5.5:443: error=context canceled"`,
		`time="2026-12-01T00:10:01Z" level=warning msg="[DNS] doh https://dns.alidns.com/dns-query operation was canceled"`,
		`time="2026-12-01T00:10:02Z" level=warning msg="[DNS] dial tcp 1.1.1.1:443: connection refused"`,
		`time="2026-12-01T00:10:03Z" level=warning msg="[DNS] nameserver SERVFAIL on query"`,
	}, "\n") + "\n"

	mgr.streamLogPipe(schema.EngineMihomo, "stderr", strings.NewReader(input))

	if len(captured) != 2 {
		t.Fatalf("expected 2 real failures and 2 race-canceled lines suppressed, got %d: %+v", len(captured), captured)
	}
	for _, c := range captured {
		if c.level != "ERROR" {
			t.Fatalf("expected ERROR for real failure, got %+v", c)
		}
		if strings.Contains(c.msg, "canceled") {
			t.Fatalf("race-canceled noise leaked into captured logs: %+v", c)
		}
	}
}

func TestIssue16_BoundedDiagLoggerRotatesWithinLimit(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "core-diag.log")
	logger := newBoundedDiagLogger(logPath, 256)
	for i := 0; i < 20; i++ {
		logger.WriteLine("ERROR", "MIHOMO", "dns nameserver https://1.1.1.1/dns-query dial timeout sample payload")
	}

	st1, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("active diag log missing: %v", err)
	}
	st2, err := os.Stat(logPath + ".1")
	if err != nil {
		t.Fatalf("rotated diag log .1 missing: %v", err)
	}
	if st1.Size() > 256 || st2.Size() > 256 {
		t.Fatalf("bounded diag log exceeded limit: active=%d backup=%d", st1.Size(), st2.Size())
	}
}

func TestV1001_StreamLogPipeClassifiesMihomoStartupListeningAsInfo(t *testing.T) {
	workDir := t.TempDir()
	mgr := &Manager{workDir: workDir}

	type logEntry struct {
		level, module, msg string
	}
	var captured []logEntry
	mgr.SetLogCallback(func(level, module, msg string) {
		captured = append(captured, logEntry{level, module, msg})
	})

	input := strings.Join([]string{
		`time="2026-12-01T06:00:00Z" level=info msg="DNS server(UDP/TCP) listening at: [::]:1053"`,
		`time="2026-12-01T06:00:00Z" level=info msg="[TUN] Tun adapter listening at: cubex-tun(198.18.0.1)"`,
		`time="2026-12-01T06:00:00Z" level=info msg="RESTful API listening at: 127.0.0.1:9090"`,
	}, "\n") + "\n"

	mgr.streamLogPipe(schema.EngineMihomo, "stdout", strings.NewReader(input))

	if len(captured) != 3 {
		t.Fatalf("expected 3 startup listening logs captured, got %d: %+v", len(captured), captured)
	}
	for _, c := range captured {
		if c.level != "INFO" {
			t.Fatalf("startup listening log misclassified as %s instead of INFO: %+v", c.level, c)
		}
	}

	diagPath := filepath.Join(workDir, "data", "logs", "core-diag.log")
	if _, err := os.Stat(diagPath); err == nil {
		t.Fatalf("normal startup listening INFO logs should not pollute core-diag.log")
	}
}

func TestPhase5Port_SwitchEngineRejectsInvalidPortWithoutStoppingActiveCore(t *testing.T) {
	origProbe := tunProbeFunc
	defer func() { tunProbeFunc = origProbe }()
	tunProbeFunc = func() (bool, string) { return true, "mock tun ok" }

	workDir := t.TempDir()
	setupFakeCoreBinaries(t, workDir)
	clashAddr, clashPort := reserveFreeTCPAddr(t)

	t.Setenv("CUBEX_ENGINE_TEST_HELPER", "1")
	t.Setenv("CUBEX_FAKE_CLASH_ADDR", clashAddr)

	ir := schema.NewDefaultIR()
	ir.Meta.ActiveEngine = schema.EngineMihomo
	ir.Network.ClashAPIPort = clashPort
	ir.Network.MixedPort = 0

	mgr := &Manager{
		ir:                ir,
		lastKnownGoodIR:   ir.Clone(),
		workDir:           workDir,
		activeEngine:      schema.EngineMihomo,
		clashAPI:          "http://" + clashAddr,
		httpClient:        &http.Client{Timeout: time.Second},
		statusCh:          make(chan schema.EngineType, 4),
		precompiledConfig: make(map[schema.EngineType][]byte),
		stopCh:            make(chan struct{}),
	}
	defer mgr.Stop()

	// Start initial healthy mihomo
	if res, err := mgr.SwitchEngine(schema.EngineMihomo); err != nil || !res.Success {
		t.Fatalf("initial SwitchEngine(mihomo) failed: err=%v res=%+v", err, res)
	}
	origPID := mgr.GetCurrentProcPID()
	if origPID <= 0 {
		t.Fatalf("expected running PID > 0")
	}

	// Inject invalid port and attempt switch -> must abort before stopping running core
	badIR := ir.Clone()
	badIR.Network.MixedPort = 70000
	mgr.mu.Lock()
	mgr.ir = badIR
	mgr.mu.Unlock()

	if _, err := mgr.SwitchEngine(schema.EngineSingbox); err == nil {
		t.Fatalf("expected invalid port SwitchEngine to fail")
	}
	if mgr.GetCurrentProcPID() != origPID || !mgr.IsCoreReady() {
		t.Fatalf("expected active core PID %d to stay alive after pre-flight abort, got PID=%d ready=%v", origPID, mgr.GetCurrentProcPID(), mgr.IsCoreReady())
	}
}

func TestV10_BoundedDiagLoggerRedactsSecrets(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "core-diag.log")
	logger := newBoundedDiagLogger(logPath, 4096)
	logger.WriteLine("ERROR", "MIHOMO", "dns auth failed Bearer superSecretToken123 password=myPass99")

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "superSecretToken123") || strings.Contains(text, "myPass99") {
		t.Fatalf("core-diag.log leaked plaintext secret:\n%s", text)
	}
}

func TestIssue16_CrossCoreHotSwapPurgesTargetStaleFakeIPCacheAndFlushesConnections(t *testing.T) {
	origProbe := tunProbeFunc
	defer func() { tunProbeFunc = origProbe }()
	tunProbeFunc = func() (bool, string) { return true, "mock tun ok" }

	workDir := t.TempDir()
	setupFakeCoreBinaries(t, workDir)
	clashAddr, clashPort := reserveFreeTCPAddr(t)
	eventsFile := filepath.Join(workDir, "clash_events.log")

	t.Setenv("CUBEX_ENGINE_TEST_HELPER", "1")
	t.Setenv("CUBEX_FAKE_CLASH_ADDR", clashAddr)
	t.Setenv("CUBEX_FAKE_EVENTS_FILE", eventsFile)

	ir := schema.NewDefaultIR()
	ir.Meta.ActiveEngine = schema.EngineMihomo
	ir.Network.ClashAPIPort = clashPort
	ir.Network.MixedPort = 0

	mgr := &Manager{
		ir:                ir,
		lastKnownGoodIR:   ir.Clone(),
		workDir:           workDir,
		activeEngine:      schema.EngineMihomo,
		clashAPI:          "http://" + clashAddr,
		httpClient:        &http.Client{Timeout: time.Second},
		statusCh:          make(chan schema.EngineType, 8),
		precompiledConfig: make(map[schema.EngineType][]byte),
		stopCh:            make(chan struct{}),
	}
	defer mgr.Stop()

	etcDir := filepath.Join(workDir, "etc")
	if err := os.MkdirAll(etcDir, 0700); err != nil {
		t.Fatal(err)
	}
	mhCache := filepath.Join(etcDir, "cache.db")
	sbCache := filepath.Join(etcDir, "singbox_cache.db")

	// 1. Boot Mihomo and seed both Mihomo & dormant sing-box Fake-IP cache files
	if res, err := mgr.SwitchEngine(schema.EngineMihomo); err != nil || !res.Success {
		t.Fatalf("initial SwitchEngine(mihomo) failed: err=%v res=%+v", err, res)
	}
	if err := os.WriteFile(mhCache, []byte("mihomo-active-cache"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sbCache, []byte("stale-singbox-cache"), 0600); err != nil {
		t.Fatal(err)
	}

	// 2. Cross-core hot-swap: Mihomo -> sing-box
	//    Must purge dormant singbox_cache.db, preserve mihomo cache.db for rollback, and flush Mihomo connections.
	if res, err := mgr.SwitchEngine(schema.EngineSingbox); err != nil || !res.Success {
		t.Fatalf("SwitchEngine(singbox) failed: err=%v res=%+v", err, res)
	}
	if _, err := os.Stat(sbCache); !os.IsNotExist(err) {
		t.Fatalf("expected stale singbox_cache.db purged on Mihomo->sing-box hot-swap, stat err=%v", err)
	}
	if _, err := os.Stat(mhCache); err != nil {
		t.Fatalf("expected previous engine cache.db preserved for rollback safety, err=%v", err)
	}

	// 3. Cross-core hot-swap BACK: sing-box -> Mihomo (Issue #16 scenario!)
	//    Seed active singbox_cache.db; dormant mihomo cache.db MUST be purged before Mihomo starts.
	if err := os.WriteFile(sbCache, []byte("singbox-active-cache"), 0600); err != nil {
		t.Fatal(err)
	}
	if res, err := mgr.SwitchEngine(schema.EngineMihomo); err != nil || !res.Success {
		t.Fatalf("SwitchEngine(mihomo) back failed: err=%v res=%+v", err, res)
	}
	if _, err := os.Stat(mhCache); !os.IsNotExist(err) {
		t.Fatalf("expected stale Mihomo cache.db purged on sing-box->Mihomo hot-swap, stat err=%v", err)
	}
	if _, err := os.Stat(sbCache); err != nil {
		t.Fatalf("expected previous singbox_cache.db preserved for rollback safety, err=%v", err)
	}

	// 4. Same-engine hot-reload: Mihomo -> Mihomo MUST preserve live cache.db
	if err := os.WriteFile(mhCache, []byte("fresh-mihomo-cache"), 0600); err != nil {
		t.Fatal(err)
	}
	if res, err := mgr.SwitchEngine(schema.EngineMihomo); err != nil || !res.Success {
		t.Fatalf("in-place reload SwitchEngine(mihomo) failed: err=%v res=%+v", err, res)
	}
	if _, err := os.Stat(mhCache); err != nil {
		t.Fatalf("expected same-engine hot-reload to preserve active cache.db, err=%v", err)
	}

	// 5. Verify DELETE /connections was issued to BOTH Mihomo and sing-box during switches
	time.Sleep(100 * time.Millisecond)
	evBytes, err := os.ReadFile(eventsFile)
	if err != nil {
		t.Fatalf("expected Clash API connection flush events log: %v", err)
	}
	evStr := string(evBytes)
	if !strings.Contains(evStr, "DELETE_CONNS:mihomo") || !strings.Contains(evStr, "DELETE_CONNS:singbox") {
		t.Fatalf("expected DELETE /connections flushed on both cores during switches, got:\n%s", evStr)
	}
}
