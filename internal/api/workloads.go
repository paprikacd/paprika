// Workloads project namespace-scoped Sandbox resources into the fleet console.
// Providers write observations to the Sandbox status subresource.
package apiserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/observability"

	"connectrpc.com/connect"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	sandbox "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	pb "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

// +kubebuilder:rbac:groups=sandboxes.paprika.io,resources=sandboxes,verbs=get;list;watch;create;delete
// +kubebuilder:rbac:groups=sandboxes.paprika.io,resources=sandboxruns,verbs=get;list;watch;create

func (s *PaprikaServer) ListWorkloads(ctx context.Context, req *connect.Request[pb.ListWorkloadsRequest]) (*connect.Response[pb.ListWorkloadsResponse], error) {
	if ns := req.Msg.GetNamespace(); ns != "" && len(validation.IsDNS1123Label(ns)) > 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid namespace"))
	}
	var list sandbox.SandboxList
	if err := s.client.List(ctx, &list, client.InNamespace(req.Msg.GetNamespace())); err != nil {
		return nil, fmt.Errorf("list sandboxes: %w", err)
	}
	allowed := make(map[auth.ProjectRef]bool)
	out := &pb.ListWorkloadsResponse{}
	for i := range list.Items {
		item := &list.Items[i]
		project := auth.ProjectRef{Namespace: item.Namespace, Name: string(item.Spec.ProjectRef)}
		if project.Name == "" {
			continue
		}
		if _, seen := allowed[project]; !seen {
			err := s.authorizeProject(ctx, auth.ActionRead, auth.ResourceWorkloads, project.Namespace, project.Name)
			if err != nil && !workloadAccessDenied(err) {
				return nil, fmt.Errorf("resolve workload access: %w", err)
			}
			allowed[project] = err == nil
		}
		if allowed[project] {
			out.Workloads = append(out.Workloads, projectWorkload(item))
		}
	}
	slices.SortFunc(out.Workloads, func(a, b *pb.Workload) int {
		return cmp.Or(strings.Compare(a.Namespace, b.Namespace), strings.Compare(a.Name, b.Name))
	})
	return connect.NewResponse(out), nil
}

func workloadAccessDenied(err error) bool {
	return errors.Is(err, auth.ErrUnauthorized) || apierrors.IsNotFound(err)
}

func validWorkloadAddress(namespace, name string) bool {
	return len(validation.IsDNS1123Label(namespace)) == 0 && len(validation.IsDNS1123Subdomain(name)) == 0
}

type workloadIdentity interface {
	GetNamespace() string
	GetName() string
	GetUid() string
}

func (s *PaprikaServer) workloadTarget(ctx context.Context, key workloadIdentity, action auth.Action) (*sandbox.Sandbox, error) {
	if !validWorkloadAddress(key.GetNamespace(), key.GetName()) || key.GetUid() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("namespace, workload name and UID are required"))
	}
	var item sandbox.Sandbox
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: key.GetNamespace(), Name: key.GetName()}, &item); err != nil {
		return nil, fmt.Errorf("get sandbox: %w", err)
	}
	project := string(item.Spec.ProjectRef)
	if project == "" {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("workload not found"))
	}
	if err := s.authorizeProject(ctx, action, auth.ResourceWorkloads, item.Namespace, project); err != nil {
		if workloadAccessDenied(err) {
			if action == auth.ActionRead || s.authorizeProject(ctx, auth.ActionRead, auth.ResourceWorkloads, item.Namespace, project) != nil {
				return nil, connect.NewError(connect.CodeNotFound, errors.New("workload not found"))
			}
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("workload write access required"))
		}
		return nil, fmt.Errorf("resolve workload access: %w", err)
	}
	if string(item.UID) != key.GetUid() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this workload was replaced; refresh the inventory"))
	}
	return &item, nil
}

func (s *PaprikaServer) GetWorkload(ctx context.Context, req *connect.Request[pb.GetWorkloadRequest]) (*connect.Response[pb.GetWorkloadResponse], error) {
	item, err := s.workloadTarget(ctx, req.Msg, auth.ActionRead)
	if err != nil {
		return nil, err
	}
	var runs sandbox.SandboxRunList
	if err := s.client.List(ctx, &runs, client.InNamespace(item.Namespace)); err != nil {
		return nil, fmt.Errorf("list sandbox runs: %w", err)
	}
	out := &pb.GetWorkloadResponse{Workload: projectWorkload(item), Conditions: convertConditions(item.Status.Conditions)}
	out.CanManage = s.authorizeProject(ctx, auth.ActionWrite, auth.ResourceWorkloads, item.Namespace, string(item.Spec.ProjectRef)) == nil
	for i := range runs.Items {
		run := &runs.Items[i]
		if targetsWorkload(run, item) {
			out.Runs = append(out.Runs, projectWorkloadRun(run))
		}
	}
	slices.SortFunc(out.Runs, func(a, b *pb.WorkloadRun) int {
		if a.CreatedAt != b.CreatedAt {
			return strings.Compare(b.CreatedAt, a.CreatedAt)
		}
		return strings.Compare(a.Name, b.Name)
	})
	out.TotalRuns = safeInt32(len(out.Runs))
	const historyLimit = 50
	if len(out.Runs) > historyLimit {
		out.Runs = out.Runs[:historyLimit]
	}
	return connect.NewResponse(out), nil
}

// Exclude unclaimed, unpinned runs and prior incarnations even if the name matches.
func targetsWorkload(run *sandbox.SandboxRun, item *sandbox.Sandbox) bool {
	ref := run.Spec.SandboxRef
	if string(ref.Name) != item.Name || (ref.UID != "" && ref.UID != item.UID) {
		return false
	}
	return cmp.Or(run.Status.SandboxUID, ref.UID) == item.UID
}

func workloadTimestamp(t *metav1.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func projectWorkload(item *sandbox.Sandbox) *pb.Workload {
	rt, st := &item.Spec.Runtime, &item.Status
	out := &pb.Workload{
		Namespace: item.Namespace, Name: item.Name, Uid: string(item.UID), Project: string(item.Spec.ProjectRef),
		Image: rt.Image, RequestedCpu: rt.CPU.String(), RequestedMemory: rt.Memory.String(),
		Phase: string(st.Phase), Capabilities: st.Capabilities, CreatedAt: workloadTimestamp(&item.CreationTimestamp),
		ExpiresAt: workloadTimestamp(st.ExpiresAt), HeartbeatAt: workloadTimestamp(st.LastHeartbeatTime),
	}
	if !item.DeletionTimestamp.IsZero() {
		out.Phase = string(sandbox.SandboxTerminating)
	} else if out.Phase == "" {
		out.Phase = string(sandbox.SandboxPending)
	}
	if item.Spec.ProviderSelector != nil {
		out.PlacementSelector = metav1.FormatLabelSelector(item.Spec.ProviderSelector)
		if out.PlacementSelector == "<none>" {
			out.PlacementSelector = ""
		}
	}
	if n := item.Spec.Network; n != nil {
		out.EgressPolicy = n.EgressPolicy
	}
	if l := item.Spec.Lifecycle; l != nil {
		out.MaxLifetimeSeconds = l.MaxLifetimeSeconds
	}
	if p := st.ProviderRef; p != nil {
		out.Adapter, out.Region, out.ProviderId = p.Adapter, p.Region, p.ID
	}
	if u := st.Usage; u != nil {
		out.Usage = &pb.WorkloadUsage{ObservedAt: workloadTimestamp(&u.ObservedAt), CpuMillicores: u.CPUMillicores, MemoryBytes: u.MemoryBytes}
		if c := u.AccruedCharge; c != nil {
			out.Usage.AccruedCharge = &pb.WorkloadCharge{AmountMicros: c.AmountMicros, Currency: c.Currency}
		}
	}
	return out
}

func projectWorkloadRun(run *sandbox.SandboxRun) *pb.WorkloadRun {
	st := &run.Status
	out := &pb.WorkloadRun{Name: run.Name, Phase: string(st.Phase), Attempt: st.Attempt, ExitCode: st.ExitCode,
		CreatedAt: workloadTimestamp(&run.CreationTimestamp), StartedAt: workloadTimestamp(st.StartedAt), FinishedAt: workloadTimestamp(st.FinishedAt)}
	if out.Phase == "" {
		out.Phase = string(sandbox.RunPending)
	}
	var latest *metav1.Condition
	for i := range st.Conditions {
		c := &st.Conditions[i]
		if latest == nil || c.LastTransitionTime.After(latest.LastTransitionTime.Time) {
			latest = c
		}
	}
	if latest != nil {
		out.OutcomeReason, out.OutcomeMessage = latest.Reason, latest.Message
	}
	for _, name := range st.ArtifactRefs {
		out.ArtifactRefs = append(out.ArtifactRefs, string(name))
	}
	return out
}

func (s *PaprikaServer) CreateWorkload(ctx context.Context, req *connect.Request[pb.CreateWorkloadRequest]) (*connect.Response[pb.CreateWorkloadResponse], error) {
	m := req.Msg
	if !validWorkloadAddress(m.Namespace, m.Name) || len(validation.IsDNS1123Subdomain(m.Project)) > 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("valid Kubernetes namespace, workload and project names are required"))
	}
	if err := s.authorizeProject(ctx, auth.ActionWrite, auth.ResourceWorkloads, m.Namespace, m.Project); err != nil {
		if workloadAccessDenied(err) {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("workload write access required for project"))
		}
		return nil, fmt.Errorf("resolve project access: %w", err)
	}
	spec, err := sandboxSpecFromRequest(m)
	if err != nil {
		return nil, err
	}
	item := &sandbox.Sandbox{ObjectMeta: metav1.ObjectMeta{Name: m.Name, Namespace: m.Namespace, Annotations: observability.WorkloadTraceAnnotations(ctx)}, Spec: *spec}
	if err := s.client.Create(ctx, item); err != nil {
		return nil, fmt.Errorf("create sandbox: %w", err)
	}
	return connect.NewResponse(&pb.CreateWorkloadResponse{Workload: projectWorkload(item)}), nil
}

func positiveWorkloadQuantity(q string) bool {
	value, err := resource.ParseQuantity(q)
	return err == nil && value.Sign() > 0
}

func sandboxSpecFromRequest(m *pb.CreateWorkloadRequest) (*sandbox.SandboxSpec, error) {
	if strings.TrimSpace(m.Image) == "" || m.MaxLifetimeSeconds < 1 || m.MaxLifetimeSeconds > 86400 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("image and a lifetime between 1 and 86400 seconds are required"))
	}
	if !positiveWorkloadQuantity(m.Cpu) || !positiveWorkloadQuantity(m.Memory) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("CPU and memory must be positive Kubernetes quantities"))
	}
	selector := &metav1.LabelSelector{MatchLabels: m.ProviderLabels}
	if _, err := metav1.LabelSelectorAsSelector(selector); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid placement labels: %w", err))
	}
	spec := &sandbox.SandboxSpec{ProjectRef: sandbox.LocalResourceName(m.Project), ProviderSelector: selector,
		Runtime:   sandbox.SandboxRuntime{Image: m.Image, CPU: intstr.FromString(m.Cpu), Memory: intstr.FromString(m.Memory)},
		Lifecycle: &sandbox.SandboxLifecycle{MaxLifetimeSeconds: m.MaxLifetimeSeconds}}
	switch m.EgressPolicy {
	case "":
	case "restricted", "deny":
		spec.Network = &sandbox.SandboxNetwork{EgressPolicy: m.EgressPolicy}
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("egress policy must be restricted or deny"))
	}
	return spec, nil
}

func (s *PaprikaServer) CreateWorkloadRun(ctx context.Context, req *connect.Request[pb.CreateWorkloadRunRequest]) (*connect.Response[pb.CreateWorkloadRunResponse], error) {
	item, err := s.workloadTarget(ctx, req.Msg, auth.ActionWrite)
	if err != nil {
		return nil, err
	}
	if item.Status.Phase != sandbox.SandboxReady || !item.DeletionTimestamp.IsZero() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("workload must be ready to accept a run"))
	}
	m := req.Msg
	if len(validation.IsDNS1123Subdomain(m.RunName)) > 0 || len(m.Command) == 0 || m.Command[0] == "" || m.TimeoutSeconds < 1 || m.TimeoutSeconds > 86400 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("valid run name, executable and timeout of 1–86400 seconds are required"))
	}
	run := &sandbox.SandboxRun{ObjectMeta: metav1.ObjectMeta{Name: m.RunName, Namespace: item.Namespace, Annotations: observability.WorkloadTraceAnnotations(ctx)},
		Spec: sandbox.SandboxRunSpec{SandboxRef: sandbox.SandboxReference{Name: sandbox.LocalResourceName(item.Name), UID: item.UID},
			Command: m.Command, TimeoutSeconds: m.TimeoutSeconds}}
	if err := s.client.Create(ctx, run); err != nil {
		return nil, fmt.Errorf("create sandbox run: %w", err)
	}
	return connect.NewResponse(&pb.CreateWorkloadRunResponse{Run: projectWorkloadRun(run)}), nil
}

func (s *PaprikaServer) TerminateWorkload(ctx context.Context, req *connect.Request[pb.TerminateWorkloadRequest]) (*connect.Response[pb.TerminateWorkloadResponse], error) {
	item, err := s.workloadTarget(ctx, req.Msg, auth.ActionWrite)
	if err != nil {
		return nil, err
	}
	if err := s.client.Delete(ctx, item, client.Preconditions{UID: &item.UID}); err != nil {
		return nil, fmt.Errorf("request sandbox cleanup: %w", err)
	}
	return connect.NewResponse(&pb.TerminateWorkloadResponse{}), nil
}
