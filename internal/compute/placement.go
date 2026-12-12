// Package compute interprets provider registration and execution evidence.
// Reading a registration does not grant permission to place or execute work.
package compute

import (
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	ProviderLabel = "compute.paprika.io/provider"
	RuntimeLabel  = "compute.paprika.io/runtime"
	AgentLabel    = "compute.paprika.io/node-agent"
	NamespaceUID  = "compute.paprika.io/namespace-uid"
	RateMicros    = "compute.paprika.io/hourly-rate-micros"
	RateCurrency  = "compute.paprika.io/hourly-rate-currency"
)

// Placement keeps infrastructure, worker mode and node agent independent.
// NamespaceUID binds a dedicated worker to one incarnation of a namespace.
type Placement struct {
	Runtime, Provider, Agent string
	NamespaceUID             string
	Bridged                  bool
}

// Identify uses the registration contract, never a list of vendor names.
// A partially configured bridge must not fall through to native node access.
func Identify(node *corev1.Node) Placement {
	labels := node.Labels
	provider := labels[ProviderLabel]
	mode := labels[RuntimeLabel]
	uid, bound := node.Annotations[NamespaceUID]
	_, worker := labels["compute.paprika.io/worker"]
	if bound || worker || mode == "sandbox" || provider == "micropod-local" {
		agent := labels[AgentLabel]
		if provider == "micropod-local" {
			provider, agent = "local", "micropod"
		}
		if mode != "instance" {
			mode = "sandbox"
		}
		return Placement{Runtime: mode, Provider: provider, Agent: agent, NamespaceUID: uid, Bridged: true}
	}
	if mode != "instance" {
		mode = "kubernetes"
	}
	if provider == "" {
		provider = infrastructure(node.Spec.ProviderID)
	}
	return Placement{Runtime: mode, Provider: provider, Agent: "kubelet"}
}

func infrastructure(id string) string {
	scheme, instance, ok := strings.Cut(id, "://")
	if ok && instance != "" && len(validation.IsDNS1123Label(scheme)) == 0 {
		return scheme
	}
	return ""
}

// AllowsNamespace is a binding check in addition to the caller's RBAC.
func (p Placement) AllowsNamespace(uid string) bool {
	return !p.Bridged || (uid != "" && p.NamespaceUID == uid)
}

// HourlyRate is an operator-configured rate for a whole worker. Never use
// this as a billed amount or allocate it to each Pod sharing the worker.
func HourlyRate(node *corev1.Node) (amount int64, currency string, valid bool) {
	currency = node.Annotations[RateCurrency]
	value := node.Annotations[RateMicros]
	if len(currency) != 3 || strings.Trim(currency, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" || value == "" || strings.Trim(value, "0123456789") != "" {
		return 0, "", false
	}
	micros, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, "", false
	}
	return micros, currency, true
}

// Startup measures creation through the first start of every declared app
// container. This is not readiness, provider API time or an image pull.
// The last state after a restart cannot establish the first start.
func Startup(pod *corev1.Pod) (time.Duration, bool) {
	if pod.CreationTimestamp.IsZero() || len(pod.Spec.Containers) == 0 {
		return 0, false
	}
	statuses := make(map[string]*corev1.ContainerStatus, len(pod.Status.ContainerStatuses))
	for i := range pod.Status.ContainerStatuses {
		state := &pod.Status.ContainerStatuses[i]
		statuses[state.Name] = state
	}
	var end time.Time
	for i := range pod.Spec.Containers {
		start := firstStart(statuses[pod.Spec.Containers[i].Name])
		if start.IsZero() || start.Before(pod.CreationTimestamp.Time) {
			return 0, false
		}
		if start.After(end) {
			end = start
		}
	}
	return end.Sub(pod.CreationTimestamp.Time), true
}

func firstStart(state *corev1.ContainerStatus) time.Time {
	if state == nil || state.RestartCount != 0 || state.LastTerminationState.Terminated != nil {
		return time.Time{}
	}
	switch {
	case state.State.Running != nil:
		return state.State.Running.StartedAt.Time
	case state.State.Terminated != nil:
		return state.State.Terminated.StartedAt.Time
	default:
		return time.Time{}
	}
}

// Scheduled returns the observed PodScheduled transition. This interval
// includes admission and queueing. It is not scheduler CPU time.
func Scheduled(pod *corev1.Pod) (time.Duration, bool) {
	if pod.CreationTimestamp.IsZero() || pod.Spec.NodeName == "" {
		return 0, false
	}
	for i := range pod.Status.Conditions {
		c := &pod.Status.Conditions[i]
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionTrue && !c.LastTransitionTime.Time.Before(pod.CreationTimestamp.Time) {
			return c.LastTransitionTime.Sub(pod.CreationTimestamp.Time), true
		}
	}
	return 0, false
}
