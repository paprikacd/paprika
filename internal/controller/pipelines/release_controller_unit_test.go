package pipelines

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	agentserver "github.com/benebsworth/paprika/internal/agent/server"
	"github.com/benebsworth/paprika/internal/analysis"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/gates"
	"github.com/benebsworth/paprika/internal/governance"
	"github.com/benebsworth/paprika/internal/traffic"
	trafficmocks "github.com/benebsworth/paprika/internal/traffic/mocks"
)

// fakeAgentClient is a test double for AgentClient that avoids importing the
// generated mocks package and the resulting import cycle.
type fakeAgentClient struct {
	applyFunc func(context.Context, *agentserver.ApplyRequest) (*agentserver.ApplyResponse, error)
}

func (f *fakeAgentClient) Apply(ctx context.Context, req *agentserver.ApplyRequest) (*agentserver.ApplyResponse, error) {
	if f.applyFunc != nil {
		return f.applyFunc(ctx, req)
	}
	return &agentserver.ApplyResponse{}, nil
}

// mockTrafficRouterFactory returns a TrafficRouterFactory that always returns the given router and error.
func mockTrafficRouterFactory(router traffic.WeightRouter, err error) TrafficRouterFactory {
	return func(_ *pipelinesv1alpha1.TrafficRouter, _ dynamic.Interface, _, _, _ string) (traffic.WeightRouter, error) {
		return router, err
	}
}

func TestReleaseReconcilerKnowsStatefulWorkloadGVRs(t *testing.T) {
	t.Parallel()

	reconciler := &ReleaseReconciler{}
	statefulSet, err := reconciler.gvrFromKind("StatefulSet", "apps", "v1")
	if err != nil {
		t.Fatalf("gvrFromKind(StatefulSet) error: %v", err)
	}
	if statefulSet != (schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "statefulsets"}) {
		t.Fatalf("StatefulSet GVR = %+v", statefulSet)
	}
	if !managedGVRPresent(schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "statefulsets"}) {
		t.Fatalf("managedGVRs missing StatefulSet cleanup GVR")
	}
	if !managedGVRPresent(schema.GroupVersionResource{Group: "", Version: "v1", Resource: "persistentvolumeclaims"}) {
		t.Fatalf("managedGVRs missing PVC cleanup GVR")
	}
	cronJob, err := reconciler.gvrFromKind("CronJob", "batch", "v1")
	if err != nil {
		t.Fatalf("gvrFromKind(CronJob) error: %v", err)
	}
	if cronJob != (schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "cronjobs"}) {
		t.Fatalf("CronJob GVR = %+v", cronJob)
	}
	if !managedGVRPresent(schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "cronjobs"}) {
		t.Fatalf("managedGVRs missing CronJob cleanup GVR")
	}
}

func managedGVRPresent(want schema.GroupVersionResource) bool {
	for _, got := range managedGVRs {
		if got == want {
			return true
		}
	}
	return false
}

type releaseFakeAnalyzer struct {
	results []analysis.Result
}

func (f *releaseFakeAnalyzer) RunChecks(_ context.Context, _ string, _ []pipelinesv1alpha1.AnalysisCheck) []analysis.Result {
	return f.results
}

type fakeGateExecutor struct {
	result gates.GateResult
}

func (f *fakeGateExecutor) Execute(_ context.Context, _ gates.GateConfig) gates.GateResult {
	return f.result
}

type fakeApprovalEvaluator struct {
	results map[string]*gates.ApprovalGateResult
}

func (f *fakeApprovalEvaluator) Evaluate(_ context.Context, gate *gates.ApprovalGate, _ *gates.ApprovalGatePayload, _ string) *gates.ApprovalGateResult {
	if r, ok := f.results[gate.Name]; ok {
		return r
	}
	return &gates.ApprovalGateResult{Status: gates.ApprovalGateStatusPending}
}

func TestReleaseReconciler_renderManifests_usesReleaseScopedSnapshotName(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = pipelinesv1alpha1.AddToScheme(scheme)

	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "git-app-dev", Namespace: "default"},
		Spec:       pipelinesv1alpha1.StageSpec{Name: "dev"},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(stage).Build()
	release := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{Name: "git-app-release-abc12345", Namespace: "default"},
		Spec:       pipelinesv1alpha1.ReleaseSpec{Target: stage.Name},
	}
	r := &ReleaseReconciler{
		client:           c,
		TemplateRenderer: &fakeAllTemplatesRenderer{manifests: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: rendered\n")},
	}

	_, snapshotName, err := r.renderManifests(ctx, release, stage)
	if err != nil {
		t.Fatalf("renderManifests failed: %v", err)
	}
	want := release.Name + "-manifest-snapshot"
	if snapshotName != want {
		t.Fatalf("snapshotName = %q, want %q", snapshotName, want)
	}
}

// Stop at the renderer so this test observes exactly what would be applied
// without creating snapshots or writing any resources.
type canaryRenderCapture struct {
	templates []pipelinesv1alpha1.Template
	params    map[string]string
	stop      error
}

func (c *canaryRenderCapture) RenderAll(_ context.Context, templates []pipelinesv1alpha1.Template, params map[string]string) ([]byte, error) {
	c.templates, c.params = templates, params
	return nil, c.stop
}

func TestReleaseReconciler_canarySourceRevision(t *testing.T) {
	ctx := t.Context()
	scheme := runtime.NewScheme()
	if err := pipelinesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	tmpl := &pipelinesv1alpha1.Template{
		ObjectMeta: metav1.ObjectMeta{Name: "chart", Namespace: "default"},
		Spec: pipelinesv1alpha1.TemplateSpec{Type: "git", Git: &pipelinesv1alpha1.GitSourceSpec{
			RepoURL: "https://example.com/repo.git", Revision: "main",
		}},
	}
	stage := &pipelinesv1alpha1.Stage{Spec: pipelinesv1alpha1.StageSpec{Templates: []string{tmpl.Name}}}
	pinned := strings.Repeat("a", 40)
	hash := pinned + ":chart"
	release := &pipelinesv1alpha1.Release{ObjectMeta: metav1.ObjectMeta{
		Name: "app-release", Namespace: tmpl.Namespace,
		Annotations: map[string]string{sourceRevisionAnnotation: pinned, sourceHashAnnotation: hash},
	}}
	capture := &canaryRenderCapture{stop: errors.New("stop after render inputs")}
	r := &ReleaseReconciler{client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(tmpl).Build(), TemplateRenderer: capture}

	for _, weight := range []int{10, 50, 100} {
		if err := r.applyCanaryWeight(ctx, release, stage, weight); !errors.Is(err, capture.stop) {
			t.Fatalf("step %d: render failure not propagated: %v", weight, err)
		}
		if len(capture.templates) != 1 || capture.params["canaryWeight"] != strconv.Itoa(weight) || capture.params["features.canary.enabled"] != "true" {
			t.Fatalf("step %d: unexpected render inputs", weight)
		}
		rendered := capture.templates[0]
		if rendered.Spec.Git.Revision != pinned || rendered.Status.SourceRevision != pinned || rendered.Status.SourceHash != hash {
			t.Errorf("step %d: got revision %q and source %q/%q, want the pinned release", weight, rendered.Spec.Git.Revision, rendered.Status.SourceRevision, rendered.Status.SourceHash)
		}

		// Simulate the live template advancing between reconciliations.
		if err := r.client.Get(ctx, client.ObjectKeyFromObject(tmpl), tmpl); err != nil {
			t.Fatal(err)
		}
		if tmpl.Spec.Git.Revision == pinned {
			t.Fatal("changed the stored template")
		}
		tmpl.Spec.Git.Revision = strings.Repeat("b", 40)
		if err := r.client.Update(ctx, tmpl); err != nil {
			t.Fatal(err)
		}
	}
	// Standalone releases without source annotations retain the stage source.
	release.Annotations = nil
	if err := r.applyCanaryWeight(ctx, release, stage, 10); !errors.Is(err, capture.stop) {
		t.Fatal(err)
	}
	if got := capture.templates[0].Spec.Git.Revision; got != tmpl.Spec.Git.Revision {
		t.Fatalf("unpinned revision = %q", got)
	}
}

func TestReleaseReconciler_fetchStageTemplates_stampsReleaseSourceIdentity(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = pipelinesv1alpha1.AddToScheme(scheme)

	template := &pipelinesv1alpha1.Template{
		ObjectMeta: metav1.ObjectMeta{Name: "git-app-template", Namespace: "default"},
		Spec: pipelinesv1alpha1.TemplateSpec{
			Type: "git",
			Git:  &pipelinesv1alpha1.GitSourceSpec{RepoURL: "https://example.com/repo.git", Revision: "main"},
		},
	}
	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "git-app-dev", Namespace: "default"},
		Spec:       pipelinesv1alpha1.StageSpec{Name: "dev", Templates: []string{template.Name}},
	}
	release := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "git-app-release-abc12345",
			Namespace: "default",
			Annotations: map[string]string{
				sourceHashAnnotation:     "commit123456789abc:chart123456789abc",
				sourceRevisionAnnotation: "commit123456789abcdef",
			},
		},
	}
	r := &ReleaseReconciler{
		client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(template, stage).Build(),
	}

	templates, err := r.fetchStageTemplates(ctx, release, stage)
	if err != nil {
		t.Fatalf("fetchStageTemplates failed: %v", err)
	}
	if got := templates[0].Status.SourceHash; got != release.Annotations[sourceHashAnnotation] {
		t.Fatalf("template source hash = %q, want release annotation", got)
	}
	if got := templates[0].Status.SourceRevision; got != release.Annotations[sourceRevisionAnnotation] {
		t.Fatalf("template source revision = %q, want release annotation", got)
	}
	if got := templates[0].Spec.Git.Revision; got != release.Annotations[sourceRevisionAnnotation] {
		t.Fatalf("template git revision = %q, want release source revision", got)
	}
}

func TestReleaseReconciler_verify(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		gateCfgs  []pipelinesv1alpha1.GateConfig
		setupMock func(m *fakeGateExecutor)
		want      bool
	}{
		{
			name:     "no gates returns true",
			gateCfgs: nil,
			setupMock: func(m *fakeGateExecutor) {
				// no calls expected
			},
			want: true,
		},
		{
			name: "single passing gate",
			gateCfgs: []pipelinesv1alpha1.GateConfig{
				{Type: "smoke-test", Endpoint: "http://test"},
			},
			setupMock: func(m *fakeGateExecutor) {
				m.result = gates.GateResult{Passed: true}
			},
			want: true,
		},
		{
			name: "failing gate returns false",
			gateCfgs: []pipelinesv1alpha1.GateConfig{
				{Type: "smoke-test", Endpoint: "http://test"},
			},
			setupMock: func(m *fakeGateExecutor) {
				m.result = gates.GateResult{Passed: false, Message: "timeout"}
			},
			want: false,
		},
		{
			name: "multiple gates all pass",
			gateCfgs: []pipelinesv1alpha1.GateConfig{
				{Type: "smoke-test", Endpoint: "http://a"},
				{Type: "duration", Timeout: 1},
			},
			setupMock: func(m *fakeGateExecutor) {
				m.result = gates.GateResult{Passed: true}
			},
			want: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mockGate := &fakeGateExecutor{}
			tc.setupMock(mockGate)

			r := &ReleaseReconciler{
				GateExecutor: mockGate,
			}

			release := &pipelinesv1alpha1.Release{
				Spec: pipelinesv1alpha1.ReleaseSpec{
					Verify: tc.gateCfgs,
				},
			}

			got := r.verify(context.Background(), release)
			if got != tc.want {
				t.Errorf("verify() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReleaseReconciler_runCanaryAnalysis(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		checks    []pipelinesv1alpha1.AnalysisCheck
		setupMock func(m *releaseFakeAnalyzer)
		wantStop  bool
		wantErr   bool
	}{
		{
			name:   "no checks returns no rollback",
			checks: nil,
			setupMock: func(m *releaseFakeAnalyzer) {
				// no calls
			},
			wantStop: false,
			wantErr:  false,
		},
		{
			name: "all checks pass",
			checks: []pipelinesv1alpha1.AnalysisCheck{
				{Type: "http", URL: "http://test"},
			},
			setupMock: func(m *releaseFakeAnalyzer) {
				m.results = []analysis.Result{{Passed: true, Message: "OK"}}
			},
			wantStop: false,
			wantErr:  false,
		},
		{
			name: "failing dry-run check is only recorded",
			checks: []pipelinesv1alpha1.AnalysisCheck{
				{Type: "http", URL: "http://test", DryRun: true},
			},
			setupMock: func(m *releaseFakeAnalyzer) {
				m.results = []analysis.Result{{Passed: false, Message: "timeout", Evidence: &analysis.TypedEvidence{DryRun: true}}}
			},
			wantStop: false,
			wantErr:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mockAnalyzer := &releaseFakeAnalyzer{}
			tc.setupMock(mockAnalyzer)

			r := &ReleaseReconciler{
				Analyzer: mockAnalyzer,
			}

			release := &pipelinesv1alpha1.Release{}
			canaryCfg := &pipelinesv1alpha1.CanaryConfig{
				Analysis: &pipelinesv1alpha1.AnalysisConfig{
					Checks:         tc.checks,
					RollbackOnFail: false,
				},
			}

			gotStop, err := r.runCanaryAnalysis(context.Background(), release, canaryCfg, nil, logr.Discard())
			if (err != nil) != tc.wantErr {
				t.Errorf("runCanaryAnalysis() error = %v, wantErr %v", err, tc.wantErr)
				return
			}
			if gotStop != tc.wantStop {
				t.Errorf("runCanaryAnalysis() stop = %v, want %v", gotStop, tc.wantStop)
			}
		})
	}
}

func TestReleaseReconciler_routerForStage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		trafficRouter *pipelinesv1alpha1.TrafficRouter
		setupFactory  TrafficRouterFactory
		wantErr       bool
		wantNil       bool
	}{
		{
			name:          "no traffic router returns nil",
			trafficRouter: nil,
			setupFactory:  nil,
			wantErr:       false,
			wantNil:       true,
		},
		{
			name: "successful router creation",
			trafficRouter: &pipelinesv1alpha1.TrafficRouter{
				Provider: "istio",
				Istio: &pipelinesv1alpha1.IstioRouterConfig{
					StableService: "svc-stable",
					CanaryService: "svc-canary",
				},
			},
			setupFactory: mockTrafficRouterFactory(&trafficmocks.MockWeightRouter{}, nil),
			wantErr:      false,
			wantNil:      false,
		},
		{
			name: "factory error",
			trafficRouter: &pipelinesv1alpha1.TrafficRouter{
				Provider: "gateway-api",
				GatewayAPI: &pipelinesv1alpha1.GatewayAPIRouterConfig{
					StableService: "svc-stable",
					CanaryService: "svc-canary",
				},
			},
			setupFactory: mockTrafficRouterFactory(nil, errors.New("unsupported")),
			wantErr:      true,
			wantNil:      false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := &ReleaseReconciler{
				TrafficRouterFactory: tc.setupFactory,
				DynamicClient:        dynamicfake.NewSimpleDynamicClient(runtime.NewScheme()),
			}

			stage := &pipelinesv1alpha1.Stage{
				Spec: pipelinesv1alpha1.StageSpec{
					TrafficRouter: tc.trafficRouter,
				},
			}
			release := &pipelinesv1alpha1.Release{
				ObjectMeta: metav1.ObjectMeta{Name: "test-release"},
			}

			router, err := r.routerForStage(context.Background(), stage, release)
			if (err != nil) != tc.wantErr {
				t.Errorf("routerForStage() error = %v, wantErr %v", err, tc.wantErr)
				return
			}
			if tc.wantNil && router != nil {
				t.Errorf("routerForStage() = %v, want nil", router)
			}
		})
	}
}

func TestCanaryStepStartedAt_advancesOnlyAfterInterval(t *testing.T) {
	t.Parallel()

	// When CanaryStepIndex > 0 and CanaryStepStartedAt is recent relative to
	// (stepIdx * interval), the controller should requeue rather than advance.
	// This protects against watch-event-driven fast-forward through the canary
	// when the status update triggers an immediate re-reconcile.

	interval := 5 * time.Second
	stepIdx := 1
	fakeClock := clock.NewFake(time.Now())
	r := &ReleaseReconciler{Clock: fakeClock}

	stepStartedAt := metav1.NewTime(fakeClock.Now())
	release := &pipelinesv1alpha1.Release{
		Status: pipelinesv1alpha1.ReleaseStatus{
			CanaryStepIndex:     stepIdx,
			CanaryStepStartedAt: &stepStartedAt,
		},
	}
	canaryCfg := &pipelinesv1alpha1.CanaryConfig{
		IntervalSeconds: int(interval.Seconds()),
	}

	// We are inside the wait window — controller must not advance.
	res, throttled := r.checkCanaryThrottle(logr.Discard(), release, canaryCfg, stepIdx)
	if !throttled {
		t.Error("expected canary step to be throttled inside the wait window")
	}
	if res.RequeueAfter <= 0 {
		t.Errorf("expected positive RequeueAfter, got %v", res.RequeueAfter)
	}

	// After waiting past the threshold, the step should be allowed to advance.
	fakeClock.Add(2 * interval)
	res, throttled = r.checkCanaryThrottle(logr.Discard(), release, canaryCfg, stepIdx)
	if throttled {
		t.Error("expected canary step to advance after the wait window passed")
	}
	if res.RequeueAfter != 0 {
		t.Errorf("expected zero RequeueAfter when not throttled, got %v", res.RequeueAfter)
	}
}

func TestReleaseReconciler_applyViaAgent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		cluster     pipelinesv1alpha1.ClusterRef
		applyFunc   func(context.Context, *agentserver.ApplyRequest) (*agentserver.ApplyResponse, error)
		wantErr     bool
		errContains string
	}{
		{
			name: "successful apply via explicit agent address",
			cluster: pipelinesv1alpha1.ClusterRef{
				Name:         "remote",
				Namespace:    "ns",
				Mode:         pipelinesv1alpha1.ClusterModeAgent,
				AgentAddress: "http://agent.example:8083",
			},
			applyFunc: func(_ context.Context, req *agentserver.ApplyRequest) (*agentserver.ApplyResponse, error) {
				expected := &agentserver.ApplyRequest{
					Namespace: "default",
					AppName:   "my-app",
					Manifests: []byte("kind: ConfigMap\n"),
				}
				if req.Namespace != expected.Namespace || req.AppName != expected.AppName || string(req.Manifests) != string(expected.Manifests) {
					return nil, errors.New("unexpected request")
				}
				return &agentserver.ApplyResponse{}, nil
			},
		},
		{
			name: "agent errors are wrapped",
			cluster: pipelinesv1alpha1.ClusterRef{
				Name:         "remote",
				Namespace:    "ns",
				Mode:         pipelinesv1alpha1.ClusterModeAgent,
				AgentAddress: "http://agent.example:8083",
			},
			applyFunc: func(context.Context, *agentserver.ApplyRequest) (*agentserver.ApplyResponse, error) {
				return nil, errors.New("connection refused")
			},
			wantErr:     true,
			errContains: "agent apply",
		},
		{
			name: "agent returns apply errors",
			cluster: pipelinesv1alpha1.ClusterRef{
				Name:         "remote",
				Namespace:    "ns",
				Mode:         pipelinesv1alpha1.ClusterModeAgent,
				AgentAddress: "http://agent.example:8083",
			},
			applyFunc: func(context.Context, *agentserver.ApplyRequest) (*agentserver.ApplyResponse, error) {
				return &agentserver.ApplyResponse{Errors: []string{"forbidden"}}, nil
			},
			wantErr:     true,
			errContains: "forbidden",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeAgentClient{applyFunc: tc.applyFunc}

			r := &ReleaseReconciler{
				AgentClientBuilder: func(_ string) AgentApplier {
					return fake
				},
			}

			err := r.applyViaAgent(context.Background(), &tc.cluster, "default", "my-app", []byte("kind: ConfigMap\n"))
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if !strings.Contains(err.Error(), tc.errContains) {
					t.Errorf("error %q does not contain %q", err.Error(), tc.errContains)
				}
			} else if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestReleaseReconciler_applyManifestsForCluster_routesToAgent(t *testing.T) {
	t.Parallel()

	fake := &fakeAgentClient{applyFunc: func(context.Context, *agentserver.ApplyRequest) (*agentserver.ApplyResponse, error) {
		return &agentserver.ApplyResponse{}, nil
	}}

	r := &ReleaseReconciler{
		AgentClientBuilder: func(_ string) AgentApplier {
			return fake
		},
	}

	cluster := pipelinesv1alpha1.ClusterRef{
		Name:         "remote",
		Namespace:    "ns",
		Mode:         pipelinesv1alpha1.ClusterModeAgent,
		AgentAddress: "http://agent.example:8083",
	}

	unrestricted := policySet{policies: pipelinesv1alpha1.DefaultManagementPolicies(), target: "remote"}
	if err := r.applyManifestsForCluster(context.Background(), "default", &cluster, "my-app", "my-release", []byte("k: v\n"), nil, nil, unrestricted); err != nil {
		t.Fatalf("applyManifestsForCluster returned error: %v", err)
	}
}

func TestReleaseReconciler_applyAllDocuments_AppliesPortableHelmResources(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	registerUnstructured := func(gvk schema.GroupVersionKind) {
		scheme.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		scheme.AddKnownTypeWithName(schema.GroupVersionKind{
			Group:   gvk.Group,
			Version: gvk.Version,
			Kind:    gvk.Kind + "List",
		}, &unstructured.UnstructuredList{})
	}
	registerUnstructured(schema.GroupVersionKind{Version: "v1", Kind: "ServiceAccount"})
	registerUnstructured(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	registerUnstructured(schema.GroupVersionKind{Group: "serving.knative.dev", Version: "v1", Kind: "Service"})

	dynClient := dynamicfake.NewSimpleDynamicClient(scheme)
	manifests := []byte(`apiVersion: v1
kind: ServiceAccount
metadata:
  name: telesis-api-release
automountServiceAccountToken: false
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: telesis-api-release
spec:
  parentRefs:
    - name: paprika
      namespace: envoy-gateway-system
  hostnames:
    - origin-vke.telesis.dev
  rules:
    - backendRefs:
         - name: telesis-api-release
           port: 9500
---
apiVersion: serving.knative.dev/v1
kind: Service
metadata:
  name: telesis-api-release
spec:
  template:
    spec:
      containers:
        - image: example.com/telesis-api:latest
`)

	r := &ReleaseReconciler{}
	applied, err := r.applyAllDocuments(
		context.Background(),
		logr.Discard(),
		dynClient,
		engine.SplitYAMLDocuments(manifests),
		"paprika-e2e",
		"telesis-api",
		"telesis-api-release",
		&pipelinesv1alpha1.SyncOptions{Replace: true},
		nil,
	)
	if err != nil {
		t.Fatalf("applyAllDocuments returned error: %v", err)
	}
	if applied != 3 {
		t.Fatalf("expected 3 applied resources, got %d", applied)
	}

	saGVR := schema.GroupVersionResource{Version: "v1", Resource: "serviceaccounts"}
	if _, err := dynClient.Resource(saGVR).Namespace("paprika-e2e").Get(context.Background(), "telesis-api-release", metav1.GetOptions{}); err != nil {
		t.Fatalf("service account was not applied: %v", err)
	}

	routeGVR := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
	if _, err := dynClient.Resource(routeGVR).Namespace("paprika-e2e").Get(context.Background(), "telesis-api-release", metav1.GetOptions{}); err != nil {
		t.Fatalf("http route was not applied: %v", err)
	}

	knativeServiceGVR := schema.GroupVersionResource{Group: "serving.knative.dev", Version: "v1", Resource: "services"}
	if _, err := dynClient.Resource(knativeServiceGVR).Namespace("paprika-e2e").Get(context.Background(), "telesis-api-release", metav1.GetOptions{}); err != nil {
		t.Fatalf("Knative service was not applied: %v", err)
	}
}

func TestReleaseReconciler_promote_blocksGovernanceViolation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const ns = "default"
	const projectName = "restricted-release-project"

	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add corev1 to scheme: %v", err)
	}
	if err := corev1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add corev1alpha1 to scheme: %v", err)
	}
	if err := pipelinesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add pipelinesv1alpha1 to scheme: %v", err)
	}

	const appName = "release-governance-app"
	const stageName = "release-governance-stage"
	const snapshotName = "release-governance-snapshot"
	const releaseName = "release-governance-release"

	project := &corev1alpha1.AppProject{
		ObjectMeta: metav1.ObjectMeta{
			Name:      projectName,
			Namespace: ns,
		},
		Spec: corev1alpha1.AppProjectSpec{
			Description: "Only ConfigMaps allowed",
			Kinds:       []string{"ConfigMap"},
		},
	}
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      appName,
			Namespace: ns,
			UID:       types.UID("app-uid"),
		},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: projectName,
		},
	}
	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{
			Name:      stageName,
			Namespace: ns,
		},
		Spec: pipelinesv1alpha1.StageSpec{
			Name:      stageName,
			Ring:      1,
			Templates: []string{},
		},
	}
	snapshot := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      snapshotName,
			Namespace: ns,
		},
		Data: map[string]string{
			"manifests.yaml": "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: blocked-deployment\nspec:\n  replicas: 1\n",
		},
	}
	release := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:       releaseName,
			Namespace:  ns,
			Finalizers: []string{releaseFinalizer},
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion: pipelinesv1alpha1.GroupVersion.String(),
					Kind:       "Application",
					Name:       appName,
					UID:        app.UID,
				},
			},
		},
		Spec: pipelinesv1alpha1.ReleaseSpec{
			Target: stageName,
			ManifestSource: &pipelinesv1alpha1.ManifestSource{
				ConfigMapRef: snapshotName,
			},
		},
		Status: pipelinesv1alpha1.ReleaseStatus{
			Phase: pipelinesv1alpha1.ReleasePromoting,
		},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(project, app, stage, snapshot, release).WithStatusSubresource(&pipelinesv1alpha1.Release{}).Build()

	r := &ReleaseReconciler{
		client:        c,
		Scheme:        scheme,
		EventRecorder: record.NewFakeRecorder(10),
		ProjectValidator: governance.NewProjectValidator(
			governance.NewProjectResolver(c),
			governance.NewClusterResolver(c),
			nil,
		),
		PolicyEvaluator: governance.NewPolicyEvaluator(c),
	}

	_, err := r.Reconcile(ctx, reconcile.Request{
		NamespacedName: types.NamespacedName{Name: releaseName, Namespace: ns},
	})
	if err != nil {
		t.Fatalf("reconcile returned error: %v", err)
	}

	var updated pipelinesv1alpha1.Release
	if err := c.Get(ctx, types.NamespacedName{Name: releaseName, Namespace: ns}, &updated); err != nil {
		t.Fatalf("get updated release: %v", err)
	}
	if updated.Status.Phase != pipelinesv1alpha1.ReleaseFailed {
		t.Errorf("expected phase %s, got %s", pipelinesv1alpha1.ReleaseFailed, updated.Status.Phase)
	}
	cond := meta.FindStatusCondition(updated.Status.Conditions, "GovernanceChecked")
	if cond == nil {
		t.Fatalf("expected GovernanceChecked condition")
	}
	if cond.Status != metav1.ConditionFalse {
		t.Errorf("expected GovernanceChecked=False, got %s", cond.Status)
	}
	if cond.Reason != "ProjectViolation" {
		t.Errorf("expected reason ProjectViolation, got %s", cond.Reason)
	}
}

func TestReleaseReconciler_findRollbackTarget(t *testing.T) {
	t.Parallel()

	appName := "rollback-app"
	target := "dev"

	newRelease := func(name string, ts time.Time, phase pipelinesv1alpha1.ReleasePhase, snapshot string) *pipelinesv1alpha1.Release {
		return &pipelinesv1alpha1.Release{
			ObjectMeta: metav1.ObjectMeta{
				Name:              name,
				Namespace:         "default",
				CreationTimestamp: metav1.Time{Time: ts},
				Labels: map[string]string{
					engine.ApplicationNameLabelKey: appName,
				},
			},
			Spec: pipelinesv1alpha1.ReleaseSpec{
				Target: target,
			},
			Status: pipelinesv1alpha1.ReleaseStatus{
				Phase:                    phase,
				RenderedManifestSnapshot: snapshot,
			},
		}
	}

	base := time.Now().UTC().Truncate(time.Second)

	buildClient := func(objs ...client.Object) client.Client {
		scheme := runtime.NewScheme()
		_ = pipelinesv1alpha1.AddToScheme(scheme)
		return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	}

	t.Run("no previous releases returns nil", func(t *testing.T) {
		ctx := context.Background()
		current := newRelease("current", base, pipelinesv1alpha1.ReleaseFailed, "snap-current")
		r := &ReleaseReconciler{client: buildClient(current)}

		target, err := r.findRollbackTarget(ctx, current, appName)
		if err != nil {
			t.Fatalf("findRollbackTarget error: %v", err)
		}
		if target != nil {
			t.Fatalf("expected nil target, got %s", target.Name)
		}
	})

	t.Run("selects newest complete release", func(t *testing.T) {
		ctx := context.Background()
		current := newRelease("current", base.Add(3*time.Hour), pipelinesv1alpha1.ReleaseFailed, "snap-current")
		oldComplete := newRelease("old-complete", base, pipelinesv1alpha1.ReleaseComplete, "snap-old")
		newComplete := newRelease("new-complete", base.Add(2*time.Hour), pipelinesv1alpha1.ReleaseComplete, "snap-new")
		r := &ReleaseReconciler{client: buildClient(current, oldComplete, newComplete)}

		target, err := r.findRollbackTarget(ctx, current, appName)
		if err != nil {
			t.Fatalf("findRollbackTarget error: %v", err)
		}
		if target == nil || target.Name != "new-complete" {
			t.Fatalf("expected new-complete, got %v", target)
		}
	})

	t.Run("falls back to newest non-failed with snapshot, including superseded", func(t *testing.T) {
		ctx := context.Background()
		current := newRelease("current", base.Add(2*time.Hour), pipelinesv1alpha1.ReleaseFailed, "snap-current")
		failed := newRelease("failed", base, pipelinesv1alpha1.ReleaseFailed, "snap-failed")
		// The release that was just replaced is the correct rollback target:
		// superseded releases keep their steady-state manifest snapshot.
		superseded := newRelease("superseded", base.Add(time.Hour), pipelinesv1alpha1.ReleaseSuperseded, "snap-super")
		viable := newRelease("viable", base.Add(30*time.Minute), pipelinesv1alpha1.ReleasePromoting, "snap-viable")
		r := &ReleaseReconciler{client: buildClient(current, failed, superseded, viable)}

		target, err := r.findRollbackTarget(ctx, current, appName)
		if err != nil {
			t.Fatalf("findRollbackTarget error: %v", err)
		}
		if target == nil || target.Name != "superseded" {
			t.Fatalf("expected superseded, got %v", target)
		}
	})

	t.Run("prefers complete over newer superseded", func(t *testing.T) {
		ctx := context.Background()
		current := newRelease("current", base.Add(3*time.Hour), pipelinesv1alpha1.ReleaseFailed, "snap-current")
		superseded := newRelease("superseded", base.Add(2*time.Hour), pipelinesv1alpha1.ReleaseSuperseded, "snap-super")
		complete := newRelease("complete", base.Add(time.Hour), pipelinesv1alpha1.ReleaseComplete, "snap-complete")
		r := &ReleaseReconciler{client: buildClient(current, superseded, complete)}

		target, err := r.findRollbackTarget(ctx, current, appName)
		if err != nil {
			t.Fatalf("findRollbackTarget error: %v", err)
		}
		if target == nil || target.Name != "complete" {
			t.Fatalf("expected complete, got %v", target)
		}
	})

	t.Run("skips releases without snapshot", func(t *testing.T) {
		ctx := context.Background()
		current := newRelease("current", base.Add(time.Hour), pipelinesv1alpha1.ReleaseFailed, "snap-current")
		noSnapshot := newRelease("no-snapshot", base, pipelinesv1alpha1.ReleaseComplete, "")
		r := &ReleaseReconciler{client: buildClient(current, noSnapshot)}

		target, err := r.findRollbackTarget(ctx, current, appName)
		if err != nil {
			t.Fatalf("findRollbackTarget error: %v", err)
		}
		if target != nil {
			t.Fatalf("expected nil target, got %s", target.Name)
		}
	})

	t.Run("skips releases with different target", func(t *testing.T) {
		ctx := context.Background()
		current := newRelease("current", base.Add(time.Hour), pipelinesv1alpha1.ReleaseFailed, "snap-current")
		otherTarget := newRelease("other-target", base, pipelinesv1alpha1.ReleaseComplete, "snap-other")
		otherTarget.Spec.Target = "prod"
		r := &ReleaseReconciler{client: buildClient(current, otherTarget)}

		target, err := r.findRollbackTarget(ctx, current, appName)
		if err != nil {
			t.Fatalf("findRollbackTarget error: %v", err)
		}
		if target != nil {
			t.Fatalf("expected nil target, got %s", target.Name)
		}
	})
}

func TestReleaseReconciler_markRolledBack_spendsRetryBudget(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = pipelinesv1alpha1.AddToScheme(scheme)

	release := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "rb-release",
			Namespace:  "default",
			Generation: 1,
		},
		Status: pipelinesv1alpha1.ReleaseStatus{
			Phase: pipelinesv1alpha1.ReleaseCanarying,
		},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(release).
		WithStatusSubresource(&pipelinesv1alpha1.Release{}).Build()
	r := &ReleaseReconciler{client: c}

	if err := r.markRolledBack(ctx, release, "prev-release", "rollback requested"); err != nil {
		t.Fatalf("markRolledBack error: %v", err)
	}

	var stored pipelinesv1alpha1.Release
	if err := c.Get(ctx, client.ObjectKey{Name: "rb-release", Namespace: "default"}, &stored); err != nil {
		t.Fatalf("get release: %v", err)
	}
	if stored.Status.Phase != pipelinesv1alpha1.ReleaseRolledBack {
		t.Fatalf("expected phase RolledBack, got %s", stored.Status.Phase)
	}
	if stored.Status.RolledBackTo != "prev-release" {
		t.Fatalf("expected RolledBackTo=prev-release, got %q", stored.Status.RolledBackTo)
	}
	// The spent retry budget is what keeps the application controller from
	// adopting this release's identity and auto-resyncing it back to life.
	got := stored.Annotations[autoRetryCountAnnotation]
	if got != strconv.Itoa(maxReleaseAutoRetries) {
		t.Fatalf("expected %s=%d, got %q", autoRetryCountAnnotation, maxReleaseAutoRetries, got)
	}
}

func TestReleaseReconciler_handleResyncAnnotation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = pipelinesv1alpha1.AddToScheme(scheme)

	tests := []struct {
		name        string
		phase       pipelinesv1alpha1.ReleasePhase
		wantPhase   pipelinesv1alpha1.ReleasePhase
		wantRequeue bool
	}{
		{"complete", pipelinesv1alpha1.ReleaseComplete, pipelinesv1alpha1.ReleasePending, true},
		{"failed", pipelinesv1alpha1.ReleaseFailed, pipelinesv1alpha1.ReleasePending, true},
		{"rolledback", pipelinesv1alpha1.ReleaseRolledBack, pipelinesv1alpha1.ReleasePending, true},
		{"superseded", pipelinesv1alpha1.ReleaseSuperseded, pipelinesv1alpha1.ReleasePending, true},
		{"promoting", pipelinesv1alpha1.ReleasePromoting, pipelinesv1alpha1.ReleasePromoting, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			release := &pipelinesv1alpha1.Release{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "app-release",
					Namespace:   "default",
					Annotations: map[string]string{"paprika.io/resync": "12345"},
				},
				Status: pipelinesv1alpha1.ReleaseStatus{Phase: tc.phase},
			}
			client := fake.NewClientBuilder().WithScheme(scheme).WithObjects(release).WithStatusSubresource(release).Build()
			r := &ReleaseReconciler{client: client, Scheme: scheme}
			var result string
			res, handled, err := r.handleResyncAnnotation(ctx, release, &result)
			if err != nil {
				t.Fatalf("handleResyncAnnotation failed: %v", err)
			}
			if !handled {
				t.Fatalf("expected resync to be handled")
			}
			if tc.wantRequeue && res.RequeueAfter == 0 {
				t.Fatalf("expected requeue")
			}

			var updated pipelinesv1alpha1.Release
			if err := client.Get(ctx, types.NamespacedName{Name: release.Name, Namespace: release.Namespace}, &updated); err != nil {
				t.Fatalf("get release: %v", err)
			}
			if updated.Status.Phase != tc.wantPhase {
				t.Fatalf("phase: got %s, want %s", updated.Status.Phase, tc.wantPhase)
			}
			if _, ok := updated.Annotations["paprika.io/resync"]; ok {
				t.Fatalf("expected resync annotation to be removed")
			}
		})
	}
}

func TestReleaseReconciler_handlePromotingPhase_awaitsApproval(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = pipelinesv1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "gate-app", Namespace: "default", UID: types.UID("uid")},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			ApprovalGates: []pipelinesv1alpha1.ApprovalGate{
				{Name: "manual-gate", Type: pipelinesv1alpha1.ApprovalGateTypeManual, Required: true},
			},
		},
	}
	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "gate-stage", Namespace: "default"},
		Spec:       pipelinesv1alpha1.StageSpec{Name: "dev", Ring: 1, Templates: []string{}},
	}
	release := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "gate-release",
			Namespace:  "default",
			Finalizers: []string{releaseFinalizer},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: pipelinesv1alpha1.GroupVersion.String(),
				Kind:       "Application",
				Name:       app.Name,
				UID:        app.UID,
			}},
		},
		Spec:   pipelinesv1alpha1.ReleaseSpec{Target: stage.Name},
		Status: pipelinesv1alpha1.ReleaseStatus{Phase: pipelinesv1alpha1.ReleasePromoting},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app, stage, release).WithStatusSubresource(&pipelinesv1alpha1.Release{}, &pipelinesv1alpha1.Application{}).Build()
	r := &ReleaseReconciler{
		client:                c,
		Scheme:                scheme,
		ApprovalGateEvaluator: &fakeApprovalEvaluator{},
	}

	_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: release.Name, Namespace: release.Namespace}})
	if err != nil {
		t.Fatalf("reconcile error: %v", err)
	}

	var updated pipelinesv1alpha1.Release
	if err := c.Get(ctx, client.ObjectKeyFromObject(release), &updated); err != nil {
		t.Fatalf("get release: %v", err)
	}
	if updated.Status.Phase != pipelinesv1alpha1.ReleaseAwaitingApproval {
		t.Errorf("phase = %s, want AwaitingApproval", updated.Status.Phase)
	}

	var updatedApp pipelinesv1alpha1.Application
	if err := c.Get(ctx, client.ObjectKeyFromObject(app), &updatedApp); err != nil {
		t.Fatalf("get app: %v", err)
	}
	if len(updatedApp.Status.Gates) != 1 || updatedApp.Status.Gates[0].Status != pipelinesv1alpha1.GateStatusPending {
		t.Errorf("gate status = %+v, want one Pending", updatedApp.Status.Gates)
	}
}

func TestReleaseReconciler_handlePromotingPhase_standaloneReleaseStageGate(t *testing.T) {
	// A Release created directly (no Application owner) is a supported flow:
	// the gate check must not fail it, and stage-level gates still apply.
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = pipelinesv1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "gate-stage", Namespace: "default"},
		Spec: pipelinesv1alpha1.StageSpec{
			Name: "dev", Ring: 1, Templates: []string{},
			ApprovalGates: []pipelinesv1alpha1.ApprovalGate{
				{Name: "stage-gate", Type: pipelinesv1alpha1.ApprovalGateTypeManual, Required: true},
			},
		},
	}
	release := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "standalone-release",
			Namespace:  "default",
			Finalizers: []string{releaseFinalizer},
		},
		Spec:   pipelinesv1alpha1.ReleaseSpec{Target: stage.Name},
		Status: pipelinesv1alpha1.ReleaseStatus{Phase: pipelinesv1alpha1.ReleasePromoting},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(stage, release).WithStatusSubresource(&pipelinesv1alpha1.Release{}).Build()
	r := &ReleaseReconciler{
		client:                c,
		Scheme:                scheme,
		ApprovalGateEvaluator: &fakeApprovalEvaluator{},
	}

	_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: release.Name, Namespace: release.Namespace}})
	if err != nil {
		t.Fatalf("reconcile error: %v", err)
	}

	var updated pipelinesv1alpha1.Release
	if err := c.Get(ctx, client.ObjectKeyFromObject(release), &updated); err != nil {
		t.Fatalf("get release: %v", err)
	}
	if updated.Status.Phase != pipelinesv1alpha1.ReleaseAwaitingApproval {
		t.Errorf("phase = %s, want AwaitingApproval", updated.Status.Phase)
	}
}

func TestReleaseReconciler_handlePromotingPhase_standaloneReleaseNoGates(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = pipelinesv1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "plain-stage", Namespace: "default"},
		Spec:       pipelinesv1alpha1.StageSpec{Name: "dev", Ring: 1, Templates: []string{}},
	}
	release := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{Name: "standalone-release", Namespace: "default"},
		Spec:       pipelinesv1alpha1.ReleaseSpec{Target: stage.Name},
		Status:     pipelinesv1alpha1.ReleaseStatus{Phase: pipelinesv1alpha1.ReleasePromoting},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(stage, release).WithStatusSubresource(&pipelinesv1alpha1.Release{}).Build()
	r := &ReleaseReconciler{client: c, Scheme: scheme, ApprovalGateEvaluator: &fakeApprovalEvaluator{}}

	approved, rejected, err := r.checkApprovalGates(ctx, release)
	if err != nil {
		t.Fatalf("checkApprovalGates error: %v", err)
	}
	if !approved || rejected {
		t.Errorf("approved=%v rejected=%v, want approved=true rejected=false", approved, rejected)
	}
}

func TestReleaseReconciler_handleAwaitingApprovalPhase_promotesWhenApproved(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = pipelinesv1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "gate-app", Namespace: "default", UID: types.UID("uid")},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			ApprovalGates: []pipelinesv1alpha1.ApprovalGate{
				{Name: "manual-gate", Type: pipelinesv1alpha1.ApprovalGateTypeManual, Required: true},
			},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			Gates: []pipelinesv1alpha1.GateStatus{
				{Name: "manual-gate", Status: pipelinesv1alpha1.GateStatusApproved, ApprovedBy: "test"},
			},
		},
	}
	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "gate-stage", Namespace: "default"},
		Spec:       pipelinesv1alpha1.StageSpec{Name: "dev", Ring: 1, Templates: []string{}},
	}
	release := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "gate-release",
			Namespace:  "default",
			Finalizers: []string{releaseFinalizer},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: pipelinesv1alpha1.GroupVersion.String(),
				Kind:       "Application",
				Name:       app.Name,
				UID:        app.UID,
			}},
		},
		Spec:   pipelinesv1alpha1.ReleaseSpec{Target: stage.Name},
		Status: pipelinesv1alpha1.ReleaseStatus{Phase: pipelinesv1alpha1.ReleaseAwaitingApproval},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app, stage, release).WithStatusSubresource(&pipelinesv1alpha1.Release{}, &pipelinesv1alpha1.Application{}).Build()
	r := &ReleaseReconciler{
		client: c,
		Scheme: scheme,
		ApprovalGateEvaluator: &fakeApprovalEvaluator{
			results: map[string]*gates.ApprovalGateResult{
				"manual-gate": {Status: gates.ApprovalGateStatusApproved, ApprovedBy: "test"},
			},
		},
	}

	_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: release.Name, Namespace: release.Namespace}})
	if err != nil {
		t.Fatalf("reconcile error: %v", err)
	}

	var updated pipelinesv1alpha1.Release
	if err := c.Get(ctx, client.ObjectKeyFromObject(release), &updated); err != nil {
		t.Fatalf("get release: %v", err)
	}
	if updated.Status.Phase != pipelinesv1alpha1.ReleasePromoting {
		t.Errorf("phase = %s, want Promoting", updated.Status.Phase)
	}
}

func TestReleaseReconciler_applyDocument_ForceRetriesOnFieldManagerConflict(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	scheme.AddKnownTypeWithName(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}, &unstructured.Unstructured{})
	scheme.AddKnownTypeWithName(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMapList"}, &unstructured.UnstructuredList{})

	dynClient := dynamicfake.NewSimpleDynamicClient(scheme)
	patches := 0
	dynClient.PrependReactor("patch", "configmaps", func(ktesting.Action) (bool, runtime.Object, error) {
		patches++
		if patches == 1 {
			return true, nil, apierrors.NewApplyConflict(
				[]metav1.StatusCause{{Type: metav1.CauseTypeFieldManagerConflict, Field: ".data.foo"}},
				`Apply failed with 1 conflict: conflict with "kubectl-client-side-apply" using v1: .data.foo`)
		}
		return true, &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "ConfigMap",
			"metadata":   map[string]interface{}{"name": "demo", "namespace": "paprika-e2e"},
		}}, nil
	})

	obj := map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata":   map[string]interface{}{"name": "demo"},
		"data":       map[string]interface{}{"foo": "bar"},
	}

	r := &ReleaseReconciler{}
	ok, err := r.applyDocument(context.Background(), logr.Discard(), dynClient, obj, "paprika-e2e", "demo-app", "demo-release", nil)
	if err != nil {
		t.Fatalf("applyDocument returned error after force retry: %v", err)
	}
	if !ok {
		t.Fatal("applyDocument reported resource as not applied")
	}
	if patches != 2 {
		t.Fatalf("expected conflict then force retry (2 patches), got %d", patches)
	}
}

func TestReleaseReconciler_applyDocument_PropagatesPersistentApplyError(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	scheme.AddKnownTypeWithName(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}, &unstructured.Unstructured{})
	scheme.AddKnownTypeWithName(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMapList"}, &unstructured.UnstructuredList{})

	dynClient := dynamicfake.NewSimpleDynamicClient(scheme)
	dynClient.PrependReactor("patch", "configmaps", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewInternalError(errors.New("boom"))
	})

	obj := map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata":   map[string]interface{}{"name": "demo"},
	}

	r := &ReleaseReconciler{}
	ok, err := r.applyDocument(context.Background(), logr.Discard(), dynClient, obj, "paprika-e2e", "demo-app", "demo-release", nil)
	if err == nil {
		t.Fatal("expected persistent apply error to propagate, got nil")
	}
	if ok {
		t.Fatal("applyDocument reported resource as applied despite error")
	}
}

func TestReleaseReconciler_applyDocument_UsesClusterScopeForClusterResources(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	scheme.AddKnownTypeWithName(schema.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinition"}, &unstructured.Unstructured{})
	scheme.AddKnownTypeWithName(schema.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinitionList"}, &unstructured.UnstructuredList{})

	dynClient := dynamicfake.NewSimpleDynamicClient(scheme)
	var gotNamespace string
	dynClient.PrependReactor("patch", "customresourcedefinitions", func(action ktesting.Action) (bool, runtime.Object, error) {
		patch, ok := action.(ktesting.PatchAction)
		if !ok {
			t.Fatalf("reactor received %T, want a PatchAction", action)
		}
		gotNamespace = patch.GetNamespace()
		return true, &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "apiextensions.k8s.io/v1",
			"kind":       "CustomResourceDefinition",
			"metadata":   map[string]interface{}{"name": "apps.deephost.io"},
		}}, nil
	})

	obj := map[string]interface{}{
		"apiVersion": "apiextensions.k8s.io/v1",
		"kind":       "CustomResourceDefinition",
		"metadata":   map[string]interface{}{"name": "apps.deephost.io"},
	}

	r := &ReleaseReconciler{}
	ok, err := r.applyDocument(context.Background(), logr.Discard(), dynClient, obj, "paprika-e2e", "demo-app", "demo-release", nil)
	if err != nil {
		t.Fatalf("applyDocument returned error: %v", err)
	}
	if !ok {
		t.Fatal("applyDocument reported resource as not applied")
	}
	if gotNamespace != "" {
		t.Errorf("cluster-scoped apply namespace = %q, want empty", gotNamespace)
	}
	metadata, ok := obj["metadata"].(map[string]interface{})
	if !ok {
		t.Fatal("manifest metadata was lost")
	}
	if _, exists := metadata["namespace"]; exists {
		t.Errorf("cluster-scoped manifest namespace = %v, want absent", metadata["namespace"])
	}
}

func TestReleaseReconciler_pruneStaleResources(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	registerUnstructured := func(gvk schema.GroupVersionKind) {
		scheme.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		scheme.AddKnownTypeWithName(schema.GroupVersionKind{
			Group:   gvk.Group,
			Version: gvk.Version,
			Kind:    gvk.Kind + "List",
		}, &unstructured.UnstructuredList{})
	}
	registerUnstructured(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"})
	registerUnstructured(schema.GroupVersionKind{Group: "serving.knative.dev", Version: "v1", Kind: "Service"})
	// Prune also lists the managed-kind table, so the fake client must know how
	// to list each of those kinds.
	registerManagedPruneKinds(registerUnstructured)

	paprikaLabels := map[string]interface{}{
		"app.paprika.io/managed-by": "paprika",
		"app.paprika.io/name":       "test-app",
	}

	// Live resources: one desired, one stale (ownerless), one generated child.
	desiredCM := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]interface{}{
			"name":      "desired-config",
			"namespace": "default",
			"labels":    paprikaLabels,
		},
		"data": map[string]interface{}{"key": "value"},
	}}
	staleCM := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]interface{}{
			"name":      "stale-config",
			"namespace": "default",
			"labels":    paprikaLabels,
		},
		"data": map[string]interface{}{"key": "stale"},
	}}
	childCM := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]interface{}{
			"name":      "child-config",
			"namespace": "default",
			"labels":    paprikaLabels,
			"ownerReferences": []interface{}{map[string]interface{}{
				"apiVersion": "v1",
				"kind":       "Secret",
				"name":       "parent-secret",
				"controller": true,
			}},
		},
		"data": map[string]interface{}{"key": "child"},
	}}

	dynClient := dynamicfake.NewSimpleDynamicClient(scheme, desiredCM, staleCM, childCM)

	// Desired manifests only contain the desired ConfigMap.
	docs := [][]byte{[]byte(`apiVersion: v1
kind: ConfigMap
metadata:
  name: desired-config
  namespace: default
data:
  key: value
`)}

	r := &ReleaseReconciler{}
	pruned, err := r.pruneStaleResources(context.Background(), logr.Discard(), dynClient, docs, "default", "test-app", nil)
	if err != nil {
		t.Fatalf("pruneStaleResources returned error: %v", err)
	}
	if pruned != 1 {
		t.Errorf("expected 1 pruned resource, got %d", pruned)
	}

	// desired-config should still exist.
	if _, getErr := dynClient.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace("default").Get(context.Background(), "desired-config", metav1.GetOptions{}); getErr != nil {
		t.Errorf("desired-config should not be pruned: %v", getErr)
	}
	// stale-config should be deleted.
	_, err = dynClient.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace("default").Get(context.Background(), "stale-config", metav1.GetOptions{})
	if err == nil {
		t.Error("stale-config should have been pruned")
	}
	// child-config should still exist (has ownerReferences).
	if _, err := dynClient.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace("default").Get(context.Background(), "child-config", metav1.GetOptions{}); err != nil {
		t.Errorf("child-config should not be pruned (has ownerReferences): %v", err)
	}
}

// TestReleaseReconciler_pruneRemovesAKindThatLeftTheBundle covers the case prune
// exists for: an application stops rendering a Service, so the Service's kind is
// absent from the new manifest set entirely. Deriving candidates from the
// desired set alone would leave it running forever.
func TestReleaseReconciler_pruneRemovesAKindThatLeftTheBundle(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	registerUnstructured := func(gvk schema.GroupVersionKind) {
		scheme.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		scheme.AddKnownTypeWithName(schema.GroupVersionKind{
			Group: gvk.Group, Version: gvk.Version, Kind: gvk.Kind + "List",
		}, &unstructured.UnstructuredList{})
	}
	registerUnstructured(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"})
	registerManagedPruneKinds(registerUnstructured)

	labels := map[string]interface{}{
		"app.paprika.io/managed-by": "paprika",
		"app.paprika.io/name":       "test-app",
	}
	orphanService := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": map[string]interface{}{
			"name": "leftover", "namespace": "default", "labels": labels,
		},
		"spec": map[string]interface{}{"ports": []interface{}{map[string]interface{}{"port": int64(80)}}},
	}}
	dynClient := dynamicfake.NewSimpleDynamicClient(scheme, orphanService)

	// The new bundle no longer renders any Service.
	docs := [][]byte{[]byte(`apiVersion: v1
kind: ConfigMap
metadata:
  name: only-config
  namespace: default
`)}

	r := &ReleaseReconciler{}
	pruned, err := r.pruneStaleResources(context.Background(), logr.Discard(), dynClient, docs, "default", "test-app", nil)
	if err != nil {
		t.Fatalf("pruneStaleResources returned error: %v", err)
	}
	if pruned != 1 {
		t.Fatalf("expected the orphaned Service to be pruned, pruned=%d", pruned)
	}
	if _, err := dynClient.Resource(schema.GroupVersionResource{Version: "v1", Resource: "services"}).
		Namespace("default").Get(context.Background(), "leftover", metav1.GetOptions{}); err == nil {
		t.Error("leftover Service should have been pruned")
	}
}

// registerManagedPruneKinds makes the fake dynamic client able to list every
// kind prune may consider, not only the kinds a single test applies.
func registerManagedPruneKinds(register func(schema.GroupVersionKind)) {
	kinds := map[schema.GroupVersionKind]bool{
		{Group: "apps", Version: "v1", Kind: "Deployment"}:                     true,
		{Group: "apps", Version: "v1", Kind: "StatefulSet"}:                    true,
		{Group: "batch", Version: "v1", Kind: "CronJob"}:                       true,
		{Group: "", Version: "v1", Kind: "Service"}:                            true,
		{Group: "", Version: "v1", Kind: "ServiceAccount"}:                     true,
		{Group: "", Version: "v1", Kind: "PersistentVolumeClaim"}:              true,
		{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"}: true,
		{Group: "networking.k8s.io", Version: "v1", Kind: "Ingress"}:           true,
	}
	for gvk := range kinds {
		register(gvk)
	}
}

func TestReleaseReconciler_pruneStaleResources_KnativeChildServiceNotPruned(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	registerUnstructured := func(gvk schema.GroupVersionKind) {
		scheme.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		scheme.AddKnownTypeWithName(schema.GroupVersionKind{
			Group:   gvk.Group,
			Version: gvk.Version,
			Kind:    gvk.Kind + "List",
		}, &unstructured.UnstructuredList{})
	}
	registerUnstructured(schema.GroupVersionKind{Version: "v1", Kind: "Service"})
	registerUnstructured(schema.GroupVersionKind{Group: "serving.knative.dev", Version: "v1", Kind: "Service"})
	// Prune considers the managed-kind table as well as the desired set, so every
	// one of those kinds has to be listable by the fake client.
	registerManagedPruneKinds(registerUnstructured)

	paprikaLabels := map[string]interface{}{
		"app.paprika.io/managed-by": "paprika",
		"app.paprika.io/name":       "deephost",
	}

	// Live Knative Service (desired) and its ExternalName child (generated).
	ksvc := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "serving.knative.dev/v1",
		"kind":       "Service",
		"metadata": map[string]interface{}{
			"name":      "deephost-hydra",
			"namespace": "deephost",
			"labels":    paprikaLabels,
		},
		"spec": map[string]interface{}{"template": map[string]interface{}{"spec": map[string]interface{}{"containers": []interface{}{map[string]interface{}{"name": "hydra"}}}}},
	}}
	childSvc := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": map[string]interface{}{
			"name":      "deephost-hydra",
			"namespace": "deephost",
			"labels":    paprikaLabels,
			"ownerReferences": []interface{}{map[string]interface{}{
				"apiVersion": "serving.knative.dev/v1",
				"kind":       "Route",
				"name":       "deephost-hydra",
				"controller": true,
			}},
		},
		"spec": map[string]interface{}{"type": "ExternalName", "externalName": "kourier-internal.kourier-system.svc.cluster.local"},
	}}

	dynClient := dynamicfake.NewSimpleDynamicClient(scheme, ksvc, childSvc)

	// Desired manifests only contain the Knative Service.
	docs := [][]byte{[]byte(`apiVersion: serving.knative.dev/v1
kind: Service
metadata:
  name: deephost-hydra
  namespace: deephost
spec:
  template:
    spec:
      containers:
        - name: hydra
`)}

	r := &ReleaseReconciler{}
	pruned, err := r.pruneStaleResources(context.Background(), logr.Discard(), dynClient, docs, "deephost", "deephost", nil)
	if err != nil {
		t.Fatalf("pruneStaleResources returned error: %v", err)
	}
	if pruned != 0 {
		t.Errorf("expected 0 pruned resources, got %d", pruned)
	}

	// Knative Service should still exist (desired).
	if _, err := dynClient.Resource(schema.GroupVersionResource{Group: "serving.knative.dev", Version: "v1", Resource: "services"}).Namespace("deephost").Get(context.Background(), "deephost-hydra", metav1.GetOptions{}); err != nil {
		t.Errorf("knative Service should not be pruned: %v", err)
	}
	// ExternalName child should still exist (has ownerReferences).
	if _, err := dynClient.Resource(schema.GroupVersionResource{Version: "v1", Resource: "services"}).Namespace("deephost").Get(context.Background(), "deephost-hydra", metav1.GetOptions{}); err != nil {
		t.Errorf("ExternalName child should not be pruned (has ownerReferences): %v", err)
	}
}
