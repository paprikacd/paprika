package sandboxes

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"

	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	"github.com/benebsworth/paprika/internal/compute"
)

// Sentinel errors for AppProject sandbox multi-tenancy enforcement (#284).
var (
	ErrCrossTenantDenied       = errors.New("sandbox request denied: namespace not authorized for AppProject")
	ErrQuotaExceeded           = errors.New("sandbox request denied: AppProject quota exceeded")
	ErrBudgetExceeded          = errors.New("sandbox request denied: AppProject spend budget exceeded")
	ErrCredentialCrossTenant   = errors.New("credential secret reference must reside in the requesting namespace")
	ErrNetworkPolicyUnenforced = errors.New("provider cannot enforce requested egress policy or default-deny ingress")
)

// ProjectSandboxPolicy defines per-AppProject sandbox quotas, allowed namespaces, network policy, and budget (#284).
type ProjectSandboxPolicy struct {
	Project                string
	AllowedNamespaces      []string
	AllowedProviders       []string
	AllowedEgressPolicies  []string
	MaxConcurrentSandboxes int
	MaxTotalCPU            resource.Quantity
	MaxTotalMemory         resource.Quantity
	MaxBudgetMicros        int64
	RequireDenyIngress     bool
}

// TenantUsageSnapshot represents current active sandbox consumption inside one AppProject.
type TenantUsageSnapshot struct {
	ActiveSandboxes int
	TotalCPU        resource.Quantity
	TotalMemory     resource.Quantity
	AccruedMicros   int64
}

// PolicyAuditEvent records an authorization allow/deny decision with zero leaked secrets.
type PolicyAuditEvent struct {
	Timestamp time.Time
	Project   string
	Namespace string
	Sandbox   string
	Allowed   bool
	Reason    string
}

// PolicyEnforcer validates namespace/project RBAC, quotas, budgets, credential isolation, and network capabilities.
type PolicyEnforcer struct {
	policies map[string]ProjectSandboxPolicy
	AuditLog []PolicyAuditEvent
}

// NewPolicyEnforcer creates an AppProject sandbox policy enforcer.
func NewPolicyEnforcer(policies ...ProjectSandboxPolicy) *PolicyEnforcer {
	m := make(map[string]ProjectSandboxPolicy, len(policies))
	for i := range policies {
		m[policies[i].Project] = policies[i]
	}
	return &PolicyEnforcer{policies: m}
}

// AuthorizeSandbox checks project/namespace binding, provider capability & network policy, quotas, and budget.
func (e *PolicyEnforcer) AuthorizeSandbox(
	sb *sandboxv1alpha1.Sandbox,
	offer *compute.SandboxOffer,
	usage *TenantUsageSnapshot,
	now time.Time,
) error {
	project := string(sb.Spec.ProjectRef)
	pol, ok := e.policies[project]
	if !ok || !slices.Contains(pol.AllowedNamespaces, sb.Namespace) {
		return e.recordDeny(project, sb.Namespace, sb.Name, now, fmt.Errorf("%w: project=%q namespace=%q", ErrCrossTenantDenied, project, sb.Namespace))
	}
	if err := checkNetworkAndProviderPolicy(&pol, sb, offer); err != nil {
		return e.recordDeny(project, sb.Namespace, sb.Name, now, err)
	}
	if err := checkQuotasAndBudget(&pol, sb, usage); err != nil {
		return e.recordDeny(project, sb.Namespace, sb.Name, now, err)
	}
	e.AuditLog = append(e.AuditLog, PolicyAuditEvent{
		Timestamp: now.UTC(), Project: project, Namespace: sb.Namespace, Sandbox: sb.Name, Allowed: true, Reason: "authorized",
	})
	return nil
}

// ValidateCredentialRef prevents cross-namespace secret reads (#284 credential isolation).
func ValidateCredentialRef(requestNamespace, secretNamespace, secretName string) error {
	if strings.TrimSpace(secretName) == "" {
		return fmt.Errorf("%w: secret name required", ErrCredentialCrossTenant)
	}
	if secretNamespace != "" && secretNamespace != requestNamespace {
		return fmt.Errorf("%w: secret namespace %q != %q", ErrCredentialCrossTenant, secretNamespace, requestNamespace)
	}
	return nil
}

func (e *PolicyEnforcer) recordDeny(project, ns, name string, now time.Time, err error) error {
	e.AuditLog = append(e.AuditLog, PolicyAuditEvent{
		Timestamp: now.UTC(), Project: project, Namespace: ns, Sandbox: name, Allowed: false, Reason: RedactSecrets(err.Error()),
	})
	return err
}

func checkNetworkAndProviderPolicy(pol *ProjectSandboxPolicy, sb *sandboxv1alpha1.Sandbox, offer *compute.SandboxOffer) error {
	if len(pol.AllowedProviders) > 0 && offer != nil && !slices.Contains(pol.AllowedProviders, offer.Adapter) {
		return fmt.Errorf("%w: provider %q not allowed for project %q", ErrCrossTenantDenied, offer.Adapter, pol.Project)
	}
	egress := "restricted"
	if sb.Spec.Network != nil && sb.Spec.Network.EgressPolicy != "" {
		egress = sb.Spec.Network.EgressPolicy
	}
	if len(pol.AllowedEgressPolicies) > 0 && !slices.Contains(pol.AllowedEgressPolicies, egress) {
		return fmt.Errorf("%w: egress policy %q forbidden by project %q", ErrNetworkPolicyUnenforced, egress, pol.Project)
	}
	if offer != nil && !slices.Contains(offer.EgressPolicies, egress) {
		return fmt.Errorf("%w: provider %q does not enforce egress policy %q", ErrNetworkPolicyUnenforced, offer.Adapter, egress)
	}
	return nil
}

func checkQuotasAndBudget(pol *ProjectSandboxPolicy, sb *sandboxv1alpha1.Sandbox, usage *TenantUsageSnapshot) error {
	if usage == nil {
		return nil
	}
	if pol.MaxConcurrentSandboxes > 0 && usage.ActiveSandboxes+1 > pol.MaxConcurrentSandboxes {
		return fmt.Errorf("%w: concurrent sandboxes %d >= max %d", ErrQuotaExceeded, usage.ActiveSandboxes, pol.MaxConcurrentSandboxes)
	}
	if err := checkResourceQuota(sb.Spec.Runtime.CPU.String(), usage.TotalCPU, pol.MaxTotalCPU, "cpu"); err != nil {
		return err
	}
	if err := checkResourceQuota(sb.Spec.Runtime.Memory.String(), usage.TotalMemory, pol.MaxTotalMemory, "memory"); err != nil {
		return err
	}
	if pol.MaxBudgetMicros > 0 && usage.AccruedMicros >= pol.MaxBudgetMicros {
		return fmt.Errorf("%w: accrued %d >= limit %d", ErrBudgetExceeded, usage.AccruedMicros, pol.MaxBudgetMicros)
	}
	return nil
}

func checkResourceQuota(reqStr string, current, limit resource.Quantity, kind string) error {
	if limit.IsZero() {
		return nil
	}
	reqQty, err := resource.ParseQuantity(reqStr)
	if err != nil {
		return fmt.Errorf("%w: invalid %s quantity", ErrQuotaExceeded, kind)
	}
	total := current.DeepCopy()
	total.Add(reqQty)
	if total.Cmp(limit) > 0 {
		return fmt.Errorf("%w: %s request %s exceeds project limit %s", ErrQuotaExceeded, kind, total.String(), limit.String())
	}
	return nil
}
