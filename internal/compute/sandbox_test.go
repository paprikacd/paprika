package compute

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	api "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
)

func TestSandboxOffer(t *testing.T) {
	offer := SandboxOffer{Adapter: "partner-x", Images: []string{"test"}, EgressPolicies: []string{"deny"},
		MaxCPU: resource.MustParse("2"), MaxMemory: resource.MustParse("1Gi")}
	base := api.SandboxSpec{Runtime: api.SandboxRuntime{Image: "test", CPU: intstr.FromString("2000m"), Memory: intstr.FromString("1024Mi")},
		Lifecycle: &api.SandboxLifecycle{MaxLifetimeSeconds: 60}, Network: &api.SandboxNetwork{EgressPolicy: "deny"}}
	require.Empty(t, offer.Rejection(&base))
	base.ProviderSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"provider": "partner-x"}}
	require.Empty(t, offer.Rejection(&base))
	idle := int32(30)
	for reason, change := range map[string]func(*api.SandboxSpec){
		"provider": func(s *api.SandboxSpec) { s.ProviderSelector.MatchLabels["provider"] = "another" },
		"selector": func(s *api.SandboxSpec) {
			s.ProviderSelector.MatchExpressions = []metav1.LabelSelectorRequirement{{Key: "x", Operator: "invalid"}}
		},
		"network": func(s *api.SandboxSpec) { s.Network.EgressPolicy = "restricted" },
		"image":   func(s *api.SandboxSpec) { s.Runtime.Image = "private-image" },
		"idle":    func(s *api.SandboxSpec) { s.Lifecycle.IdleTTLSeconds = &idle },
		"agent":   func(s *api.SandboxSpec) { s.Execution = &api.SandboxExecution{AgentMode: "required"} },
		"zero":    func(s *api.SandboxSpec) { s.Runtime.CPU = intstr.FromInt32(0) },
		"cpu":     func(s *api.SandboxSpec) { s.Runtime.CPU = intstr.FromString("2001m") },
		"memory":  func(s *api.SandboxSpec) { s.Runtime.Memory = intstr.FromString("1025Mi") },
	} {
		t.Run(reason, func(t *testing.T) {
			spec := base.DeepCopy()
			change(spec)
			message := offer.Rejection(spec)
			require.NotEmpty(t, message)
			require.NotContains(t, message, "private-image")
		})
	}
	offer.GuestAgent, offer.IdleExpiry = true, true
	base.Execution = &api.SandboxExecution{AgentMode: "required"}
	base.Lifecycle.IdleTTLSeconds = &idle
	require.Empty(t, offer.Rejection(&base))
}
