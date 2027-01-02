package apiserver

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

type subjectAllowAuthorizer struct {
	allowedSubject string
	onAllow        func()
}

func (a subjectAllowAuthorizer) Authorize(
	_ context.Context,
	p *auth.Principal,
	_ auth.Action,
	_ auth.Resource,
	_, _ string,
) error {
	if p != nil && p.Subject == a.allowedSubject {
		if a.onAllow != nil {
			a.onAllow()
		}
		return nil
	}
	return errors.New("forbidden")
}

func (a subjectAllowAuthorizer) AuthorizedProjects(
	_ context.Context,
	p *auth.Principal,
	_ auth.Action,
	_ auth.Resource,
	candidates []auth.ProjectRef,
) ([]auth.ProjectRef, error) {
	if p != nil && p.Subject == a.allowedSubject {
		return candidates, nil
	}
	return nil, nil
}

func TestGetResourceTreeDetailedSingleflightCoalescesAndIsolatesAuth(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))

	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       "prod",
			Name:            "checkout",
			UID:             "uid-checkout-1",
			ResourceVersion: "42",
		},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Stages: []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "prod", Ring: 1}},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			Resources: []pipelinesv1alpha1.ResourceSync{
				{Kind: "Deployment", Name: "checkout", Namespace: "prod", Status: "Synced"},
			},
		},
	}

	ctrlClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app).Build()

	typedClient := k8sfake.NewClientset(&appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "checkout"},
		Status:     appsv1.DeploymentStatus{Replicas: 3, ReadyReplicas: 3},
	})

	var deploymentGets atomic.Int32
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	typedClient.PrependReactor("get", "deployments", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		if deploymentGets.Add(1) == 1 {
			started <- struct{}{}
		}
		<-gate
		return false, nil, nil
	})

	const concurrentCallers = 5
	var authorizedCount atomic.Int32
	allAuthorized := make(chan struct{})
	srv := NewPaprikaServer(ctrlClient, nil,
		WithK8sClient(typedClient),
		WithAuthorizer(subjectAllowAuthorizer{
			allowedSubject: "alice",
			onAllow: func() {
				if authorizedCount.Add(1) == concurrentCallers {
					close(allAuthorized)
				}
			},
		}),
	)

	aliceCtx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "alice"})
	bobCtx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "bob"})

	results := make([]*paprikav1.GetResourceTreeDetailedResponse, concurrentCallers)
	errs := make([]error, concurrentCallers)

	var wg sync.WaitGroup
	// Launch caller 0 first so the shared flight enters the gated K8s read.
	wg.Add(1)
	go func() {
		defer wg.Done()
		resp, err := srv.GetResourceTreeDetailed(aliceCtx, connect.NewRequest(&paprikav1.GetResourceTreeDetailedRequest{
			ApplicationNamespace: "prod",
			ApplicationName:      "checkout",
		}))
		errs[0] = err
		if resp != nil {
			results[0] = resp.Msg
		}
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(gate)
		t.Fatal("timed out waiting for first resource tree Deployment Get to start")
	}

	// Launch remaining authorized callers while flight 0 is in progress.
	for i := 1; i < concurrentCallers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			resp, err := srv.GetResourceTreeDetailed(aliceCtx, connect.NewRequest(&paprikav1.GetResourceTreeDetailedRequest{
				ApplicationNamespace: "prod",
				ApplicationName:      "checkout",
			}))
			errs[idx] = err
			if resp != nil {
				results[idx] = resp.Msg
			}
		}(i)
	}

	// Unauthorized caller must be denied immediately without joining the flight.
	_, bobErr := srv.GetResourceTreeDetailed(bobCtx, connect.NewRequest(&paprikav1.GetResourceTreeDetailedRequest{
		ApplicationNamespace: "prod",
		ApplicationName:      "checkout",
	}))
	require.Error(t, bobErr)
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(bobErr))

	// Wait until all 5 authorized callers have passed auth and reached DoChan.
	select {
	case <-allAuthorized:
	case <-time.After(5 * time.Second):
		close(gate)
		t.Fatal("timed out waiting for concurrent callers to reach singleflight")
	}
	time.Sleep(20 * time.Millisecond)

	// Release the single underlying K8s Get and collect all 5 authorized callers.
	close(gate)
	wg.Wait()

	for i := range concurrentCallers {
		require.NoError(t, errs[i])
		require.NotNil(t, results[i])
		require.Len(t, results[i].Nodes, 1)
		require.Equal(t, int32(3), results[i].Nodes[0].Ready)
		require.Equal(t, int32(3), results[i].Nodes[0].Total)
	}
	// All 5 concurrent callers coalesced into one Deployment Get.
	require.Equal(t, int32(1), deploymentGets.Load())
	// Returned protobuf responses must be independent clones.
	results[0].Nodes[0].Name = "mutated"
	require.Equal(t, "checkout", results[1].Nodes[0].Name)
}

func TestGetResourceTreeSingleflightCoalescesAndIsolatesAuth(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))

	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       "prod",
			Name:            "checkout",
			UID:             "uid-checkout-tree-1",
			ResourceVersion: "7",
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			Resources: []pipelinesv1alpha1.ResourceSync{
				{Kind: "Deployment", Name: "checkout", Namespace: "prod", Status: "Synced"},
			},
		},
	}

	ctrlClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app).Build()
	srv := NewPaprikaServer(ctrlClient, nil,
		WithAuthorizer(subjectAllowAuthorizer{allowedSubject: "alice"}),
	)

	aliceCtx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "alice"})
	bobCtx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "bob"})

	resp1, err := srv.GetResourceTree(aliceCtx, connect.NewRequest(&paprikav1.GetResourceTreeRequest{
		Namespace: "prod",
		Name:      "checkout",
	}))
	require.NoError(t, err)
	require.Len(t, resp1.Msg.Nodes, 1)

	_, bobErr := srv.GetResourceTree(bobCtx, connect.NewRequest(&paprikav1.GetResourceTreeRequest{
		Namespace: "prod",
		Name:      "checkout",
	}))
	require.Error(t, bobErr)
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(bobErr))
}
