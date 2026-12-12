package compute

import (
	"slices"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"

	api "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
)

// SandboxOffer lists verified capabilities of one adapter. It checks the
// admitted spec without rewriting quantities or widening a network request.
// Project authorization, available capacity and ownership are separate checks.
type SandboxOffer struct {
	Adapter           string
	Images            []string
	EgressPolicies    []string
	MaxCPU, MaxMemory resource.Quantity
	IdleExpiry        bool
	GuestAgent        bool
}

// Rejection returns a bounded status message, safe to store even when the
// request contains sensitive image paths or selector values.
func (o *SandboxOffer) Rejection(spec *api.SandboxSpec) string {
	switch {
	case !o.matches(spec.ProviderSelector):
		return "no matching provider"
	case !slices.Contains(o.Images, spec.Runtime.Image):
		return "unsupported runtime image"
	case !o.networkSupported(spec.Network):
		return "unsupported egress policy"
	case !o.lifecycleSupported(spec.Lifecycle):
		return "unsupported lifetime policy"
	case !o.agentSupported(spec.Execution):
		return "unsupported guest agent mode"
	case !fits(spec.Runtime.CPU.String(), o.MaxCPU):
		return "invalid CPU request or provider limit exceeded"
	case !fits(spec.Runtime.Memory.String(), o.MaxMemory):
		return "invalid memory request or provider limit exceeded"
	default:
		return ""
	}
}

func (o *SandboxOffer) matches(raw *metav1.LabelSelector) bool {
	if o.Adapter == "" {
		return false
	}
	if raw == nil {
		return true
	}
	selector, err := metav1.LabelSelectorAsSelector(raw)
	return err == nil && selector.Matches(labels.Set{"provider": o.Adapter})
}

func (o *SandboxOffer) networkSupported(policy *api.SandboxNetwork) bool {
	return policy != nil && policy.EgressPolicy != "" && slices.Contains(o.EgressPolicies, policy.EgressPolicy)
}

func (o *SandboxOffer) lifecycleSupported(life *api.SandboxLifecycle) bool {
	if life == nil || life.MaxLifetimeSeconds <= 0 {
		return false
	}
	idle := life.IdleTTLSeconds
	return idle == nil || (o.IdleExpiry && *idle > 0 && *idle <= life.MaxLifetimeSeconds)
}

func (o *SandboxOffer) agentSupported(exec *api.SandboxExecution) bool {
	if exec == nil {
		return true
	}
	switch exec.AgentMode {
	case "", "preferred", "disabled":
		return true
	case "required":
		return o.GuestAgent
	default:
		return false
	}
}

func fits(raw string, limit resource.Quantity) bool {
	request, err := resource.ParseQuantity(raw)
	return err == nil && request.Sign() > 0 && request.Cmp(limit) <= 0
}
