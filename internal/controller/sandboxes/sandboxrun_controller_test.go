package sandboxes

import (
	"context"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	sb "github.com/benebsworth/paprika/internal/sandboxes"
)

func setupReadySandbox(t *testing.T, provider *sb.FaultInjectingFakeProvider, ns, name string, uid types.UID, now time.Time) *sandboxv1alpha1.Sandbox {
	t.Helper()
	obj := makeTestSandbox(name, ns, uid, "team-alpha", now)
	info, err := provider.EnsureSandbox(context.Background(), &sb.EnsureSandboxRequest{
		OperationKey: "sb-" + string(uid),
		SandboxUID:   uid,
		Namespace:    ns,
		Name:         name,
		Project:      "team-alpha",
		Spec:         obj.Spec,
	})
	if err != nil {
		t.Fatalf("setup ensure sandbox: %v", err)
	}
	obj.Status.Phase = sandboxv1alpha1.SandboxReady
	obj.Status.ProviderRef = &sandboxv1alpha1.ProviderReference{
		Adapter: info.Adapter,
		ID:      info.InstanceID,
		Region:  info.Region,
	}
	return obj
}

func TestSandboxRunHappyPathGuestAgentZeroExitAndArtifacts(t *testing.T) {
	scheme := newSandboxTestScheme(t)
	now := time.Date(2026, 12, 13, 12, 15, 0, 0, time.UTC)
	provider := sb.NewFaultInjectingFakeProvider("fake-a37")
	readySB := setupReadySandbox(t, provider, "alpha-ns", "sb-exec", "uid-exec-1", now)

	run := &sandboxv1alpha1.SandboxRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "run-build",
			Namespace:  "alpha-ns",
			UID:        "uid-run-1",
			Generation: 1,
		},
		Spec: sandboxv1alpha1.SandboxRunSpec{
			SandboxRef:     sandboxv1alpha1.SandboxReference{Name: "sb-exec", UID: "uid-exec-1"},
			Command:        []string{"/bin/sh", "-c", "go test ./..."},
			TimeoutSeconds: 120,
			ArtifactPaths:  []string{"/workspace/report.json"},
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&sandboxv1alpha1.Sandbox{}, &sandboxv1alpha1.SandboxRun{}).
		WithObjects(readySB, run).
		Build()

	tel, _ := sb.NewTelemetry(nil)
	rec := &SandboxRunReconciler{
		Client:    cl,
		Scheme:    scheme,
		Registry:  sb.NewRegistry(provider),
		Telemetry: tel,
		NowFn:     func() time.Time { return now },
	}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "alpha-ns", Name: "run-build"}}
	if _, err := rec.Reconcile(context.Background(), req); err != nil {
		t.Fatalf("reconcile run: %v", err)
	}

	var got sandboxv1alpha1.SandboxRun
	if err := cl.Get(context.Background(), req.NamespacedName, &got); err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.Status.Phase != sandboxv1alpha1.RunSucceeded {
		t.Fatalf("expected Succeeded, got %s", got.Status.Phase)
	}
	if got.Status.ExitCode == nil || *got.Status.ExitCode != 0 {
		t.Fatalf("expected explicit ExitCode=0, got %v", got.Status.ExitCode)
	}
	if provider.AgentCalls != 1 || provider.ExecCalls != 1 {
		t.Fatalf("expected guest-agent execution once, got agent=%d exec=%d", provider.AgentCalls, provider.ExecCalls)
	}
	if len(got.Status.ArtifactRefs) != 1 {
		t.Fatalf("expected 1 exported artifact ref, got %v", got.Status.ArtifactRefs)
	}

	// Verify Artifact CR created in same namespace.
	var art pipelinesv1alpha1.Artifact
	if err := cl.Get(context.Background(), types.NamespacedName{Namespace: "alpha-ns", Name: string(got.Status.ArtifactRefs[0])}, &art); err != nil {
		t.Fatalf("expected same-namespace Artifact CR: %v", err)
	}
	if art.Spec.Reference != "/workspace/report.json" {
		t.Fatalf("unexpected artifact reference: %s", art.Spec.Reference)
	}

	// Re-reconciling terminal run must NOT replay execution.
	if _, err := rec.Reconcile(context.Background(), req); err != nil {
		t.Fatalf("terminal re-reconcile: %v", err)
	}
	if provider.ExecCalls != 1 {
		t.Fatalf("terminal run replayed! execCalls=%d", provider.ExecCalls)
	}
}

func TestSandboxRunUncertainUnknownBlocksReplayAndUIDMismatchFails(t *testing.T) {
	scheme := newSandboxTestScheme(t)
	now := time.Date(2026, 12, 13, 12, 20, 0, 0, time.UTC)
	provider := sb.NewFaultInjectingFakeProvider("fake-a37")
	provider.Faults.UncertainExecOnce = true
	provider.Faults.InspectExecReturnsUnknown = true

	readySB := setupReadySandbox(t, provider, "alpha-ns", "sb-fence", "uid-fence-1", now)
	unknownRun := &sandboxv1alpha1.SandboxRun{
		ObjectMeta: metav1.ObjectMeta{Name: "run-uncertain", Namespace: "alpha-ns", UID: "uid-run-unk", Generation: 1},
		Spec: sandboxv1alpha1.SandboxRunSpec{
			SandboxRef: sandboxv1alpha1.SandboxReference{Name: "sb-fence"},
			Command:    []string{"/bin/deploy"},
		},
	}
	recreatedRun := &sandboxv1alpha1.SandboxRun{
		ObjectMeta: metav1.ObjectMeta{Name: "run-recreated", Namespace: "alpha-ns", UID: "uid-run-rec", Generation: 1},
		Spec: sandboxv1alpha1.SandboxRunSpec{
			SandboxRef: sandboxv1alpha1.SandboxReference{Name: "sb-fence"},
			Command:    []string{"/bin/echo", "hi"},
		},
		Status: sandboxv1alpha1.SandboxRunStatus{
			Phase:       sandboxv1alpha1.RunRunning,
			SandboxUID:  "uid-old-incarnation",
			Attempt:     1,
			LeaseEpoch:  1,
			ExecutionID: "run-uid-run-rec-a1",
		},
	}
	traversalRun := &sandboxv1alpha1.SandboxRun{
		ObjectMeta: metav1.ObjectMeta{Name: "run-traversal", Namespace: "alpha-ns", UID: "uid-run-trav", Generation: 1},
		Spec: sandboxv1alpha1.SandboxRunSpec{
			SandboxRef:    sandboxv1alpha1.SandboxReference{Name: "sb-fence"},
			Command:       []string{"/bin/true"},
			ArtifactPaths: []string{"/workspace/../../etc/passwd"},
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&sandboxv1alpha1.Sandbox{}, &sandboxv1alpha1.SandboxRun{}).
		WithObjects(readySB, unknownRun, recreatedRun, traversalRun).
		Build()

	rec := &SandboxRunReconciler{
		Client:   cl,
		Scheme:   scheme,
		Registry: sb.NewRegistry(provider),
		NowFn:    func() time.Time { return now },
	}

	// 1) Uncertain timeout -> requeues, then InspectExec returns "unknown" -> RunUnknown, ExitCode=nil, NO replay!
	unkReq := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "alpha-ns", Name: "run-uncertain"}}
	res, err := rec.Reconcile(context.Background(), unkReq)
	if err != nil || res.RequeueAfter <= 0 {
		t.Fatalf("first uncertain reconcile: res=%+v err=%v", res, err)
	}
	if _, err := rec.Reconcile(context.Background(), unkReq); err != nil {
		t.Fatalf("second reconcile inspecting unknown: %v", err)
	}
	var gotUnk sandboxv1alpha1.SandboxRun
	_ = cl.Get(context.Background(), unkReq.NamespacedName, &gotUnk)
	if gotUnk.Status.Phase != sandboxv1alpha1.RunUnknown || gotUnk.Status.ExitCode != nil {
		t.Fatalf("expected RunUnknown with nil ExitCode, got phase=%s exit=%v", gotUnk.Status.Phase, gotUnk.Status.ExitCode)
	}
	// Third reconcile must never replay!
	_, _ = rec.Reconcile(context.Background(), unkReq)
	if provider.ExecCalls != 1 {
		t.Fatalf("unknown outcome was replayed! execCalls=%d", provider.ExecCalls)
	}

	// 2) Recreated Sandbox with new UID -> rejected without executing!
	recReq := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "alpha-ns", Name: "run-recreated"}}
	if _, err := rec.Reconcile(context.Background(), recReq); err != nil {
		t.Fatalf("recreated sandbox reconcile: %v", err)
	}
	var gotRec sandboxv1alpha1.SandboxRun
	_ = cl.Get(context.Background(), recReq.NamespacedName, &gotRec)
	if gotRec.Status.Phase != sandboxv1alpha1.RunFailed {
		t.Fatalf("expected RunFailed on Sandbox UID mismatch, got %s", gotRec.Status.Phase)
	}
	if provider.ExecCalls != 1 {
		t.Fatalf("mismatched Sandbox UID executed! execCalls=%d", provider.ExecCalls)
	}

	// 3) Artifact path traversal rejected cleanly before dispatch.
	travReq := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "alpha-ns", Name: "run-traversal"}}
	if _, err := rec.Reconcile(context.Background(), travReq); err != nil {
		t.Fatalf("traversal reconcile: %v", err)
	}
	var gotTrav sandboxv1alpha1.SandboxRun
	_ = cl.Get(context.Background(), travReq.NamespacedName, &gotTrav)
	if gotTrav.Status.Phase != sandboxv1alpha1.RunFailed {
		t.Fatalf("expected RunFailed for traversal artifact path, got %s", gotTrav.Status.Phase)
	}
	if provider.ExecCalls != 1 {
		t.Fatalf("traversal run executed! execCalls=%d", provider.ExecCalls)
	}
}
