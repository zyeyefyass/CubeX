package deployer

import (
	"strings"
	"sync"
	"time"
)

// EventType 定义 SSE 事件流中的消息种类
type EventType string

const (
	EventPhase    EventType = "phase"
	EventStep     EventType = "step"
	EventLog      EventType = "log"
	EventProgress EventType = "progress"
	EventVerify   EventType = "verify"
	EventDone     EventType = "done"
	EventError    EventType = "error"
)

// Event 为环形事件总线中的单条可重放事件，支持 SSE Last-Event-ID 断线续传
type Event struct {
	SeqID       uint64      `json:"seq_id"`
	JobID       string      `json:"job_id"`
	Timestamp   time.Time   `json:"timestamp"`
	Type        EventType   `json:"type"`
	Phase       JobPhase    `json:"phase,omitempty"`
	StepID      string      `json:"step_id,omitempty"`
	StepStatus  StepStatus  `json:"step_status,omitempty"`
	Level       string      `json:"level,omitempty"`
	ProgressPct int         `json:"progress_pct,omitempty"`
	Message     string      `json:"message,omitempty"`
	Payload     any         `json:"payload,omitempty"`
}

const (
	defaultRingCapacity = 512
	subscriberChanSize  = 128
)

type subscriber struct {
	id    uint64
	jobID string
	ch    chan Event
}

// EventHub 提供定长环形缓冲 + 多订阅者非阻塞扇出 + 敏感词实时擦除
type EventHub struct {
	mu       sync.RWMutex
	capacity int
	nextSeq  uint64
	nextSub  uint64
	ring     []Event
	head     int
	count    int
	subs     map[uint64]*subscriber
	secrets  map[string]struct{}
}

// NewEventHub 创建指定环形缓冲容量的 SSE 事件中心
func NewEventHub(capacity int) *EventHub {
	if capacity <= 0 {
		capacity = defaultRingCapacity
	}
	return &EventHub{
		capacity: capacity,
		ring:     make([]Event, capacity),
		subs:     make(map[uint64]*subscriber),
		secrets:  make(map[string]struct{}),
	}
}

// RegisterSecrets 注册需在日志与事件消息中强制掩码的敏感凭据
func (h *EventHub) RegisterSecrets(secrets ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range secrets {
		trimmed := strings.TrimSpace(s)
		if len(trimmed) >= 3 && trimmed != RedactedPlaceholder {
			h.secrets[trimmed] = struct{}{}
		}
	}
}

// ClearSecrets 在部署任务收尾后清理内存态敏感词表
func (h *EventHub) ClearSecrets() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.secrets = make(map[string]struct{})
}

// Scrub 对任意消息应用全局敏感模式规则与已注册作业密钥擦除
func (h *EventHub) Scrub(msg string) string {
	if msg == "" {
		return ""
	}
	if h == nil {
		return ScrubSensitiveText(msg)
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.scrubLocked(msg)
}

func (h *EventHub) scrubLocked(msg string) string {
	if msg == "" {
		return msg
	}
	out := ScrubSensitiveText(msg)
	for sec := range h.secrets {
		out = strings.ReplaceAll(out, sec, RedactedPlaceholder)
	}
	return out
}

// Publish 写入一条新事件至环形缓冲区并异步非阻塞扇出给匹配的订阅者
func (h *EventHub) Publish(ev Event) Event {
	h.mu.Lock()
	h.nextSeq++
	ev.SeqID = h.nextSeq
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	ev.Message = h.scrubLocked(ev.Message)

	idx := (h.head + h.count) % h.capacity
	if h.count == h.capacity {
		h.ring[h.head] = ev
		h.head = (h.head + 1) % h.capacity
	} else {
		h.ring[idx] = ev
		h.count++
	}

	targets := make([]chan Event, 0, len(h.subs))
	for _, sub := range h.subs {
		if sub.jobID == "" || sub.jobID == ev.JobID {
			targets = append(targets, sub.ch)
		}
	}
	h.mu.Unlock()

	// 非阻塞投递，防止慢速断开的 HTTP 客户端拖死后台编排主协程
	for _, ch := range targets {
		select {
		case ch <- ev:
		default:
		}
	}
	return ev
}

// Replay 返回指定 jobID 且 SeqID > afterSeq 的缓冲历史事件（按时间正序）
func (h *EventHub) Replay(jobID string, afterSeq uint64) []Event {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.replayLocked(jobID, afterSeq)
}

func (h *EventHub) replayLocked(jobID string, afterSeq uint64) []Event {
	if h.count == 0 {
		return nil
	}
	out := make([]Event, 0, h.count)
	for i := 0; i < h.count; i++ {
		ev := h.ring[(h.head+i)%h.capacity]
		if ev.SeqID <= afterSeq {
			continue
		}
		if jobID != "" && ev.JobID != jobID {
			continue
		}
		out = append(out, ev)
	}
	return out
}

// Subscribe 原子获取历史增量（SeqID > afterSeq）并建立实时订阅通道，确保断线重连零漏消息、零重复
func (h *EventHub) Subscribe(jobID string, afterSeq uint64) (<-chan Event, []Event, func()) {
	h.mu.Lock()
	backlog := h.replayLocked(jobID, afterSeq)
	h.nextSub++
	subID := h.nextSub
	ch := make(chan Event, subscriberChanSize)
	h.subs[subID] = &subscriber{
		id:    subID,
		jobID: jobID,
		ch:    ch,
	}
	h.mu.Unlock()

	unsubscribe := func() {
		h.mu.Lock()
		if s, ok := h.subs[subID]; ok {
			delete(h.subs, subID)
			close(s.ch)
		}
		h.mu.Unlock()
	}
	return ch, backlog, unsubscribe
}
