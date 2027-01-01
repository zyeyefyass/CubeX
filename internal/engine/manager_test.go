package engine

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestMain(m *testing.M) {
	if os.Getenv("CUBEX_ENGINE_TEST_HELPER") == "1" {
		runEngineTestHelper()
		return
	}
	os.Exit(m.Run())
}

func runEngineTestHelper() {
	// Support dry-run flags (-t for mihomo, check for sing-box)
	for _, arg := range os.Args[1:] {
		if arg == "-t" || arg == "check" {
			os.Exit(0)
		}
	}

	mode := os.Getenv("CUBEX_FAKE_MODE")
	isMihomo := len(os.Args) > 1 && os.Args[1] == "-d"

	if mode == "spawn-pipe-holder" {
		// Spawn a detached child that inherits stdout/stderr and sleeps 2s, while parent exits immediately.
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "CUBEX_FAKE_MODE=sleep-only")
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err == nil {
			if pidFile := os.Getenv("CUBEX_CHILD_PID_FILE"); pidFile != "" {
				_ = os.WriteFile(pidFile, []byte(strconv.Itoa(child.Process.Pid)), 0644)
			}
		}
		os.Exit(0)
	}
	if mode == "sleep-only" {
		time.Sleep(2 * time.Second)
		os.Exit(0)
	}

	if mode == "rollback-deadlock" && !isMihomo {
		// Target engine (sing-box) fails immediately during startup/probe
		os.Exit(1)
	}

	clashAddr := os.Getenv("CUBEX_FAKE_CLASH_ADDR")
	if clashAddr != "" {
		ln, err := net.Listen("tcp", clashAddr)
		if err != nil {
			os.Exit(2)
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/proxies", func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"proxies": map[string]any{}})
		})
		mux.HandleFunc("/proxies/", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})
		mux.HandleFunc("/connections", func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodDelete {
				if evFile := os.Getenv("CUBEX_FAKE_EVENTS_FILE"); evFile != "" {
					eng := "singbox"
					if isMihomo {
						eng = "mihomo"
					}
					f, fErr := os.OpenFile(evFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
					if fErr == nil {
						_, _ = f.WriteString("DELETE_CONNS:" + eng + "\n")
						_ = f.Close()
					}
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"connections": []any{}})
		})
		mux.HandleFunc("/cache/fakeip/flush", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})
		srv := &http.Server{Handler: mux}
		go func() {
			_ = srv.Serve(ln)
		}()
	}

	time.Sleep(15 * time.Second)
}

func TestStreamLogPipeClassification(t *testing.T) {
	mgr := &Manager{}

	type logEntry struct {
		Level   string
		Module  string
		Message string
	}
	var captured []logEntry
	mgr.SetLogCallback(func(level, module, msg string) {
		captured = append(captured, logEntry{
			Level:   level,
			Module:  module,
			Message: msg,
		})
	})

	tests := []struct {
		engine     schema.EngineType
		input      string
		wantLevel  string
		wantModule string
		wantMsgSub string
		shouldDrop bool
	}{
		{
			engine:     schema.EngineSingbox,
			input:      "ERROR [2876942641 3.87s] connection: connection download closed: close tcp 172.19.0.1:59936->198.18.0.73:443: endpoint not connected\n",
			shouldDrop: true,
		},
		{
			engine:     schema.EngineSingbox,
			input:      "router: missing fakeip record, try enable experimental.cache_file\n",
			shouldDrop: true,
		},
		{
			engine:     schema.EngineSingbox,
			input:      "FATAL sing-box crashed: cannot parse configuration json\n",
			wantLevel:  "ERROR",
			wantModule: "SINGBOX",
			wantMsgSub: "sing-box crashed",
		},
		{
			engine:     schema.EngineMihomo,
			input:      `time="2026-10-22T21:47:09.917846991+08:00" level=warning msg="deprecated rule set format"` + "\n",
			wantLevel:  "WARN",
			wantModule: "MIHOMO",
			wantMsgSub: "deprecated rule set format",
		},
		{
			engine:     schema.EngineMihomo,
			input:      `time="2026-10-24T10:09:26Z" level=warning msg="Mihomo shutting down"` + "\n",
			wantLevel:  "INFO",
			wantModule: "MIHOMO",
			wantMsgSub: "Mihomo shutting down",
		},
	}

	for _, tc := range tests {
		captured = nil
		mgr.streamLogPipe(tc.engine, "stdout", strings.NewReader(tc.input))
		if tc.shouldDrop {
			if len(captured) != 0 {
				t.Fatalf("expected log to be dropped for input %q, but got %d logs", tc.input, len(captured))
			}
			continue
		}
		if len(captured) != 1 {
			t.Fatalf("expected 1 log captured for input %q, got %d", tc.input, len(captured))
		}
		got := captured[0]
		if got.Level != tc.wantLevel {
			t.Errorf("input %q: got Level %s, want %s", tc.input, got.Level, tc.wantLevel)
		}
		if got.Module != tc.wantModule {
			t.Errorf("input %q: got Module %s, want %s", tc.input, got.Module, tc.wantModule)
		}
		if !strings.Contains(got.Message, tc.wantMsgSub) {
			t.Errorf("input %q: got Message %q, expected to contain %q", tc.input, got.Message, tc.wantMsgSub)
		}
	}
}

func TestWaitForPortsReleaseFast(t *testing.T) {
	mgr := &Manager{}
	// Empty or zero ports should return true immediately
	ports := []int{0, -1}
	if !mgr.waitForPortsRelease(ports, 50*time.Millisecond) {
		t.Fatalf("expected true for empty ports")
	}
}

func TestSwitchingGracePeriod(t *testing.T) {
	mgr := &Manager{}
	if mgr.IsSwitchingInGracePeriod() {
		t.Error("expected false initially")
	}

	// Set deadline 200ms in the future
	mgr.switchingGraceDeadline.Store(time.Now().Add(200 * time.Millisecond).UnixNano())
	if !mgr.IsSwitchingInGracePeriod() {
		t.Error("expected true within grace period")
	}

	// Wait for grace period to expire
	time.Sleep(250 * time.Millisecond)
	if mgr.IsSwitchingInGracePeriod() {
		t.Error("expected false after grace period expiration")
	}
}

func TestCheckTunDevice_MissingAndPermissionErrors(t *testing.T) {
	ok, msg := probeTunDevicePath("/nonexistent/dev/net/tun-cubex-test")
	if ok {
		t.Fatalf("expected missing tun device check to fail")
	}
	if !strings.Contains(msg, "--device /dev/net/tun") || !strings.Contains(msg, "tun.ko") {
		t.Fatalf("expected actionable guidance in tun error, got: %s", msg)
	}

	permMsg := classifyTunOpenError("/dev/net/tun", errString("operation not permitted"))
	if !strings.Contains(permMsg, "NET_ADMIN") || !strings.Contains(permMsg, "--device /dev/net/tun") {
		t.Fatalf("expected NET_ADMIN guidance for permission error, got: %s", permMsg)
	}

	nodevMsg := classifyTunOpenError("/dev/net/tun", errString("no such device"))
	if !strings.Contains(nodevMsg, "insmod /lib/modules/tun.ko") {
		t.Fatalf("expected insmod guidance for ENODEV error, got: %s", nodevMsg)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestSwitchEngine_BlockedWhenTunUnavailable(t *testing.T) {
	origProbe := tunProbeFunc
	defer func() { tunProbeFunc = origProbe }()

	tunProbeFunc = func() (bool, string) {
		return false, "缺少 TUN 虚拟网卡设备 (/dev/net/tun 不存在)"
	}

	tmpDir := t.TempDir()
	mgr := NewManager(tmpDir, schema.NewDefaultIR())
	res, err := mgr.SwitchEngine(schema.EngineSingbox)
	if err == nil || res == nil || res.Success {
		t.Fatalf("expected SwitchEngine to block when /dev/net/tun is unavailable, got res=%+v err=%v", res, err)
	}
	if !strings.Contains(res.ErrorMessage, "/dev/net/tun") {
		t.Fatalf("expected ErrorMessage to contain /dev/net/tun, got %q", res.ErrorMessage)
	}
	st := mgr.GetEngineFaultStatus()
	if st.TunReady {
		t.Fatalf("expected TunReady=false, got true")
	}
	if !strings.Contains(st.LastCoreError, "/dev/net/tun") {
		t.Fatalf("expected LastCoreError to preserve tun failure, got %q", st.LastCoreError)
	}
}

func TestDualEngineFailoverCircuitBreaker_BothUnavailable(t *testing.T) {
	mgr := &Manager{}
	var calls []schema.EngineType
	mgr.switchHook = func(target schema.EngineType) (*SwitchResult, error) {
		calls = append(calls, target)
		if target == schema.EngineSingbox {
			return &SwitchResult{Success: false}, errString("sing-box exit status 1: no /dev/net/tun")
		}
		return &SwitchResult{Success: false}, errString("mihomo dry-run failed: This program can only be run on AMD64 processors with v3 microarchitecture support.")
	}

	// Simulate singbox active failure count == 1 -> tries quick restart singbox, then standby mihomo -> both fail -> MUST TRIP IMMEDIATELY
	mgr.runSupervisorFailover(schema.EngineSingbox, schema.EngineMihomo, 1)
	if len(calls) != 2 {
		t.Fatalf("expected exactly 2 switch attempts (singbox then mihomo), got %d (%v)", len(calls), calls)
	}
	if !mgr.IsCircuitBroken() {
		t.Fatalf("expected circuit breaker to trip when both active and standby cores fail")
	}

	st := mgr.GetEngineFaultStatus()
	if !strings.Contains(st.CircuitBrokenReason, "v3 microarchitecture") || !strings.Contains(st.CircuitBrokenReason, "/dev/net/tun") {
		t.Fatalf("expected CircuitBrokenReason to expose both core failures clearly, got: %s", st.CircuitBrokenReason)
	}

	// Further supervisor invocations while tripped MUST NOT invoke switchHook (no infinite loop!)
	mgr.runSupervisorFailover(schema.EngineSingbox, schema.EngineMihomo, 2)
	mgr.runSupervisorFailover(schema.EngineSingbox, schema.EngineMihomo, 3)
	if len(calls) != 2 {
		t.Fatalf("expected zero additional switch attempts once circuit broken, got total %d", len(calls))
	}

	// Resetting circuit breaker clears broken state
	mgr.ResetCircuitBreaker()
	if mgr.IsCircuitBroken() {
		t.Fatalf("expected ResetCircuitBreaker to clear circuitBroken")
	}
}

func TestDualEngineFailoverCircuitBreaker_RapidThrashingLimit(t *testing.T) {
	mgr := &Manager{
		failoverWindow:      60 * time.Second,
		failoverMaxFailures: 4,
	}
	var calls int
	mgr.switchHook = func(target schema.EngineType) (*SwitchResult, error) {
		calls++
		// Simulate core starts briefly (returns nil) but keeps crashing immediately afterward
		return &SwitchResult{Success: true, ElapsedMs: 10}, nil
	}

	for i := 1; i <= 6; i++ {
		mgr.runSupervisorFailover(schema.EngineSingbox, schema.EngineMihomo, i)
	}
	if !mgr.IsCircuitBroken() {
		t.Fatalf("expected rapid thrashing (4 crashes within 60s) to trip circuit breaker")
	}
	if calls != 4 {
		t.Fatalf("expected circuit breaker to stop loop at exactly 4 failover attempts, got %d", calls)
	}
}

func TestStreamLogPipe_CapturesV3StderrError(t *testing.T) {
	mgr := &Manager{}
	v3Msg := "This program can only be run on AMD64 processors with v3 microarchitecture support."
	mgr.streamLogPipe(schema.EngineMihomo, "stderr", strings.NewReader(v3Msg+"\n"))

	st := mgr.GetEngineFaultStatus()
	if st.LastCoreError != v3Msg {
		t.Fatalf("expected LastCoreError=%q, got %q", v3Msg, st.LastCoreError)
	}
}

func TestNewManager_EmptyProxiesPreservedAndCorruptBackedUp(t *testing.T) {
	// 1. Empty proxies with custom rule/port must NOT be discarded by default IR
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		t.Fatal(err)
	}
	customJSON := `{"meta":{"active_engine":"sing-box","proxy_mode":"global"},"network":{"mixed_port":17890,"dns_port":53,"clash_api_port":9090},"proxies":[],"rules":[{"type":"DOMAIN-SUFFIX","payload":"example.com","target":"DIRECT"}]}`
	irPath := filepath.Join(dataDir, "config.ir.json")
	if err := os.WriteFile(irPath, []byte(customJSON), 0600); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(tmpDir, schema.NewDefaultIR())
	defer mgr.Stop()
	got := mgr.GetIR()
	if got.Network.MixedPort != 17890 || got.Meta.ProxyMode != schema.ModeGlobal || got.Meta.ActiveEngine != schema.EngineSingbox {
		t.Fatalf("expected empty-proxy custom config preserved (including sing-box alias -> singbox), got mixed_port=%d mode=%s engine=%s", got.Network.MixedPort, got.Meta.ProxyMode, got.Meta.ActiveEngine)
	}

	// 2. Corrupt config.ir.json must be backed up as .corrupt.*
	corruptDir := t.TempDir()
	cDataDir := filepath.Join(corruptDir, "data")
	if err := os.MkdirAll(cDataDir, 0700); err != nil {
		t.Fatal(err)
	}
	cIrPath := filepath.Join(cDataDir, "config.ir.json")
	if err := os.WriteFile(cIrPath, []byte("{corrupt json"), 0600); err != nil {
		t.Fatal(err)
	}
	mgr2 := NewManager(corruptDir, schema.NewDefaultIR())
	defer mgr2.Stop()
	matches, _ := filepath.Glob(cIrPath + ".corrupt.*")
	if len(matches) == 0 {
		t.Fatalf("expected corrupt config.ir.json to be backed up with .corrupt.* suffix")
	}
}

func TestPatrolCircuitBreaker_SingleNodeDoesNotSwitchToEmptyGroup(t *testing.T) {
	var mu sync.Mutex
	var putCalls []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/proxies" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxies": map[string]any{
					"🚀 节点选择": map[string]any{
						"name": "🚀 节点选择",
						"type": "Selector",
						"now":  "自建-新加坡-01",
						"all":  []string{"🇭🇰 香港自动", "🇸🇬 新加坡自动", "🇭🇰 香港故转", "🌐 国外流量", "自建-新加坡-01", "DIRECT"},
					},
					"🇭🇰 香港自动": map[string]any{
						"name": "🇭🇰 香港自动",
						"type": "URLTest",
						"now":  "DIRECT",
						"all":  []string{"DIRECT"},
					},
					"🇸🇬 新加坡自动": map[string]any{
						"name": "🇸🇬 新加坡自动",
						"type": "URLTest",
						"now":  "自建-新加坡-01",
						"all":  []string{"自建-新加坡-01"},
					},
					"🇭🇰 香港故转": map[string]any{
						"name": "🇭🇰 香港故转",
						"type": "Fallback",
						"now":  "DIRECT",
						"all":  []string{"DIRECT"},
					},
					"🌐 国外流量": map[string]any{
						"name": "🌐 国外流量",
						"type": "Selector",
						"now":  "🇭🇰 香港自动",
						"all":  []string{"🇭🇰 香港自动", "DIRECT"},
					},
					"自建-新加坡-01": map[string]any{
						"name":    "自建-新加坡-01",
						"type":    "VLESS",
						"history": []map[string]any{{"delay": 0}},
					},
					"DIRECT": map[string]any{
						"name": "DIRECT",
						"type": "Direct",
					},
				},
			})
			return
		}
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/proxies/") {
			mu.Lock()
			putCalls = append(putCalls, r.URL.Path)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	ir := schema.NewDefaultIR()
	ir.Groups = []schema.StrategyGroup{
		{Name: "🚀 节点选择", Type: "select", Now: "自建-新加坡-01", Proxies: []string{"🇭🇰 香港自动", "自建-新加坡-01", "DIRECT"}},
	}
	mgr := &Manager{
		ir:         ir,
		workDir:    t.TempDir(),
		clashAPI:   srv.URL,
		httpClient: srv.Client(),
	}
	var logs []string
	mgr.SetLogCallback(func(level, module, msg string) {
		logs = append(logs, msg)
	})

	healed := mgr.PatrolCircuitBreaker()
	if healed != 0 {
		t.Fatalf("expected healed=0 when only 1 global physical node exists, got %d", healed)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(putCalls) != 0 {
		t.Fatalf("expected no PUT /proxies switch calls in single-node scenario, got %v", putCalls)
	}
	if mgr.ir.Groups[0].Now != "自建-新加坡-01" {
		t.Fatalf("expected group Now to remain '自建-新加坡-01', got %q", mgr.ir.Groups[0].Now)
	}
	if len(logs) == 0 || !strings.Contains(logs[0], "原地保留") {
		t.Fatalf("expected hold-in-place log message, got %v", logs)
	}
}

func TestPatrolCircuitBreaker_MultiNodeSwitchesToNonEmptyAutoGroup(t *testing.T) {
	var mu sync.Mutex
	var switchedTo string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/proxies" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxies": map[string]any{
					"🚀 节点选择": map[string]any{
						"name": "🚀 节点选择",
						"type": "Selector",
						"now":  "美国-01",
						"all":  []string{"🇭🇰 香港自动", "🇯🇵 日本自动", "🇺🇸 美国自动", "美国-01", "日本-01", "DIRECT"},
					},
					"🇭🇰 香港自动": map[string]any{
						"name": "🇭🇰 香港自动",
						"type": "URLTest",
						"now":  "DIRECT",
						"all":  []string{"DIRECT"},
					},
					"🇯🇵 日本自动": map[string]any{
						"name": "🇯🇵 日本自动",
						"type": "URLTest",
						"now":  "日本-01",
						"all":  []string{"日本-01"},
					},
					"🇺🇸 美国自动": map[string]any{
						"name": "🇺🇸 美国自动",
						"type": "URLTest",
						"now":  "美国-01",
						"all":  []string{"美国-01"},
					},
					"美国-01": map[string]any{
						"name":    "美国-01",
						"type":    "VLESS",
						"history": []map[string]any{{"delay": 0}},
					},
					"日本-01": map[string]any{
						"name":    "日本-01",
						"type":    "VLESS",
						"history": []map[string]any{{"delay": 45}},
					},
					"DIRECT": map[string]any{
						"name": "DIRECT",
						"type": "Direct",
					},
				},
			})
			return
		}
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/proxies/") {
			var payload struct {
				Name string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			mu.Lock()
			switchedTo = payload.Name
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	ir := schema.NewDefaultIR()
	ir.Groups = []schema.StrategyGroup{
		{Name: "🚀 节点选择", Type: "select", Now: "美国-01", Proxies: []string{"🇭🇰 香港自动", "🇯🇵 日本自动", "🇺🇸 美国自动", "美国-01", "日本-01", "DIRECT"}},
	}
	mgr := &Manager{
		ir:         ir,
		workDir:    t.TempDir(),
		clashAPI:   srv.URL,
		httpClient: srv.Client(),
	}

	healed := mgr.PatrolCircuitBreaker()
	if healed != 1 {
		t.Fatalf("expected healed=1 when a non-empty auto group exists, got %d", healed)
	}
	mu.Lock()
	defer mu.Unlock()
	if switchedTo != "🇯🇵 日本自动" {
		t.Fatalf("expected fallback to non-empty '🇯🇵 日本自动' (skipping empty '🇭🇰 香港自动'), got %q", switchedTo)
	}
	if mgr.ir.Groups[0].Now != "🇯🇵 日本自动" {
		t.Fatalf("expected persisted group Now='🇯🇵 日本自动', got %q", mgr.ir.Groups[0].Now)
	}
}

func TestPatrolCircuitBreaker_SkipsNestedPolicyGroupAndGlobalInRuleMode(t *testing.T) {
	var mu sync.Mutex
	var switchedGroups []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/proxies":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxies": map[string]any{
					"GLOBAL": map[string]any{
						"name":    "GLOBAL",
						"type":    "Selector",
						"now":     "🌐 国外流量",
						"all":     []string{"🌐 国外流量", "DIRECT", "🇯🇵 日本自动"},
						"history": []map[string]any{{"delay": 0}},
					},
					"🎬 国际媒体": map[string]any{
						"name":    "🎬 国际媒体",
						"type":    "Selector",
						"now":     "🌐 国外流量",
						"all":     []string{"🌐 国外流量", "🇯🇵 日本自动"},
						"history": []map[string]any{{"delay": 0}},
					},
					"🌐 国外流量": map[string]any{
						"name":    "🌐 国外流量",
						"type":    "Selector",
						"now":     "美国-01",
						"all":     []string{"美国-01", "🇯🇵 日本自动"},
						"history": []map[string]any{{"delay": 0}},
					},
					"🇯🇵 日本自动": map[string]any{
						"name": "🇯🇵 日本自动",
						"type": "URLTest",
						"now":  "日本-01",
						"all":  []string{"日本-01"},
					},
					"美国-01": map[string]any{
						"name":    "美国-01",
						"type":    "Shadowsocks",
						"history": []map[string]any{{"delay": 0}},
					},
					"日本-01": map[string]any{
						"name":    "日本-01",
						"type":    "Shadowsocks",
						"history": []map[string]any{{"delay": 85}},
					},
				},
			})
			return
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/proxies/"):
			mu.Lock()
			switchedGroups = append(switchedGroups, strings.TrimPrefix(r.URL.Path, "/proxies/"))
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	ir := schema.NewDefaultIR()
	ir.Meta.ProxyMode = schema.ModeRule
	ir.Groups = []schema.StrategyGroup{
		{Name: "GLOBAL", Type: "select", Now: "🌐 国外流量", Proxies: []string{"🌐 国外流量", "DIRECT", "🇯🇵 日本自动"}},
		{Name: "🎬 国际媒体", Type: "select", Now: "🌐 国外流量", Proxies: []string{"🌐 国外流量", "🇯🇵 日本自动"}},
		{Name: "🌐 国外流量", Type: "select", Now: "美国-01", Proxies: []string{"美国-01", "🇯🇵 日本自动"}},
	}
	var logged []string
	mgr := &Manager{
		ir:         ir,
		workDir:    t.TempDir(),
		clashAPI:   srv.URL,
		httpClient: srv.Client(),
	}
	mgr.SetLogCallback(func(level, module, msg string) {
		logged = append(logged, msg)
	})

	healed := mgr.PatrolCircuitBreaker()
	if healed != 1 {
		t.Fatalf("expected only 1 real physical-node group healed (skipping GLOBAL and nested Selector), got %d", healed)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(switchedGroups) != 1 || !strings.Contains(switchedGroups[0], "国外流量") {
		t.Fatalf("expected only 🌐 国外流量 switched, got %+v", switchedGroups)
	}
	for _, msg := range logged {
		if strings.Contains(msg, "🛡️") {
			t.Fatalf("circuit breaker log should not contain shield emoji: %q", msg)
		}
	}
}

func TestWaitForPortsRelease_WaitsAndDetectsFree(t *testing.T) {
	mgr := &Manager{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port

	go func() {
		time.Sleep(60 * time.Millisecond)
		_ = ln.Close()
	}()

	if !mgr.waitForPortsRelease([]int{port}, 600*time.Millisecond) {
		t.Fatalf("expected waitForPortsRelease to succeed after listener closed")
	}
}

func TestTriggerAllCoresDown_ClearsStateAndInvokesCallback(t *testing.T) {
	mgr := &Manager{
		activeEngine: schema.EngineSingbox,
	}
	var gotReason string
	mgr.SetFaultCallbacks(func(reason string) {
		gotReason = reason
	}, nil)

	mgr.triggerAllCoresDown("both cores failed")
	if mgr.GetActiveEngine() != "" {
		t.Fatalf("expected activeEngine cleared, got %q", mgr.GetActiveEngine())
	}
	if gotReason != "both cores failed" {
		t.Fatalf("expected callback reason 'both cores failed', got %q", gotReason)
	}
}

func setupFakeCoreBinaries(t *testing.T, workDir string) {
	t.Helper()
	exePath, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable failed: %v", err)
	}
	src, err := os.Open(exePath)
	if err != nil {
		t.Fatalf("open executable failed: %v", err)
	}
	defer src.Close()

	binDir := filepath.Join(workDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	for _, name := range []string{"mihomo" + ext, "sing-box" + ext} {
		dstPath := filepath.Join(binDir, name)
		if _, err := src.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(dst, src); err != nil {
			dst.Close()
			t.Fatal(err)
		}
		dst.Close()
	}
}

func reserveFreeTCPAddr(t *testing.T) (addr string, port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port failed: %v", err)
	}
	tcpAddr := ln.Addr().(*net.TCPAddr)
	_ = ln.Close()
	return tcpAddr.String(), tcpAddr.Port
}

func TestSwitchEngine_ProbeFailRollbackRestoresWithoutDeadlock(t *testing.T) {
	origProbe := tunProbeFunc
	defer func() { tunProbeFunc = origProbe }()
	tunProbeFunc = func() (bool, string) { return true, "mock tun ok" }

	workDir := t.TempDir()
	setupFakeCoreBinaries(t, workDir)
	clashAddr, clashPort := reserveFreeTCPAddr(t)

	t.Setenv("CUBEX_ENGINE_TEST_HELPER", "1")
	t.Setenv("CUBEX_FAKE_MODE", "rollback-deadlock")
	t.Setenv("CUBEX_FAKE_CLASH_ADDR", clashAddr)

	ir := schema.NewDefaultIR()
	ir.Meta.ActiveEngine = schema.EngineMihomo
	ir.Network.ClashAPIPort = clashPort
	ir.Network.MixedPort = 0
	ir.Network.TProxyPort = 0
	ir.Network.RedirPort = 0
	ir.Network.DNSPort = 0
	ir.Groups = []schema.StrategyGroup{
		{Name: "Proxy", Type: "select", Now: "DIRECT", Proxies: []string{"DIRECT"}},
	}

	mgr := &Manager{
		ir:                ir,
		workDir:           workDir,
		activeEngine:      schema.EngineMihomo,
		clashAPI:          "http://" + clashAddr,
		httpClient:        &http.Client{Timeout: time.Second},
		statusCh:          make(chan schema.EngineType, 4),
		precompiledConfig: make(map[schema.EngineType][]byte),
		stopCh:            make(chan struct{}),
	}
	defer mgr.Stop()

	done := make(chan error, 1)
	go func() {
		_, err := mgr.SwitchEngine(schema.EngineSingbox)
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("expected SwitchEngine(sing-box) to fail and rollback")
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("SwitchEngine deadlocked during rollback RestoreClashState")
	}

	if mgr.GetActiveEngine() != schema.EngineMihomo {
		t.Fatalf("expected rollback to restore activeEngine=%s, got %s", schema.EngineMihomo, mgr.GetActiveEngine())
	}
	if !mgr.IsCoreReady() {
		t.Fatalf("expected IsCoreReady() == true after successful rollback (GO-08)")
	}
}

func TestDualEngineFailoverCircuitBreaker_RealSwitchEngineSemantics(t *testing.T) {
	origProbe := tunProbeFunc
	defer func() { tunProbeFunc = origProbe }()
	tunProbeFunc = func() (bool, string) { return true, "mock tun ok" }

	workDir := t.TempDir()
	setupFakeCoreBinaries(t, workDir)
	clashAddr, clashPort := reserveFreeTCPAddr(t)

	t.Setenv("CUBEX_ENGINE_TEST_HELPER", "1")
	t.Setenv("CUBEX_FAKE_MODE", "circuit-breaker-4")
	t.Setenv("CUBEX_FAKE_CLASH_ADDR", clashAddr)

	ir := schema.NewDefaultIR()
	ir.Meta.ActiveEngine = schema.EngineSingbox
	ir.Network.ClashAPIPort = clashPort
	ir.Network.MixedPort = 0
	ir.Network.TProxyPort = 0
	ir.Network.RedirPort = 0
	ir.Network.DNSPort = 0

	mgr := &Manager{
		ir:                  ir,
		workDir:             workDir,
		activeEngine:        schema.EngineSingbox,
		clashAPI:            "http://" + clashAddr,
		httpClient:          &http.Client{Timeout: time.Second},
		statusCh:            make(chan schema.EngineType, 8),
		precompiledConfig:   make(map[schema.EngineType][]byte),
		stopCh:              make(chan struct{}),
		failoverWindow:      60 * time.Second,
		failoverMaxFailures: 4,
	}
	defer mgr.Stop()

	for i := 1; i <= 4; i++ {
		mgr.runSupervisorFailover(schema.EngineSingbox, schema.EngineMihomo, i)
	}
	if !mgr.IsCircuitBroken() {
		t.Fatalf("expected 4 real SwitchEngine crash recoveries within 60s to trip circuit breaker")
	}
}

func TestWaitEngineProcess_DoesNotHangOnInheritedPipes(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	t.Setenv("CUBEX_ENGINE_TEST_HELPER", "1")
	t.Setenv("CUBEX_FAKE_MODE", "spawn-pipe-holder")
	t.Setenv("CUBEX_CHILD_PID_FILE", pidFile)
	t.Cleanup(func() {
		if raw, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && pid > 0 {
				if p, err := os.FindProcess(pid); err == nil {
					_ = p.Kill()
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	})

	mgr := &Manager{}
	cmd := exec.Command(os.Args[0])
	cmd.Env = os.Environ()
	pipeWG, err := mgr.startEngineProcess(schema.EngineSingbox, cmd)
	if err != nil {
		t.Fatalf("startEngineProcess failed: %v", err)
	}

	done := make(chan struct{})
	start := time.Now()
	go mgr.waitEngineProcess(schema.EngineSingbox, cmd, pipeWG, done)

	select {
	case <-done:
		if time.Since(start) > 3*time.Second {
			t.Fatalf("waitEngineProcess took too long (%v) waiting on inherited child pipe", time.Since(start))
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("waitEngineProcess hung waiting on child process stdio pipe")
	}
}

func TestConcurrentSwitchEngineAndReload_SerializedWithoutRaceOrPostStopLeak(t *testing.T) {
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
		statusCh:          make(chan schema.EngineType, 16),
		precompiledConfig: make(map[schema.EngineType][]byte),
		stopCh:            make(chan struct{}),
	}
	defer mgr.Stop()

	if res, err := mgr.SwitchEngine(schema.EngineMihomo); err != nil || !res.Success {
		t.Fatalf("initial boot failed: err=%v res=%+v", err, res)
	}

	// Collide user topbar SwitchEngine calls with background ReloadActiveEngine + UpdateIR + LKG/CircuitBreaker patrols
	var wg sync.WaitGroup
	targets := []schema.EngineType{schema.EngineSingbox, schema.EngineMihomo, schema.EngineSingbox, ""}
	for idx, target := range targets {
		wg.Add(1)
		go func(i int, tgt schema.EngineType) {
			defer wg.Done()
			if i%2 == 0 {
				cloned := mgr.GetIR()
				cloned.Meta.ActiveProfile = "concurrent-" + strconv.Itoa(i)
				mgr.UpdateIR(cloned)
			}
			if tgt == "" {
				_, _ = mgr.ReloadActiveEngine()
			} else {
				_, _ = mgr.SwitchEngine(tgt)
			}
			mgr.saveLastKnownGoodConfig()
			_ = mgr.PatrolCircuitBreaker()
		}(idx, target)
	}
	wg.Wait()

	if !mgr.IsCoreReady() || mgr.GetCurrentProcPID() <= 0 {
		t.Fatalf("expected healthy active core after serialized concurrent switches, ready=%v pid=%d", mgr.IsCoreReady(), mgr.GetCurrentProcPID())
	}
	etcDir := filepath.Join(workDir, "etc")
	if rawJSON, err := os.ReadFile(filepath.Join(etcDir, "config.json")); err == nil {
		var parsed map[string]any
		if uErr := json.Unmarshal(rawJSON, &parsed); uErr != nil {
			t.Fatalf("corrupted etc/config.json after concurrent switches: %v", uErr)
		}
	}

	// Verify unapplied UpdateIR does NOT overwrite lastKnownGoodIR during periodic saveLastKnownGoodConfig
	lkgBefore := mgr.lastKnownGoodIR.Clone()
	unvalidated := mgr.GetIR()
	unvalidated.Meta.ActiveProfile = "unvalidated-pending-reload"
	if err := mgr.UpdateIRWithErr(unvalidated); err != nil {
		t.Fatal(err)
	}
	mgr.saveLastKnownGoodConfig()
	if mgr.lastKnownGoodIR.Meta.ActiveProfile != lkgBefore.Meta.ActiveProfile {
		t.Fatalf("saveLastKnownGoodConfig poisoned LKG with unapplied UpdateIR: got %q, want %q",
			mgr.lastKnownGoodIR.Meta.ActiveProfile, lkgBefore.Meta.ActiveProfile)
	}

	// Verify Stop() blocks any subsequent SwitchEngine from spawning orphan processes
	mgr.Stop()
	if res, err := mgr.SwitchEngine(schema.EngineSingbox); err == nil || (res != nil && res.Success) {
		t.Fatalf("expected SwitchEngine after Stop() to fail cleanly, got res=%+v err=%v", res, err)
	}
	if mgr.GetCurrentProcPID() != 0 {
		t.Fatalf("expected 0 PID after Stop() + rejected SwitchEngine, got %d", mgr.GetCurrentProcPID())
	}
}

func TestWatchdogDecision_SuppressesUpstreamAllDeadAndSwitchesOnDeadCore(t *testing.T) {
	if got := decideWatchdogTimeoutAction(2, true, true); got != "none" {
		t.Fatalf("failCount=2 should do nothing, got %q", got)
	}
	if got := decideWatchdogTimeoutAction(3, true, true); got != "upstream_stall" {
		t.Fatalf("failCount=3 with coreAlive & domesticOK should notify upstream_stall, got %q", got)
	}
	if got := decideWatchdogTimeoutAction(6, true, true); got != "suppress_switch" {
		t.Fatalf("failCount=6 with coreAlive & domesticOK must suppress engine ping-pong, got %q", got)
	}
	if got := decideWatchdogTimeoutAction(3, true, false); got != "wan_down_hold" {
		t.Fatalf("failCount=3 with coreAlive & !domesticOK must hold on WAN down, got %q", got)
	}
	if got := decideWatchdogTimeoutAction(6, true, false); got != "wan_down_hold" {
		t.Fatalf("failCount=6 with coreAlive & !domesticOK must hold on WAN down (never switch), got %q", got)
	}
	if got := decideWatchdogTimeoutAction(3, false, true); got != "switch_engine" {
		t.Fatalf("coreAlive=false must switch engine immediately at failCount=3, got %q", got)
	}
	if got := decideWatchdogTimeoutAction(6, false, false); got != "switch_engine" {
		t.Fatalf("coreAlive=false must switch engine immediately at failCount=6, got %q", got)
	}
}

func TestShouldSkipWatchdogProbe_Modes(t *testing.T) {
	now := int64(1798760000)

	irRule := schema.NewDefaultIR()
	irRule.Meta.ProxyMode = schema.ModeRule
	if shouldSkipWatchdogProbe(irRule, now) {
		t.Fatal("normal rule mode should not skip watchdog")
	}

	irDirect := schema.NewDefaultIR()
	irDirect.Meta.ProxyMode = schema.ModeDirect
	if !shouldSkipWatchdogProbe(irDirect, now) {
		t.Fatal("direct mode must skip watchdog")
	}

	irTimed := schema.NewDefaultIR()
	irTimed.Meta.ProxyMode = schema.ModeRule
	irTimed.Meta.DirectUntilUnix = now + 300
	if !shouldSkipWatchdogProbe(irTimed, now) {
		t.Fatal("active timed temporary direct must skip watchdog")
	}

	irWL0 := schema.NewDefaultIR()
	irWL0.FamilyScenes = &schema.FamilyScenesConfig{NewDevicesDefaultDirect: true}
	if !shouldSkipWatchdogProbe(irWL0, now) {
		t.Fatal("0-device whitelist must skip watchdog")
	}

	irWL1 := schema.NewDefaultIR()
	irWL1.FamilyScenes = &schema.FamilyScenesConfig{NewDevicesDefaultDirect: true}
	irWL1.DevicePolicies = []schema.DevicePolicy{{IP: "198.51.100.10", Mode: "proxy"}}
	if shouldSkipWatchdogProbe(irWL1, now) {
		t.Fatal("whitelist with active proxy device should not skip watchdog")
	}
}



