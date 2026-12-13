package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/workflows"
)

func newTestWorkflowActionServer(t *testing.T) *PaprikaServer {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	return NewPaprikaServer(k8sClient, nil, WithClock(clock.NewFake(time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC))))
}

func TestWorkflowActionsLifecycleAndHonestAdapters(t *testing.T) {
	ctx := context.Background()
	srv := newTestWorkflowActionServer(t)

	// 1. List actions and verify honest adapter discovery (HTTP/MCP unavailable).
	listResp, err := srv.ListWorkflowActions(ctx, connect.NewRequest(&paprikav1.ListWorkflowActionsRequest{
		Namespace: "commerce",
		Project:   "payments",
	}))
	require.NoError(t, err)
	require.Len(t, listResp.Msg.GetActions(), 3)
	require.Len(t, listResp.Msg.GetAdapters(), 4)
	adapters := make(map[string]*paprikav1.WorkflowActionAdapter)
	for _, a := range listResp.Msg.GetAdapters() {
		adapters[a.GetKind()] = a
	}
	assert.Equal(t, "supported", adapters["native"].GetStatus())
	assert.Equal(t, "supported", adapters["kubernetes_job"].GetStatus())
	assert.Equal(t, "unavailable", adapters["http"].GetStatus())
	assert.Equal(t, "unavailable", adapters["mcp"].GetStatus())

	// 2. Get action detail and verify immutable published v2.
	getResp, err := srv.GetWorkflowAction(ctx, connect.NewRequest(&paprikav1.GetWorkflowActionRequest{
		Namespace: "commerce",
		Project:   "payments",
		ActionId:  "kubernetes.patch-env",
	}))
	require.NoError(t, err)
	require.Len(t, getResp.Msg.GetAction().GetPublishedVersions(), 2)
	v2 := getResp.Msg.GetAction().GetPublishedVersions()[1]
	v2Digest := v2.GetDigest()

	// 3. Edit creates Draft v3 based on v2 without modifying published v2.
	editedSpec := toProtoWorkflowActionSpec(&workflows.BuiltinActions("commerce", "payments")[0].PublishedVersions[1].Spec)
	editedSpec.Title = "Restore connection pool (draft v3)"
	editedSpec.Capabilities.TimeoutSeconds = 90

	saveResp, err := srv.SaveWorkflowActionDraft(ctx, connect.NewRequest(&paprikav1.SaveWorkflowActionDraftRequest{
		Namespace:        "commerce",
		Project:          "payments",
		ActionId:         "kubernetes.patch-env",
		ExpectedRevision: getResp.Msg.GetAction().GetRevision(),
		Spec:             editedSpec,
	}))
	require.NoError(t, err)
	assert.True(t, saveResp.Msg.GetValidForPublish())
	require.NotNil(t, saveResp.Msg.GetAction().GetDraft())
	assert.Equal(t, int32(3), saveResp.Msg.GetAction().GetDraft().GetDraftVersion())
	assert.Equal(t, int32(2), saveResp.Msg.GetAction().GetDraft().GetBasedOnVersion())
	assert.Equal(t, v2Digest, saveResp.Msg.GetAction().GetPublishedVersions()[1].GetDigest())

	// 4. Stale revision guard rejects concurrent draft write.
	_, err = srv.SaveWorkflowActionDraft(ctx, connect.NewRequest(&paprikav1.SaveWorkflowActionDraftRequest{
		Namespace:        "commerce",
		Project:          "payments",
		ActionId:         "kubernetes.patch-env",
		ExpectedRevision: "stale-rev",
		Spec:             editedSpec,
	}))
	require.Error(t, err)
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

	// 5. Publish immutable v3.
	pubResp, err := srv.PublishWorkflowActionVersion(ctx, connect.NewRequest(&paprikav1.PublishWorkflowActionVersionRequest{
		Namespace:        "commerce",
		Project:          "payments",
		ActionId:         "kubernetes.patch-env",
		ExpectedRevision: saveResp.Msg.GetAction().GetRevision(),
		Summary:          "Bump timeout to 90s",
	}))
	require.NoError(t, err)
	require.NotNil(t, pubResp.Msg.GetPublishedVersion())
	assert.Equal(t, int32(3), pubResp.Msg.GetPublishedVersion().GetVersion())
	assert.True(t, pubResp.Msg.GetPublishedVersion().GetImmutable())
	assert.Nil(t, pubResp.Msg.GetAction().GetDraft())
	require.Len(t, pubResp.Msg.GetAction().GetPublishedVersions(), 3)
}

func TestWorkflowActionsRejectUnsupportedAdaptersAndRunStubbedFixtures(t *testing.T) {
	ctx := context.Background()
	srv := newTestWorkflowActionServer(t)

	// Draft with HTTP adapter saves for inspection with validation errors but cannot publish.
	httpSpec := toProtoWorkflowActionSpec(&workflows.BuiltinActions("commerce", "payments")[0].PublishedVersions[1].Spec)
	httpSpec.ActionId = "http.notify-incident"
	httpSpec.Executor = "http"

	saveResp, err := srv.SaveWorkflowActionDraft(ctx, connect.NewRequest(&paprikav1.SaveWorkflowActionDraftRequest{
		Namespace: "commerce",
		Project:   "payments",
		ActionId:  "http.notify-incident",
		Spec:      httpSpec,
	}))
	require.NoError(t, err)
	assert.False(t, saveResp.Msg.GetValidForPublish())
	require.NotEmpty(t, saveResp.Msg.GetValidationIssues())
	assert.Equal(t, "ADAPTER_UNAVAILABLE", saveResp.Msg.GetValidationIssues()[0].GetCode())

	_, err = srv.PublishWorkflowActionVersion(ctx, connect.NewRequest(&paprikav1.PublishWorkflowActionVersionRequest{
		Namespace:        "commerce",
		Project:          "payments",
		ActionId:         "http.notify-incident",
		ExpectedRevision: saveResp.Msg.GetAction().GetRevision(),
	}))
	require.Error(t, err)
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

	// All 5 stubbed fixture scenarios run cleanly with production calls blocked.
	scenarios := map[string]string{
		"valid_change":           "passed",
		"incompatible_binding":   "rejected_contract",
		"unavailable_connection": "connection_unavailable",
		"stale_target":           "conflict_stale_target",
		"lost_response":          "uncertain_reconcile_required",
	}
	for scenario, wantOutcome := range scenarios {
		resp, testErr := srv.TestWorkflowActionFixture(ctx, connect.NewRequest(&paprikav1.TestWorkflowActionFixtureRequest{
			Namespace: "commerce",
			Project:   "payments",
			ActionId:  "kubernetes.patch-env",
			Version:   2,
			Scenario:  scenario,
		}))
		require.NoError(t, testErr)
		assert.Equal(t, "Published v2", resp.Msg.GetEvaluatedTargetLabel())
		assert.Equal(t, wantOutcome, resp.Msg.GetResult().GetOutcome())
		assert.True(t, resp.Msg.GetResult().GetStubbed())
		assert.True(t, resp.Msg.GetResult().GetProductionCallBlocked())
		assert.True(t, resp.Msg.GetResult().GetCredentialsRedacted())
	}
}
