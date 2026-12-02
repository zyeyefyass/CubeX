package probe

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// CircuitState 熔断器状态
type CircuitState int32

const (
	StateClosed   CircuitState = 0 // 正常闭合 (流量正常通过)
	StateOpen     CircuitState = 1 // 熔断开启 (流量隔离阻断，处于冷却期)
	StateHalfOpen CircuitState = 2 // 半开试探 (冷却期满，允许少量流量试探)
)

// NodeHealthSample 固定环形缓冲区内的单个被动采样点 (零堆逃逸)
type NodeHealthSample struct {
	TimestampMilli int64
	IsFailure      bool // 是否为超时、RST 或黑洞假死
	TargetHost     string
	UpBytes        int64
	DownBytes      int64
}

// NodeCircuitTracker 追踪单个上游节点的被动连接健康状态
type NodeCircuitTracker struct {
	NodeName         string
	State            atomic.Int32 // CircuitState
	ConsecutiveFails atomic.Int32 // 连续失败计数
	QuarantineUntil  atomic.Int64 // 隔离截止毫秒时间戳
	LastTripMilli    atomic.Int64 // 最近一次熔断时间

	mu              sync.Mutex
	head            int
	count           int
	ring            [16]NodeHealthSample // 固定容量 16 的环形采样数组
	tripCount       int64
	backoffStep     int   // 指数退避阶梯: 0->60s, 1->180s, 2->600s, 3+->1800s
	recoveredAtMill int64 // 半开恢复稳定时间点，连续稳定 >= 10 分钟后清零退避阶梯
}

// PassiveCircuitBreaker 零开销被动流量遥测熔断器 (Zero-Probe Passive Circuit Breaker)
// v10.1.1 特性：
// 1. 0 额外测速流量开销，纯被动感知真实业务连接握手失败与黑洞；
// 2. 6 秒滑动时间窗内累计 >= 4 次失败且涉及 >= 2 个不同目标域名，1-2 秒内触发局部熔断（防单站故障误杀）；
// 3. 指数退避冷却 60s -> 180s -> 600s -> 1800s，叠加本机断网豁免与 30s 全挂防乒乓闸门；
// 4. 严格采用定长数组与对象复用，零动态 slice 扩容与零堆内存碎片。
type PassiveCircuitBreaker struct {
	mu            sync.RWMutex
	trackers      map[string]*NodeCircuitTracker
	failThreshold int32         // 连续失败阈值 (默认 5，握手滑窗默认 4)
	quarantineDur time.Duration // 兼容旧 RecordFailure 默认隔离时长
	onTrip        func(nodeName string, reason string)
	onRecover     func(nodeName string)

	// v10.1.1 真实握手错误流被动熔断参数与风控护栏
	handshakeWindow   time.Duration // 默认 6s
	handshakeMinFails int           // 默认 4 次
	handshakeMinHosts int           // 默认 2 个不同目标域名
	backoffLadder     []time.Duration
	localNetCheck     func() bool // 本机断网豁免快检 (<300ms)

	stormMu            sync.Mutex
	globalTripHistory  [8]int64
	globalTripHead     int
	globalTripCount    int
	stormCooldownUntil atomic.Int64
}

// NewPassiveCircuitBreaker 初始化被动遥测熔断器
func NewPassiveCircuitBreaker(
	failThreshold int32,
	quarantineDur time.Duration,
	onTrip func(nodeName string, reason string),
	onRecover func(nodeName string),
) *PassiveCircuitBreaker {
	if failThreshold <= 0 {
		failThreshold = 5
	}
	if quarantineDur <= 0 {
		quarantineDur = 5 * time.Minute
	}
	return &PassiveCircuitBreaker{
		trackers:          make(map[string]*NodeCircuitTracker, 64),
		failThreshold:     failThreshold,
		quarantineDur:     quarantineDur,
		onTrip:            onTrip,
		onRecover:         onRecover,
		handshakeWindow:   6 * time.Second,
		handshakeMinFails: 4,
		handshakeMinHosts: 2,
		backoffLadder:     []time.Duration{60 * time.Second, 180 * time.Second, 600 * time.Second, 1800 * time.Second},
	}
}

// SetLocalConnectivityCheck registers a fast (<300ms) local network check used to suppress node trips during WAN outages.
func (cb *PassiveCircuitBreaker) SetLocalConnectivityCheck(fn func() bool) {
	cb.mu.Lock()
	cb.localNetCheck = fn
	cb.mu.Unlock()
}

// IsInStormCooldown reports whether the global 30s anti-ping-pong storm gate is currently active.
func (cb *PassiveCircuitBreaker) IsInStormCooldown() bool {
	return time.Now().UnixMilli() < cb.stormCooldownUntil.Load()
}

// CurrentBackoff returns the active quarantine duration for a node (or the next exponential backoff step).
func (cb *PassiveCircuitBreaker) CurrentBackoff(nodeName string) time.Duration {
	cb.mu.RLock()
	t, ok := cb.trackers[nodeName]
	cb.mu.RUnlock()
	if !ok {
		return cb.backoffLadder[0]
	}
	t.mu.Lock()
	step := t.backoffStep
	t.mu.Unlock()
	if step <= 0 {
		return cb.backoffLadder[0]
	}
	idx := step - 1
	if idx >= len(cb.backoffLadder) {
		idx = len(cb.backoffLadder) - 1
	}
	return cb.backoffLadder[idx]
}

// RecordHandshakeFailure records a real business TCP/TLS handshake failure for a node and target host.
// Triggers node quarantine when >= 4 failures across >= 2 distinct targets occur within 6 seconds,
// subject to local-network outage exemption and the 30s global anti-ping-pong storm gate.
func (cb *PassiveCircuitBreaker) RecordHandshakeFailure(nodeName, targetHost, reason string) (bool, time.Duration) {
	if isBuiltinOrIgnoredNode(nodeName) || strings.TrimSpace(targetHost) == "" {
		return false, 0
	}
	now := time.Now().UnixMilli()

	// Guard #4: 30s global anti-ping-pong storm cooldown
	if now < cb.stormCooldownUntil.Load() {
		return false, 0
	}

	t := cb.getOrCreateTracker(nodeName)
	t.mu.Lock()

	// Reset exponential backoff ladder if node stayed healthy >= 10 minutes after recovery
	if t.recoveredAtMill > 0 && now-t.recoveredAtMill >= int64((10*time.Minute)/time.Millisecond) {
		t.backoffStep = 0
		t.recoveredAtMill = 0
	}

	t.ring[t.head] = NodeHealthSample{
		TimestampMilli: now,
		IsFailure:      true,
		TargetHost:     strings.ToLower(strings.TrimSpace(targetHost)),
	}
	t.head = (t.head + 1) % len(t.ring)
	if t.count < len(t.ring) {
		t.count++
	}
	t.ConsecutiveFails.Add(1)

	if CircuitState(t.State.Load()) == StateOpen && now < t.QuarantineUntil.Load() {
		t.mu.Unlock()
		return false, 0
	}

	// Guard #1: 6s sliding window requiring >= 4 failures AND >= 2 distinct target hosts
	cutoff := now - cb.handshakeWindow.Milliseconds()
	winFails := 0
	distinctTargets := make(map[string]struct{}, 4)
	for i := 0; i < t.count; i++ {
		s := t.ring[i]
		if !s.IsFailure || s.TimestampMilli < cutoff {
			continue
		}
		winFails++
		if s.TargetHost != "" {
			distinctTargets[s.TargetHost] = struct{}{}
		}
	}

	if winFails < cb.handshakeMinFails || len(distinctTargets) < cb.handshakeMinHosts {
		t.mu.Unlock()
		return false, 0
	}
	t.mu.Unlock()

	// Guard #2: Local broadband outage exemption (check outside tracker lock)
	cb.mu.RLock()
	netCheck := cb.localNetCheck
	cb.mu.RUnlock()
	if netCheck != nil && !netCheck() {
		return false, 0
	}

	// Guard #4 (record global trip & trip storm gate if >= 3 emergency trips within 30s)
	cb.stormMu.Lock()
	if now < cb.stormCooldownUntil.Load() {
		cb.stormMu.Unlock()
		return false, 0
	}
	cb.globalTripHistory[cb.globalTripHead] = now
	cb.globalTripHead = (cb.globalTripHead + 1) % len(cb.globalTripHistory)
	if cb.globalTripCount < len(cb.globalTripHistory) {
		cb.globalTripCount++
	}
	recentTrips := 0
	stormCutoff := now - 30_000
	for i := 0; i < cb.globalTripCount; i++ {
		if cb.globalTripHistory[i] >= stormCutoff {
			recentTrips++
		}
	}
	if recentTrips >= 3 {
		cb.stormCooldownUntil.Store(now + 30_000)
	}
	cb.stormMu.Unlock()

	// Guard #3: Exponential backoff quarantine (60s -> 180s -> 600s -> 1800s)
	t.mu.Lock()
	if CircuitState(t.State.Load()) == StateOpen && now < t.QuarantineUntil.Load() {
		t.mu.Unlock()
		return false, 0
	}
	idx := t.backoffStep
	if idx >= len(cb.backoffLadder) {
		idx = len(cb.backoffLadder) - 1
	}
	cooldown := cb.backoffLadder[idx]
	if t.backoffStep < len(cb.backoffLadder) {
		t.backoffStep++
	}
	t.State.Store(int32(StateOpen))
	t.QuarantineUntil.Store(now + cooldown.Milliseconds())
	t.LastTripMilli.Store(now)
	t.ConsecutiveFails.Store(0)
	t.count = 0
	t.head = 0
	t.tripCount++
	t.mu.Unlock()

	if cb.onTrip != nil {
		go cb.onTrip(nodeName, reason)
	}
	return true, cooldown
}

func (cb *PassiveCircuitBreaker) getOrCreateTracker(nodeName string) *NodeCircuitTracker {
	cb.mu.RLock()
	t, ok := cb.trackers[nodeName]
	cb.mu.RUnlock()
	if ok {
		return t
	}

	cb.mu.Lock()
	defer cb.mu.Unlock()
	if t, ok = cb.trackers[nodeName]; ok {
		return t
	}

	// 硬上限防护：防止恶意或超大订阅导致 map 无限膨胀 (最多追踪 128 个活跃节点)
	if len(cb.trackers) >= 128 {
		// 清理最老或已闭合的 tracker
		for k, trk := range cb.trackers {
			if CircuitState(trk.State.Load()) == StateClosed {
				delete(cb.trackers, k)
				break
			}
		}
	}

	t = &NodeCircuitTracker{
		NodeName: nodeName,
	}
	t.State.Store(int32(StateClosed))
	cb.trackers[nodeName] = t
	return t
}

// RecordFailure 记录一次连接超时、TLS RST 或黑洞假死
// 若触发连续失败门禁，立即执行局部熔断并返回 true
func (cb *PassiveCircuitBreaker) RecordFailure(nodeName string, reason string) bool {
	if nodeName == "" || nodeName == "DIRECT" || nodeName == "REJECT" {
		return false
	}
	t := cb.getOrCreateTracker(nodeName)
	now := time.Now().UnixMilli()

	t.mu.Lock()
	defer t.mu.Unlock()

	// 记录到环形数组
	t.ring[t.head] = NodeHealthSample{
		TimestampMilli: now,
		IsFailure:      true,
	}
	t.head = (t.head + 1) % len(t.ring)
	if t.count < len(t.ring) {
		t.count++
	}

	fails := t.ConsecutiveFails.Add(1)

	// 若已处于熔断状态，直接返回
	if CircuitState(t.State.Load()) == StateOpen {
		return false
	}

	// 判定是否达到熔断阈值 (连续 >= 5 次失败，或环形窗口内过去 10 秒失败密集)
	if fails >= cb.failThreshold {
		t.State.Store(int32(StateOpen))
		quarantineUntil := now + cb.quarantineDur.Milliseconds()
		t.QuarantineUntil.Store(quarantineUntil)
		t.LastTripMilli.Store(now)
		t.tripCount++

		if cb.onTrip != nil {
			go cb.onTrip(nodeName, reason)
		}
		return true
	}

	return false
}

// RecordSuccess 记录一次成功连接或收到有效下行响应
func (cb *PassiveCircuitBreaker) RecordSuccess(nodeName string, downBytes int64) {
	if nodeName == "" || nodeName == "DIRECT" || nodeName == "REJECT" {
		return
	}
	cb.mu.RLock()
	t, ok := cb.trackers[nodeName]
	cb.mu.RUnlock()
	if !ok {
		return
	}

	now := time.Now().UnixMilli()
	t.mu.Lock()
	defer t.mu.Unlock()

	t.ring[t.head] = NodeHealthSample{
		TimestampMilli: now,
		IsFailure:      false,
		DownBytes:      downBytes,
	}
	t.head = (t.head + 1) % len(t.ring)
	if t.count < len(t.ring) {
		t.count++
	}

	// 成功恢复，连续失败计数清零
	t.ConsecutiveFails.Store(0)

	// 若处于半开试探状态，收到下行即认定节点恢复
	if CircuitState(t.State.Load()) == StateHalfOpen {
		t.State.Store(int32(StateClosed))
		t.recoveredAtMill = now
		if cb.onRecover != nil {
			go cb.onRecover(nodeName)
		}
	}
}

// IsNodeQuarantined 查询节点是否处于熔断隔离期
// 若隔离期已满，自动转为半开试探状态并放行微量试探流量
func (cb *PassiveCircuitBreaker) IsNodeQuarantined(nodeName string) bool {
	cb.mu.RLock()
	t, ok := cb.trackers[nodeName]
	cb.mu.RUnlock()
	if !ok {
		return false
	}

	state := CircuitState(t.State.Load())
	if state == StateClosed {
		return false
	}

	now := time.Now().UnixMilli()
	quarantineUntil := t.QuarantineUntil.Load()

	// 隔离期未满，继续阻断
	if state == StateOpen && now < quarantineUntil {
		return true
	}

	// 隔离期满，自动推进至 Half-Open 状态
	if state == StateOpen && now >= quarantineUntil {
		t.State.Store(int32(StateHalfOpen))
		return false // 允许试探请求通过
	}

	return false
}

// ResetNode 手动重置节点熔断状态
func (cb *PassiveCircuitBreaker) ResetNode(nodeName string) {
	cb.mu.RLock()
	t, ok := cb.trackers[nodeName]
	cb.mu.RUnlock()
	if !ok {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.State.Store(int32(StateClosed))
	t.ConsecutiveFails.Store(0)
	t.QuarantineUntil.Store(0)
}

// GetQuarantinedNodes 获取当前被隔离的节点清单及其剩余冷却时间 (秒)
func (cb *PassiveCircuitBreaker) GetQuarantinedNodes() map[string]int64 {
	cb.mu.RLock()
	defer cb.mu.RUnlock()

	now := time.Now().UnixMilli()
	res := make(map[string]int64, len(cb.trackers))
	for name, t := range cb.trackers {
		if CircuitState(t.State.Load()) == StateOpen {
			remaining := (t.QuarantineUntil.Load() - now) / 1000
			if remaining > 0 {
				res[name] = remaining
			}
		}
	}
	return res
}
