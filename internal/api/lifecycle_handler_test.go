package apiserver

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	api "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	pb "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/fleet"
)

func lifecycleObjects() (*api.Application, *api.Pipeline, *api.Release) {
	owned := func(name, kind, owner string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Namespace: "tenant", Name: name, OwnerReferences: []metav1.OwnerReference{{
			APIVersion: api.GroupVersion.String(), Kind: kind, Name: owner, UID: types.UID(owner), Controller: ptr(true),
		}}}
	}
	started := metav1.NewTime(time.Date(2026, 12, 25, 6, 0, 0, 0, time.UTC))
	finished := metav1.NewTime(started.Add(90 * time.Second))
	app := &api.Application{ObjectMeta: metav1.ObjectMeta{Namespace: "tenant", Name: "checkout", UID: "checkout"}}
	app.Spec.Project = "payments"
	app.Spec.Build = &api.ApplicationBuildSpec{Steps: []api.ApplicationBuildStep{{Name: "image"}}}
	app.Status = api.ApplicationStatus{
		Phase: api.ApplicationPromoting, SourceRevision: "v1.4.0", PipelineRef: "checkout-pipeline", ReleaseRef: "checkout-9",
	}
	pipeline := &api.Pipeline{ObjectMeta: owned("checkout-pipeline", "Application", "checkout")}
	pipeline.Spec.Steps = []api.PipelineStep{{Name: "image"}}
	pipeline.Status = api.PipelineStatus{Phase: api.PipelineSucceeded, StepStatuses: []api.StepStatus{
		{Name: "image", Phase: api.StepSucceeded, StartedAt: &started, CompletedAt: &finished},
	}}
	release := &api.Release{ObjectMeta: owned("checkout-9", "Application", "checkout")}
	release.Status = api.ReleaseStatus{Phase: api.ReleaseAwaitingApproval, RenderedManifestSnapshot: "checkout-9-manifests"}
	return app, pipeline, release
}

func TestApplicationLifecycleReadsTheControllersRecords(t *testing.T) {
	t.Parallel()
	app, pipeline, release := lifecycleObjects()
	server := consoleStubServer(t)
	server.client = newArtifactTestClient(app, pipeline, release)
	request := connect.NewRequest(&pb.GetApplicationLifecycleRequest{Namespace: "tenant", Name: "checkout"})

	response, err := server.GetApplicationLifecycle(t.Context(), request)
	require.NoError(t, err)
	phases := response.Msg.GetLifecycle().GetPhases()
	require.Len(t, phases, len(detailLifecyclePhases))
	states := make([]pb.LifecyclePhaseState, 0, len(phases))
	for i, phase := range phases {
		require.Equal(t, detailLifecyclePhases[i], phase.GetPhase())
		states = append(states, phase.GetState())
	}
	assert.Equal(t, []pb.LifecyclePhaseState{
		pb.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_SUCCEEDED,
		pb.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_SUCCEEDED,
		pb.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_NOT_APPLICABLE,
		pb.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_SUCCEEDED,
		pb.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_BLOCKED,
		pb.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_PENDING,
	}, states)
	assert.Equal(t, "Revision v1.4.0", phases[fleet.LifecycleSource].GetDetail())
	assert.Equal(t, int64(90_000), phases[fleet.LifecycleBuild].GetDurationMs())
	assert.Equal(t, "Pipeline", phases[fleet.LifecycleBuild].GetReferenceKind())
	assert.Equal(t, "checkout-9", phases[fleet.LifecycleDeploy].GetReference().GetName())
	assert.Positive(t, response.Msg.GetLifecycle().GetObservedAtUnixMs())

	source := server.lifecycleDataSourceStatus(lifecycleUnavailableReason)
	assert.Equal(t, pb.DataState_DATA_STATE_OK, source.GetState())
	assert.Empty(t, source.GetUnavailableReason())
}

func TestApplicationLifecycleIgnoresARecordOfSomethingElse(t *testing.T) {
	t.Parallel()
	app, pipeline, release := lifecycleObjects()
	release.OwnerReferences[0].UID = "another-application"
	server := consoleStubServer(t)
	server.client = newArtifactTestClient(app, pipeline, release)

	response, err := server.GetApplicationLifecycle(t.Context(), connect.NewRequest(
		&pb.GetApplicationLifecycleRequest{Namespace: "tenant", Name: "checkout"}))
	require.NoError(t, err)
	assert.Equal(t, pb.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_UNKNOWN,
		response.Msg.GetLifecycle().GetPhases()[fleet.LifecycleDeploy].GetState())
}

func TestApplicationLifecycleNeedsReadAccessToTheApplication(t *testing.T) {
	t.Parallel()
	app, _, _ := lifecycleObjects()
	denied := NewPaprikaServer(newArtifactTestClient(app), nil, WithAuthorizer(auth.NewRBACAuthorizer([]auth.RBACRule{{
		Subjects: []string{"alice"}, Actions: []string{"read"}, Resources: []string{"applications"},
		Namespaces: []string{"tenant"}, Projects: []string{"other"},
	}})))
	ctx := auth.WithPrincipal(t.Context(), &auth.Principal{Subject: "alice"})
	_, err := denied.lifecycleRecords(ctx, "tenant", "checkout")
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestFleetRowCarriesTheLifecycleOnlyWhenItWasRead(t *testing.T) {
	t.Parallel()
	row := fleetApplicationResultToProto(&fleet.ApplicationQueryResult{Summary: fleet.ApplicationSummary{
		Lifecycle: fleet.LifecycleVector{
			fleet.LifecycleStateSucceeded, fleet.LifecycleStateNotApplicable, fleet.LifecycleStateNotApplicable,
			fleet.LifecycleStateSucceeded, fleet.LifecycleStateRunning, fleet.LifecycleStatePending,
		},
	}})
	require.Len(t, row.GetLifecycle().GetStates(), len(detailLifecyclePhases))
	assert.Equal(t, pb.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_RUNNING, row.GetLifecycle().GetStates()[fleet.LifecycleDeploy])
	assert.Nil(t, fleetApplicationResultToProto(&fleet.ApplicationQueryResult{}).GetLifecycle())
}
