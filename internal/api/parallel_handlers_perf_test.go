package apiserver

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	observabilityv1alpha1 "github.com/benebsworth/paprika/api/observability/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/events"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/fleet"
)

type barrierClient struct {
	client.Client
	inFlight    atomic.Int32
	maxInFlight atomic.Int32
	delay       time.Duration
}

func (b *barrierClient) track() func() {
	cur := b.inFlight.Add(1)
	for {
		prev := b.maxInFlight.Load()
		if cur <= prev || b.maxInFlight.CompareAndSwap(prev, cur) {
			break
		}
	}
	if b.delay > 0 {
		time.Sleep(b.delay)
	}
	return func() {
		b.inFlight.Add(-1)
	}
}

func (b *barrierClient) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	defer b.track()()
	return b.Client.List(ctx, list, opts...)
}

func (b *barrierClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	defer b.track()()
	return b.Client.Get(ctx, key, obj, opts...)
}

func newParallelHandlerTestScheme(tb testing.TB) *runtime.Scheme {
	tb.Helper()
	scheme := runtime.NewScheme()
	require.NoError(tb, corev1.AddToScheme(scheme))
	require.NoError(tb, clustersv1alpha1.AddToScheme(scheme))
	require.NoError(tb, observabilityv1alpha1.AddToScheme(scheme))
	require.NoError(tb, pipelinesv1alpha1.AddToScheme(scheme))
	require.NoError(tb, rolloutsv1alpha1.AddToScheme(scheme))
	return scheme
}

func TestGetDataSourcesRunsAsyncProbesConcurrentlyAndPreservesOrder(t *testing.T) {
	t.Parallel()

	scheme := newParallelHandlerTestScheme(t)
	now := metav1.NewTime(time.Unix(1_750_000_000, 0).UTC())
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "checkout"},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Operations: &pipelinesv1alpha1.ApplicationOperations{Owner: "payments"},
		},
	}
	ro := &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "checkout-rollout"},
		Status: rolloutsv1alpha1.RolloutStatus{
			DecisionReceipts: []rolloutsv1alpha1.RolloutDecisionReceipt{
				{ID: "r1", DecidedAt: now},
			},
		},
	}

	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app, ro).Build()
	tracked := &barrierClient{Client: base, delay: 25 * time.Millisecond}
	srv := NewPaprikaServer(tracked, nil, WithFleetIndex(&systemStatusReader{snapshot: buildSystemStatusSnapshot(t, 1, nil)}))

	resp, err := srv.GetDataSources(context.Background(), connect.NewRequest(&paprikav1.GetDataSourcesRequest{}))
	require.NoError(t, err)
	require.Len(t, resp.Msg.Sources, len(detailDataSources))
	for i, expected := range detailDataSources {
		require.Equal(t, expected.class, resp.Msg.Sources[i].DataClass)
	}
	// Ownership and RolloutHistory list probes must overlap concurrently.
	require.GreaterOrEqual(t, tracked.maxInFlight.Load(), int32(2))
}

func TestGetSystemHealthFetchesApplicationsAndReleasesConcurrently(t *testing.T) {
	t.Parallel()

	scheme := newParallelHandlerTestScheme(t)
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "checkout", Generation: 2},
		Status:     pipelinesv1alpha1.ApplicationStatus{ObservedGeneration: 1},
	}
	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app).Build()
	tracked := &barrierClient{Client: base, delay: 25 * time.Millisecond}
	snapshot := buildSystemStatusSnapshot(t, 1, []fleet.ApplicationSummary{
		systemStatusApplication("prod", "checkout", "default", fleet.HealthHealthy, fleet.SyncStateSynced),
	})
	srv := NewPaprikaServer(tracked, nil, WithFleetIndex(&systemStatusReader{snapshot: snapshot}))

	resp, err := srv.GetSystemHealth(context.Background(), connect.NewRequest(&paprikav1.GetSystemHealthRequest{}))
	require.NoError(t, err)
	require.Equal(t, uint64(1), resp.Msg.ApplicationsStale)
	require.GreaterOrEqual(t, tracked.maxInFlight.Load(), int32(2))
}

func TestLifecycleRecordsFetchesPipelineAndReleaseConcurrently(t *testing.T) {
	t.Parallel()

	scheme := newParallelHandlerTestScheme(t)
	isController := true
	appUID := types.UID("app-uid-1")
	relUID := types.UID("rel-uid-1")
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "checkout", UID: appUID},
		Status: pipelinesv1alpha1.ApplicationStatus{
			PipelineRef: "checkout-pipe",
			ReleaseRef:  "checkout-rel",
		},
	}
	pipe := &pipelinesv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "prod",
			Name:      "checkout-pipe",
			OwnerReferences: []metav1.OwnerReference{
				{UID: appUID, Controller: &isController},
			},
		},
	}
	rel := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "prod",
			Name:      "checkout-rel",
			UID:       relUID,
			OwnerReferences: []metav1.OwnerReference{
				{UID: appUID, Controller: &isController},
			},
		},
		Status: pipelinesv1alpha1.ReleaseStatus{RolloutRef: "checkout-ro"},
	}
	ro := &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "prod",
			Name:      "checkout-ro",
			OwnerReferences: []metav1.OwnerReference{
				{UID: relUID, Controller: &isController},
			},
		},
	}

	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app, pipe, rel, ro).Build()
	tracked := &barrierClient{Client: base, delay: 25 * time.Millisecond}
	srv := NewPaprikaServer(tracked, nil)

	records, err := srv.lifecycleRecords(context.Background(), "prod", "checkout")
	require.NoError(t, err)
	require.NotNil(t, records.Application)
	require.NotNil(t, records.Pipeline)
	require.NotNil(t, records.Release)
	require.NotNil(t, records.Rollout)
	require.GreaterOrEqual(t, tracked.maxInFlight.Load(), int32(2))
}

func BenchmarkConvertOperations(b *testing.B) {
	ops := &pipelinesv1alpha1.ApplicationOperations{
		Owner:      "payments-team",
		OwnerLabel: "Payments",
		OnCall:     "https://pager.example.com/payments",
		Tier:       1,
		Links: []pipelinesv1alpha1.OperationalLink{
			{Kind: "dashboard", Label: "Service Overview", URL: "https://paprika.example.com/dashboards/payments"},
			{Kind: "logs", Label: "Prod Logs", URL: "https://logs.example.com/payments"},
			{Kind: "runbook", Label: "Runbook", URL: "https://docs.example.com/runbooks/payments"},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := convertOperations(ops)
		if len(got.Links) != 3 {
			b.Fatalf("expected 3 links, got %d", len(got.Links))
		}
	}
}

func BenchmarkLatestAuthorizedRolloutReceiptTimestamp(b *testing.B) {
	now := metav1.NewTime(time.Unix(1_750_000_000, 0).UTC())
	items := make([]rolloutsv1alpha1.Rollout, 100)
	for i := range items {
		items[i] = rolloutsv1alpha1.Rollout{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: fmt.Sprintf("ns-%02d", i%5),
				Name:      fmt.Sprintf("ro-%03d", i),
				Labels:    map[string]string{projectLabelKey: fmt.Sprintf("proj-%02d", i%4)},
			},
			Status: rolloutsv1alpha1.RolloutStatus{
				DecisionReceipts: []rolloutsv1alpha1.RolloutDecisionReceipt{
					{ID: "r1", DecidedAt: now},
				},
			},
		}
	}
	authorizer := auth.NewRBACAuthorizer([]auth.RBACRule{
		{
			Subjects:   []string{"alice"},
			Actions:    []string{string(auth.ActionRead)},
			Resources:  []string{string(auth.ResourceRollouts)},
			Namespaces: []string{"ns-00", "ns-01", "ns-02"},
			Projects:   []string{"*"},
		},
	})
	srv := NewPaprikaServer(nil, nil)
	srv.authorizer = authorizer
	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "alice"})

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		ok, ts := srv.latestAuthorizedRolloutReceiptTimestamp(ctx, items)
		if !ok || ts == 0 {
			b.Fatalf("expected receipts, got ok=%v ts=%d", ok, ts)
		}
	}
}

func TestLoadIntelligenceFleetSnapshotRunsListsConcurrently(t *testing.T) {
	t.Parallel()

	scheme := newParallelHandlerTestScheme(t)
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "checkout"},
	}
	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app).Build()
	tracked := &barrierClient{Client: base, delay: 25 * time.Millisecond}
	baseServer := NewPaprikaServer(tracked, nil)
	intel := NewIntelligenceServer(baseServer)

	snap := intel.loadIntelligenceFleetSnapshot(context.Background(), "prod", "")
	require.Len(t, snap.Apps, 1)
	require.GreaterOrEqual(t, tracked.maxInFlight.Load(), int32(4))
}

type noopFleetSink struct{}

func (noopFleetSink) Send(*paprikav1.FleetEvent) error { return nil }

func BenchmarkMaybeSendFleetEventFilteredOut(b *testing.B) {
	srv := NewPaprikaServer(nil, nil)
	filter := fleetStreamFilter{
		eventTypes: map[string]bool{events.TypeApplication: true},
	}
	ev := &events.Event{
		Seq:       42,
		Type:      events.TypeRollout,
		Payload:   []byte(`{"resource_type":"rollout","namespace":"prod","name":"checkout","phase":"Progressing"}`),
		Timestamp: time.Now().UTC(),
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := srv.maybeSendFleetEvent(ctx, filter, ev, 0, noopFleetSink{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMaybeSendFleetEventAudit(b *testing.B) {
	srv := NewPaprikaServer(nil, nil)
	srv.authorizer = auth.NewRBACAuthorizer([]auth.RBACRule{
		{Subjects: []string{"alice"}, Actions: []string{"*"}, Resources: []string{"*"}, Namespaces: []string{"*"}, Projects: []string{"*"}},
	})
	filter := fleetStreamFilter{}
	ev := &events.Event{
		Seq:       42,
		Type:      events.TypeAudit,
		Payload:   []byte(`{"principal":"alice","action":"sync","resource":"applications","namespace":"prod","name":"checkout"}`),
		Timestamp: time.Now().UTC(),
	}
	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "alice"})
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := srv.maybeSendFleetEvent(ctx, filter, ev, 0, noopFleetSink{}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestLoadRollbackPlanInputsFetchesConcurrently(t *testing.T) {
	t.Parallel()

	scheme := newParallelHandlerTestScheme(t)
	current := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "rel-2", UID: "uid-2"},
		Spec:       pipelinesv1alpha1.ReleaseSpec{Target: "prod-stage"},
		Status:     pipelinesv1alpha1.ReleaseStatus{RenderedManifestSnapshot: "snap-2"},
	}
	target := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "rel-1", UID: "uid-1"},
		Spec:       pipelinesv1alpha1.ReleaseSpec{Target: "prod-stage"},
		Status:     pipelinesv1alpha1.ReleaseStatus{RenderedManifestSnapshot: "snap-1"},
	}
	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "prod-stage", UID: "uid-stage"},
	}
	snap1 := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "snap-1", UID: "uid-snap-1"},
		Data:       map[string]string{"manifests.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n"},
	}
	snap2 := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "snap-2", UID: "uid-snap-2"},
		Data:       map[string]string{"manifests.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: b\n"},
	}
	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(current, target, stage, snap1, snap2).Build()
	tracked := &barrierClient{Client: base, delay: 25 * time.Millisecond}
	srv := NewPaprikaServer(tracked, nil)

	inputs, err := srv.loadRollbackPlanInputs(context.Background(), current, target)
	require.NoError(t, err)
	require.NotNil(t, inputs.stage)
	require.GreaterOrEqual(t, tracked.maxInFlight.Load(), int32(3))
}
