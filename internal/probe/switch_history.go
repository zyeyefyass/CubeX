package probe

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

const defaultSwitchHistoryCap = 64

// SwitchHistoryRecord 为前端展示设计的定长切线记录，含大白话中文归因
type SwitchHistoryRecord struct {
	Timestamp time.Time `json:"timestamp"`
	TimeText  string    `json:"time_text"`
	Group     string    `json:"group"`
	FromNode  string    `json:"from_node"`
	ToNode    string    `json:"to_node"`
	Reason    string    `json:"reason"`
	Emergency bool      `json:"emergency"`
}

// SwitchHistoryRing 是并发安全、固定容量的换线记录环形缓冲区 (默认 64 条，绝不无限膨胀)
type SwitchHistoryRing struct {
	mu      sync.RWMutex
	cap     int
	items   []SwitchHistoryRecord
	nextIdx int
	full    bool
}

// NewSwitchHistoryRing 构造定长换线记录环形缓冲 (capacity 会被收敛到 [16, 100])
func NewSwitchHistoryRing(capacity int) *SwitchHistoryRing {
	if capacity <= 0 {
		capacity = defaultSwitchHistoryCap
	}
	if capacity > 100 {
		capacity = 100
	}
	return &SwitchHistoryRing{
		cap:   capacity,
		items: make([]SwitchHistoryRecord, capacity),
	}
}

// Record 写入一条自动切线事件，并自动转化为大白话中文原因
func (r *SwitchHistoryRing) Record(ev SwitchEvent) {
	if r == nil {
		return
	}
	ts := ev.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}
	rec := SwitchHistoryRecord{
		Timestamp: ts,
		TimeText:  ts.Format("15:04:05"),
		Group:     strings.TrimSpace(ev.Group),
		FromNode:  strings.TrimSpace(ev.FromNode),
		ToNode:    strings.TrimSpace(ev.ToNode),
		Reason:    FormatPlainSwitchReason(ev.Reason, ev.Emergency, ev),
		Emergency: ev.Emergency,
	}

	r.mu.Lock()
	r.items[r.nextIdx] = rec
	r.nextIdx = (r.nextIdx + 1) % r.cap
	if r.nextIdx == 0 {
		r.full = true
	}
	r.mu.Unlock()
}

// ListNewestFirst 按时间倒序返回最近 limit 条切线记录
func (r *SwitchHistoryRing) ListNewestFirst(limit int) []SwitchHistoryRecord {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	total := r.nextIdx
	if r.full {
		total = r.cap
	}
	if total == 0 {
		return []SwitchHistoryRecord{}
	}
	if limit <= 0 || limit > total {
		limit = total
	}
	out := make([]SwitchHistoryRecord, 0, limit)
	for i := 0; i < limit; i++ {
		idx := (r.nextIdx - 1 - i + r.cap) % r.cap
		out = append(out, r.items[idx])
	}
	return out
}

// Count 返回当前已记录条数 (<= cap)
func (r *SwitchHistoryRing) Count() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.full {
		return r.cap
	}
	return r.nextIdx
}

// FormatPlainSwitchReason 将调度器内部原因转化为大白话纯中文说明，屏蔽 EWMA/SRTT 等晦涩术语
func FormatPlainSwitchReason(raw string, emergency bool, ev SwitchEvent) string {
	trimmed := strings.TrimSpace(raw)
	low := strings.ToLower(trimmed)

	switch {
	case strings.Contains(low, "fast-failover") || strings.Contains(low, "consecutive_fails") || strings.Contains(low, "连续超时"):
		if ev.ToNode != "" {
			return fmt.Sprintf("原线路多次测速超时未响应，已自动避让并切往「%s」保障不断网", ev.ToNode)
		}
		return "原线路连续多次超时未响应，已自动紧急切往备用稳定线路"
	case strings.Contains(low, "blackhole") || strings.Contains(low, "stall") || strings.Contains(low, "黑洞") || strings.Contains(low, "卡顿"):
		return "检测到当前线路持续卡顿无回包，已自动切换到畅通线路"
	case strings.Contains(low, "handshake") || strings.Contains(low, "tls") || strings.Contains(low, "x509") || strings.Contains(low, "circuit") || strings.Contains(low, "握手") || strings.Contains(low, "熔断"):
		return "检测到当前线路握手异常或频繁断流，已自动避让并切往健康线路"
	case strings.Contains(low, "被动"):
		return "连接出现连续异常失败，系统已自动避开故障线路"
	}

	if !emergency {
		if strings.Contains(trimmed, "优于") || strings.Contains(trimmed, "提升") || strings.Contains(trimmed, "延迟") {
			// 提取不含英文缩写的技术括注
			clean := strings.NewReplacer("EWMA", "综合", "SRTT", "平均延迟", "RTTVAR", "波动").Replace(trimmed)
			return clean
		}
		if ev.ToNode != "" {
			return fmt.Sprintf("发现「%s」响应更快且更稳定，已自动平滑切换", ev.ToNode)
		}
		return "发现延迟更低、稳定性更好的线路，已自动平滑切换"
	}

	if trimmed == "" {
		return "当前线路出现异常波动，已自动切换至稳定备用线路"
	}
	clean := strings.NewReplacer("EWMA", "综合", "SRTT", "平均延迟", "RTTVAR", "波动").Replace(trimmed)
	if strings.ContainsAny(clean, "abcdefghijklmnopqrstuvwxyz") && !strings.Contains(clean, "ms") {
		return "检测到当前线路连通性异常，已自动紧急切换至健康线路"
	}
	return clean
}
