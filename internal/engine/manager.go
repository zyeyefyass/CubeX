package engine

import (
	"bufio"

	"context"

	"crypto/sha256"

	"encoding/json"

	"fmt"

	"io"

	"log"

	"net"

	"net/http"

	"net/url"

	"regexp"

	"os"

	"os/exec"

	"path/filepath"

	"runtime"
	"runtime/debug"

	"strconv"

	"strings"

	"sync"

	"sync/atomic"

	"syscall"

	"time"

	"github.com/zyeyefyass/CubeX/internal/clashapi"
	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/netutil"
	"github.com/zyeyefyass/CubeX/internal/perf"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

var (
	ansiStripRegex  = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]|\x1b\].*?\x07`)
	conntrackExecMu sync.Mutex

	corePipeMu       sync.Mutex
	corePipeDedupMap = make(map[string]*corePipeThrottleEntry)
)

type corePipeThrottleEntry struct {
	lastEmit   time.Time
	suppressed int
}

const (
	corePipeThrottleWindow = 30 * time.Second
	corePipeThrottleMaxCap = 128
)

var pipeDigitsRegex = regexp.MustCompile(`\d+`)

// ClassifyEngineLogLine 对双核 stdout/stderr 日志做分级与降噪分类（导出供单测验证）：
// 1. 后台 urltest 周期探测淘汰单个失效节点属于常规探活噪音，统一降级为 WARN（不染红 ERROR）；
// 2. 内核冷启/热切后 12 秒建网过渡期内偶发的瞬时 DNS/首包超时，降级为 WARN 并附注启动过渡标记。
func ClassifyEngineLogLine(lower string, withinBootWindow bool) (level string, isURLTestNoise bool, isBootTransition bool, drop bool) {
	isURLTestNoise = strings.Contains(lower, "outbound/urltest") &&
		(strings.Contains(lower, "i/o timeout") ||
			strings.Contains(lower, "context deadline exceeded") ||
			strings.Contains(lower, "connection refused") ||
			strings.Contains(lower, "eof") ||
			strings.Contains(lower, "network is unreachable"))
	if isURLTestNoise {
		return "WARN", true, false, false
	}

	if withinBootWindow &&
		(strings.Contains(lower, "dns resolve failed: all dns requests failed") ||
			(strings.Contains(lower, ":53: i/o timeout") && strings.Contains(lower, "read udp"))) {
		return "WARN", false, true, false
	}

	isBenign := strings.Contains(lower, "operation was canceled") ||
		strings.Contains(lower, "context canceled") ||
		strings.Contains(lower, "context deadline exceeded") ||
		strings.Contains(lower, "i/o timeout") ||
		strings.Contains(lower, "use of closed network connection") ||
		strings.Contains(lower, "connection reset by peer") ||
		strings.Contains(lower, "broken pipe") ||
		strings.Contains(lower, "missing fakeip record") ||
		strings.Contains(lower, "endpoint not connected") ||
		strings.Contains(lower, "software caused connection abort") ||
		strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "connection download closed") ||
		strings.Contains(lower, "connection upload closed") ||
		strings.Contains(lower, "network is unreachable") ||
		strings.Contains(lower, "no route to host") ||
		strings.Contains(lower, "default interface changed by monitor") ||
		strings.Contains(lower, "tunsetoffload") ||
		strings.Contains(lower, "enable offload") ||
		strings.Contains(lower, "tls: first record does not look like a tls handshake")

	isLifecycleInfo := strings.Contains(lower, "shutting down") ||
		strings.Contains(lower, "shutdown complete") ||
		strings.Contains(lower, "service stopped") ||
		strings.Contains(lower, "service reload") ||
		strings.Contains(lower, "graceful shutdown")

	isStartupListeningInfo := strings.Contains(lower, "listening at:") ||
		strings.Contains(lower, "listening on ") ||
		strings.Contains(lower, "tun adapter listening") ||
		(strings.Contains(lower, "dns server(") && strings.Contains(lower, "listening")) ||
		strings.Contains(lower, "restful api listening") ||
		strings.Contains(lower, "mixed(http+socks) proxy listening") ||
		strings.Contains(lower, "tproxy server listening") ||
		strings.Contains(lower, "redir server listening")

	isExplicitInfo := strings.Contains(lower, "level=info") || strings.Contains(lower, " info ")

	isDNSDiagRelevant := isDNSDiagRelevantLine(lower)
	isNodeHandshakeFailure := strings.Contains(lower, "hysteria") ||
		strings.Contains(lower, "quic") ||
		strings.Contains(lower, "handshake") ||
		strings.Contains(lower, "x509:") ||
		strings.Contains(lower, "certificate") ||
		strings.Contains(lower, "authenticate") ||
		(strings.Contains(lower, "outbound/") && !strings.Contains(lower, "outbound/urltest"))
	isRealFailure := strings.Contains(lower, "context deadline exceeded") ||
		strings.Contains(lower, "i/o timeout") ||
		strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "servfail") ||
		strings.Contains(lower, "handshake") ||
		strings.Contains(lower, "x509:") ||
		strings.Contains(lower, "authenticate")
	isRaceCanceled := (strings.Contains(lower, "context canceled") ||
		strings.Contains(lower, "operation was canceled")) && !isRealFailure

	if isRaceCanceled {
		return "", false, false, true
	}

	isHealthCheckWarn := strings.Contains(lower, "activate health check") ||
		(strings.Contains(lower, "failed multiple times") && strings.Contains(lower, "health check"))
	isRoutineNodeDialTimeout := (strings.Contains(lower, "[tcp] dial ") || strings.Contains(lower, "[udp] dial ")) &&
		!isDNSDiagRelevant && !isNodeHandshakeFailure &&
		(strings.Contains(lower, "i/o timeout") || strings.Contains(lower, "context deadline exceeded"))

	if isHealthCheckWarn || isRoutineNodeDialTimeout {
		return "WARN", false, false, false
	}
	if isBenign && !isDNSDiagRelevant && !isNodeHandshakeFailure {
		return "", false, false, true
	}
	if isLifecycleInfo || isStartupListeningInfo {
		return "INFO", false, false, false
	}
	if isRealFailure || strings.Contains(lower, "error") || strings.Contains(lower, "fatal") || strings.Contains(lower, "panic") || strings.Contains(lower, "fail") {
		return "ERROR", false, false, false
	}
	if strings.Contains(lower, "warn") || (isDNSDiagRelevant && !isExplicitInfo) {
		return "WARN", false, false, false
	}
	if strings.Contains(lower, "debug") {
		return "DEBUG", false, false, false
	}
	return "INFO", false, false, false
}

// shouldEmitCorePipeLine 对内核 stdout/stderr 透传行按 30 秒时间窗去重合并，防止异常死循环刷爆宿主日志。
func shouldEmitCorePipeLine(pipeType, cleanLine string) (emit bool, suppressed int) {
	sig := pipeType + "|" + pipeDigitsRegex.ReplaceAllString(strings.TrimSpace(cleanLine), "#")
	if len(sig) > 160 {
		sig = sig[:160]
	}
	now := time.Now()
	corePipeMu.Lock()
	defer corePipeMu.Unlock()

	if entry, ok := corePipeDedupMap[sig]; ok {
		if now.Sub(entry.lastEmit) < corePipeThrottleWindow {
			entry.suppressed++
			return false, 0
		}
		sup := entry.suppressed
		entry.lastEmit = now
		entry.suppressed = 0
		return true, sup
	}

	if len(corePipeDedupMap) >= corePipeThrottleMaxCap {
		for k, e := range corePipeDedupMap {
			if now.Sub(e.lastEmit) >= corePipeThrottleWindow || len(corePipeDedupMap) >= corePipeThrottleMaxCap {
				delete(corePipeDedupMap, k)
				if len(corePipeDedupMap) < corePipeThrottleMaxCap {
					break
				}
			}
		}
	}
	corePipeDedupMap[sig] = &corePipeThrottleEntry{lastEmit: now}
	return true, 0
}

// ExtractDryRunErrorLine 从 mihomo -t / sing-box check 的失败输出中提取最核心 1 行可诊断报错并做基础脱敏。
func ExtractDryRunErrorLine(raw string) string {
	raw = ansiStripRegex.ReplaceAllString(raw, "")
	raw = scrubDiagLogLine(raw)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var fallback string
	for _, line := range strings.Split(raw, "\n") {
		l := strings.TrimSpace(line)
		if l == "" {
			continue
		}
		if fallback == "" {
			fallback = l
		}
		lower := strings.ToLower(l)
		if strings.Contains(lower, "fatal") ||
			strings.Contains(lower, "not found") ||
			strings.Contains(lower, "error") ||
			strings.Contains(lower, "invalid") ||
			strings.Contains(lower, "failed") ||
			strings.Contains(lower, "parse") {
			if len(l) > 220 {
				l = l[:220] + "..."
			}
			return l
		}
	}
	if len(fallback) > 220 {
		fallback = fallback[:220] + "..."
	}
	return fallback
}

// CoreLifecycleState defines the standardized state machine for dual-engine lifecycle management.
type CoreLifecycleState string

const (
	LifecycleStopped     CoreLifecycleState = "stopped"
	LifecycleRendering   CoreLifecycleState = "rendering"
	LifecycleValidating  CoreLifecycleState = "validating"
	LifecycleStarting    CoreLifecycleState = "starting"
	LifecycleRunning     CoreLifecycleState = "running"
	LifecycleSwitching   CoreLifecycleState = "switching"
	LifecycleRollingBack CoreLifecycleState = "rolling_back"
	LifecycleStopping    CoreLifecycleState = "stopping"
	LifecycleDegraded    CoreLifecycleState = "degraded"
)

// LifecycleSnapshot exposes an atomic point-in-time snapshot of the core lifecycle state machine.
type LifecycleSnapshot struct {
	State         CoreLifecycleState   `json:"state"`
	Detail        string               `json:"detail,omitempty"`
	UpdatedAt     string               `json:"updated_at,omitempty"`
	TransitionSeq uint64               `json:"transition_seq"`
	RecentStates  []CoreLifecycleState `json:"recent_states,omitempty"`
}

// SwitchResult contains statistics about the kernel switch.

type SwitchResult struct {
	FromEngine     schema.EngineType  `json:"from_engine"`
	ToEngine       schema.EngineType  `json:"to_engine"`
	ElapsedMs      int64              `json:"elapsed_ms"`
	TotalCostMs    int64              `json:"total_cost_ms"`
	StopCostMs     int64              `json:"stop_cost_ms"`
	StartupCostMs  int64              `json:"startup_cost_ms"`
	ActiveRules    int                `json:"active_rules"`
	RestoredGroups int                `json:"restored_groups"`
	Success        bool               `json:"success"`
	RolledBack     bool               `json:"rolled_back,omitempty"`
	LifecycleState CoreLifecycleState `json:"lifecycle_state,omitempty"`
	ErrorMessage   string             `json:"error_message,omitempty"`
	Timestamp      time.Time          `json:"timestamp"`
}

// Manager controls the dual-engine lifecycle, hot-swap state machine, and status.

// LogFunc is the callback signature for streaming real-time core and engine events to the ring buffer.

type LogFunc func(level, module, msg string)

type Manager struct {
	switchMu sync.Mutex

	mu sync.RWMutex

	cbMu sync.RWMutex

	ir *schema.ConfigIR

	lastKnownGoodIR *schema.ConfigIR

	workDir string

	activeEngine schema.EngineType

	currentProc *os.Process

	procDone chan struct{}

	clashAPI string

	httpClient *http.Client

	lastResult *SwitchResult

	statusCh chan schema.EngineType

	stopping bool

	crashCount int

	logCallback LogFunc

	dryRunCache     sync.Map
	dryRunCacheSize atomic.Int32

	precompiledConfig      map[schema.EngineType][]byte
	precompiledMu          sync.RWMutex
	irVersion              atomic.Uint64
	appliedIRVersion       uint64
	switchSeq              atomic.Uint64
	switching              atomic.Bool
	stoppingFlag           atomic.Bool
	switchingGraceDeadline atomic.Int64
	coreReady              atomic.Bool
	bootedAt               time.Time
	lastCoreStartUnix      atomic.Int64
	stopCh chan struct{}
	stopOnce sync.Once

	faultMu             sync.Mutex
	circuitBroken       bool
	circuitBrokenReason string
	circuitBrokenAt     time.Time
	circuitHoldLogAt    map[string]time.Time
	failoverHistory     []time.Time
	failoverWindow      time.Duration
	failoverMaxFailures int
	lastCoreError       string
	recentStderr        []string
	switchHook          func(schema.EngineType) (*SwitchResult, error)
	onAllCoresDown      func(reason string)
	onUpstreamStall     func(active schema.EngineType, detail string)
	onCrashRecovered    func(from, to schema.EngineType, detail string)
	onCoreLogLine       func(eng schema.EngineType, rawLine string)

	diagLogOnce sync.Once
	diagLogger  *boundedDiagLogger

	lifecycleMu        sync.RWMutex
	lifecycleState     CoreLifecycleState
	lifecycleDetail    string
	lifecycleUpdatedAt time.Time
	lifecycleSeq       uint64
	lifecycleHistory   []CoreLifecycleState

	// v10.0.9 Make-Before-Break 双槽零断流与前置分派状态
	mbbMu          sync.Mutex
	frontDisp      *FrontDispatcher
	activeSlot     string
	activeTunIface string
	draining       *drainingSlotState
	drainGen       atomic.Uint64
}

// NewManager creates a dual-engine manager.

func NewManager(workDir string, initialIR *schema.ConfigIR) *Manager {

	if initialIR == nil {

		initialIR = schema.NewDefaultIR()

	}

	layout := config.ResolveStorageLayout(workDir)
	_ = os.MkdirAll(layout.DataDir, 0700)
	_ = os.MkdirAll(layout.EtcDir, 0700)

	irFile := filepath.Join(layout.DataDir, "config.ir.json")
	goodFile := filepath.Join(layout.DataDir, "config.last-known-good.json")

	var loaded bool
	var bootLKG *schema.ConfigIR

	if data, err := os.ReadFile(irFile); err == nil {

		var savedIR schema.ConfigIR

		if uErr := json.Unmarshal(data, &savedIR); uErr == nil {

			// Clean up any corrupted groups from old files

			cleanGroups := make([]schema.StrategyGroup, 0, len(savedIR.Groups))

			for _, g := range savedIR.Groups {

				if strings.Contains(g.Name, "??") || strings.Contains(g.Name, "\ufffd") || strings.HasSuffix(g.Name, "手动") || g.Policy == "manual" {

					continue

				}

				cleanGroups = append(cleanGroups, g)

			}

			savedIR.Groups = cleanGroups

			initialIR = &savedIR

			loaded = true

		} else {

			log.Printf("⚠️ [Engine] Failed to parse config.ir.json (%v); backing up corrupt file", uErr)

			corruptPath := fmt.Sprintf("%s.corrupt.%d", irFile, time.Now().Unix())

			_ = os.Rename(irFile, corruptPath)

		}

	} else if !os.IsNotExist(err) {

		log.Printf("⚠️ [Engine] Failed to read config.ir.json (%v)", err)

	}

	// Load or fallback to last-known-good snapshot
	if gData, gErr := os.ReadFile(goodFile); gErr == nil {
		var goodIR schema.ConfigIR
		if uErr := json.Unmarshal(gData, &goodIR); uErr == nil {
			goodIR.NormalizeDefaults()
			schema.SyncAllStrategyGroups(&goodIR)
			bootLKG = goodIR.Clone()
			if !loaded {
				initialIR = &goodIR
				log.Printf("🛡️ [Engine] Restored configuration from last-known-good snapshot (%d proxies)", len(goodIR.Proxies))
			}
		} else if !loaded {
			log.Printf("⚠️ [Engine] Failed to parse last-known-good snapshot (%v)", uErr)
		}
	}

	initialIR.NormalizeDefaults()
	schema.SyncAllStrategyGroups(initialIR)
	if bootLKG == nil {
		bootLKG = initialIR.Clone()
	}

	if cleanData, err := json.MarshalIndent(initialIR, "", "  "); err == nil {

		_ = schema.WriteFileAtomicSecure(irFile, cleanData)

	}

	apiAddr := config.ResolveClashAPIBase(initialIR.Network.ClashAPIPort)
	now := time.Now()

	mgr := &Manager{

		ir: initialIR,

		lastKnownGoodIR: bootLKG,

		workDir: workDir,

		activeEngine: initialIR.Meta.ActiveEngine,

		clashAPI: apiAddr,

		httpClient: &http.Client{
			Timeout: 2 * time.Second,
			Transport: &http.Transport{
				MaxIdleConns:        100,
				MaxIdleConnsPerHost: 100,
				IdleConnTimeout:     60 * time.Second,
				DisableKeepAlives:   false,
			},
		},

		statusCh:           make(chan schema.EngineType, 10),
		precompiledConfig:  make(map[schema.EngineType][]byte),
		bootedAt:           now,
		stopCh:             make(chan struct{}),
		lifecycleState:     LifecycleStopped,
		lifecycleDetail:    "待启动",
		lifecycleUpdatedAt: now,
		lifecycleHistory:   []CoreLifecycleState{LifecycleStopped},
	}

	netutil.SafeGo("WarmStandbyConfigs", mgr.WarmStandbyConfigs)

	mgr.StartSupervisor()

	mgr.StartEndToEndWatchdog()

	return mgr

}

// SetCoreLogObserver registers a lightweight non-blocking observer for raw core stderr/stdout lines
// (used by passive handshake circuit breaker & DNS jitter blackbox aggregation).
func (m *Manager) SetCoreLogObserver(fn func(eng schema.EngineType, rawLine string)) {
	m.faultMu.Lock()
	m.onCoreLogLine = fn
	m.faultMu.Unlock()
}

// IsCoreReady reports whether a core engine process has passed its startup readiness probe.
func (m *Manager) IsCoreReady() bool {
	if m == nil {
		return false
	}
	return m.coreReady.Load()
}

// GetActiveTunInterface returns the currently bound TUN interface name (e.g. "cubex-tun" or "cubex-tun-b").
func (m *Manager) GetActiveTunInterface() string {
	if m == nil {
		return ""
	}
	m.mbbMu.Lock()
	tun := m.activeTunIface
	m.mbbMu.Unlock()
	if tun != "" {
		return tun
	}
	if ir := m.GetIR(); ir != nil && ir.Network.TunInterface != "" {
		return ir.Network.TunInterface
	}
	return ""
}

func (m *Manager) storageLayout() config.StoreLayout {
	if m == nil {
		return config.ResolveStorageLayout("")
	}
	return config.ResolveStorageLayout(m.workDir)
}

func (m *Manager) setLifecycleState(state CoreLifecycleState, detail string) {
	if m == nil {
		return
	}
	now := time.Now()
	m.lifecycleMu.Lock()
	if m.lifecycleState != state {
		m.lifecycleSeq++
		m.lifecycleHistory = append(m.lifecycleHistory, state)
		if len(m.lifecycleHistory) > 24 {
			m.lifecycleHistory = append([]CoreLifecycleState(nil), m.lifecycleHistory[len(m.lifecycleHistory)-24:]...)
		}
	}
	m.lifecycleState = state
	m.lifecycleDetail = strings.TrimSpace(detail)
	m.lifecycleUpdatedAt = now
	m.lifecycleMu.Unlock()
}

// GetLifecycleState returns the current standardized lifecycle state of the dual-engine manager.
func (m *Manager) GetLifecycleState() CoreLifecycleState {
	return m.GetLifecycleSnapshot().State
}

// GetLifecycleSnapshot returns an atomic snapshot of the core lifecycle state machine and recent transition trail.
func (m *Manager) GetLifecycleSnapshot() LifecycleSnapshot {
	if m == nil {
		return LifecycleSnapshot{State: LifecycleStopped}
	}
	m.lifecycleMu.RLock()
	st := m.lifecycleState
	detail := m.lifecycleDetail
	updated := m.lifecycleUpdatedAt
	seq := m.lifecycleSeq
	hist := append([]CoreLifecycleState(nil), m.lifecycleHistory...)
	m.lifecycleMu.RUnlock()

	if st == "" {
		m.faultMu.Lock()
		broken := m.circuitBroken
		m.faultMu.Unlock()
		if broken {
			st = LifecycleDegraded
		} else if m.coreReady.Load() {
			st = LifecycleRunning
		} else {
			st = LifecycleStopped
		}
	}
	snap := LifecycleSnapshot{
		State:         st,
		Detail:        detail,
		TransitionSeq: seq,
		RecentStates:  hist,
	}
	if !updated.IsZero() {
		snap.UpdatedAt = updated.Format(time.RFC3339)
	}
	return snap
}

func collectCorePorts(irs ...*schema.ConfigIR) []int {
	seen := make(map[int]bool, 4)
	var ports []int
	add := func(p int) {
		if p > 0 && p <= 65535 && !seen[p] {
			seen[p] = true
			ports = append(ports, p)
		}
	}
	for _, ir := range irs {
		if ir == nil {
			continue
		}
		add(ir.Network.ClashAPIPort)
		add(ir.Network.MixedPort)
	}
	return ports
}

func validateIRNetworkPorts(ir *schema.ConfigIR) error {
	if ir == nil {
		return nil
	}
	checks := []struct {
		name string
		port int
	}{
		{"clash_api_port", ir.Network.ClashAPIPort},
		{"mixed_port", ir.Network.MixedPort},
		{"dns_port", ir.Network.DNSPort},
		{"redir_port", ir.Network.RedirPort},
		{"tproxy_port", ir.Network.TProxyPort},
	}
	for _, item := range checks {
		if item.port < 0 || item.port > 65535 {
			return fmt.Errorf("invalid %s=%d (must be within 0..65535)", item.name, item.port)
		}
	}
	return nil
}

func resolveExecutablePath(binPath string) string {
	if strings.TrimSpace(binPath) == "" {
		return ""
	}
	if info, err := os.Stat(binPath); err == nil && !info.IsDir() {
		return binPath
	}
	if lookedUp, err := exec.LookPath(binPath); err == nil {
		return lookedUp
	}
	return ""
}

func (m *Manager) persistLastKnownGoodLocked(layout config.StoreLayout, target schema.EngineType, configFileName string, configData []byte) {
	if m.ir != nil {
		cloned := m.ir.Clone()
		cloned.Meta.ActiveEngine = target
		m.lastKnownGoodIR = cloned
		if data, err := json.MarshalIndent(cloned, "", "  "); err == nil {
			_ = os.MkdirAll(layout.DataDir, 0700)
			_ = schema.WriteFileAtomicSecure(filepath.Join(layout.DataDir, "config.last-known-good.json"), data)
		}
	}
	if len(configData) > 0 && configFileName != "" {
		_ = os.MkdirAll(layout.EtcDir, 0700)
		_ = schema.WriteFileAtomicSecure(filepath.Join(layout.EtcDir, configFileName+".bak"), configData)
	}
}

func (m *Manager) resolveLastKnownGoodIRLocked() *schema.ConfigIR {
	if m.lastKnownGoodIR != nil {
		return m.lastKnownGoodIR.Clone()
	}
	layout := m.storageLayout()
	goodFile := filepath.Join(layout.DataDir, "config.last-known-good.json")
	if gData, err := os.ReadFile(goodFile); err == nil && len(gData) > 0 {
		var goodIR schema.ConfigIR
		if uErr := json.Unmarshal(gData, &goodIR); uErr == nil {
			goodIR.NormalizeDefaults()
			schema.SyncAllStrategyGroups(&goodIR)
			m.lastKnownGoodIR = goodIR.Clone()
			return goodIR.Clone()
		}
	}
	return nil
}

func (m *Manager) restoreIRFromLKGLocked(layout config.StoreLayout, activeEng schema.EngineType, snapshot map[string]string) {
	if lkg := m.resolveLastKnownGoodIRLocked(); lkg != nil {
		lkg.Meta.ActiveEngine = activeEng
		for i := range lkg.Groups {
			if nowNode, ok := snapshot[lkg.Groups[i].Name]; ok && nowNode != "" {
				lkg.Groups[i].Now = nowNode
			}
		}
		m.ir = lkg
		if lkg.Network.ClashAPIPort > 0 {
			m.clashAPI = config.ResolveClashAPIBase(lkg.Network.ClashAPIPort)
		}
	} else if m.ir != nil {
		m.ir.Meta.ActiveEngine = activeEng
	}
	newVer := m.irVersion.Add(1)
	m.appliedIRVersion = newVer
	m.precompiledMu.Lock()
	m.precompiledConfig = make(map[schema.EngineType][]byte)
	m.precompiledMu.Unlock()
	if m.ir != nil {
		_ = os.MkdirAll(layout.DataDir, 0700)
		if data, mErr := marshalIRForDisk(m.ir); mErr == nil {
			_ = schema.WriteFileAtomicSecure(filepath.Join(layout.DataDir, "config.ir.json"), data)
		}
	}
}

// SetCoreReady sets the core readiness state explicitly (useful for testing and coordinated boot).
func (m *Manager) SetCoreReady(ready bool) {
	if m == nil {
		return
	}
	m.coreReady.Store(ready)
}

// SetFaultCallbacks 注册双核全挂逃生回调与上游节点假死回调。
func (m *Manager) SetFaultCallbacks(onAllCoresDown func(reason string), onUpstreamStall func(active schema.EngineType, detail string)) {
	m.cbMu.Lock()
	m.onAllCoresDown = onAllCoresDown
	m.onUpstreamStall = onUpstreamStall
	m.cbMu.Unlock()
}

// SetCrashRecoveredCallback registers a non-blocking notification hook fired after supervisor auto-recovery.
func (m *Manager) SetCrashRecoveredCallback(cb func(from, to schema.EngineType, detail string)) {
	m.cbMu.Lock()
	m.onCrashRecovered = cb
	m.cbMu.Unlock()
}

// WarmStandbyConfigs pre-compiles standby engine configuration in the background to achieve zero-millisecond compile latency during hot-swap.
func (m *Manager) WarmStandbyConfigs() {
	ver := m.irVersion.Load()
	m.prewarmStandbyVersion(ver)
}

// prewarmStandbyVersion performs async precompilation guarded by targetVer generation counter to eliminate ABA race conditions.
func (m *Manager) prewarmStandbyVersion(targetVer uint64) {
	m.mu.RLock()
	ir := m.ir.Clone()
	eng := m.activeEngine
	m.mu.RUnlock()
	if ir == nil {
		return
	}
	// Skip holding a duplicate standby config buffer in RAM on low-memory hosts or large proxy sets.
	if totalMB := perf.DetectTotalRAMMb(); (totalMB > 0 && totalMB <= 512) || len(ir.Proxies) >= 300 {
		return
	}

	// Initial version guard before expensive compilation
	if m.irVersion.Load() != targetVer {
		return
	}

	var sb, mh []byte
	var err error
	if eng == schema.EngineMihomo {
		sb, err = compiler.BuildSingBox(ir)
	} else {
		mh, err = compiler.BuildMihomo(ir)
	}

	m.precompiledMu.Lock()
	// Guard against ABA write-back race condition: if irVersion mutated or switch/stop started, discard stale compilation
	if m.irVersion.Load() != targetVer || m.switching.Load() || m.stoppingFlag.Load() {
		m.precompiledMu.Unlock()
		return
	}
	if m.precompiledConfig == nil {
		m.precompiledConfig = make(map[schema.EngineType][]byte)
	}
	if eng == schema.EngineMihomo && err == nil {
		m.precompiledConfig[schema.EngineSingbox] = sb
	} else if err == nil {
		m.precompiledConfig[schema.EngineMihomo] = mh
	}
	m.precompiledMu.Unlock()
	m.reclaimOSMemory()
}

// GetActiveEngine returns the currently active persona.

func (m *Manager) GetActiveEngine() schema.EngineType {

	m.mu.RLock()

	defer m.mu.RUnlock()

	return m.activeEngine

}

// SetLogCallback registers the receiver for real-time engine and core logs.

func (m *Manager) SetLogCallback(fn LogFunc) {

	m.cbMu.Lock()

	defer m.cbMu.Unlock()

	m.logCallback = fn

}

func (m *Manager) log(level, module, msg string) {

	m.cbMu.RLock()

	cb := m.logCallback

	m.cbMu.RUnlock()

	if cb != nil {

		cb(level, module, msg)

	}

}

// GetCurrentProcPID returns the OS PID of the running core process, or 0.

func (m *Manager) GetCurrentProcPID() int {

	m.mu.RLock()

	defer m.mu.RUnlock()

	if m.currentProc != nil {

		return m.currentProc.Pid

	}

	return 0

}

// GetCoreMemorySnapshot 返回活跃内核进程真实 VmRSS (MB)、PID 与采集来源（无虚构兜底值）。
func (m *Manager) GetCoreMemorySnapshot() (vmRSSMB float64, pid int, source string) {
	m.mu.RLock()
	proc := m.currentProc
	m.mu.RUnlock()

	if proc == nil || proc.Pid <= 0 {
		return 0, 0, "unavailable"
	}
	pid = proc.Pid
	if runtime.GOOS != "linux" {
		return 0, pid, "unavailable"
	}
	statusPath := fmt.Sprintf("/proc/%d/status", pid)
	data, err := os.ReadFile(statusPath)
	if err != nil {
		return 0, pid, "unavailable"
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if kb, pErr := strconv.ParseFloat(fields[1], 64); pErr == nil && kb >= 0 {
					return kb / 1024.0, pid, "procfs"
				}
			}
		}
	}
	return 0, pid, "unavailable"
}

// GetCoreMemoryRSS returns the live real-time VmRSS (MB) of the active engine process (0 when unavailable).
func (m *Manager) GetCoreMemoryRSS() float64 {
	vmRSS, _, src := m.GetCoreMemorySnapshot()
	if src == "procfs" {
		return vmRSS
	}
	return 0
}

// GetLastResult returns the telemetry of the most recent switch.

func (m *Manager) GetLastResult() *SwitchResult {

	m.mu.RLock()

	defer m.mu.RUnlock()

	return m.lastResult

}

// GetIR returns a reference to the active IR config.

func (m *Manager) snapshotNetMeta() (clashAPI, clashSecret, tunIface string) {
	m.mu.RLock()
	clashAPI = m.clashAPI
	tunIface = "cubex-tun"
	if m.ir != nil {
		clashSecret = m.ir.Network.ClashSecret
		if m.ir.Network.TunInterface != "" {
			tunIface = m.ir.Network.TunInterface
		}
	}
	m.mu.RUnlock()
	m.mbbMu.Lock()
	if m.activeTunIface != "" {
		tunIface = m.activeTunIface
	}
	m.mbbMu.Unlock()
	return clashAPI, clashSecret, tunIface
}

// GetIR returns a defensive deep copy of the configuration IR to prevent caller data races.
func (m *Manager) GetIR() *schema.ConfigIR {

	m.mu.RLock()

	defer m.mu.RUnlock()

	return m.ir.Clone()

}

// UpdateIRWithErr safely updates the configuration IR in memory, increments irVersion,
// immediately invalidates stale precompiled configs under lock, persists atomically to disk,
// and asynchronously prewarms the standby engine for the new irVersion.
func (m *Manager) UpdateIRWithErr(newIR *schema.ConfigIR) error {
	if newIR == nil {
		return fmt.Errorf("cannot update engine with nil ConfigIR")
	}

	m.mu.Lock()
	curVer := m.irVersion.Add(1)

	m.precompiledMu.Lock()
	m.precompiledConfig = make(map[schema.EngineType][]byte)
	m.precompiledMu.Unlock()

	cloned := newIR.Clone()
	if cloned.Meta.ActiveEngine == "" && m.activeEngine != "" {
		cloned.Meta.ActiveEngine = schema.NormalizeEngineType(m.activeEngine)
	} else if cloned.Meta.ActiveEngine != "" {
		cloned.Meta.ActiveEngine = schema.NormalizeEngineType(cloned.Meta.ActiveEngine)
	}
	m.ir = cloned

	layout := m.storageLayout()
	_ = os.MkdirAll(layout.DataDir, 0700)
	var persistErr error
	if data, err := json.MarshalIndent(cloned, "", "  "); err != nil {
		persistErr = err
	} else if err := schema.WriteFileAtomicSecure(filepath.Join(layout.DataDir, "config.ir.json"), data); err != nil {
		persistErr = err
	}
	m.mu.Unlock()

	if persistErr != nil {
		return persistErr
	}

	netutil.SafeGo("PrewarmStandbyVersion", func() {
		m.prewarmStandbyVersion(curVer)
	})
	return nil
}

// UpdateIR safely updates the configuration IR and logs any persistence failure.
func (m *Manager) UpdateIR(newIR *schema.ConfigIR) {
	if err := m.UpdateIRWithErr(newIR); err != nil {
		log.Printf("⚠️ [Engine] Failed to persist updated ConfigIR: %v", err)
	}
}

// SnapshotClashState snapshots active selector node choices from Clash API.
func (m *Manager) SnapshotClashState() map[string]string {
	clashAPI, clashSecret, _ := m.snapshotNetMeta()
	var groups []schema.StrategyGroup
	m.mu.RLock()
	if m.ir != nil && len(m.ir.Groups) > 0 {
		groups = append([]schema.StrategyGroup(nil), m.ir.Groups...)
	}
	m.mu.RUnlock()
	return m.snapshotClashStateWithMeta(clashAPI, clashSecret, groups)
}

func (m *Manager) snapshotClashStateLocked() map[string]string {
	clashAPI := m.clashAPI
	if m.currentProc == nil || !m.coreReady.Load() {
		clashAPI = ""
	}
	clashSecret := ""
	var groups []schema.StrategyGroup
	if m.ir != nil {
		clashSecret = m.ir.Network.ClashSecret
		if len(m.ir.Groups) > 0 {
			groups = m.ir.Groups
		}
	}
	return m.snapshotClashStateWithMeta(clashAPI, clashSecret, groups)
}

func (m *Manager) snapshotClashStateWithMeta(clashAPI, clashSecret string, groups []schema.StrategyGroup) map[string]string {
	snapshot := make(map[string]string)

	if clashAPI != "" {
		apiClient := clashapi.NewClient(clashAPI, clashSecret, m.httpClient)
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
		proxies, err := apiClient.GetProxies(ctx)
		cancel()
		if err == nil {
			for name, p := range proxies {
				if p.Now != "" {
					snapshot[name] = p.Now
				}
			}
		}
	}

	// Fallback / merge with IR defaults if any group is missing in snapshot
	for _, g := range groups {
		if snapshot[g.Name] == "" && g.Now != "" {
			snapshot[g.Name] = g.Now
		}
	}

	return snapshot
}

// RestoreClashState injects cached state into the newly launched core's Clash API concurrently.
func (m *Manager) RestoreClashState(snapshot map[string]string) int {
	if len(snapshot) == 0 {
		return 0
	}
	clashAPI, clashSecret, _ := m.snapshotNetMeta()
	return m.restoreClashStateWithMeta(clashAPI, clashSecret, snapshot)
}

// restoreClashStateWithMeta injects cached state using caller-supplied Clash API metadata without acquiring m.mu.
func (m *Manager) restoreClashStateWithMeta(clashAPI, clashSecret string, snapshot map[string]string) int {
	if len(snapshot) == 0 || clashAPI == "" {
		return 0
	}

	apiClient := clashapi.NewClient(clashAPI, clashSecret, m.httpClient)

	var wg sync.WaitGroup
	var restoredCount atomic.Int64
	sem := make(chan struct{}, 40)

	for groupName, targetNode := range snapshot {
		if groupName == "" || targetNode == "" {
			continue
		}

		wg.Add(1)
		sem <- struct{}{}

		grp, node := groupName, targetNode
		netutil.SafeGo("RestoreClashGroup", func() {
			defer wg.Done()
			defer func() { <-sem }()

			ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
			defer cancel()

			if err := apiClient.SwitchProxy(ctx, grp, node); err == nil {
				restoredCount.Add(1)
			}
		})
	}

	wg.Wait()
	return int(restoredCount.Load())
}

func (m *Manager) findBinary(binName string) string {
	if resolved, err := ResolveCoreBinaryPath(m.workDir, binName); err == nil && resolved != "" {
		return resolved
	}
	if runtime.GOOS == "windows" {
		return NormalizeCoreBinName(binName) + ".exe"
	}
	return NormalizeCoreBinName(binName)
}

func getAdaptiveEngineMemoryLimits() (gomemlimit string, gogc string) {
	if customLimit := os.Getenv("CUBEX_CORE_GOMEMLIMIT"); customLimit != "" {
		gc := os.Getenv("CUBEX_CORE_GOGC")
		if gc == "" {
			gc = "100"
		}
		return "GOMEMLIMIT=" + customLimit, "GOGC=" + gc
	}

	totalMb := perf.DetectTotalRAMMb()
	limitMb := 64
	gc := 100

	if totalMb <= 256 {
		limitMb = 48 // 256M low-mem container/router: 48MiB profile
		gc = 50
	} else {
		limitMb = 64 // Standard PVE/NAS/RouterOS: 64MiB golden balance sweetspot
		gc = 100
	}

	return fmt.Sprintf("GOMEMLIMIT=%dMiB", limitMb), fmt.Sprintf("GOGC=%d", gc)
}

func (m *Manager) buildCmd(eng schema.EngineType, binPath, etcDir, configPath string) *exec.Cmd {

	var cmd *exec.Cmd

	if eng == schema.EngineMihomo {

		cmd = exec.Command(binPath, "-d", etcDir, "-f", configPath)

	} else {

		cmd = exec.Command(binPath, "run", "-c", configPath, "-D", etcDir)

		cmd.Dir = etcDir

	}

	// High-Performance Go Runtime & GC tuning:
	// Adaptive GOMEMLIMIT ensures tight memory ceiling on routers and containers,
	// with dynamic GOGC for prompt garbage reclamation of network packets and TLS buffers.
	limitEnv, gcEnv := getAdaptiveEngineMemoryLimits()
	cmd.Env = append(os.Environ(),
		limitEnv,
		gcEnv,
		"GODEBUG=madvdontneed=1",
		"ENABLE_DEPRECATED_OUTBOUND_DNS_RULE_ITEM=true",
	)

	// Configure Linux process group isolation and parent death cleanup
	configureSysProcAttr(cmd)

	return cmd

}

func (m *Manager) streamLogPipe(eng schema.EngineType, pipeType string, r io.Reader) {
	m.streamLogPipeWithDiag(eng, pipeType, r, nil)
}

func (m *Manager) streamLogPipeWithDiag(eng schema.EngineType, pipeType string, r io.Reader, procDiag *coreProcDiag) {

	scanner := bufio.NewScanner(r)

	buf := make([]byte, 64*1024)

	scanner.Buffer(buf, 64*1024)

	module := "SINGBOX"

	if eng == schema.EngineMihomo {

		module = "MIHOMO"

	}

	type dedupEntry struct {
		lastSeen time.Time
		suppressed int
	}
	const dedupWindow = 3 * time.Second
	dedupMap := make(map[string]*dedupEntry, 16)

	for scanner.Scan() {

		line := strings.TrimSpace(scanner.Text())

		if line == "" {

			continue

		}

		cleanLine := ansiStripRegex.ReplaceAllString(line, "")
		if procDiag != nil {
			procDiag.record(pipeType, cleanLine)
		}
		m.captureCoreOutput(pipeType, cleanLine)

		lower := strings.ToLower(cleanLine)

		startMs := m.lastCoreStartUnix.Load()
		withinBootWindow := time.Since(m.bootedAt) <= 12*time.Second || (startMs > 0 && time.Since(time.UnixMilli(startMs)) <= 12*time.Second)
		classifiedLevel, isURLTestNoise, isBootTransition, dropLine := ClassifyEngineLogLine(lower, withinBootWindow)
		if dropLine {
			continue
		}
		level := classifiedLevel

		isDNSDiagRelevant := isDNSDiagRelevantLine(lower)
		isNodeHandshakeFailure := !isURLTestNoise && !isBootTransition && (strings.Contains(lower, "hysteria") ||
			strings.Contains(lower, "quic") ||
			strings.Contains(lower, "handshake") ||
			strings.Contains(lower, "x509:") ||
			strings.Contains(lower, "certificate") ||
			strings.Contains(lower, "authenticate") ||
			(strings.Contains(lower, "outbound/") && !strings.Contains(lower, "outbound/urltest")))

		m.faultMu.Lock()
		logObs := m.onCoreLogLine
		m.faultMu.Unlock()
		if logObs != nil {
			logObs(eng, cleanLine)
		}

		if ((isDNSDiagRelevant || isNodeHandshakeFailure) && level == "ERROR") || level == "ERROR" {
			m.writeDiagLog(level, module, cleanLine)
		}

		if emit, suppressed := shouldEmitCorePipeLine(pipeType, cleanLine); emit {
			if pipeType == "stderr" {
				if suppressed > 0 {
					fmt.Fprintf(os.Stderr, "[EnginePipe] (过去30s已合并 %d 条重复stderr) %s\n", suppressed, line)
				} else {
					fmt.Fprintln(os.Stderr, line)
				}
			} else {
				if suppressed > 0 {
					fmt.Fprintf(os.Stdout, "[EnginePipe] (过去30s已合并 %d 条重复stdout) %s\n", suppressed, line)
				} else {
					fmt.Fprintln(os.Stdout, line)
				}
			}
		}

		// Strip redundant timestamp & level prefix from sing-box lines

		displayMsg := cleanLine

		if strings.HasPrefix(displayMsg, "+") && len(displayMsg) > 26 {

			displayMsg = strings.TrimSpace(displayMsg[26:])

		}

		for _, pfx := range []string{"WARN ", "ERROR ", "INFO ", "DEBUG ", "FATAL ", "WARN: ", "ERROR: ", "INFO: ", "DEBUG: "} {

			if strings.HasPrefix(strings.ToUpper(displayMsg), pfx) {

				displayMsg = strings.TrimSpace(displayMsg[len(pfx):])

				break

			}

		}

		// Clean Mihomo logfmt envelope: time="..." level=... msg="..."

		if eng == schema.EngineMihomo && strings.Contains(displayMsg, "msg=\"") {

			if idx := strings.Index(displayMsg, "msg=\""); idx != -1 {

				mPart := displayMsg[idx+5:]

				if endIdx := strings.LastIndex(mPart, "\""); endIdx != -1 {

					displayMsg = mPart[:endIdx]

				} else {

					displayMsg = mPart

				}

			}

		}

		if isBootTransition {
			displayMsg = "[启动过渡期] " + displayMsg
		}

		// 3-second burst deduplication (60s for background urltest dead-node probes)
		if level == "WARN" || level == "ERROR" {
			now := time.Now()
			win := dedupWindow
			dedupKey := level + "|" + displayMsg
			if isURLTestNoise {
				win = 60 * time.Second
				dedupKey = "URLTEST_WARN|" + string(eng)
			}
			if prev, ok := dedupMap[dedupKey]; ok && now.Sub(prev.lastSeen) < win {
				prev.suppressed++
				continue
			}
			if len(dedupMap) >= 64 {
				for k, v := range dedupMap {
					if now.Sub(v.lastSeen) >= dedupWindow {
						delete(dedupMap, k)
					}
				}
				if len(dedupMap) >= 64 {
					clear(dedupMap)
				}
			}
			if prev, ok := dedupMap[dedupKey]; ok && prev.suppressed > 0 {
				displayMsg = fmt.Sprintf("%s (过去 %.0fs 内已折叠 %d 条同类探活告警)", displayMsg, win.Seconds(), prev.suppressed)
			}
			dedupMap[dedupKey] = &dedupEntry{lastSeen: now}
		}

		m.log(level, module, displayMsg)

	}

}

const procIPv4ForwardPath = "/proc/sys/net/ipv4/ip_forward"

type ipForwardEnsureResult struct {
	Checked      bool
	AlreadyOn    bool
	Healed       bool
	ReadOnlyWarn bool
	Err          error
}

var (
	ipForwardGOOS       = func() string { return runtime.GOOS }
	readIPForwardSysctl = func(path string) (string, error) {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	writeIPForwardSysctl = func(path, value string) error {
		return os.WriteFile(path, []byte(value), 0644)
	}
)

// ensureIPv4ForwardWith inspects net.ipv4.ip_forward and attempts a best-effort non-blocking
// write of "1" when set to "0". Write failures (e.g. unprivileged LXC or read-only /proc/sys)
// emit a friendly warning log and never block proxy core startup.
func ensureIPv4ForwardWith(
	goos string,
	readFn func(string) (string, error),
	writeFn func(string, string) error,
	logFn func(level, module, msg string),
) ipForwardEnsureResult {
	if goos != "linux" {
		return ipForwardEnsureResult{Checked: false}
	}
	emitLog := func(level, msg string) {
		if logFn != nil {
			logFn(level, "ENGINE", msg)
		}
	}
	val, err := readFn(procIPv4ForwardPath)
	if err != nil {
		emitLog("WARN", fmt.Sprintf("⚠️ 启动前读取系统转发开关失败 (%s: %v)，将继续启动代理内核；如需旁路透明转发请按体检诊断卡提示检查 net.ipv4.ip_forward", procIPv4ForwardPath, err))
		log.Printf("⚠️ [Engine] Non-blocking ip_forward read failed (%s: %v); continuing core startup", procIPv4ForwardPath, err)
		return ipForwardEnsureResult{Checked: true, ReadOnlyWarn: true, Err: err}
	}
	trimmed := strings.TrimSpace(val)
	if trimmed == "1" {
		return ipForwardEnsureResult{Checked: true, AlreadyOn: true}
	}
	if wErr := writeFn(procIPv4ForwardPath, "1"); wErr != nil {
		emitLog("WARN", fmt.Sprintf("⚠️ 检测到宿主机 net.ipv4.ip_forward=%s 且无法自动写入开启（常见于非特权 LXC 或只读 /proc/sys 容器：%v）；代理内核仍将正常启动，请在宿主机参照体检诊断卡写入 /etc/sysctl.d/99-cubex.conf", trimmed, wErr))
		log.Printf("⚠️ [Engine] Non-blocking ip_forward self-heal failed (current=%q, err=%v); continuing core startup", trimmed, wErr)
		return ipForwardEnsureResult{Checked: true, ReadOnlyWarn: true, Err: wErr}
	}
	emitLog("INFO", fmt.Sprintf("🔧 检测到宿主机 net.ipv4.ip_forward=%s，启动内核前已自动写入 1 开启 IPv4 透明转发", trimmed))
	log.Printf("🔧 [Engine] Auto-enabled %s=1 (was %q) before core startup", procIPv4ForwardPath, trimmed)
	return ipForwardEnsureResult{Checked: true, Healed: true}
}

func (m *Manager) ensureIPv4ForwardBeforeStart() ipForwardEnsureResult {
	var logFn func(level, module, msg string)
	if m != nil {
		logFn = m.log
	}
	return ensureIPv4ForwardWith(ipForwardGOOS(), readIPForwardSysctl, writeIPForwardSysctl, logFn)
}

func (m *Manager) startEngineProcess(eng schema.EngineType, cmd *exec.Cmd) (*sync.WaitGroup, error) {
	return m.startEngineProcessWithDiag(eng, cmd, nil)
}

func (m *Manager) startEngineProcessWithDiag(eng schema.EngineType, cmd *exec.Cmd, procDiag *coreProcDiag) (*sync.WaitGroup, error) {
	// Best-effort non-blocking IPv4 forwarding self-heal before launching any proxy core.
	m.ensureIPv4ForwardBeforeStart()

	stdoutPipe, err := cmd.StdoutPipe()

	if err != nil {

		cmd.Stdout = os.Stdout

	}

	stderrPipe, err2 := cmd.StderrPipe()

	if err2 != nil {

		cmd.Stderr = os.Stderr

	}

	if err := cmd.Start(); err != nil {

		return nil, err

	}

	var pipeWG sync.WaitGroup

	if stdoutPipe != nil {

		pipeWG.Add(1)

		netutil.SafeGo("EngineStdoutPipe", func() {

			defer pipeWG.Done()

			m.streamLogPipeWithDiag(eng, "stdout", stdoutPipe, procDiag)

		})

	}

	if stderrPipe != nil {

		pipeWG.Add(1)

		netutil.SafeGo("EngineStderrPipe", func() {

			defer pipeWG.Done()

			m.streamLogPipeWithDiag(eng, "stderr", stderrPipe, procDiag)

		})

	}

	return &pipeWG, nil

}

func (m *Manager) waitEngineProcess(eng schema.EngineType, cmd *exec.Cmd, pipeWG *sync.WaitGroup, done chan struct{}) {
	pid := 0
	if cmd != nil && cmd.Process != nil {
		pid = cmd.Process.Pid
	}
	err := cmd.Wait()
	if pipeWG != nil {
		pipeDone := make(chan struct{})
		netutil.SafeGo("WaitPipeClosure", func() {
			pipeWG.Wait()
			close(pipeDone)
		})
		select {
		case <-pipeDone:
		case <-time.After(1500 * time.Millisecond):
			log.Printf("⚠️ [Engine] Timed out waiting for stdio pipes of %s (PID %d) to close", eng, pid)
		}
	}
	state := cmd.ProcessState
	isCurrentLive := m.currentProc != nil && cmd.Process != nil && m.currentProc.Pid == cmd.Process.Pid
	if isCurrentLive && (err != nil || (state != nil && !state.Success())) {
		detail := m.summarizeRecentStderr()
		if detail != "" {
			errMsg := fmt.Sprintf("%s (PID %d) 异常退出 (%v): %s", eng, pid, err, detail)
			m.setLastCoreError(errMsg)
			m.writeDiagLog("ERROR", strings.ToUpper(string(eng)), errMsg)
		} else {
			errMsg := fmt.Sprintf("%s (PID %d) 异常退出 (%v, state: %v)", eng, pid, err, state)
			m.setLastCoreError(errMsg)
			m.writeDiagLog("ERROR", strings.ToUpper(string(eng)), errMsg)
		}
	}
	log.Printf("⚠️ [Engine] Core process %s (PID %d) exited: %v (state: %v)", eng, pid, err, state)
	close(done)
}

// DryRunValidateIR verifies network port contracts and performs dual-core compilation + native binary dry-run checks
// (whenever mihomo / sing-box binaries are installed) against a candidate IR without touching live processes.
func (m *Manager) DryRunValidateIR(ir *schema.ConfigIR) error {
	if ir == nil {
		return fmt.Errorf("配置 IR 不能为空")
	}
	if err := validateIRNetworkPorts(ir); err != nil {
		return err
	}

	mhData, err := compiler.BuildMihomo(ir)
	if err != nil {
		return fmt.Errorf("Mihomo 配置编译失败: %w", err)
	}
	sbData, err := compiler.BuildSingBox(ir)
	if err != nil {
		return fmt.Errorf("sing-box 配置编译失败: %w", err)
	}

	etcDir := config.ResolveStorageLayout(m.workDir).EtcDir
	tmpDir, err := os.MkdirTemp("", "cubex-dryrun-*")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(tmpDir)

	checks := []struct {
		eng     schema.EngineType
		binName string
		cfgName string
		payload []byte
	}{
		{schema.EngineMihomo, "mihomo", "config.yaml", mhData},
		{schema.EngineSingbox, "sing-box", "sing-box.json", sbData},
	}

	for _, c := range checks {
		resolvedBin, binErr := ResolveCoreBinaryPath(m.workDir, c.binName)
		if binErr != nil {
			continue
		}
		execPath := resolveExecutablePath(resolvedBin)
		if execPath == "" {
			continue
		}
		cfgPath := filepath.Join(tmpDir, c.cfgName)
		if wErr := os.WriteFile(cfgPath, c.payload, 0600); wErr != nil {
			return fmt.Errorf("写入预检配置 %s 失败: %w", c.cfgName, wErr)
		}
		if dErr := m.dryRunCheck(c.eng, execPath, etcDir, cfgPath); dErr != nil {
			return dErr
		}
	}
	return nil
}

func (m *Manager) dryRunCheck(eng schema.EngineType, binPath, etcDir, configPath string) error {

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)

	defer cancel()

	var testCmd *exec.Cmd

	if eng == schema.EngineMihomo {

		testCmd = exec.CommandContext(ctx, binPath, "-t", "-d", etcDir, "-f", configPath)

	} else {

		testCmd = exec.CommandContext(ctx, binPath, "check", "-c", configPath, "-D", etcDir)

		testCmd.Dir = etcDir

	}

	out, err := testCmd.CombinedOutput()

	outStr := strings.TrimSpace(string(out))

	engTag := "MIHOMO"

	if eng == schema.EngineSingbox {

		engTag = "SINGBOX"

	}

	if err != nil {
		coreLine := ExtractDryRunErrorLine(outStr)
		if coreLine == "" {
			coreLine = outStr
		}
		m.log("ERROR", engTag, fmt.Sprintf("内核预检失败: %s (%v)", coreLine, err))
		m.writeDiagLog("ERROR", engTag, fmt.Sprintf("内核预检失败: %s (%v)", coreLine, err))

		return fmt.Errorf("%s dry-run failed: %s (%w)", eng, coreLine, err)

	}

	if outStr != "" {

		m.log("INFO", engTag, fmt.Sprintf("内核预检通过: %s", outStr))

	} else {

		m.log("INFO", engTag, "内核配置预检通过: 语法与规则校验合规")

	}

	return nil

}

func isTCPPortFree(port int) bool {
	for _, host := range []string{"127.0.0.1", "0.0.0.0"} {
		addr := fmt.Sprintf("%s:%d", host, port)
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return false
		}
		_ = l.Close()
	}
	return true
}

func (m *Manager) waitForPortsRelease(ports []int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		allFree := true
		for _, port := range ports {
			if port <= 0 {
				continue
			}
			if !isTCPPortFree(port) {
				allFree = false
				if time.Now().After(deadline) {
					log.Printf("⚠️ [Engine] Port %d still occupied after %v", port, timeout)
				}
				break
			}
		}
		if allFree {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

const (
	// HotSwitchGracePeriod is the maximum grace period for old engine SIGTERM during hot-swap
	HotSwitchGracePeriod = 60 * time.Millisecond
	// ShutdownGracePeriod is the graceful shutdown period (SIGTERM 3s -> SIGKILL)
	ShutdownGracePeriod = 3 * time.Second
)

// Stop gracefully stops the active core and unbinds TUN interfaces before system shutdown.
func (m *Manager) Stop() {
	m.stoppingFlag.Store(true)
	m.switchMu.Lock()
	defer m.switchMu.Unlock()

	m.mu.Lock()
	m.stopping = true
	m.switchSeq.Add(1)
	m.setLifecycleState(LifecycleStopping, "正在停止代理核心")
	active := m.activeEngine
	waitPorts := collectCorePorts(m.ir, m.lastKnownGoodIR)
	m.reapDrainingSlot("")
	m.stopCurrentCoreWithGrace(active, ShutdownGracePeriod)
	m.mbbMu.Lock()
	if m.frontDisp != nil {
		m.frontDisp.Close()
		m.frontDisp = nil
	}
	m.mbbMu.Unlock()
	if len(waitPorts) > 0 && !m.waitForPortsRelease(waitPorts, 2*time.Second) {
		log.Printf("⚠️ [Engine] Timeout waiting for ports %v release during Stop()", waitPorts)
	}
	m.activeEngine = ""
	m.setLifecycleState(LifecycleStopped, "已停止")
	m.reclaimOSMemory()
	m.mu.Unlock()

	m.stopOnce.Do(func() {
		if m.stopCh != nil {
			close(m.stopCh)
		}
	})
}

func (m *Manager) stopCurrentCore(binName string) {
	m.stopCurrentCoreWithGrace(schema.EngineType(binName), HotSwitchGracePeriod)
}

func (m *Manager) stopCurrentCoreWithGrace(target schema.EngineType, gracePeriod time.Duration) {
	m.coreReady.Store(false)
	if m.currentProc == nil || m.currentProc.Pid <= 0 {
		return
	}

	pid := m.currentProc.Pid
	done := m.procDone
	procBin := "sing-box"
	if target == schema.EngineMihomo || string(target) == "mihomo" {
		procBin = "mihomo"
	}

	defer func() {
		m.currentProc = nil
		m.procDone = nil
	}()

	// If already done, return
	if done != nil {
		select {
		case <-done:
			log.Printf("✨ [Engine] Core (PID %d) already finished", pid)
			return
		default:
		}
	}

	log.Printf("🛑 [Engine] Stopping active core (PID %d, grace %v)...", pid, gracePeriod)

	// Step 1: Send SIGTERM to process group
	_ = signalProcessGroup(pid, syscall.SIGTERM)

	if done == nil {
		return
	}

	timer := time.NewTimer(gracePeriod)
	defer timer.Stop()

	select {
	case <-done:
		// Clean exit: kernel exit_files() automatically closed sockets and destroyed tun
		log.Printf("✨ [Engine] Core (PID %d) cleanly stopped within grace window", pid)
		return
	case <-timer.C:
		// Step 2: Escalate to SIGKILL on process group
		log.Printf("⚠️ [Engine] Core (PID %d) exceeded grace %v; escalating to SIGKILL on process group", pid, gracePeriod)
		_ = signalProcessGroup(pid, syscall.SIGKILL)
		select {
		case <-done:
			log.Printf("✨ [Engine] Core (PID %d) terminated via SIGKILL barrier", pid)
			return
		case <-time.After(1500 * time.Millisecond):
			log.Printf("🚨 [Engine] Process group %d stuck after SIGKILL", pid)
			if m.currentProc != nil {
				_ = m.currentProc.Kill()
			}
			if runtime.GOOS != "windows" {
				// 仅清理当前失控引擎对应进程名，绝不误杀另一内核
				_ = exec.Command("pkill", "-9", "-x", procBin).Run()
			}
		}
	}
}

func (m *Manager) probeCoreHealth(target schema.EngineType, maxWait time.Duration) bool {
	clashSecret := ""
	mixedPort := 0
	if m.ir != nil {
		clashSecret = m.ir.Network.ClashSecret
		mixedPort = m.ir.Network.MixedPort
	}
	return m.probeCoreHealthForWithPorts(m.currentProc, m.procDone, target, m.clashAPI, clashSecret, mixedPort, maxWait)
}

func (m *Manager) probeCoreHealthFor(proc *os.Process, procDone <-chan struct{}, target schema.EngineType, clashAPI string, maxWait time.Duration) bool {
	return m.probeCoreHealthForWithPorts(proc, procDone, target, clashAPI, "", 0, maxWait)
}

func (m *Manager) probeCoreHealthForWithPorts(proc *os.Process, procDone <-chan struct{}, target schema.EngineType, clashAPI, clashSecret string, mixedPort int, maxWait time.Duration) bool {
	deadline := time.Now().Add(maxWait)
	backoff := 5 * time.Millisecond
	maxBackoff := 30 * time.Millisecond

	baseURL := strings.TrimRight(strings.TrimSpace(clashAPI), "/")
	if baseURL == "" {
		baseURL = "http://" + config.ResolveClashAPIAddr(0)
	} else if !strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://") {
		baseURL = "http://" + baseURL
	}

	probeClient := &http.Client{
		Timeout: 120 * time.Millisecond,
		Transport: &http.Transport{
			DisableKeepAlives: true,
		},
	}
	defer probeClient.CloseIdleConnections()

	for time.Now().Before(deadline) {
		if proc == nil {
			return false
		}

		// Fail-fast if process exited prematurely
		if procDone != nil {
			select {
			case <-procDone:
				log.Printf("🚨 [Engine] Target core process exited prematurely during startup")
				return false
			default:
			}
		}

		// Verify Clash API HTTP server responds (prevents false positives on raw TCP port blockers)
		req, reqErr := http.NewRequest(http.MethodGet, baseURL+"/version", nil)
		if reqErr == nil {
			if clashSecret != "" {
				req.Header.Set("Authorization", "Bearer "+clashSecret)
			}
			resp, err := probeClient.Do(req)
			if err == nil && resp != nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()

				// Also verify MixedPort dataplane listener when configured
				mixedReady := true
				if mixedPort > 0 && mixedPort <= 65535 {
					mc, mErr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", mixedPort), 30*time.Millisecond)
					if mErr != nil {
						mixedReady = false
					} else {
						_ = mc.Close()
					}
				}
				if mixedReady {
					if procDone != nil {
						select {
						case <-procDone:
							return false
						default:
						}
					}
					return true
				}
			}
		}

		time.Sleep(backoff)
		if backoff < maxBackoff {
			backoff = backoff * 3 / 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}

	return false
}

// prewarmEngineAssets pre-heats binaries and active SRS rules into Linux VFS PageCache
func (m *Manager) prewarmEngineAssets(binPath, cfgPath string, srsPaths []string) {
	buf := make([]byte, 64*1024)
	warmFile := func(p string) {
		if p == "" {
			return
		}
		f, err := os.Open(p)
		if err != nil {
			return
		}
		_, _ = io.CopyBuffer(io.Discard, f, buf)
		_ = f.Close()
	}

	warmFile(binPath)
	warmFile(cfgPath)
	for _, p := range srsPaths {
		warmFile(p)
	}
}

func marshalIRForDisk(ir *schema.ConfigIR) ([]byte, error) {
	if ir != nil && len(ir.Proxies) >= 150 {
		return json.Marshal(ir)
	}
	return json.MarshalIndent(ir, "", "  ")
}

// reclaimOSMemory forces runtime GC and returns free heap spans to the OS via madvise
func (m *Manager) reclaimOSMemory() {
	runtime.GC()
	debug.FreeOSMemory()
}

func (m *Manager) rollback(eng schema.EngineType, etcDir string, snapshot map[string]string, prevConfig []byte) bool {
	if eng == "" {
		return false
	}

	m.setLifecycleState(LifecycleRollingBack, fmt.Sprintf("异常回退至上一可用核心 %s", eng))
	log.Printf("🛡️ [Engine] Initiating emergency self-healing rollback to %s...", eng)
	if strings.TrimSpace(etcDir) == "" {
		etcDir = filepath.Join(m.workDir, "etc")
	}
	_ = os.MkdirAll(etcDir, 0700)
	lkgIR := m.resolveLastKnownGoodIRLocked()

	waitPorts := collectCorePorts(m.ir, lkgIR)
	if len(waitPorts) > 0 && !m.waitForPortsRelease(waitPorts, 1500*time.Millisecond) {
		log.Printf("⚠️ [Engine] Timeout waiting for ports %v release before rollback to %s", waitPorts, eng)
	}

	layout := m.storageLayout()
	if strings.TrimSpace(etcDir) == "" {
		etcDir = layout.EtcDir
	}
	_ = os.MkdirAll(etcDir, 0700)

	binName := "mihomo"
	configFile := "config.yaml"
	if eng == schema.EngineSingbox {
		binName = "sing-box"
		configFile = "config.json"
	}

	binPath := m.findBinary(binName)
	configPath := filepath.Join(etcDir, configFile)
	if len(prevConfig) > 0 {
		_ = schema.WriteFileAtomicSecure(configPath, prevConfig)
	} else if bakData, bErr := os.ReadFile(configPath + ".bak"); bErr == nil && len(bakData) > 0 {
		_ = schema.WriteFileAtomicSecure(configPath, bakData)
	} else if _, sErr := os.Stat(configPath); os.IsNotExist(sErr) {
		seedIR := lkgIR
		if seedIR == nil && m.ir != nil {
			seedIR = m.ir.Clone()
		}
		if seedIR != nil {
			var compiled []byte
			var cErr error
			if eng == schema.EngineMihomo {
				compiled, cErr = compiler.BuildMihomo(seedIR)
			} else {
				compiled, cErr = compiler.BuildSingBox(seedIR)
			}
			if cErr == nil && len(compiled) > 0 {
				_ = schema.WriteFileAtomicSecure(configPath, compiled)
			}
		}
	}

	if lkgIR != nil && lkgIR.Network.ClashAPIPort > 0 {
		m.clashAPI = config.ResolveClashAPIBase(lkgIR.Network.ClashAPIPort)
	}

	cmd := m.buildCmd(eng, binPath, etcDir, configPath)
	pipeWG, err := m.startEngineProcess(eng, cmd)
	if err != nil {
		log.Printf("🚨 [Engine] Critical: rollback to %s failed: %v", eng, err)
		return false
	}

	m.currentProc = cmd.Process
	done := make(chan struct{})
	m.procDone = done
	log.Printf("🛡️ [Engine] Rollback process for %s started with PID %d", eng, cmd.Process.Pid)

	netutil.SafeGo("WaitRollbackEngine", func() {
		m.waitEngineProcess(eng, cmd, pipeWG, done)
	})

	if m.probeCoreHealth(eng, 3*time.Second) {
		m.restoreIRFromLKGLocked(layout, eng, snapshot)
		m.activeEngine = eng
		m.lastCoreStartUnix.Store(time.Now().UnixMilli())
		m.coreReady.Store(true)
		clashAPI := m.clashAPI
		clashSecret := ""
		if lkgIR != nil {
			clashSecret = lkgIR.Network.ClashSecret
		} else if m.ir != nil {
			clashSecret = m.ir.Network.ClashSecret
		}
		m.restoreClashStateWithMeta(clashAPI, clashSecret, snapshot)
		m.setLifecycleState(LifecycleRunning, fmt.Sprintf("已自动回退至上一可用快照 (%s)", eng))
		log.Printf("✅ [Engine] Self-healing rollback to %s succeeded! Network & LKG IR preserved.", eng)
		return true
	}

	log.Printf("🚨 [Engine] Critical: rollback process %s failed health probe; stopping orphaned rollback process", eng)
	m.stopCurrentCore(binName)
	if len(waitPorts) > 0 {
		m.waitForPortsRelease(waitPorts, 1500*time.Millisecond)
	}
	return false
}

func (m *Manager) triggerAllCoresDown(reason string) {
	m.coreReady.Store(false)
	m.activeEngine = ""
	m.currentProc = nil
	m.procDone = nil
	m.setLifecycleState(LifecycleDegraded, reason)
	m.log("ERROR", "ENGINE", fmt.Sprintf("🚨 双核均启动/回滚失败，触发保底直通逃生: %s", reason))
	m.cbMu.RLock()
	cb := m.onAllCoresDown
	m.cbMu.RUnlock()
	if cb != nil {
		cb(reason)
	}
}

// ReloadActiveEngine atomically reloads the currently active engine under switchMu/mu without TOCTOU races.
func (m *Manager) ReloadActiveEngine() (*SwitchResult, error) {
	return m.SwitchEngine("")
}

func (m *Manager) isSwitchEpochActive(epoch uint64, target schema.EngineType) bool {
	if m == nil || m.stoppingFlag.Load() || m.switching.Load() || !m.coreReady.Load() || m.switchSeq.Load() != epoch {
		return false
	}
	m.mu.RLock()
	ok := !m.stopping && (target == "" || m.activeEngine == target)
	m.mu.RUnlock()
	return ok
}

// SwitchEngine performs the Make-Before-Break Zero-Downtime Hot-Swap with health probe & auto-rollback.

func (m *Manager) SwitchEngine(target schema.EngineType) (*SwitchResult, error) {
	target = schema.NormalizeEngineType(target)

	m.switchMu.Lock()
	defer m.switchMu.Unlock()

	m.mu.Lock()
	if m.stopping || m.stoppingFlag.Load() {
		fromEng := m.activeEngine
		m.mu.Unlock()
		res := &SwitchResult{
			FromEngine:     fromEng,
			ToEngine:       target,
			Success:        false,
			LifecycleState: LifecycleStopped,
			ErrorMessage:   "engine manager is stopping",
			Timestamp:      time.Now(),
		}
		return res, fmt.Errorf("engine manager is stopping")
	}

	if target == "" {
		if m.activeEngine != "" {
			target = schema.NormalizeEngineType(m.activeEngine)
		} else if m.ir != nil && m.ir.Meta.ActiveEngine != "" {
			target = schema.NormalizeEngineType(m.ir.Meta.ActiveEngine)
		} else if m.lastKnownGoodIR != nil && m.lastKnownGoodIR.Meta.ActiveEngine != "" {
			target = schema.NormalizeEngineType(m.lastKnownGoodIR.Meta.ActiveEngine)
		} else {
			target = schema.EngineSingbox
		}
	}

	switchEpoch := m.switchSeq.Add(1)
	m.switching.Store(true)
	// Set 1500ms grace window for /healthz/dataplane and Supervisor to prevent false alarms during active switch
	m.switchingGraceDeadline.Store(time.Now().Add(1500 * time.Millisecond).UnixNano())

	startTime := time.Now()

	fromEngine := m.activeEngine

	res := &SwitchResult{

		FromEngine: fromEngine,

		ToEngine: target,

		Timestamp: startTime,
	}

	defer func() {
		m.switching.Store(false)
		if res.Success {
			// Post-switch stabilization grace window so background probes do not fire immediately after launch
			m.switchingGraceDeadline.Store(time.Now().Add(2 * time.Second).UnixNano())
		} else {
			m.switchingGraceDeadline.Store(0)
		}
		m.mu.Unlock()
	}()

	if fromEngine != "" && m.currentProc != nil {
		m.setLifecycleState(LifecycleSwitching, fmt.Sprintf("%s -> %s", fromEngine, target))
	}

	if fromEngine == target {
		m.log("INFO", "ENGINE", fmt.Sprintf("执行核心配置热重载: %s (配置同步与连接平滑保持)", target))
	} else {
		m.log("INFO", "ENGINE", fmt.Sprintf("发起双核热切换: %s ➔ %s (Zero-Downtime 平滑容灾)", fromEngine, target))
	}

	layout := m.storageLayout()
	etcDir := layout.EtcDir
	_ = os.MkdirAll(etcDir, 0700)
	_ = os.MkdirAll(layout.DataDir, 0700)

	// Step 1: Snapshot active selections (lock already held by SwitchEngine)
	t0 := time.Now()
	snapshot := m.snapshotClashStateLocked()
	dSnapshot := time.Since(t0).Milliseconds()

	abortBeforeStop := func(errMsg string, cause error) (*SwitchResult, error) {
		if fromEngine != "" && m.currentProc != nil && m.coreReady.Load() {
			m.setLifecycleState(LifecycleRollingBack, errMsg)
			m.restoreIRFromLKGLocked(layout, fromEngine, snapshot)
			m.setLifecycleState(LifecycleRunning, fmt.Sprintf("预检拦截异常变更，继续保持 %s 稳定运行", fromEngine))
			res.RolledBack = true
		} else {
			m.setLifecycleState(LifecycleDegraded, errMsg)
		}
		res.Success = false
		res.ErrorMessage = errMsg
		res.LifecycleState = m.GetLifecycleState()
		m.lastResult = res
		return res, cause
	}

	// Synchronize snapshot selections into IR so new engine defaults directly to active nodes
	if m.ir != nil && len(snapshot) > 0 {
		for i := range m.ir.Groups {
			if nowNode, ok := snapshot[m.ir.Groups[i].Name]; ok && nowNode != "" {
				m.ir.Groups[i].Now = nowNode
			}
		}
	}

	// v10.0.9 Make-Before-Break 双槽零断流快车道（Linux 下前置分派器成功接管 :53/:7890/:9090 时自动启用）
	if m.ensureFrontDispatcher(m.ir) {
		return m.switchEngineMBBLocked(target, fromEngine, switchEpoch, startTime, layout, etcDir, snapshot, dSnapshot, res)
	}

	// Step 2: Compile target config (checking pre-compiled standby cache first)
	m.setLifecycleState(LifecycleRendering, fmt.Sprintf("编译渲染 %s 配置与规则集", target))
	tCompStart := time.Now()
	var configData []byte
	var configFileName string
	var binName string

	if target == schema.EngineMihomo {
		configFileName = "config.yaml"
		binName = "mihomo"
	} else {
		configFileName = "config.json"
		binName = "sing-box"
	}

	m.precompiledMu.Lock()
	cachedData := m.precompiledConfig[target]
	delete(m.precompiledConfig, target)
	m.precompiledMu.Unlock()

	if len(cachedData) > 0 {
		configData = cachedData
		m.log("INFO", "ENGINE", fmt.Sprintf("⚡ 目标内核配置预编译极速命中 (0ms): %s", target))
	} else if target == schema.EngineMihomo {
		compiled, err := compiler.BuildMihomo(m.ir)
		if err != nil {
			return abortBeforeStop("mihomo compile error: "+err.Error(), err)
		}
		configData = compiled
	} else {
		compiled, err := compiler.BuildSingBox(m.ir)
		if err != nil {
			return abortBeforeStop("singbox compile error: "+err.Error(), err)
		}
		configData = compiled
	}
	dCompile := time.Since(tCompStart).Milliseconds()

	// Persist target config (save previous config bytes for rollback)
	tWriteStart := time.Now()
	targetConfigPath := filepath.Join(etcDir, configFileName)
	var prevConfigBytes []byte
	hadPrevConfig := false
	if oldData, rErr := os.ReadFile(targetConfigPath); rErr == nil {
		prevConfigBytes = oldData
		hadPrevConfig = true
	}
	restoreTargetConfigFile := func() {
		if hadPrevConfig && len(prevConfigBytes) > 0 {
			_ = schema.WriteFileAtomicSecure(targetConfigPath, prevConfigBytes)
		} else if bakData, bErr := os.ReadFile(targetConfigPath + ".bak"); bErr == nil && len(bakData) > 0 {
			_ = schema.WriteFileAtomicSecure(targetConfigPath, bakData)
		} else {
			_ = os.Remove(targetConfigPath)
		}
	}

	if err := schema.WriteFileAtomicSecure(targetConfigPath, configData); err != nil {
		return abortBeforeStop("failed to write config: "+err.Error(), err)
	}
	dWrite := time.Since(tWriteStart).Milliseconds()

	binPath := m.findBinary(binName)

	// Step 2.2: Pre-flight port range & /dev/net/tun availability check before launching core
	m.setLifecycleState(LifecycleValidating, fmt.Sprintf("校验 %s 配置语法与运行环境", target))
	if portErr := validateIRNetworkPorts(m.ir); portErr != nil {
		restoreTargetConfigFile()
		m.setLastCoreError(portErr.Error())
		m.log("ERROR", "ENGINE", fmt.Sprintf("❌ 启动前端口契约预检失败 (%s): %v", target, portErr))
		return abortBeforeStop(portErr.Error(), portErr)
	}
	if tunOK, tunReason := CheckTunDevice(); !tunOK {
		restoreTargetConfigFile()
		m.setLastCoreError(tunReason)
		m.log("ERROR", "ENGINE", fmt.Sprintf("❌ 启动前 TUN 设备预检失败 (%s): %s", target, tunReason))
		return abortBeforeStop(tunReason, fmt.Errorf("%s", tunReason))
	}

	resolvedBin, binErr := ResolveCoreBinaryPath(m.workDir, binName)
	if binErr != nil {
		restoreTargetConfigFile()
		m.setLastCoreError(binErr.Error())
		m.log("ERROR", "ENGINE", fmt.Sprintf("❌ 启动前内核二进制预检失败 (%s)，已保持当前健康内核零中断运行: %v", target, binErr))
		return abortBeforeStop(binErr.Error(), binErr)
	}
	binPath = resolvedBin

	// Step 2.5: Mandatory Pre-Switch Dry-Run Guard across all platforms whenever core binary is present
	tDryStart := time.Now()
	if execPath := resolveExecutablePath(binPath); execPath != "" {
		configHash := sha256.Sum256(configData)
		var binSize, binModNano int64
		if st, sErr := os.Stat(execPath); sErr == nil {
			binSize = st.Size()
			binModNano = st.ModTime().UnixNano()
		}
		cacheKey := fmt.Sprintf("%s:%d:%d:%x", target, binSize, binModNano, configHash)

		if _, verified := m.dryRunCache.Load(cacheKey); !verified {
			if err := m.dryRunCheck(target, execPath, etcDir, targetConfigPath); err != nil {
				restoreTargetConfigFile()
				m.setLastCoreError(err.Error())
				m.log("ERROR", "ENGINE", fmt.Sprintf("⚠️ 目标内核配置预检失败，阻断热重载以保护当前稳定运行态: %v", err))
				return abortBeforeStop("dry-run verification failed: "+err.Error(), err)
			}
			// 限制 dryRunCache 上限，避免长期频繁切配导致无界增长
			if m.dryRunCacheSize.Load() >= 16 {
				m.dryRunCache.Range(func(k, _ any) bool {
					m.dryRunCache.Delete(k)
					return true
				})
				m.dryRunCacheSize.Store(0)
			}
			m.dryRunCache.Store(cacheKey, true)
			m.dryRunCacheSize.Add(1)
		} else {
			m.log("INFO", "ENGINE", fmt.Sprintf("⚡ 目标内核配置预检通过 (缓存极速命中 0ms): %s", target))
		}
	}
	dDry := time.Since(tDryStart).Milliseconds()

	// Step 2.8: Pre-flight VFS PageCache prewarm (warms target binary, config, and active rules into kernel memory)
	var srsFiles []string
	if target == schema.EngineSingbox {
		srsDir := filepath.Join(etcDir, "rules")
		if entries, err := os.ReadDir(srsDir); err == nil {
			for _, entry := range entries {
				if strings.HasSuffix(entry.Name(), ".srs") {
					srsFiles = append(srsFiles, filepath.Join(srsDir, entry.Name()))
				}
			}
		}
	}
	m.prewarmEngineAssets(binPath, targetConfigPath, srsFiles)

	// Step 3: Drain active connections and stop old engine to release ports & TUN device
	tStopStart := time.Now()
	if fromEngine != "" && m.currentProc != nil && m.clashAPI != "" {
		oldSecret := ""
		if m.ir != nil {
			oldSecret = m.ir.Network.ClashSecret
		}
		m.flushConnectionsDirect(m.clashAPI, oldSecret, 250*time.Millisecond)
	}
	prevBin := "mihomo"
	if fromEngine == schema.EngineSingbox {
		prevBin = "sing-box"
	}
	m.stopCurrentCore(prevBin)
	waitPorts := collectCorePorts(m.ir, m.lastKnownGoodIR)
	if len(waitPorts) > 0 && !m.waitForPortsRelease(waitPorts, 1500*time.Millisecond) {
		log.Printf("⚠️ [Engine] Timeout waiting for ports %v release before spawning %s", waitPorts, target)
	}
	// Step 3.5: On cross-engine hot-swap, purge target core's dormant Fake-IP cache DB before spawn
	// (prevents loading hours/days-old stale Fake-IP mappings like CN=tzcdn.ksc-test.com while keeping
	// fromEngine's cache DB intact for rollback safety; active proxy selections are restored in Step 1/7).
	if target == schema.EngineMihomo {
		prepareMihomoTmpfsCacheDB(etcDir)
	}
	if fromEngine != "" && fromEngine != target {
		if removed := purgeTargetStaleFakeIPCache(etcDir, target); len(removed) > 0 {
			log.Printf("🧹 [Engine] Purged stale Fake-IP cache DB before cross-core switch (%s -> %s): %v", fromEngine, target, removed)
			m.log("INFO", "ENGINE", fmt.Sprintf("🧹 跨核切换前已清理目标内核陈旧 Fake-IP 缓存 (%s): %s", target, strings.Join(removed, ", ")))
		}
	}
	if fromEngine != "" {
		ipv6Enabled := m.ir != nil && m.ir.Network.IPv6
		flushFakeIPConntrack(ipv6Enabled)
	}
	if m.ir != nil && m.ir.Network.ClashAPIPort > 0 {
		m.clashAPI = config.ResolveClashAPIBase(m.ir.Network.ClashAPIPort)
	}
	dStop := time.Since(tStopStart).Milliseconds()

	// Step 5: Start new engine
	m.setLifecycleState(LifecycleStarting, fmt.Sprintf("启动 %s 并等待健康探针", target))
	tStartStart := time.Now()
	m.clearRecentCoreOutput()
	cmd := m.buildCmd(target, binPath, etcDir, targetConfigPath)
	pipeWG, err := m.startEngineProcess(target, cmd)
	if err != nil {
		log.Printf("🚨 [Engine] Failed to spawn %s: %v. Triggering self-healing rollback to %s!", target, err, fromEngine)
		m.setLastCoreError(err.Error())
		res.ErrorMessage = fmt.Sprintf("failed to spawn %s: %v", target, err)
		if fromEngine != target {
			restoreTargetConfigFile()
		}
		var rollbackPrev []byte
		if fromEngine == target {
			rollbackPrev = prevConfigBytes
		}
		if fromEngine != "" && m.rollback(fromEngine, etcDir, snapshot, rollbackPrev) {
			res.RolledBack = true
		} else {
			m.triggerAllCoresDown(res.ErrorMessage)
		}
		res.Success = false
		res.LifecycleState = m.GetLifecycleState()
		m.lastResult = res
		return res, err
	}

	m.currentProc = cmd.Process
	done := make(chan struct{})
	m.procDone = done
	log.Printf("🚀 [Engine] Core engine %s started with PID %d", target, cmd.Process.Pid)

	netutil.SafeGo("WaitEngineProcess", func() {
		m.waitEngineProcess(target, cmd, pipeWG, done)
	})
	dStart := time.Since(tStartStart).Milliseconds()

	// Step 6: Active Health Probe (verify Clash API readiness within 3s)
	tProbeStart := time.Now()
	if !m.probeCoreHealth(target, 3*time.Second) {
		detail := m.summarizeRecentStderr()
		if detail != "" {
			res.ErrorMessage = fmt.Sprintf("core %s failed liveness health check (%s); network rolled back to %s", target, detail, fromEngine)
			m.log("ERROR", "ENGINE", fmt.Sprintf("❌ 核心 %s 启动后健康探针未就绪: %s", target, detail))
		} else {
			res.ErrorMessage = fmt.Sprintf("core %s failed liveness health check; network rolled back to %s", target, fromEngine)
		}
		m.setLastCoreError(res.ErrorMessage)
		log.Printf("🚨 [Engine] Target core %s failed health probe after launch! Triggering self-healing rollback to %s...", target, fromEngine)
		m.stopCurrentCore(binName)
		if len(waitPorts) > 0 && !m.waitForPortsRelease(waitPorts, 1500*time.Millisecond) {
			log.Printf("⚠️ [Engine] Timeout waiting for failed target %s ports %v release before rollback", target, waitPorts)
		}
		if fromEngine != target {
			restoreTargetConfigFile()
		}
		var rollbackPrev []byte
		if fromEngine == target {
			rollbackPrev = prevConfigBytes
		}
		if fromEngine != "" && m.rollback(fromEngine, etcDir, snapshot, rollbackPrev) {
			res.RolledBack = true
		} else {
			m.triggerAllCoresDown(res.ErrorMessage)
		}
		res.Success = false
		res.LifecycleState = m.GetLifecycleState()
		m.lastResult = res
		return res, fmt.Errorf("%s", res.ErrorMessage)
	}
	dProbe := time.Since(tProbeStart).Milliseconds()

	// Step 7: Restore node states (asynchronously reconcile via Clash API; target core boots with active snapshot nodes at index 0)
	tRestoreStart := time.Now()
	snapCopy := make(map[string]string, len(snapshot))
	for k, v := range snapshot {
		snapCopy[k] = v
	}
	epochClashAPI := m.clashAPI
	epochClashSecret := ""
	if m.ir != nil {
		epochClashSecret = m.ir.Network.ClashSecret
	}
	netutil.SafeGo("RestoreClashState", func() {
		if !m.isSwitchEpochActive(switchEpoch, target) {
			return
		}
		count := m.restoreClashStateWithMeta(epochClashAPI, epochClashSecret, snapCopy)
		log.Printf("✨ [Engine] Asynchronous proxy state reconciliation completed (%d groups)", count)
	})
	dRestore := time.Since(tRestoreStart).Milliseconds()
	restoredCount := len(snapshot)

	res.RestoredGroups = restoredCount
	res.StopCostMs = dStop
	res.StartupCostMs = dStart
	res.ElapsedMs = time.Since(startTime).Milliseconds()
	res.TotalCostMs = res.ElapsedMs
	if m.ir != nil {
		res.ActiveRules = len(m.ir.Rules)
		m.ir.Meta.ActiveEngine = target
		appliedVer := m.irVersion.Add(1)
		m.appliedIRVersion = appliedVer
		m.precompiledMu.Lock()
		m.precompiledConfig = make(map[schema.EngineType][]byte)
		m.precompiledMu.Unlock()
		if data, mErr := marshalIRForDisk(m.ir); mErr == nil {
			_ = schema.WriteFileAtomicSecure(filepath.Join(layout.DataDir, "config.ir.json"), data)
		}
	}
	// Immediately persist LKG IR & engine config backup as soon as health probe succeeds
	m.persistLastKnownGoodLocked(layout, target, configFileName, configData)
	configData = nil
	m.activeEngine = target
	m.lastCoreStartUnix.Store(time.Now().UnixMilli())
	m.coreReady.Store(true)
	m.setLifecycleState(LifecycleRunning, fmt.Sprintf("%s 运行就绪", target))
	res.Success = true
	res.LifecycleState = LifecycleRunning
	m.lastResult = res

	// Stage 7.5: Reclaim unused Go heap spans back to OS kernel (maintains ~35MB RSS ceiling)
	m.reclaimOSMemory()

	// Stage 7.6: Flush stale half-open connections via Clash API (epoch-guarded so a subsequent switch is never disturbed)
	netutil.SafeGo("FlushStaleConnectionsAfterSwitch", func() {
		m.flushStaleConnectionsForEpoch(switchEpoch, target, epochClashAPI, epochClashSecret)
	})

	log.Printf("⏱️ [Engine Timing] Snapshot: %dms, Compile: %dms, Write: %dms, DryRun: %dms, Stop: %dms, Start: %dms, Probe: %dms, Restore: %dms -> Total: %dms",
		dSnapshot, dCompile, dWrite, dDry, dStop, dStart, dProbe, dRestore, res.ElapsedMs)

	if fromEngine == target {
		log.Printf("✨ [Engine] In-place configuration hot-reload for %s completed in %d ms (%d groups restored)", target, res.ElapsedMs, restoredCount)
		m.log("INFO", "ENGINE", fmt.Sprintf("✅ 核心 %s 配置热重载完成 (耗时 %d ms, 恢复策略组: %d)", target, res.ElapsedMs, restoredCount))
	} else {
		log.Printf("✨ [Engine] Zero-downtime hot-swap to %s completed in %d ms (%d groups restored)", target, res.ElapsedMs, restoredCount)
		m.log("INFO", "ENGINE", fmt.Sprintf("✅ 双核平滑切换完成: %s ➔ %s (耗时 %d ms, 恢复策略组: %d)", fromEngine, target, res.ElapsedMs, restoredCount))
	}

	select {

	case m.statusCh <- target:

	default:

	}

	netutil.SafeGo("PrewarmEngine", func() { m.prewarmEngineForEpoch(target, switchEpoch) })
	netutil.SafeGo("WarmStandbyConfigs", m.WarmStandbyConfigs)

	return res, nil

}

// prewarmEngine pre-heats active proxy groups immediately after engine start
// to eliminate cold-start TLS latency and ensure instant traffic flow for LAN clients.
func (m *Manager) prewarmEngine(target schema.EngineType) {
	m.prewarmEngineForEpoch(target, m.switchSeq.Load())
}

func (m *Manager) prewarmEngineForEpoch(target schema.EngineType, epoch uint64) {
	if m.stopCh != nil {
		select {
		case <-time.After(150 * time.Millisecond):
		case <-m.stopCh:
			return
		}
	} else {
		time.Sleep(150 * time.Millisecond)
	}

	if !m.isSwitchEpochActive(epoch, target) {
		return
	}

	clashAPI, clashSecret, tunIface := m.snapshotNetMeta()

	// In Linux environments (PVE LXC / Container / Host), ensure Fake-IP route 198.18.0.0/15 dev cubex-tun is active
	// Serialized under conntrackExecMu and guarded by switch epoch to eliminate races with concurrent SwitchEngine calls.
	if runtime.GOOS == "linux" {
		m.mu.RLock()
		ipv6Enabled := m.ir != nil && m.ir.Network.IPv6
		m.mu.RUnlock()

		// Make-Before-Break 排空窗口期内严禁清空 conntrack 或覆盖正在排空的旧核 /16 路由
		if !m.hasDrainingSlot() {
			conntrackExecMu.Lock()
			if m.isSwitchEpochActive(epoch, target) {
				_ = exec.Command("ip", "route", "replace", "198.18.0.0/15", "dev", tunIface).Run()
				flushFakeIPConntrackLocked(ipv6Enabled)
			}
			conntrackExecMu.Unlock()
		}
	}

	// 优先从当前 IR 抽取业务策略组进行预热，不写死固定分组名
	var warmGroups []string
	m.mu.RLock()
	if m.ir != nil {
		for _, g := range m.ir.Groups {
			if g.Category == "service" || g.Category == "business" {
				warmGroups = append(warmGroups, g.Name)
				if len(warmGroups) >= 4 {
					break
				}
			}
		}
	}
	m.mu.RUnlock()
	if len(warmGroups) == 0 {
		warmGroups = []string{"🌐 国外流量", "YouTube", "Google", "AI"}
	}

	testURL := "https://www.gstatic.com/generate_204"
	if config.GlobalRuntimeSpec != nil && len(config.GlobalRuntimeSpec.ProbeURLs) > 0 {
		testURL = config.GlobalRuntimeSpec.ProbeURLs[0]
	}

	for _, g := range warmGroups {
		if !m.isSwitchEpochActive(epoch, target) {
			return
		}

		escaped := url.PathEscape(g)

		// 1. Warm specific proxy

		uProxy := fmt.Sprintf("%s/proxies/%s/delay?url=%s&timeout=2000", clashAPI, escaped, url.QueryEscape(testURL))

		ctx, cancel := context.WithTimeout(context.Background(), 2200*time.Millisecond)

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, uProxy, nil)

		if err == nil {

			if clashSecret != "" {

				req.Header.Set("Authorization", "Bearer "+clashSecret)

			}

			resp, err := m.httpClient.Do(req)

			if err == nil {

				netutil.DrainAndCloseBody(resp)

			}

		}

		cancel()

		// 2. Pre-warm entire group (keep-fixed=true preserves fixed/manual node selection on Mihomo v1.19.36+)

		uGroup := fmt.Sprintf("%s/group/%s/delay?url=%s&timeout=2000&keep-fixed=true", clashAPI, escaped, url.QueryEscape(testURL))

		ctx2, cancel2 := context.WithTimeout(context.Background(), 2200*time.Millisecond)

		req2, err2 := http.NewRequestWithContext(ctx2, http.MethodGet, uGroup, nil)

		if err2 == nil {

			if clashSecret != "" {

				req2.Header.Set("Authorization", "Bearer "+clashSecret)

			}

			resp2, err2 := m.httpClient.Do(req2)

			if err2 == nil {

				netutil.DrainAndCloseBody(resp2)

			}

		}

		cancel2()

	}

	runtime.GC()
	debug.FreeOSMemory()

}

// StartSupervisor runs the 2.5s periodic health heartbeat & auto-healing state machine
func (m *Manager) StartSupervisor() {
	netutil.SafeGo("EngineSupervisor", func() {
		ticker := time.NewTicker(2500 * time.Millisecond)
		defer ticker.Stop()
		var healthyConsecutive int

		for {
			select {
			case <-m.stopCh:
				return
			case <-ticker.C:
				m.mu.RLock()
				stopping := m.stopping
				active := m.activeEngine
				proc := m.currentProc
				procDone := m.procDone
				clashAPI := m.clashAPI
				probeEpoch := m.switchSeq.Load()
				m.mu.RUnlock()

				if stopping || m.stoppingFlag.Load() {
					return
				}
				if m.switching.Load() || m.IsSwitchingInGracePeriod() {
					continue
				}
				if m.IsCircuitBroken() {
					continue
				}
				if active == "" || proc == nil || !m.coreReady.Load() {
					continue
				}

				// 1. Process Liveness Check
				isAlive := true
				if runtime.GOOS != "windows" {
					if err := proc.Signal(syscall.Signal(0)); err != nil {
						isAlive = false
					}
				}

				// 2. Health API Probe
				if isAlive {
					isAlive = m.probeCoreHealthFor(proc, procDone, active, clashAPI, 1200*time.Millisecond)
				}

				if !isAlive {
					// Re-check epoch & switch state under lock: if an intentional SwitchEngine/reload/Stop occurred
					// while probeCoreHealthFor was in flight, do NOT misclassify it as a crash or trigger failover!
					m.mu.Lock()
					if m.stopping || m.stoppingFlag.Load() || m.switching.Load() || m.IsSwitchingInGracePeriod() ||
						m.switchSeq.Load() != probeEpoch || m.currentProc != proc || m.activeEngine != active || !m.coreReady.Load() {
						m.mu.Unlock()
						continue
					}
					healthyConsecutive = 0
					m.crashCount++
					count := m.crashCount
					m.mu.Unlock()

					pid := 0
					if proc != nil {
						pid = proc.Pid
					}

					m.log("WARN", "SUPERVISOR", fmt.Sprintf("🚨 核心 %s (PID %d) 异常退出或无响应 (故障计数: %d)", active, pid, count))
					log.Printf("🚨 [Supervisor] Detected active engine %s (PID %d) unhealthy/crashed! (Crash count: %d)", active, pid, count)

					standby := schema.EngineSingbox
					if active == schema.EngineSingbox {
						standby = schema.EngineMihomo
					}

					m.runSupervisorFailover(active, standby, count)
				} else {
					if m.switching.Load() || m.switchSeq.Load() != probeEpoch {
						continue
					}
					healthyConsecutive++

					if healthyConsecutive >= 10 { // 25s continuous healthy operation
						m.mu.Lock()
						if m.crashCount > 0 {
							m.crashCount = 0
						}
						m.mu.Unlock()

						m.clearFailoverHistory()

						if healthyConsecutive%24 == 0 { // Snapshot last-known-good every ~60s of healthy operation
							m.saveLastKnownGoodConfig()
						}

						if healthyConsecutive%6 == 0 { // Audit dead-node circuit breaker every ~15s
							m.PatrolCircuitBreaker()
						}
					}
				}

			}

		}

	})

}

func (m *Manager) saveLastKnownGoodConfig() {
	if m.workDir == "" || m.stoppingFlag.Load() || m.switching.Load() {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping || m.switching.Load() || !m.coreReady.Load() || m.ir == nil {
		return
	}
	// Never overwrite last-known-good with an unvalidated UpdateIR that has not yet passed SwitchEngine
	if m.appliedIRVersion != m.irVersion.Load() {
		return
	}
	layout := m.storageLayout()
	dst := filepath.Join(layout.DataDir, "config.last-known-good.json")
	cloned := m.ir.Clone()
	if m.activeEngine != "" {
		cloned.Meta.ActiveEngine = m.activeEngine
	}
	if data, err := json.MarshalIndent(cloned, "", "  "); err == nil && len(data) > 0 {
		_ = os.MkdirAll(layout.DataDir, 0700)
		_ = schema.WriteFileAtomicSecure(dst, data)
		m.lastKnownGoodIR = cloned
	}
}

// GetLastKnownGoodTime returns when the last known good snapshot was persisted.
func (m *Manager) GetLastKnownGoodTime() string {
	layout := m.storageLayout()
	dst := filepath.Join(layout.DataDir, "config.last-known-good.json")
	if info, err := os.Stat(dst); err == nil {
		return info.ModTime().Format("2006-01-02 15:04:05")
	}
	return "就绪保护中"
}

// PatrolCircuitBreaker audits all Selector groups in Clash API (127.0.0.1:9090).

// If any group is statically locked to a single concrete node that has timed out (Delay <= 0)

// or failed health checks, it automatically triggers a circuit-breaker to safely fall back to an active dynamic group.

func (m *Manager) PatrolCircuitBreaker() int {
	if m.stoppingFlag.Load() || m.switching.Load() || m.IsSwitchingInGracePeriod() {
		return 0
	}
	patrolEpoch := m.switchSeq.Load()
	clashAPI, clashSecret, _ := m.snapshotNetMeta()
	apiClient := clashapi.NewClient(clashAPI, clashSecret, m.httpClient)

	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()

	proxies, err := apiClient.GetProxies(ctx)
	if err != nil {
		return 0
	}

	healedCount := 0
	globalPhysicalCount := countGlobalPhysicalNodes(proxies)
	proxyMode := schema.ModeRule
	m.mu.RLock()
	if m.ir != nil && m.ir.Meta.ProxyMode != "" {
		proxyMode = m.ir.Meta.ProxyMode
	}
	m.mu.RUnlock()

	isSafeTarget := func(name string) bool {
		return strings.Contains(name, "自动") || strings.Contains(name, "故转") ||
			strings.Contains(name, "容灾") || name == "DIRECT" || name == "REJECT" || name == "block"
	}

	for grpName, grp := range proxies {
		if strings.EqualFold(grpName, "GLOBAL") && proxyMode != schema.ModeGlobal {
			continue
		}
		if grp.Type != "Selector" || grp.Now == "" || isSafeTarget(grp.Now) {
			continue
		}

		// grp.Now is a single physical node (e.g. "[HHost-JP] xtls-reality"). Skip nested groups and built-in targets.
		nodeInfo, exists := proxies[grp.Now]
		if !exists || len(nodeInfo.All) > 0 || isVirtualOrBuiltInProxy(grp.Now, nodeInfo.Type) {
			continue
		}

		isDead := false
		lastDelay := 0
		if len(nodeInfo.History) > 0 {
			lastDelay = nodeInfo.History[len(nodeInfo.History)-1].Delay
			if lastDelay <= 0 || lastDelay >= 7500 {
				isDead = true
			}
		}

		if isDead {
			if globalPhysicalCount <= 1 {
				m.logCircuitHoldOnce(grpName, grp.Now, fmt.Sprintf("智能熔断: 策略组 [%s] 节点 [%s] 异常(%dms)，但全局仅配置 %d 个有效物理节点，禁止切入空分组或 DIRECT，原地保留等待主路由/外网恢复", grpName, grp.Now, lastDelay, globalPhysicalCount))
				continue
			}

			// Find optimal non-empty fallback dynamic target from grp.All
			fallbackTarget := selectCircuitBreakerFallback(proxies, grp.All, grp.Now)
			if fallbackTarget == "" {
				m.logCircuitHoldOnce(grpName, grp.Now, fmt.Sprintf("智能熔断: 策略组 [%s] 节点 [%s] 异常(%dms)，备选自动/容灾分组均为空或无其他可用物理节点，原地保留等待主路由/外网恢复", grpName, grp.Now, lastDelay))
				continue
			}

			if fallbackTarget != grp.Now {
				if m.stoppingFlag.Load() || m.switching.Load() || m.switchSeq.Load() != patrolEpoch {
					return healedCount
				}
				ctxPut, cancelPut := context.WithTimeout(context.Background(), 1500*time.Millisecond)
				sErr := apiClient.SwitchProxy(ctxPut, grpName, fallbackTarget)
				cancelPut()
				if sErr != nil {
					continue
				}

				m.mu.Lock()
				if m.stopping || m.switching.Load() || m.switchSeq.Load() != patrolEpoch {
					m.mu.Unlock()
					return healedCount
				}
				if m.ir != nil {
					for i := range m.ir.Groups {
						if m.ir.Groups[i].Name == grpName {
							m.ir.Groups[i].Now = fallbackTarget
							break
						}
					}
					wasApplied := m.appliedIRVersion == m.irVersion.Load()
					newVer := m.irVersion.Add(1)
					if wasApplied {
						m.appliedIRVersion = newVer
					}
					m.precompiledMu.Lock()
					m.precompiledConfig = make(map[schema.EngineType][]byte)
					m.precompiledMu.Unlock()
					if data, err := marshalIRForDisk(m.ir); err == nil {
						_ = schema.WriteFileAtomicSecure(filepath.Join(m.storageLayout().DataDir, "config.ir.json"), data)
					}
				}
				m.mu.Unlock()

				healedCount++
				log.Printf("[CircuitBreaker] 策略组 [%s] 节点 [%s] 延迟异常(%dms)，已触发智能熔断回退至 [%s]！", grpName, grp.Now, lastDelay, fallbackTarget)
				m.log("WARN", "HA", fmt.Sprintf("智能熔断: 策略组 [%s] 单节点 [%s] 异常不可达，已静默回退至 [%s]", grpName, grp.Now, fallbackTarget))
			}
		}
	}

	return healedCount
}

// StartEndToEndWatchdog periodically verifies actual outbound data flow through the proxy.
// If the local core is unresponsive or both proxy and domestic paths stall, it auto-switches to the standby engine;
// if the core Clash API & domestic network are healthy while only proxy targets time out, it avoids unnecessary kernel thrashing.
func (m *Manager) StartEndToEndWatchdog() {
	netutil.SafeGo("EngineE2EWatchdog", func() {
		select {
		case <-m.stopCh:
			return
		case <-time.After(45 * time.Second):
		}

		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		var failCount int

		for {
			select {
			case <-m.stopCh:
				return
			case <-ticker.C:
				m.mu.RLock()
				stopping := m.stopping
				active := m.activeEngine
				ir := m.ir.Clone()
				proc := m.currentProc
				procDone := m.procDone
				clashAPI := m.clashAPI
				probeEpoch := m.switchSeq.Load()
				m.mu.RUnlock()

				if stopping || m.stoppingFlag.Load() {
					return
				}
				if m.switching.Load() || m.IsSwitchingInGracePeriod() {
					continue
				}
				if m.IsCircuitBroken() {
					continue
				}
				if active == "" || ir == nil || len(ir.Proxies) == 0 {
					continue
				}
				if shouldSkipWatchdogProbe(ir, time.Now().Unix()) {
					failCount = 0
					continue
				}

				proxyURL, err := url.Parse(config.ResolveMixedProxyURL(ir.Network.MixedPort))
				if err != nil {
					continue
				}

				probeURLs := []string{"https://www.gstatic.com/generate_204", "http://cp.cloudflare.com/generate_204"}
				if config.GlobalRuntimeSpec != nil && len(config.GlobalRuntimeSpec.ProbeURLs) > 0 {
					probeURLs = config.GlobalRuntimeSpec.ProbeURLs
				}

				transport := &http.Transport{
					Proxy: http.ProxyURL(proxyURL),
					DialContext: (&net.Dialer{
						Timeout: 4 * time.Second,
					}).DialContext,
					ResponseHeaderTimeout: 4 * time.Second,
					DisableKeepAlives:     true,
				}
				client := &http.Client{
					Transport: transport,
					Timeout:   5 * time.Second,
				}

				ok := false
				for _, targetURL := range probeURLs {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
					if rErr == nil {
						resp, dErr := client.Do(req)
						if dErr == nil {
							netutil.DrainAndCloseBody(resp)
							if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
								ok = true
							}
						}
					}
					cancel()
					if ok {
						break
					}
				}
				transport.CloseIdleConnections()

				if m.stoppingFlag.Load() || m.switching.Load() || m.IsSwitchingInGracePeriod() || m.switchSeq.Load() != probeEpoch {
					continue
				}

				if ok {
					if failCount > 0 {
						m.log("INFO", "WATCHDOG", fmt.Sprintf("✅ 国际分流业务链路恢复畅通 (引擎: %s)", active))
					}
					failCount = 0
				} else {
					failCount++
					m.log("WARN", "WATCHDOG", fmt.Sprintf("⚠️ 国际分流业务链路探测超时 (引擎: %s, 连续失败: %d/6)", active, failCount))

					if failCount >= 3 {
						// 区分“内核/本地代理端口挂死”与“仅上游节点全灭”：
						// 仅当 coreAlive == true && domesticOK == true 时确认系上游全灭，
						// 先触发 onUpstreamStall 交由 EWMA/跨区逃生处理；连续 6 次仍超限时抑制无效乒乓切核并告警；
						// 若内核进程崩坏或 Clash API/MixedPort 失联（coreAlive == false），立即触发 SwitchEngine 切核自愈。
						coreAlive := m.probeCoreHealthForWithPorts(proc, procDone, active, clashAPI, ir.Network.ClashSecret, ir.Network.MixedPort, 800*time.Millisecond)
						domesticOK := probeDirectConnectivity()
						action := decideWatchdogTimeoutAction(failCount, coreAlive, domesticOK)
						switch action {
						case "wan_down_hold":
							if failCount == 3 || failCount >= 6 {
								m.log("WARN", "WATCHDOG", "⚠️ 检测到国内直连也不可达（疑似 WAN 断网），保持当前引擎不切换、不改动规则")
							}
							if failCount >= 6 {
								failCount = 0
							}
							continue
						case "upstream_stall":
							m.cbMu.RLock()
							upCb := m.onUpstreamStall
							m.cbMu.RUnlock()
							if upCb != nil {
								upCb(active, fmt.Sprintf("连续 %d 次代理探测超时，内核接口与直连正常", failCount))
							}
							continue
						case "suppress_switch":
							failCount = 0
							m.cbMu.RLock()
							upCb := m.onUpstreamStall
							m.cbMu.RUnlock()
							if upCb != nil {
								upCb(active, "连续 6 次代理探测超时，内核与直连正常，抑制双核轮切并尝试跨区逃生")
							}
							m.log("WARN", "WATCHDOG", "⚠️ 当前为上游选定节点/地区全灭所致，非内核故障，已暂停双核轮切，请在策略组切换可用地区或更新订阅")
							continue
						}

						failCount = 0
						standby := schema.EngineSingbox
						if active == schema.EngineSingbox {
							standby = schema.EngineMihomo
						}
						m.log("WARN", "SUPERVISOR", fmt.Sprintf("🚨 核心 %s 链路连续异常，触发容灾热切换 ➔ %s...", active, standby))
						if res, err := m.SwitchEngine(standby); err == nil {
							m.log("INFO", "SUPERVISOR", fmt.Sprintf("✅ 业务假死容灾自愈完成: 已切换至 %s (耗时 %d ms)", standby, res.ElapsedMs))
						}
					}
				}
			}
		}
	})
}

func shouldSkipWatchdogProbe(ir *schema.ConfigIR, nowUnix int64) bool {
	if ir == nil {
		return true
	}
	if ir.Meta.ProxyMode == schema.ModeDirect {
		return true
	}
	if ir.Meta.DirectUntilUnix > nowUnix {
		return true
	}
	if ir.FamilyScenes != nil && ir.FamilyScenes.NewDevicesDefaultDirect {
		hasProxied := false
		for _, p := range ir.DevicePolicies {
			mode := strings.ToLower(strings.TrimSpace(p.Mode))
			if mode == "proxy" || mode == "media" || mode == "node" || (mode == "rule" && !p.BypassAdblock) {
				hasProxied = true
				break
			}
			if strings.TrimSpace(p.BoundNode) != "" && mode != "bypass" && mode != "direct" {
				hasProxied = true
				break
			}
		}
		if !hasProxied {
			return true
		}
	}
	return false
}

func decideWatchdogTimeoutAction(failCount int, coreAlive, domesticOK bool) string {
	if failCount < 3 {
		return "none"
	}
	if !coreAlive {
		return "switch_engine"
	}
	if !domesticOK {
		return "wan_down_hold"
	}
	if failCount < 6 {
		return "upstream_stall"
	}
	return "suppress_switch"
}

func probeDirectConnectivity() bool {
	for _, addr := range []string{"223.5.5.5:53", "119.29.29.29:53"} {
		c, err := net.DialTimeout("tcp", addr, 800*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return true
		}
	}
	return false
}

// IsSwitchingInGracePeriod checks if an intentional core switch is currently in progress within the 1500ms grace window.
func (m *Manager) IsSwitchingInGracePeriod() bool {
	deadline := m.switchingGraceDeadline.Load()
	return deadline > 0 && time.Now().UnixNano() < deadline
}

// SetSwitchingGraceDeadline explicitly sets a switching grace deadline (useful for testing and deterministic timeout control).
func (m *Manager) SetSwitchingGraceDeadline(deadline time.Time) {
	m.switchingGraceDeadline.Store(deadline.UnixNano())
}

// flushConnectionsDirect sends a bounded DELETE /connections to the specified Clash API endpoint.
// Safe to invoke while holding m.mu because it does not re-acquire manager locks.
func (m *Manager) flushConnectionsDirect(clashAPI, secret string, timeout time.Duration) {
	if strings.TrimSpace(clashAPI) == "" {
		return
	}
	if timeout <= 0 {
		timeout = 250 * time.Millisecond
	}
	apiClient := clashapi.NewClient(clashAPI, secret, m.httpClient)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := apiClient.DeleteAllConnections(ctx); err == nil {
		log.Printf("🧹 [Engine] Flushed active connections via Clash API (%s)", apiClient.BaseURL)
	}
}

// purgeTargetStaleFakeIPCache removes the dormant target core's persistent Fake-IP cache DB
// (Mihomo cache.db or sing-box singbox_cache.db) during cross-engine hot-swaps so stale mappings
// from earlier sessions cannot poison freshly switched traffic.
func purgeTargetStaleFakeIPCache(etcDir string, target schema.EngineType) []string {
	if strings.TrimSpace(etcDir) == "" {
		return nil
	}
	var baseNames []string
	switch schema.NormalizeEngineType(target) {
	case schema.EngineMihomo:
		baseNames = []string{"cache.db", "cache.db-wal", "cache.db-shm"}
	case schema.EngineSingbox:
		baseNames = []string{
			"singbox_cache.db", "singbox_cache.db-wal", "singbox_cache.db-shm",
			"singbox_cache.slot-a.db", "singbox_cache.slot-a.db-wal", "singbox_cache.slot-a.db-shm",
			"singbox_cache.slot-b.db", "singbox_cache.slot-b.db-wal", "singbox_cache.slot-b.db-shm",
		}
	default:
		return nil
	}
	var removed []string
	searchDirs := []string{etcDir}
	if rtDir, isTmpfs := config.ResolveRuntimeTmpfsDir(etcDir); isTmpfs {
		searchDirs = append(searchDirs, filepath.Join(rtDir, "cache"))
	}
	for _, dir := range searchDirs {
		for _, name := range baseNames {
			full := filepath.Join(dir, name)
			if err := os.Remove(full); err == nil {
				removed = append(removed, name)
			}
		}
	}
	return removed
}

// prepareMihomoTmpfsCacheDB 在 Linux (>256MB 且 /run/cubex 可用空间 >=32MiB) 时将 Mihomo 的 etc/cache.db 软链至 /run/cubex/cache/cache.db，减少闪存写磨损
func prepareMihomoTmpfsCacheDB(etcDir string) {
	if runtime.GOOS != "linux" || strings.TrimSpace(etcDir) == "" {
		return
	}
	ramMB := perf.DetectTotalRAMMb()
	cacheDir, useTmpfs, _ := config.ResolveCacheDBPolicy(etcDir, ramMB)
	if !useTmpfs || cacheDir == "" || cacheDir == etcDir {
		return
	}
	_ = os.MkdirAll(cacheDir, 0755)
	target := filepath.Join(cacheDir, "cache.db")
	linkPath := filepath.Join(etcDir, "cache.db")
	if fi, err := os.Lstat(linkPath); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			if dest, rErr := os.Readlink(linkPath); rErr == nil && dest == target {
				return
			}
			_ = os.Remove(linkPath)
		} else {
			// 若已有旧版闪存 cache.db，移除并切换至 tmpfs 软链，避免双写闪存
			_ = os.Remove(linkPath)
		}
	}
	_ = os.Symlink(target, linkPath)
}

// flushFakeIPConntrack clears stale Linux netfilter conntrack entries targeting or sourced from
// the dual-core Fake-IP supernet (198.18.0.0/15, and fc00::/18 when IPv6 is enabled).
// Serialized via conntrackExecMu to prevent netlink races between SwitchEngine and background prewarm/reload tasks.
func flushFakeIPConntrack(ipv6Enabled bool) {
	if runtime.GOOS != "linux" {
		return
	}
	conntrackExecMu.Lock()
	defer conntrackExecMu.Unlock()
	flushFakeIPConntrackLocked(ipv6Enabled)
}

func flushFakeIPConntrackLocked(ipv6Enabled bool) {
	if runtime.GOOS != "linux" {
		return
	}
	runWithTimeout := func(args ...string) {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		_ = exec.CommandContext(ctx, "conntrack", args...).Run()
	}
	runWithTimeout("-D", "-d", "198.18.0.0/15")
	runWithTimeout("-D", "-s", "198.18.0.0/15")
	if ipv6Enabled {
		runWithTimeout("-f", "ipv6", "-D", "-d", "fc00::/18")
		runWithTimeout("-f", "ipv6", "-D", "-s", "fc00::/18")
	}
}

// flushStaleConnectionsAfterSwitch cleans up stale half-open connections in the kernel after an engine switch,
// so client browsers immediately re-resolve and connect with the new core's Fake-IP pool.
func (m *Manager) flushStaleConnectionsAfterSwitch() {
	if !m.coreReady.Load() || m.switching.Load() || m.stoppingFlag.Load() {
		return
	}
	clashAPI, secret, _ := m.snapshotNetMeta()
	m.flushConnectionsDirect(clashAPI, secret, 1*time.Second)
}

func (m *Manager) flushStaleConnectionsForEpoch(epoch uint64, target schema.EngineType, clashAPI, secret string) {
	if !m.isSwitchEpochActive(epoch, target) {
		return
	}
	m.flushConnectionsDirect(clashAPI, secret, 1*time.Second)
}

type clashProxyEntry = clashapi.ProxyEntry

func isVirtualOrBuiltInProxy(name, typ string) bool {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "", "DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE", "GLOBAL", "BLOCK", "DNS-OUT":
		return true
	}
	if schema.IsInformationalOrInvalidNode(name) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "", "selector", "urltest", "url-test", "fallback", "loadbalance", "load-balance", "relay",
		"direct", "reject", "rejectdrop", "reject-drop", "block", "pass", "compatible", "dns", "unknown":
		return true
	}
	return false
}

func collectValidPhysicalNodes(proxies map[string]clashProxyEntry, target string, visited map[string]bool) []string {
	if target == "" || visited[target] {
		return nil
	}
	visited[target] = true

	entry, ok := proxies[target]
	if !ok {
		return nil
	}
	if len(entry.All) == 0 {
		if isVirtualOrBuiltInProxy(target, entry.Type) {
			return nil
		}
		return []string{target}
	}

	var out []string
	seen := make(map[string]bool)
	for _, member := range entry.All {
		for _, node := range collectValidPhysicalNodes(proxies, member, visited) {
			if !seen[node] {
				seen[node] = true
				out = append(out, node)
			}
		}
	}
	return out
}

func countGlobalPhysicalNodes(proxies map[string]clashProxyEntry) int {
	count := 0
	for name, entry := range proxies {
		if len(entry.All) == 0 && !isVirtualOrBuiltInProxy(name, entry.Type) {
			count++
		}
	}
	return count
}

func groupHasUsableAlternative(proxies map[string]clashProxyEntry, candidate, currentDead string) bool {
	if candidate == "" || candidate == currentDead || schema.IsInformationalOrInvalidNode(candidate) {
		return false
	}
	nodes := collectValidPhysicalNodes(proxies, candidate, make(map[string]bool))
	for _, n := range nodes {
		if n != currentDead {
			return true
		}
	}
	return false
}

func selectCircuitBreakerFallback(proxies map[string]clashProxyEntry, candidates []string, currentDead string) string {
	tiers := []func(string) bool{
		func(c string) bool { return strings.Contains(c, "自动") },
		func(c string) bool { return strings.Contains(c, "故转") || strings.Contains(c, "容灾") },
		func(c string) bool { return c == "🌐 国外流量" },
	}
	for _, matchTier := range tiers {
		for _, candidate := range candidates {
			if matchTier(candidate) && groupHasUsableAlternative(proxies, candidate, currentDead) {
				return candidate
			}
		}
	}
	return ""
}

func (m *Manager) logCircuitHoldOnce(grpName, nodeName, msg string) {
	key := grpName + "|" + nodeName
	now := time.Now()
	m.faultMu.Lock()
	if m.circuitHoldLogAt == nil {
		m.circuitHoldLogAt = make(map[string]time.Time)
	}
	last, exists := m.circuitHoldLogAt[key]
	if exists && now.Sub(last) < 60*time.Second {
		m.faultMu.Unlock()
		return
	}
	m.circuitHoldLogAt[key] = now
	m.faultMu.Unlock()

	log.Print(msg)
	m.log("WARN", "HA", msg)
}
