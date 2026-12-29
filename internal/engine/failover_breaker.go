package engine

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

const (
	defaultFailoverCircuitWindow      = 60 * time.Second
	defaultFailoverCircuitMaxFailures = 4
	maxCoreDiagnosticLines            = 12
)

// EngineFaultStatus captures observable engine failure and circuit-breaker telemetry.
type EngineFaultStatus struct {
	CircuitBroken       bool               `json:"circuit_broken"`
	CircuitBrokenReason string             `json:"circuit_broken_reason,omitempty"`
	CircuitBrokenAt     string             `json:"circuit_broken_at,omitempty"`
	LastCoreError       string             `json:"last_core_error,omitempty"`
	TunReady            bool               `json:"tun_ready"`
	TunDetail           string             `json:"tun_detail,omitempty"`
	FailureCount        int                `json:"failure_count"`
	LifecycleState      CoreLifecycleState `json:"lifecycle_state,omitempty"`
	LifecycleDetail     string             `json:"lifecycle_detail,omitempty"`
}

// GetEngineFaultStatus returns a thread-safe snapshot of engine circuit-breaker, recent stderr, and TUN preflight status.
func (m *Manager) GetEngineFaultStatus() EngineFaultStatus {
	tunOK, tunMsg := CheckTunDevice()
	lc := m.GetLifecycleSnapshot()

	m.faultMu.Lock()
	broken := m.circuitBroken
	reason := m.circuitBrokenReason
	brokenAt := m.circuitBrokenAt
	lastErr := m.lastCoreError
	failCnt := len(m.failoverHistory)
	m.faultMu.Unlock()

	st := EngineFaultStatus{
		CircuitBroken:       broken,
		CircuitBrokenReason: reason,
		LastCoreError:       lastErr,
		TunReady:            tunOK,
		TunDetail:           tunMsg,
		FailureCount:        failCnt,
		LifecycleState:      lc.State,
		LifecycleDetail:     lc.Detail,
	}
	if !brokenAt.IsZero() {
		st.CircuitBrokenAt = brokenAt.Format(time.RFC3339)
	}
	return st
}

// IsCircuitBroken reports whether automatic dual-engine failover has tripped its circuit breaker.
func (m *Manager) IsCircuitBroken() bool {
	m.faultMu.Lock()
	defer m.faultMu.Unlock()
	return m.circuitBroken
}

// ResetCircuitBreaker clears any tripped dual-engine circuit breaker and failure window.
func (m *Manager) ResetCircuitBreaker() {
	m.faultMu.Lock()
	m.circuitBroken = false
	m.circuitBrokenReason = ""
	m.circuitBrokenAt = time.Time{}
	m.failoverHistory = nil
	m.faultMu.Unlock()

	if m.IsCoreReady() {
		m.setLifecycleState(LifecycleRunning, "熔断已复位")
	} else {
		m.setLifecycleState(LifecycleStopped, "熔断已复位，待启动")
	}
}

func (m *Manager) clearFailoverHistory() {
	m.faultMu.Lock()
	if !m.circuitBroken && len(m.failoverHistory) > 0 {
		m.failoverHistory = nil
	}
	m.faultMu.Unlock()
}

func (m *Manager) setLastCoreError(msg string) {
	trimmed := strings.TrimSpace(msg)
	if trimmed == "" {
		return
	}
	m.faultMu.Lock()
	m.lastCoreError = trimmed
	m.faultMu.Unlock()
}

func isRoutineTrafficLogLine(low string) bool {
	return strings.Contains(low, "outbound connection to ") ||
		strings.Contains(low, "inbound connection from ") ||
		strings.Contains(low, "inbound/tun") && strings.Contains(low, "open connection") ||
		strings.Contains(low, "outbound/direct") && strings.Contains(low, "connection") ||
		strings.Contains(low, "dns: match ") ||
		strings.Contains(low, "dns: lookup succeed")
}

func isHighSignalCoreDiagLine(pipeType, low string) bool {
	if isRoutineTrafficLogLine(low) && !strings.Contains(low, "error") && !strings.Contains(low, "fatal") && !strings.Contains(low, "panic") {
		return false
	}
	if strings.Contains(low, "fatal") ||
		strings.Contains(low, "panic") ||
		strings.Contains(low, "error") ||
		strings.Contains(low, "failed") ||
		strings.Contains(low, "permission denied") ||
		strings.Contains(low, "operation not permitted") ||
		strings.Contains(low, "address already in use") ||
		strings.Contains(low, "bind:") ||
		strings.Contains(low, "listen") ||
		strings.Contains(low, "microarchitecture") ||
		strings.Contains(low, "exec format error") ||
		strings.Contains(low, "no such file") ||
		strings.Contains(low, "bbolt") ||
		strings.Contains(low, "deprecated") ||
		strings.Contains(low, "invalid") ||
		strings.Contains(low, "unable to") {
		return true
	}
	return pipeType == "stderr" && strings.Contains(low, "tun")
}

// TranslateCoreErrorToChinese 将内核启动/探针失败时的原始日志提纯并附带大白话中文归因
func TranslateCoreErrorToChinese(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "新核未在规定时间内就绪（未捕获到有效错误日志，可能被内存或系统资源限制中止）"
	}
	low := strings.ToLower(trimmed)
	var reason string
	switch {
	case strings.Contains(low, "address already in use") || strings.Contains(low, "bind:"):
		reason = "监听端口被占用（旧内核或宿主进程未及时释放端口）"
	case strings.Contains(low, "permission denied") || strings.Contains(low, "operation not permitted") || strings.Contains(low, "cap_net_admin"):
		reason = "系统权限不足（缺少 NET_ADMIN 权限或 /dev/net/tun 设备不可用）"
	case strings.Contains(low, "bbolt") || strings.Contains(low, "resource temporarily unavailable") || (strings.Contains(low, ".db") && strings.Contains(low, "timeout")):
		reason = "缓存数据库文件锁冲突（singbox_cache.db / cache.db 被旧进程占用）"
	case strings.Contains(low, "exec format error") || strings.Contains(low, "cannot execute binary file") || strings.Contains(low, "microarchitecture"):
		reason = "下载的内核二进制与当前设备 CPU 架构不兼容"
	case strings.Contains(low, "no such file") && (strings.Contains(low, ".srs") || strings.Contains(low, ".mrs") || strings.Contains(low, "rule_set") || strings.Contains(low, "rule-providers")):
		reason = "规则集文件（.srs/.mrs）缺失，请先执行一次【一键自愈与规则加固】"
	case strings.Contains(low, "decode") || strings.Contains(low, "unknown field") || strings.Contains(low, "unmarshal") || strings.Contains(low, "invalid"):
		reason = "生成的配置文件语法或字段与该内核版本不兼容"
	case strings.Contains(low, "tun") && (strings.Contains(low, "busy") || strings.Contains(low, "failed") || strings.Contains(low, "open")):
		reason = "TUN 虚拟网卡创建或打开失败"
	}
	if reason != "" && !strings.Contains(trimmed, reason) {
		return reason + " | 原始诊断: " + trimmed
	}
	return trimmed
}

type coreProcDiag struct {
	mu    sync.Mutex
	lines []string
	fatal []string
}

func (d *coreProcDiag) record(pipeType, cleanLine string) {
	if d == nil {
		return
	}
	line := strings.TrimSpace(cleanLine)
	if line == "" {
		return
	}
	low := strings.ToLower(line)
	if isRoutineTrafficLogLine(low) && !strings.Contains(low, "error") && !strings.Contains(low, "fatal") && !strings.Contains(low, "panic") {
		return
	}
	isSig := isHighSignalCoreDiagLine(pipeType, low)
	d.mu.Lock()
	if isSig {
		d.fatal = append(d.fatal, line)
		if len(d.fatal) > 12 {
			d.fatal = d.fatal[len(d.fatal)-12:]
		}
	} else {
		d.lines = append(d.lines, line)
		if len(d.lines) > maxCoreDiagnosticLines {
			d.lines = d.lines[len(d.lines)-maxCoreDiagnosticLines:]
		}
	}
	d.mu.Unlock()
}

func (d *coreProcDiag) summarize() string {
	if d == nil {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	src := d.fatal
	if len(src) == 0 {
		src = d.lines
	}
	if len(src) == 0 {
		return ""
	}
	start := len(src) - 3
	if start < 0 {
		start = 0
	}
	return strings.Join(src[start:], " | ")
}

func (m *Manager) captureCoreOutput(pipeType, cleanLine string) {
	line := strings.TrimSpace(cleanLine)
	if line == "" {
		return
	}
	low := strings.ToLower(line)
	// 过滤常态业务连接日志（如 outbound connection to ...），防止掩盖新核启动关键故障
	if isRoutineTrafficLogLine(low) && !strings.Contains(low, "error") && !strings.Contains(low, "fatal") && !strings.Contains(low, "panic") {
		return
	}
	isImportant := isHighSignalCoreDiagLine(pipeType, low)

	m.faultMu.Lock()
	m.recentStderr = append(m.recentStderr, line)
	if len(m.recentStderr) > maxCoreDiagnosticLines {
		m.recentStderr = m.recentStderr[len(m.recentStderr)-maxCoreDiagnosticLines:]
	}
	if isImportant {
		m.lastCoreError = line
	}
	m.faultMu.Unlock()
}

func (m *Manager) clearRecentCoreOutput() {
	m.faultMu.Lock()
	m.recentStderr = nil
	m.faultMu.Unlock()
}

func (m *Manager) summarizeRecentStderr() string {
	m.faultMu.Lock()
	defer m.faultMu.Unlock()
	if len(m.recentStderr) == 0 {
		return TranslateCoreErrorToChinese(m.lastCoreError)
	}
	var highSignal []string
	for _, ln := range m.recentStderr {
		if isHighSignalCoreDiagLine("stderr", strings.ToLower(ln)) {
			highSignal = append(highSignal, ln)
		}
	}
	src := highSignal
	if len(src) == 0 {
		src = m.recentStderr
	}
	start := len(src) - 3
	if start < 0 {
		start = 0
	}
	return TranslateCoreErrorToChinese(strings.Join(src[start:], " | "))
}

func (m *Manager) tripFailoverCircuit(reason string) {
	now := time.Now()
	m.faultMu.Lock()
	already := m.circuitBroken
	m.circuitBroken = true
	m.circuitBrokenReason = reason
	m.circuitBrokenAt = now
	m.lastCoreError = reason
	m.faultMu.Unlock()

	m.setLifecycleState(LifecycleDegraded, reason)

	if !already {
		m.log("ERROR", "SUPERVISOR", fmt.Sprintf("🛑 双核灾备保护已触发熔断，停止自动循环切换！原因: %s", reason))
		log.Printf("🛑 [Supervisor] Dual-engine failover circuit breaker TRIPPED: %s", reason)
	}
}

func (m *Manager) recordFailoverFailureAndMaybeTrip(now time.Time, detail string) bool {
	win := m.failoverWindow
	if win <= 0 {
		win = defaultFailoverCircuitWindow
	}
	maxFail := m.failoverMaxFailures
	if maxFail <= 0 {
		maxFail = defaultFailoverCircuitMaxFailures
	}

	m.faultMu.Lock()
	cutoff := now.Add(-win)
	kept := m.failoverHistory[:0]
	for _, ts := range m.failoverHistory {
		if !ts.Before(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	m.failoverHistory = kept
	failCount := len(kept)
	m.faultMu.Unlock()

	if failCount >= maxFail {
		reason := fmt.Sprintf("短时 (%s) 连续发生 %d 次内核异常或切换失败，已中止死循环重试。最后报错: %s", win, failCount, detail)
		m.tripFailoverCircuit(reason)
		return true
	}
	return false
}

func (m *Manager) notifyCrashRecovered(from, to schema.EngineType, detail string) {
	m.cbMu.RLock()
	cb := m.onCrashRecovered
	m.cbMu.RUnlock()
	if cb != nil {
		cb(from, to, detail)
	}
}

// runSupervisorFailover executes one supervisor failure-recovery step and trips the circuit breaker
// immediately if both active and standby engines fail or rapid thrashing exceeds threshold.
func (m *Manager) runSupervisorFailover(active, standby schema.EngineType, count int) {
	if m.IsCircuitBroken() {
		return
	}

	switchFn := m.switchHook
	if switchFn == nil {
		switchFn = m.SwitchEngine
	}

	if count == 1 {
		m.log("INFO", "SUPERVISOR", fmt.Sprintf("🛡️ 自愈中枢正在极速重启核心 %s...", active))
		if _, err := switchFn(active); err == nil {
			m.log("INFO", "SUPERVISOR", fmt.Sprintf("✅ 核心 %s 快速复位自愈成功", active))
			log.Printf("✅ [Supervisor] Successfully revived engine %s on quick restart", active)
			m.notifyCrashRecovered(active, active, fmt.Sprintf("核心 %s 瞬时故障已快速复位自愈", active))
			m.recordFailoverFailureAndMaybeTrip(time.Now(), fmt.Sprintf("%s 发生瞬时故障并快速复位", active))
			return
		} else {
			m.log("WARN", "SUPERVISOR", fmt.Sprintf("⚠️ 核心 %s 快速复位失败 (%v)，尝试切换至备用核心 %s...", active, err, standby))
			res, sErr := switchFn(standby)
			if sErr == nil {
				m.log("INFO", "SUPERVISOR", fmt.Sprintf("✅ 容灾切换成功: 当前主控平滑降级至 %s (耗时 %d ms)", standby, res.ElapsedMs))
				m.mu.Lock()
				m.crashCount = 0
				m.mu.Unlock()
				m.notifyCrashRecovered(active, standby, fmt.Sprintf("主核 %s 复位失败，已无感切至备用核 %s (耗时 %d ms)", active, standby, res.ElapsedMs))
				m.recordFailoverFailureAndMaybeTrip(time.Now(), fmt.Sprintf("主核 %s 失败 (%v)，已切至 %s", active, err, standby))
				return
			}
			// Both active quick-restart and standby switch failed -> trip circuit immediately!
			combined := fmt.Sprintf("主核 %s 复位失败 (%v)；备用核心 %s 切换失败 (%v)", active, err, standby, sErr)
			m.tripFailoverCircuit(combined)
			return
		}
	}

	m.log("WARN", "SUPERVISOR", fmt.Sprintf("🚨 核心 %s 连续异常，启动双核容灾切换 ➔ %s...", active, standby))
	res, err := switchFn(standby)
	if err == nil {
		m.log("INFO", "SUPERVISOR", fmt.Sprintf("✅ 双核容灾自愈完成: 已平滑切换至 %s (耗时 %d ms, 恢复策略组: %d)", standby, res.ElapsedMs, res.RestoredGroups))
		log.Printf("✅ [Supervisor] Auto-failover to %s succeeded in %d ms", standby, res.ElapsedMs)
		m.mu.Lock()
		m.crashCount = 0
		m.mu.Unlock()
		m.notifyCrashRecovered(active, standby, fmt.Sprintf("主核 %s 连续异常，已容灾切至备用核 %s (耗时 %d ms)", active, standby, res.ElapsedMs))
		m.recordFailoverFailureAndMaybeTrip(time.Now(), fmt.Sprintf("主核 %s 连续异常已切换至 %s", active, standby))
		return
	}

	detail := fmt.Sprintf("主核 %s 异常且容灾切换 %s 失败: %v", active, standby, err)
	if !m.recordFailoverFailureAndMaybeTrip(time.Now(), detail) {
		// Even on first failure of standby switch during crash count >= 2, trip immediately because both engines are unhealthy.
		m.tripFailoverCircuit(detail)
	}
}
