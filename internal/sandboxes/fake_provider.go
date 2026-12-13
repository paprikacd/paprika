package sandboxes

import (
	"context"
	"fmt"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"

	"github.com/benebsworth/paprika/internal/compute"
)

// FakeProviderFaults injects deterministic failures for #281/#283 controller resilience tests.
type FakeProviderFaults struct {
	LoseCreateResponseOnce    bool
	FailDeleteTimes           int
	UncertainExecOnce         bool
	InspectExecReturnsUnknown bool
	DegradeHeartbeat          bool
	ExecExitCode              int32
}

type fakeInstance struct {
	info       InstanceInfo
	owned      OwnedInstance
	opKey      string
	executions map[string]ExecResult
}

// FaultInjectingFakeProvider is a thread-safe in-memory sandbox provider with deterministic fault injection.
type FaultInjectingFakeProvider struct {
	mu          sync.Mutex
	name        string
	offer       compute.SandboxOffer
	Faults      FakeProviderFaults
	NowFn       func() time.Time
	CreateCalls int
	DeleteCalls int
	ExecCalls   int
	AgentCalls  int
	instances   map[string]*fakeInstance
	byOpKey     map[string]string
	seq         int
}

func (f *FaultInjectingFakeProvider) now() time.Time {
	if f.NowFn != nil {
		return f.NowFn().UTC()
	}
	return time.Now().UTC()
}

// NewFaultInjectingFakeProvider creates a fake provider matching Paprika's alpha capability envelope.
func NewFaultInjectingFakeProvider(name string) *FaultInjectingFakeProvider {
	if name == "" {
		name = "fake-sandbox"
	}
	return &FaultInjectingFakeProvider{
		name: name,
		offer: compute.SandboxOffer{
			Adapter:        name,
			Images:         []string{"ghcr.io/paprikacd/sandbox-base:v1", "alpine:3.20"},
			EgressPolicies: []string{"restricted", "deny"},
			MaxCPU:         resource.MustParse("8"),
			MaxMemory:      resource.MustParse("16Gi"),
			IdleExpiry:     true,
			GuestAgent:     true,
		},
		instances: make(map[string]*fakeInstance),
		byOpKey:   make(map[string]string),
	}
}

func (f *FaultInjectingFakeProvider) Name() string                { return f.name }
func (f *FaultInjectingFakeProvider) Offer() compute.SandboxOffer { return f.offer }

// ActiveCount reports live instances currently held in the fake provider (used for zero-leak assertions).
func (f *FaultInjectingFakeProvider) ActiveCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.instances)
}

// InjectOrphan plants an untagged/unowned instance for #281 orphan-sweeper verification.
func (f *FaultInjectingFakeProvider) InjectOrphan(instanceID string, uid types.UID, ns, name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	f.instances[instanceID] = &fakeInstance{
		info:       InstanceInfo{Adapter: f.name, InstanceID: instanceID, State: "ready", LastHeartbeat: now},
		owned:      OwnedInstance{Adapter: f.name, InstanceID: instanceID, SandboxUID: uid, Namespace: ns, Name: name, CreatedAt: now},
		executions: make(map[string]ExecResult),
	}
}

func (f *FaultInjectingFakeProvider) EnsureSandbox(_ context.Context, req *EnsureSandboxRequest) (InstanceInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.CreateCalls++

	if existingID, ok := f.byOpKey[req.OperationKey]; ok {
		if inst, exists := f.instances[existingID]; exists {
			return inst.info, nil
		}
	}

	f.seq++
	id := fmt.Sprintf("%s-inst-%d", f.name, f.seq)
	cpu := int64(250)
	mem := int64(128 * 1024 * 1024)
	charge := int64(4500)
	now := f.now()
	inst := &fakeInstance{
		opKey: req.OperationKey,
		info: InstanceInfo{
			Adapter:         f.name,
			InstanceID:      id,
			Region:          "omega-local",
			State:           "ready",
			Capabilities:    []string{"egress:restricted", "egress:deny", "guest-agent"},
			LastHeartbeat:   now,
			CPUMillicores:   &cpu,
			MemoryBytes:     &mem,
			AccruedMicros:   &charge,
			Currency:        "USD",
			GuestAgentReady: true,
		},
		owned: OwnedInstance{
			Adapter:    f.name,
			InstanceID: id,
			SandboxUID: req.SandboxUID,
			Namespace:  req.Namespace,
			Name:       req.Name,
			CreatedAt:  now,
		},
		executions: make(map[string]ExecResult),
	}
	f.instances[id] = inst
	f.byOpKey[req.OperationKey] = id

	if f.Faults.LoseCreateResponseOnce {
		f.Faults.LoseCreateResponseOnce = false
		return InstanceInfo{}, fmt.Errorf("%w: connection reset after instance provisioned", ErrOutcomeUncertain)
	}
	return inst.info, nil
}

func (f *FaultInjectingFakeProvider) InspectSandbox(_ context.Context, instanceID string) (InstanceInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	inst, ok := f.instances[instanceID]
	if !ok {
		return InstanceInfo{}, ErrInstanceNotFound
	}
	info := inst.info
	if f.Faults.DegradeHeartbeat {
		info.State = "degraded"
		info.LastHeartbeat = f.now().Add(-15 * time.Minute)
	}
	return info, nil
}

func (f *FaultInjectingFakeProvider) DeleteSandbox(_ context.Context, instanceID, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.DeleteCalls++
	if f.Faults.FailDeleteTimes > 0 {
		f.Faults.FailDeleteTimes--
		return fmt.Errorf("%w: transient delete outage", ErrProviderUnavailable)
	}
	if inst, ok := f.instances[instanceID]; ok {
		delete(f.byOpKey, inst.opKey)
		delete(f.instances, instanceID)
	}
	return nil
}

func (f *FaultInjectingFakeProvider) ListOwnedSandboxes(_ context.Context, _ string) ([]OwnedInstance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]OwnedInstance, 0, len(f.instances))
	for _, inst := range f.instances {
		out = append(out, inst.owned)
	}
	return out, nil
}

func (f *FaultInjectingFakeProvider) Exec(_ context.Context, req *ExecRequest) (ExecResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.recordExecLocked(req, false)
}

func (f *FaultInjectingFakeProvider) ExecuteViaAgent(_ context.Context, req *ExecRequest) (ExecResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.AgentCalls++
	return f.recordExecLocked(req, true)
}

func (f *FaultInjectingFakeProvider) recordExecLocked(req *ExecRequest, viaAgent bool) (ExecResult, error) {
	inst, ok := f.instances[req.InstanceID]
	if !ok {
		return ExecResult{}, ErrInstanceNotFound
	}
	if existing, exists := inst.executions[req.ExecutionID]; exists {
		return existing, nil
	}
	f.ExecCalls++
	now := f.now()
	code := f.Faults.ExecExitCode
	state := "succeeded"
	if code != 0 {
		state = "failed"
	}
	res := ExecResult{
		ExecutionID:   req.ExecutionID,
		State:         state,
		ExitCode:      &code,
		StartedAt:     now,
		FinishedAt:    now,
		LogExcerpt:    fmt.Sprintf("executed %v viaAgent=%t", req.Command, viaAgent),
		ExportedPaths: req.ArtifactPaths,
	}
	if f.Faults.UncertainExecOnce {
		f.Faults.UncertainExecOnce = false
		if f.Faults.InspectExecReturnsUnknown {
			inst.executions[req.ExecutionID] = ExecResult{ExecutionID: req.ExecutionID, State: "unknown", StartedAt: now}
		} else {
			inst.executions[req.ExecutionID] = res
		}
		return ExecResult{}, fmt.Errorf("%w: exec response lost after dispatch", ErrOutcomeUncertain)
	}
	inst.executions[req.ExecutionID] = res
	return res, nil
}

func (f *FaultInjectingFakeProvider) InspectExec(_ context.Context, instanceID, executionID string) (ExecResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	inst, ok := f.instances[instanceID]
	if !ok {
		return ExecResult{}, ErrInstanceNotFound
	}
	res, ok := inst.executions[executionID]
	if !ok {
		return ExecResult{}, ErrExecNotFound
	}
	return res, nil
}
