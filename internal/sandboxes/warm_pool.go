package sandboxes

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"

	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
)

// WarmPoolConfig gates optional pre-warmed sandbox pooling behind an explicit feature flag and budget (#286).
type WarmPoolConfig struct {
	Enabled               bool
	TargetSize            int
	MaxHourlyBudgetMicros int64
	UnitHourlyCostMicros  int64
	IdleTTL               time.Duration
	Project               string
	Namespace             string
	Image                 string
	CPU                   string
	Memory                string
}

type pooledInstance struct {
	info      InstanceInfo
	createdAt time.Time
}

// WarmPoolManager manages feature-gated, budget-bounded pre-warmed sandboxes (#286).
type WarmPoolManager struct {
	mu       sync.Mutex
	provider Provider
	cfg      WarmPoolConfig
	nowFn    func() time.Time
	idle     []pooledInstance
	seq      int
}

// NewWarmPoolManager constructs a warm-pool manager. Pooling stays inactive unless cfg.Enabled is true.
func NewWarmPoolManager(provider Provider, cfg *WarmPoolConfig, nowFn func() time.Time) *WarmPoolManager {
	c := WarmPoolConfig{}
	if cfg != nil {
		c = *cfg
	}
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	if c.IdleTTL <= 0 {
		c.IdleTTL = 10 * time.Minute
	}
	if c.UnitHourlyCostMicros <= 0 {
		c.UnitHourlyCostMicros = 50_000
	}
	if c.CPU == "" {
		c.CPU = "500m"
	}
	if c.Memory == "" {
		c.Memory = "512Mi"
	}
	return &WarmPoolManager{provider: provider, cfg: c, nowFn: nowFn}
}

// EffectiveCapacity returns the pool size allowed by both TargetSize and MaxHourlyBudgetMicros.
func (m *WarmPoolManager) EffectiveCapacity() int {
	if !m.cfg.Enabled || m.cfg.TargetSize <= 0 {
		return 0
	}
	if m.cfg.MaxHourlyBudgetMicros <= 0 {
		return 0
	}
	budgetCap := int(m.cfg.MaxHourlyBudgetMicros / m.cfg.UnitHourlyCostMicros)
	return min(m.cfg.TargetSize, budgetCap)
}

// ReconcilePool evicts expired idle instances and warms new instances within the hourly budget cap.
func (m *WarmPoolManager) ReconcilePool(ctx context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.nowFn()
	if err := m.evictExpiredLocked(ctx, now); err != nil {
		return len(m.idle), err
	}
	capSize := m.EffectiveCapacity()
	for len(m.idle) > capSize {
		victim := m.idle[len(m.idle)-1]
		if err := m.provider.DeleteSandbox(ctx, victim.info.InstanceID, "pool-trim-"+victim.info.InstanceID); err != nil {
			return len(m.idle), fmt.Errorf("trimming warm pool instance %s: %w", victim.info.InstanceID, err)
		}
		m.idle = m.idle[:len(m.idle)-1]
	}
	for len(m.idle) < capSize {
		m.seq++
		opKey := fmt.Sprintf("warm-%s-%d", m.provider.Name(), m.seq)
		info, err := m.provider.EnsureSandbox(ctx, &EnsureSandboxRequest{
			OperationKey: opKey,
			SandboxUID:   types.UID(opKey),
			Namespace:    m.cfg.Namespace,
			Name:         opKey,
			Project:      m.cfg.Project,
			Spec:         m.warmSpec(),
		})
		if err != nil {
			return len(m.idle), fmt.Errorf("warming sandbox instance: %w", err)
		}
		m.idle = append(m.idle, pooledInstance{info: info, createdAt: now})
	}
	return len(m.idle), nil
}

// Acquire returns a warm instance if available and valid, or falls back to cold provisioning.
func (m *WarmPoolManager) Acquire(ctx context.Context, req *EnsureSandboxRequest) (InstanceInfo, bool, error) {
	m.mu.Lock()
	if m.cfg.Enabled && len(m.idle) > 0 {
		now := m.nowFn()
		for len(m.idle) > 0 {
			candidate := m.idle[0]
			m.idle = m.idle[1:]
			if now.Sub(candidate.createdAt) <= m.cfg.IdleTTL {
				m.mu.Unlock()
				return candidate.info, true, nil
			}
			if delErr := m.provider.DeleteSandbox(ctx, candidate.info.InstanceID, "pool-expire-"+candidate.info.InstanceID); delErr != nil {
				m.mu.Unlock()
				return InstanceInfo{}, false, fmt.Errorf("evicting stale warm instance %s: %w", candidate.info.InstanceID, delErr)
			}
		}
	}
	m.mu.Unlock()

	info, err := m.provider.EnsureSandbox(ctx, req)
	if err != nil {
		return InstanceInfo{}, false, fmt.Errorf("cold provisioning sandbox: %w", err)
	}
	return info, false, nil
}

// Drain removes all remaining idle pooled instances so zero external capacity leaks on shutdown.
func (m *WarmPoolManager) Drain(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for len(m.idle) > 0 {
		inst := m.idle[len(m.idle)-1]
		if err := m.provider.DeleteSandbox(ctx, inst.info.InstanceID, "pool-drain-"+inst.info.InstanceID); err != nil {
			return fmt.Errorf("draining warm pool instance %s: %w", inst.info.InstanceID, err)
		}
		m.idle = m.idle[:len(m.idle)-1]
	}
	return nil
}

// IdleCount returns the current number of pre-warmed idle instances.
func (m *WarmPoolManager) IdleCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.idle)
}

func (m *WarmPoolManager) evictExpiredLocked(ctx context.Context, now time.Time) error {
	kept := m.idle[:0]
	for i := range m.idle {
		item := &m.idle[i]
		if now.Sub(item.createdAt) > m.cfg.IdleTTL {
			if err := m.provider.DeleteSandbox(ctx, item.info.InstanceID, "pool-ttl-"+item.info.InstanceID); err != nil {
				return fmt.Errorf("evicting expired warm instance %s: %w", item.info.InstanceID, err)
			}
			continue
		}
		kept = append(kept, *item)
	}
	m.idle = kept
	return nil
}

func (m *WarmPoolManager) warmSpec() sandboxv1alpha1.SandboxSpec {
	image := m.cfg.Image
	if image == "" {
		image = "alpine:3.20"
	}
	return sandboxv1alpha1.SandboxSpec{
		ProjectRef: sandboxv1alpha1.LocalResourceName(m.cfg.Project),
		Runtime: sandboxv1alpha1.SandboxRuntime{
			Image:  image,
			CPU:    intstr.FromString(m.cfg.CPU),
			Memory: intstr.FromString(m.cfg.Memory),
		},
		Lifecycle: &sandboxv1alpha1.SandboxLifecycle{MaxLifetimeSeconds: 1800},
		Network:   &sandboxv1alpha1.SandboxNetwork{EgressPolicy: "restricted"},
		Execution: &sandboxv1alpha1.SandboxExecution{AgentMode: "preferred"},
	}
}

// WarmPoolBenchmarkReport summarizes reproducible cold vs warm startup latency and cost tradeoffs (#286).
type WarmPoolBenchmarkReport struct {
	Samples                 int     `json:"samples"`
	WarmPoolEnabled         bool    `json:"warmPoolEnabled"`
	EffectivePoolCapacity   int     `json:"effectivePoolCapacity"`
	ColdP50Ms               float64 `json:"coldP50Ms"`
	ColdP95Ms               float64 `json:"coldP95Ms"`
	WarmP50Ms               float64 `json:"warmP50Ms"`
	WarmP95Ms               float64 `json:"warmP95Ms"`
	WarmHitRate             float64 `json:"warmHitRate"`
	EstimatedColdCostMicros int64   `json:"estimatedColdCostMicros"`
	EstimatedWarmCostMicros int64   `json:"estimatedWarmCostMicros"`
	Recommendation          string  `json:"recommendation"`
}

// RunWarmPoolBenchmark measures cold-start vs feature-gated warm-pool acquisition latency and cost (#286).
func RunWarmPoolBenchmark(ctx context.Context, provider Provider, cfg *WarmPoolConfig, samples int, coldPenalty time.Duration) (WarmPoolBenchmarkReport, error) {
	if samples <= 0 {
		samples = 10
	}
	coldLat, err := measureColdStarts(ctx, provider, cfg, samples, coldPenalty)
	if err != nil {
		return WarmPoolBenchmarkReport{}, err
	}
	mgr := NewWarmPoolManager(provider, cfg, nil)
	warmLat, warmHits, err := measureWarmStarts(ctx, provider, mgr, cfg, samples, coldPenalty)
	if err != nil {
		return WarmPoolBenchmarkReport{}, err
	}
	if err := mgr.Drain(ctx); err != nil {
		return WarmPoolBenchmarkReport{}, fmt.Errorf("draining benchmark warm pool: %w", err)
	}
	return buildBenchmarkReport(cfg, mgr.EffectiveCapacity(), samples, warmHits, coldLat, warmLat), nil
}

func measureColdStarts(ctx context.Context, provider Provider, cfg *WarmPoolConfig, samples int, coldPenalty time.Duration) ([]float64, error) {
	lat := make([]float64, 0, samples)
	for i := range samples {
		start := time.Now()
		if coldPenalty > 0 {
			time.Sleep(coldPenalty)
		}
		opKey := fmt.Sprintf("bench-cold-%d", i)
		info, err := provider.EnsureSandbox(ctx, &EnsureSandboxRequest{
			OperationKey: opKey, SandboxUID: types.UID(opKey), Namespace: cfg.Namespace, Name: opKey, Project: cfg.Project,
		})
		if err != nil {
			return nil, fmt.Errorf("cold benchmark sample %d: %w", i, err)
		}
		lat = append(lat, float64(time.Since(start).Microseconds())/1000.0)
		if derr := provider.DeleteSandbox(ctx, info.InstanceID, "bench-clean-"+opKey); derr != nil {
			return nil, fmt.Errorf("cleaning cold benchmark sample %d: %w", i, derr)
		}
	}
	return lat, nil
}

func measureWarmStarts(ctx context.Context, provider Provider, mgr *WarmPoolManager, cfg *WarmPoolConfig, samples int, coldPenalty time.Duration) (lat []float64, warmHits int, err error) {
	lat = make([]float64, 0, samples)
	for i := range samples {
		if _, err := mgr.ReconcilePool(ctx); err != nil {
			return nil, 0, fmt.Errorf("replenishing warm pool sample %d: %w", i, err)
		}
		start := time.Now()
		opKey := fmt.Sprintf("bench-warm-%d", i)
		info, hit, err := mgr.Acquire(ctx, &EnsureSandboxRequest{
			OperationKey: opKey, SandboxUID: types.UID(opKey), Namespace: cfg.Namespace, Name: opKey, Project: cfg.Project,
		})
		if err != nil {
			return nil, 0, fmt.Errorf("warm benchmark sample %d: %w", i, err)
		}
		if hit {
			warmHits++
		} else if coldPenalty > 0 {
			time.Sleep(coldPenalty)
		}
		lat = append(lat, float64(time.Since(start).Microseconds())/1000.0)
		if derr := provider.DeleteSandbox(ctx, info.InstanceID, "bench-warm-clean-"+opKey); derr != nil {
			return nil, 0, fmt.Errorf("cleaning warm benchmark sample %d: %w", i, derr)
		}
	}
	return lat, warmHits, nil
}

func buildBenchmarkReport(cfg *WarmPoolConfig, effCap, samples, warmHits int, coldLat, warmLat []float64) WarmPoolBenchmarkReport {
	hitRate := float64(warmHits) / float64(samples)
	coldCost := int64(samples) * (cfg.UnitHourlyCostMicros / 12)
	warmCost := coldCost + int64(effCap)*cfg.UnitHourlyCostMicros
	rec := "keep warm pool disabled until burst frequency justifies idle standby cost"
	if effCap > 0 && hitRate >= 0.8 && percentile(warmLat, 0.95) < percentile(coldLat, 0.95) {
		rec = "enable budget-gated warm pool for interactive low-latency workloads"
	}
	return WarmPoolBenchmarkReport{
		Samples:                 samples,
		WarmPoolEnabled:         cfg.Enabled,
		EffectivePoolCapacity:   effCap,
		ColdP50Ms:               percentile(coldLat, 0.50),
		ColdP95Ms:               percentile(coldLat, 0.95),
		WarmP50Ms:               percentile(warmLat, 0.50),
		WarmP95Ms:               percentile(warmLat, 0.95),
		WarmHitRate:             hitRate,
		EstimatedColdCostMicros: coldCost,
		EstimatedWarmCostMicros: warmCost,
		Recommendation:          rec,
	}
}

func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	sorted := slices.Clone(vals)
	slices.Sort(sorted)
	idx := int(float64(len(sorted)-1) * p)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}
