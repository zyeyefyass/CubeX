package deployer

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

// EventSink 供各底座 Driver 在执行/回滚/验收期间上报步骤进度与实时终端日志
type EventSink interface {
	OnPhase(phase JobPhase, message string)
	OnStepStart(stepID, title string)
	OnStepDone(stepID, message string)
	OnStepSkipped(stepID, reason string)
	OnStepFailed(stepID string, err error)
	Logf(level, format string, args ...any)
	SetProgress(pct int)
}

// Driver 定义 6 大部署底座统一的编排驱动契约
type Driver interface {
	Platform() PlatformType
	Preflight(ctx context.Context, spec TargetSpec) (*PreflightReport, error)
	BuildPlan(ctx context.Context, spec TargetSpec, preflight *PreflightReport) (*DeployPlan, error)
	Execute(ctx context.Context, spec TargetSpec, plan *DeployPlan, sink EventSink) (*ExecutionReceipt, error)
	Rollback(ctx context.Context, spec TargetSpec, receipt *ExecutionReceipt, sink EventSink) error
	Verify(ctx context.Context, spec TargetSpec, sink EventSink) (*ThreeLightReport, error)
}

// Registry 线程安全地维护全部已注册底座 Driver
type Registry struct {
	mu      sync.RWMutex
	drivers map[PlatformType]Driver
}

// NewRegistry 创建空的 Driver 注册表
func NewRegistry() *Registry {
	return &Registry{
		drivers: make(map[PlatformType]Driver),
	}
}

// Register 注册单个底座 Driver（同平台重复注册将覆盖旧实例）
func (r *Registry) Register(d Driver) {
	if d == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.drivers[d.Platform()] = d
}

// Get 按平台类型获取对应 Driver
func (r *Registry) Get(platform PlatformType) (Driver, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.drivers[platform]
	if !ok {
		return nil, fmt.Errorf("unsupported or unregistered platform driver: %s", platform)
	}
	return d, nil
}

// Platforms 按固定字典序返回当前已注册的所有平台标识
func (r *Registry) Platforms() []PlatformType {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]PlatformType, 0, len(r.drivers))
	for k := range r.drivers {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
