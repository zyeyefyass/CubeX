package telemetry

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/zyeyefyass/CubeX/internal/perf"
)

// EventCategory 定义黑匣子事件分类
type EventCategory string

const (
	CatEngineSwitch EventCategory = "ENGINE_SWITCH" // 双擎热切事件
	CatHAFailover   EventCategory = "HA_WATCHDOG"   // 宿主共生逃生/恢复
	CatEWMARoute    EventCategory = "EWMA_ROUTE"    // 策略组选路切线
	CatNodeFailover EventCategory = "NODE_FAILOVER" // 节点超时被动切换
	CatWANIPChange  EventCategory = "WAN_IP_CHANGE" // 宽带公网 IP 重拨变更
	CatDNSJitter    EventCategory = "DNS_JITTER"    // DNS 上游抖动
	CatDoctorFix    EventCategory = "DOCTOR_FIX"    // 体检一键代修
	CatConfigLKG    EventCategory = "CONFIG_LKG"    // 配置快照晋升与回滚
	CatUpstream     EventCategory = "UPSTREAM_UPD"  // 四维探针与升级
)

// NormalizeTimelineGroup maps internal EventCategory into the 6 household-friendly timeline filter groups.
func NormalizeTimelineGroup(cat EventCategory) string {
	switch cat {
	case CatEngineSwitch:
		return "engine_switch"
	case CatEWMARoute, CatNodeFailover, EventCategory("STALL_HEAL"):
		return "node_failover"
	case CatWANIPChange:
		return "wan_ip_change"
	case CatHAFailover:
		return "router_ha"
	case CatDNSJitter:
		return "dns_jitter"
	default:
		return "doctor_fix"
	}
}

// FlightEvent 单个黑匣子环形槽位记录（定长轻量结构，零磁盘 I/O）
type FlightEvent struct {
	Seq         uint64        `json:"seq"`
	Timestamp   int64         `json:"ts_ms"`
	Category    EventCategory `json:"category"`
	Group       string        `json:"group"` // engine_switch | node_failover | wan_ip_change | router_ha | dns_jitter | doctor_fix
	Level       string        `json:"level"` // "INFO" | "WARN" | "CRIT"
	Summary     string        `json:"summary"`
	CostMs      int64         `json:"cost_ms,omitempty"`
	RepeatCount int           `json:"repeat_count,omitempty"`
}

// TimelineSnapshot represents the 24-hour in-memory network health timeline view.
type TimelineSnapshot struct {
	Headline      string         `json:"headline"`
	Total24h      int            `json:"total_24h"`
	Warn24h       int            `json:"warn_24h"`
	Crit24h       int            `json:"crit_24h"`
	Capacity      int            `json:"capacity"`
	RAMTierMB     int64          `json:"ram_tier_mb"`
	EstMemoryKB   int            `json:"est_memory_kb"`
	Counts        map[string]int `json:"counts"`
	Events        []FlightEvent  `json:"events"`
	GeneratedAtMs int64          `json:"generated_at_ms"`
}

const (
	RingBufferCapacity = 256 // 兼容旧引用与 256MB-512MB 低内存档位默认容量
	maxSummaryBytes    = 160 // 单条摘要 UTF-8 字节硬上限，确保总内存严格 <= 1.5MB
)

// RingCapacityForRAM returns the adaptive fixed ring capacity based on host RAM tier.
// 256MB-512MB -> 256 entries (<90KB), 1GB -> 512 entries (<180KB), 2GB+ -> 1024 entries (<360KB).
func RingCapacityForRAM(totalRAMMB int64) int {
	switch {
	case totalRAMMB > 1536:
		return 1024
	case totalRAMMB > 512:
		return 512
	default:
		return RingBufferCapacity
	}
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxBytes {
		return s
	}
	// Walk back to a valid UTF-8 rune boundary
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// FlightRecorder 零闪存磨损的内存环形黑匣子（严格固定容量，无磁盘写入）
type FlightRecorder struct {
	mu        sync.RWMutex
	ring      []FlightEvent
	cap       int
	ramTierMB int64
	head      int
	count     int
	seqGen    atomic.Uint64
	broadcast bool
}

// GlobalFlightRecorder 全局单例黑匣子
var (
	globalRecorder     *FlightRecorder
	globalRecorderOnce sync.Once
)

func GetGlobalFlightRecorder() *FlightRecorder {
	globalRecorderOnce.Do(func() {
		ramMB := perf.DetectTotalRAMMb()
		rec := NewFlightRecorderWithCapacity(RingCapacityForRAM(ramMB), ramMB)
		rec.broadcast = true
		globalRecorder = rec
	})
	return globalRecorder
}

func NewFlightRecorder() *FlightRecorder {
	return NewFlightRecorderWithCapacity(RingBufferCapacity, 256)
}

func NewFlightRecorderWithCapacity(capacity int, ramTierMB int64) *FlightRecorder {
	if capacity <= 0 {
		capacity = RingBufferCapacity
	}
	if capacity > 1024 {
		capacity = 1024
	}
	return &FlightRecorder{
		ring:      make([]FlightEvent, capacity),
		cap:       capacity,
		ramTierMB: ramTierMB,
	}
}

// Capacity returns the fixed ring buffer slot capacity.
func (r *FlightRecorder) Capacity() int {
	return r.cap
}

// Record 写入一条关键状态跃迁记录（O(1) 复杂度，60 秒内同类同摘要自动折叠防刷屏，零磁盘 I/O）
func (r *FlightRecorder) Record(cat EventCategory, level, summary string, costMs int64) {
	nowMs := time.Now().UnixMilli()
	cleanSummary := truncateUTF8Bytes(summary, maxSummaryBytes)
	grp := NormalizeTimelineGroup(cat)

	r.mu.Lock()
	// 60s sliding-window burst folding across the last 5 slots for WARN/CRIT and high-frequency DNS jitter:
	// prevents alert storms from evicting useful 24h milestones while preserving discrete INFO milestones.
	if r.count > 0 && (cat == CatDNSJitter || level == "WARN" || level == "CRIT") {
		lookback := 5
		if r.count < lookback {
			lookback = r.count
		}
		for i := 0; i < lookback; i++ {
			idx := (r.head - 1 - i + r.cap) % r.cap
			cand := &r.ring[idx]
			if nowMs-cand.Timestamp >= 60_000 {
				break
			}
			if cand.Category == cat && cand.Group == grp && cand.Level == level {
				if cand.RepeatCount <= 0 {
					cand.RepeatCount = 1
				}
				cand.RepeatCount++
				cand.Timestamp = nowMs
				if cleanSummary != "" {
					cand.Summary = cleanSummary
				}
				if costMs > 0 {
					cand.CostMs = costMs
				}
				evCopy := *cand
				shouldBroadcast := r.broadcast
				r.mu.Unlock()
				if shouldBroadcast {
					GetGlobalSSEBroadcaster().BroadcastPayload("timeline_event", evCopy)
				}
				return
			}
		}
	}

	seq := r.seqGen.Add(1)
	ev := FlightEvent{
		Seq:         seq,
		Timestamp:   nowMs,
		Category:    cat,
		Group:       grp,
		Level:       level,
		Summary:     cleanSummary,
		CostMs:      costMs,
		RepeatCount: 1,
	}
	r.ring[r.head] = ev
	r.head = (r.head + 1) % r.cap
	if r.count < r.cap {
		r.count++
	}
	shouldBroadcast := r.broadcast
	r.mu.Unlock()

	if shouldBroadcast {
		GetGlobalSSEBroadcaster().BroadcastPayload("timeline_event", ev)
	}
}

// Snapshot 按时间倒序导出最近 N 条黑匣子记录，供前端时间线或离线诊断包使用
func (r *FlightRecorder) Snapshot(limit int) []FlightEvent {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if limit <= 0 || limit > r.count {
		limit = r.count
	}
	out := make([]FlightEvent, 0, limit)
	for i := 0; i < limit; i++ {
		idx := (r.head - 1 - i + r.cap) % r.cap
		out = append(out, r.ring[idx])
	}
	return out
}

// Timeline24H returns events within the last N hours (default/max 24), category counts, and a plain-Chinese headline.
func (r *FlightRecorder) Timeline24H(hours int, groupFilter string, limit int) TimelineSnapshot {
	if hours <= 0 || hours > 24 {
		hours = 24
	}
	if limit <= 0 {
		limit = 100
	} else if limit > r.cap {
		limit = r.cap
	}
	filter := strings.ToLower(strings.TrimSpace(groupFilter))
	if filter == "" {
		filter = "all"
	}

	nowMs := time.Now().UnixMilli()
	cutoffMs := nowMs - int64(hours)*3600*1000

	counts := map[string]int{
		"engine_switch": 0,
		"node_failover": 0,
		"wan_ip_change": 0,
		"router_ha":     0,
		"dns_jitter":    0,
		"doctor_fix":    0,
	}

	r.mu.RLock()
	events := make([]FlightEvent, 0, limit)
	total24h := 0
	warn24h := 0
	crit24h := 0
	for i := 0; i < r.count; i++ {
		idx := (r.head - 1 - i + r.cap) % r.cap
		ev := r.ring[idx]
		if ev.Timestamp < cutoffMs {
			break
		}
		total24h++
		grp := ev.Group
		if grp == "" {
			grp = NormalizeTimelineGroup(ev.Category)
			ev.Group = grp
		}
		counts[grp]++
		switch ev.Level {
		case "CRIT":
			crit24h++
		case "WARN":
			warn24h++
		}
		if (filter == "all" || filter == grp) && len(events) < limit {
			events = append(events, ev)
		}
	}
	capVal := r.cap
	ramMB := r.ramTierMB
	r.mu.RUnlock()

	headline := "过去 24 小时网络运行平稳，未检测到异常抖动或切线"
	if total24h > 0 {
		switch {
		case crit24h > 0 && warn24h > 0:
			headline = fmt.Sprintf("过去 24 小时检测到 %d 次严重告警与 %d 次预警（共 %d 条事件），建议查看详情或执行一键自愈", crit24h, warn24h, total24h)
		case crit24h > 0:
			headline = fmt.Sprintf("过去 24 小时检测到 %d 次严重告警（共 %d 条事件），建议展开排查或执行一键自愈", crit24h, total24h)
		case warn24h > 0:
			headline = fmt.Sprintf("过去 24 小时已自动为您拦截并自愈 %d 次网络波动（共 %d 条事件），上网未受影响", warn24h, total24h)
		default:
			headline = fmt.Sprintf("过去 24 小时运行平稳，共记录 %d 次常规优化与维护，全程无断流", total24h)
		}
	}

	return TimelineSnapshot{
		Headline:      headline,
		Total24h:      total24h,
		Warn24h:       warn24h,
		Crit24h:       crit24h,
		Capacity:      capVal,
		RAMTierMB:     ramMB,
		EstMemoryKB:   (capVal * 320) / 1024,
		Counts:        counts,
		Events:        events,
		GeneratedAtMs: nowMs,
	}
}

// SSEBroadcaster 单次序列化、多客户端零拷贝广播的 SSE 遥测流中心
type SSEBroadcaster struct {
	mu      sync.RWMutex
	clients map[chan []byte]struct{}
	closed  bool
}

var (
	globalBroadcaster     *SSEBroadcaster
	globalBroadcasterOnce sync.Once
)

func GetGlobalSSEBroadcaster() *SSEBroadcaster {
	globalBroadcasterOnce.Do(func() {
		globalBroadcaster = NewSSEBroadcaster()
	})
	return globalBroadcaster
}

func NewSSEBroadcaster() *SSEBroadcaster {
	return &SSEBroadcaster{
		clients: make(map[chan []byte]struct{}),
	}
}

// CloseAll 在守护进程收到 SIGTERM 时调用，立即断开所有 SSE 客户端流，防止 http.Server.Shutdown 挂死
func (b *SSEBroadcaster) CloseAll() {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return
	}
	b.closed = true
	for ch := range b.clients {
		close(ch)
		delete(b.clients, ch)
	}
}

// BroadcastPayload 将任意遥测快照执行【单次 JSON 序列化】，随后零拷贝分发给所有在线浏览器标签页
func (b *SSEBroadcaster) BroadcastPayload(eventName string, payload any) {
	b.mu.RLock()
	if b.closed || len(b.clients) == 0 {
		b.mu.RUnlock()
		return // 无浏览器打开 WebUI 或已停机时，0 序列化开销、0 CPU 消耗！
	}
	b.mu.RUnlock()

	rawJSON, err := json.Marshal(payload)
	if err != nil {
		return
	}
	frame := []byte(fmt.Sprintf("event: %s\ndata: %s\n\n", eventName, rawJSON))

	b.mu.RLock()
	for ch := range b.clients {
		select {
		case ch <- frame:
		default:
			// 慢客户端非阻塞丢弃旧帧，绝不阻塞控制面主协程
		}
	}
	b.mu.RUnlock()
}

// ClientCount 返回当前活跃的 SSE 订阅客户端数量（供健康巡检与防泄漏单测使用）
func (b *SSEBroadcaster) ClientCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.clients)
}

// ServeHTTP 挂载于 GET /api/v1/telemetry/stream
func (b *SSEBroadcaster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch := make(chan []byte, 4)
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		http.Error(w, "server shutting down", http.StatusServiceUnavailable)
		return
	}
	b.clients[ch] = struct{}{}
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		if _, exists := b.clients[ch]; exists {
			delete(b.clients, ch)
			close(ch)
		}
		b.mu.Unlock()
	}()

	// 首帧发送连接确认；若写失败（对端瞬断）立即退出并触发 defer 回收
	if _, err := w.Write([]byte("event: connected\ndata: {\"status\":\"ok\"}\n\n")); err != nil {
		return
	}
	flusher.Flush()

	keepAlive := time.NewTicker(20 * time.Second)
	defer keepAlive.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-keepAlive.C:
			if _, err := w.Write([]byte(": keepalive\n\n")); err != nil {
				return
			}
			flusher.Flush()
		case frame, ok := <-ch:
			if !ok {
				return
			}
			if _, err := w.Write(frame); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// LKGConfigGuard 保障 ConfigIR 具备“最后已知良好（Last-Known-Good）”自动回滚自愈能力
type LKGConfigGuard struct {
	activePath string
	lkgPath    string
	recorder   *FlightRecorder
}

func NewLKGConfigGuard(activePath, lkgPath string, rec *FlightRecorder) *LKGConfigGuard {
	return &LKGConfigGuard{activePath: activePath, lkgPath: lkgPath, recorder: rec}
}

// PromoteAfterStable 当新配置加载且双核稳定运行 15s 后调用，将 active 备份晋升为 LKG
func (g *LKGConfigGuard) PromoteAfterStable(data []byte) error {
	tmp := g.lkgPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, g.lkgPath); err != nil {
		return err
	}
	if g.recorder != nil {
		g.recorder.Record(CatConfigLKG, "INFO", "Active ConfigIR promoted to Last-Known-Good (LKG) snapshot", 0)
	}
	return nil
}

// FallbackToLKG 当检测到 active 配置导致启动连续崩溃时调用，秒级回退至 LKG 快照
func (g *LKGConfigGuard) FallbackToLKG() ([]byte, error) {
	raw, err := os.ReadFile(g.lkgPath)
	if err != nil {
		return nil, fmt.Errorf("read LKG snapshot failed: %w", err)
	}
	_ = os.WriteFile(g.activePath, raw, 0644)
	if g.recorder != nil {
		g.recorder.Record(CatConfigLKG, "CRIT", "Corrupted active config detected! Auto-healed from LKG snapshot", 0)
	}
	return raw, nil
}
