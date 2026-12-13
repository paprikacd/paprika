package sandboxes

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/types"

	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	"github.com/benebsworth/paprika/internal/compute"
)

// Sentinel errors returned by sandbox provider adapters.
var (
	ErrInstanceNotFound     = errors.New("sandbox instance not found in provider")
	ErrExecNotFound         = errors.New("sandbox execution not found in provider")
	ErrOutcomeUncertain     = errors.New("provider outcome uncertain after transport failure")
	ErrProviderUnavailable  = errors.New("sandbox provider unavailable")
	ErrNoEligibleProvider   = errors.New("no eligible sandbox provider matches spec and capabilities")
	ErrAPISupportUnverified = errors.New("provider API support not verified; adapter blocked from live dispatch")
)

// EnsureSandboxRequest declares an idempotent sandbox creation request keyed by Sandbox UID.
type EnsureSandboxRequest struct {
	OperationKey string
	SandboxUID   types.UID
	Namespace    string
	Name         string
	Project      string
	Spec         sandboxv1alpha1.SandboxSpec
	OwnerTags    map[string]string
}

// InstanceInfo captures non-secret provider state for one provisioned sandbox instance.
type InstanceInfo struct {
	Adapter         string
	InstanceID      string
	Region          string
	State           string // provisioning | ready | degraded | failed | terminating
	Capabilities    []string
	LastHeartbeat   time.Time
	CPUMillicores   *int64
	MemoryBytes     *int64
	AccruedMicros   *int64
	Currency        string
	GuestAgentReady bool
}

// OwnedInstance identifies an external provider instance tagged with Paprika ownership metadata.
type OwnedInstance struct {
	Adapter    string
	InstanceID string
	SandboxUID types.UID
	Namespace  string
	Name       string
	CreatedAt  time.Time
}

// ExecRequest describes a fenced execution against a bound sandbox instance.
type ExecRequest struct {
	InstanceID    string
	ExecutionID   string
	LeaseEpoch    int64
	Attempt       int32
	Command       []string
	Timeout       time.Duration
	ArtifactPaths []string
	UseGuestAgent bool
}

// ExecResult reports observed process state and exported artifact names.
type ExecResult struct {
	ExecutionID   string
	State         string // running | succeeded | failed | unknown
	ExitCode      *int32
	StartedAt     time.Time
	FinishedAt    time.Time
	LogExcerpt    string
	ExportedPaths []string
}

// Provider is the provider-neutral SPI implemented by Agent37 and future sandbox adapters (#282).
type Provider interface {
	Name() string
	Offer() compute.SandboxOffer
	EnsureSandbox(ctx context.Context, req *EnsureSandboxRequest) (InstanceInfo, error)
	InspectSandbox(ctx context.Context, instanceID string) (InstanceInfo, error)
	DeleteSandbox(ctx context.Context, instanceID, operationKey string) error
	ListOwnedSandboxes(ctx context.Context, controlPlaneID string) ([]OwnedInstance, error)
	Exec(ctx context.Context, req *ExecRequest) (ExecResult, error)
	InspectExec(ctx context.Context, instanceID, executionID string) (ExecResult, error)
}

// GuestAgentExecutor optionally executes commands over a lease-fenced guest-agent channel (#283).
type GuestAgentExecutor interface {
	ExecuteViaAgent(ctx context.Context, req *ExecRequest) (ExecResult, error)
}

// Registry stores registered sandbox providers and performs capability-aware placement.
type Registry struct {
	providers map[string]Provider
	order     []string
}

// NewRegistry creates an empty provider registry.
func NewRegistry(providers ...Provider) *Registry {
	r := &Registry{providers: make(map[string]Provider, len(providers))}
	for _, p := range providers {
		if p == nil || strings.TrimSpace(p.Name()) == "" {
			continue
		}
		if _, exists := r.providers[p.Name()]; !exists {
			r.order = append(r.order, p.Name())
		}
		r.providers[p.Name()] = p
	}
	return r
}

// Get returns a registered provider by adapter name.
func (r *Registry) Get(name string) (Provider, bool) {
	if r == nil {
		return nil, false
	}
	p, ok := r.providers[name]
	return p, ok
}

// All returns all registered providers in deterministic registration order.
func (r *Registry) All() []Provider {
	if r == nil {
		return nil
	}
	out := make([]Provider, 0, len(r.order))
	for _, name := range r.order {
		out = append(out, r.providers[name])
	}
	return out
}

// Select chooses the first registered provider whose verified SandboxOffer accepts spec.
func (r *Registry) Select(spec *sandboxv1alpha1.SandboxSpec) (Provider, string, error) {
	if r == nil || len(r.order) == 0 {
		return nil, "no providers registered", ErrNoEligibleProvider
	}
	reasons := make([]string, 0, len(r.order))
	for _, name := range r.order {
		p := r.providers[name]
		offer := p.Offer()
		reason := offer.Rejection(spec)
		if reason == "" {
			return p, "", nil
		}
		reasons = append(reasons, fmt.Sprintf("%s: %s", name, reason))
	}
	return nil, strings.Join(reasons, "; "), ErrNoEligibleProvider
}

var secretTokenPattern = regexp.MustCompile(`(?i)(bearer\s+[a-z0-9._\-+/=]+|sk-[a-z0-9_\-]{6,}|token=[a-z0-9._\-+/=]+|api[_-]?key[=:]\s*[a-z0-9._\-+/=]+)`)

// RedactSecrets strips bearer tokens, API keys, and query secrets from errors and logs (#282).
func RedactSecrets(msg string, knownSecrets ...string) string {
	out := secretTokenPattern.ReplaceAllString(msg, "[REDACTED]")
	for _, secret := range knownSecrets {
		if trimmed := strings.TrimSpace(secret); trimmed != "" {
			out = strings.ReplaceAll(out, trimmed, "[REDACTED]")
		}
	}
	return out
}
