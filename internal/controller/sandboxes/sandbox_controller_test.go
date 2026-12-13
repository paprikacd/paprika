package sandboxes

import (
	"context"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	sb "github.com/benebsworth/paprika/internal/sandboxes"
)

func newSandboxTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := sandboxv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add sandboxes scheme: %v", err)
	}
	if err := pipelinesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add pipelines scheme: %v", err)
	}
	return scheme
}

func makeTestSandbox(name, ns string, uid types.UID, project string, created time.Time) *sandboxv1alpha1.Sandbox {
	return &sandboxv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:              name,
			Namespace:         ns,
			UID:               uid,
			Generation:        1,
			CreationTimestamp: metav1.NewTime(created),
		},
		Spec: sandboxv1alpha1.SandboxSpec{
			ProjectRef: sandboxv1alpha1.LocalResourceName(project),
			Runtime: sandboxv1alpha1.SandboxRuntime{
				Image:  "alpine:3.20",
				CPU:    intstr.FromString("500m"),
				Memory: intstr.FromString("512Mi"),
			},
			Lifecycle: &sandboxv1alpha1.SandboxLifecycle{MaxLifetimeSeconds: 300},
			Network:   &sandboxv1alpha1.SandboxNetwork{EgressPolicy: "restricted"},
			Execution: &sandboxv1alpha1.SandboxExecution{AgentMode: "preferred"},
		},
	}
}

func TestSandboxReconcilerLostCreateRecoveryAndDeleteOutageZeroLeak(t *testing.T) {
	scheme := newSandboxTestScheme(t)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	obj := makeTestSandbox("sb-resilient", "alpha-ns", "uid-sb-1", "team-alpha", now)

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&sandboxv1alpha1.Sandbox{}).
		WithObjects(obj).
		Build()

	provider := sb.NewFaultInjectingFakeProvider("fake-a37")
	provider.NowFn = func() time.Time { return now }
	provider.Faults.LoseCreateResponseOnce = true
	provider.Faults.FailDeleteTimes = 2

	tel, err := sb.NewTelemetry(nil)
	if err != nil {
		t.Fatalf("NewTelemetry: %v", err)
	}
	policy := sb.NewPolicyEnforcer(sb.ProjectSandboxPolicy{
		Project:                "team-alpha",
		AllowedNamespaces:      []string{"alpha-ns"},
		AllowedProviders:       []string{"fake-a37"},
		AllowedEgressPolicies:  []string{"restricted", "deny"},
		MaxConcurrentSandboxes: 2,
		MaxTotalCPU:            resource.MustParse("4"),
		MaxTotalMemory:         resource.MustParse("4Gi"),
	})

	rec := &SandboxReconciler{
		Client:    cl,
		Scheme:    scheme,
		Registry:  sb.NewRegistry(provider),
		Policy:    policy,
		Telemetry: tel,
		NowFn:     func() time.Time { return now },
	}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "alpha-ns", Name: "sb-resilient"}}

	// Step 1: First reconcile adds finalizer BEFORE any provider call (#281).
	res, err := rec.Reconcile(context.Background(), req)
	if err != nil || res.RequeueAfter <= 0 {
		t.Fatalf("reconcile 1 (finalizer): res=%+v err=%v", res, err)
	}
	if provider.CreateCalls != 0 {
		t.Fatalf("expected 0 provider calls before finalizer persisted, got %d", provider.CreateCalls)
	}

	// Step 2: Second reconcile provisions, response lost -> phase=Provisioning, requeues with backoff.
	res, err = rec.Reconcile(context.Background(), req)
	if err != nil || res.RequeueAfter <= 0 {
		t.Fatalf("reconcile 2 (lost create): res=%+v err=%v", res, err)
	}
	if provider.CreateCalls != 1 || provider.ActiveCount() != 1 {
		t.Fatalf("expected 1 create call & 1 live instance, got calls=%d active=%d", provider.CreateCalls, provider.ActiveCount())
	}

	// Step 3: Third reconcile recovers owned instance via ListOwnedSandboxes with ZERO duplicate creates!
	_, err = rec.Reconcile(context.Background(), req)
	if err != nil {
		t.Fatalf("reconcile 3 (recover): %v", err)
	}
	if provider.CreateCalls != 1 || provider.ActiveCount() != 1 {
		t.Fatalf("duplicate create detected! calls=%d active=%d", provider.CreateCalls, provider.ActiveCount())
	}
	got := mustGetSandbox(t, cl, req.NamespacedName)
	if got.Status.Phase != sandboxv1alpha1.SandboxReady || got.Status.ProviderRef == nil {
		t.Fatalf("expected Ready + bound ProviderRef, got phase=%s ref=%+v", got.Status.Phase, got.Status.ProviderRef)
	}
	boundRef := *got.Status.ProviderRef

	// Step 4: Heartbeat degrades -> phase transitions to Degraded without altering immutable ProviderRef.
	provider.Faults.DegradeHeartbeat = true
	if _, err = rec.Reconcile(context.Background(), req); err != nil {
		t.Fatalf("reconcile 4 (degraded): %v", err)
	}
	got = mustGetSandbox(t, cl, req.NamespacedName)
	if got.Status.Phase != sandboxv1alpha1.SandboxDegraded {
		t.Fatalf("expected Degraded phase, got %s", got.Status.Phase)
	}
	if got.Status.ProviderRef == nil || *got.Status.ProviderRef != boundRef {
		t.Fatalf("ProviderRef mutated: got %+v want %+v", got.Status.ProviderRef, boundRef)
	}

	// Step 5: Delete object; 2 transient provider delete outages retain finalizer; 3rd succeeds with zero leaks!
	assertDeleteRetryThenZeroLeak(t, cl, rec, provider, tel, req, &got)
}

func mustGetSandbox(t *testing.T, cl client.Client, key types.NamespacedName) sandboxv1alpha1.Sandbox {
	t.Helper()
	var got sandboxv1alpha1.Sandbox
	if err := cl.Get(context.Background(), key, &got); err != nil {
		t.Fatalf("get sandbox %s: %v", key, err)
	}
	return got
}

func assertDeleteRetryThenZeroLeak(
	t *testing.T,
	cl client.Client,
	rec *SandboxReconciler,
	provider *sb.FaultInjectingFakeProvider,
	tel *sb.Telemetry,
	req ctrl.Request,
	got *sandboxv1alpha1.Sandbox,
) {
	t.Helper()
	if err := cl.Delete(context.Background(), got); err != nil {
		t.Fatalf("delete sandbox: %v", err)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		res, err := rec.Reconcile(context.Background(), req)
		if err != nil || res.RequeueAfter <= 0 {
			t.Fatalf("delete retry %d: res=%+v err=%v", attempt, res, err)
		}
		current := mustGetSandbox(t, cl, req.NamespacedName)
		if !controllerutil.ContainsFinalizer(&current, SandboxFinalizer) {
			t.Fatalf("finalizer removed prematurely on retry %d", attempt)
		}
	}
	if _, err := rec.Reconcile(context.Background(), req); err != nil {
		t.Fatalf("final delete reconcile: %v", err)
	}
	if provider.ActiveCount() != 0 {
		t.Fatalf("expected 0 leaked instances after finalization, got %d", provider.ActiveCount())
	}
	if tel.Snapshot().Retries < 3 {
		t.Fatalf("expected >= 3 retries recorded, got %+v", tel.Snapshot())
	}
}

func TestSandboxTTLExpiryOrphanSweeperAndPolicyDenial(t *testing.T) {
	scheme := newSandboxTestScheme(t)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

	ttlObj := makeTestSandbox("sb-ttl", "alpha-ns", "uid-ttl", "team-alpha", now)
	deniedObj := makeTestSandbox("sb-denied", "rogue-ns", "uid-rogue", "team-alpha", now)

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&sandboxv1alpha1.Sandbox{}).
		WithObjects(ttlObj, deniedObj).
		Build()

	provider := sb.NewFaultInjectingFakeProvider("fake-a37")
	provider.NowFn = func() time.Time { return now }
	provider.InjectOrphan("orphan-ext-99", "uid-deleted-long-ago", "alpha-ns", "ghost")

	tel, _ := sb.NewTelemetry(nil)
	policy := sb.NewPolicyEnforcer(sb.ProjectSandboxPolicy{
		Project:               "team-alpha",
		AllowedNamespaces:     []string{"alpha-ns"},
		AllowedProviders:      []string{"fake-a37"},
		AllowedEgressPolicies: []string{"restricted"},
	})
	rec := &SandboxReconciler{
		Client:    cl,
		Scheme:    scheme,
		Registry:  sb.NewRegistry(provider),
		Policy:    policy,
		Telemetry: tel,
		NowFn:     func() time.Time { return now },
	}

	// Cross-tenant sandbox fails without creating external instance.
	deniedReq := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "rogue-ns", Name: "sb-denied"}}
	_, _ = rec.Reconcile(context.Background(), deniedReq) // finalizer
	_, err := rec.Reconcile(context.Background(), deniedReq)
	if err != nil {
		t.Fatalf("reconcile denied: %v", err)
	}
	var gotDenied sandboxv1alpha1.Sandbox
	_ = cl.Get(context.Background(), deniedReq.NamespacedName, &gotDenied)
	if gotDenied.Status.Phase != sandboxv1alpha1.SandboxFailed {
		t.Fatalf("expected Failed for cross-tenant sandbox, got %s", gotDenied.Status.Phase)
	}
	if provider.CreateCalls != 0 || tel.Snapshot().QuotaDenials != 1 {
		t.Fatalf("expected 0 provider creates and 1 denial, got creates=%d snap=%+v", provider.CreateCalls, tel.Snapshot())
	}

	// Provision TTL sandbox, then advance clock past 300s -> automatic cleanup.
	ttlReq := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "alpha-ns", Name: "sb-ttl"}}
	_, _ = rec.Reconcile(context.Background(), ttlReq) // finalizer
	_, _ = rec.Reconcile(context.Background(), ttlReq) // provision -> Ready
	if provider.CreateCalls != 1 {
		t.Fatalf("expected 1 create for ttl sandbox, got %d", provider.CreateCalls)
	}

	// Orphan sweeper deletes injected orphan while sparing live sb-ttl!
	sweeper := &OrphanSweeper{
		Client:    cl,
		Registry:  sb.NewRegistry(provider),
		Telemetry: tel,
		NowFn:     func() time.Time { return now },
	}
	report, err := sweeper.Sweep(context.Background())
	if err != nil {
		t.Fatalf("orphan sweep: %v", err)
	}
	if report.Orphans != 1 || report.Deleted != 1 || provider.ActiveCount() != 1 {
		t.Fatalf("unexpected sweep report=%+v active=%d", report, provider.ActiveCount())
	}

	// Advance clock past MaxLifetimeSeconds (300s) -> reconciler terminates and deletes sandbox.
	now = now.Add(301 * time.Second)
	_, err = rec.Reconcile(context.Background(), ttlReq)
	if err != nil {
		t.Fatalf("reconcile expired ttl: %v", err)
	}
	// Finish deletion finalizer on expired sandbox.
	_, err = rec.Reconcile(context.Background(), ttlReq)
	if err != nil {
		t.Fatalf("finalize expired ttl: %v", err)
	}
	if provider.ActiveCount() != 0 {
		t.Fatalf("expected 0 active instances after TTL expiry + orphan sweep, got %d", provider.ActiveCount())
	}
}
