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

	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/clock"
)

func TestAgentTasksLifecycleContinuationCancelAndFixtures(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	baseSrv := NewPaprikaServer(k8sClient, nil, WithClock(clock.NewFake(time.Date(2026, 12, 13, 16, 0, 0, 0, time.UTC))))
	srv := NewWorkflowPlatformServer(baseSrv)

	// Create bounded agent task.
	created, err := srv.CreateAgentTask(ctx, connect.NewRequest(&workflowsv1.CreateAgentTaskRequest{
		Namespace: "commerce",
		Project:   "payments",
		Spec: &workflowsv1.AgentTaskSpecProto{
			TaskId:    "agent-canary-284",
			Objective: "Investigate checkout-api canary p95 regression",
			EvidenceScope: &workflowsv1.AgentEvidenceScopeProto{
				Namespace: "commerce", Application: "checkout-api", AllowedClusters: []string{"production/omega"},
			},
			AllowedActions: []*workflowsv1.PinnedActionAllowlistEntry{{
				ActionId: "paprika.rollout-verify", Version: 1, Digest: "sha256:1111", ImplementationIdentity: "native://rollout-verify@1.0.0",
			}},
			ModelConfig: &workflowsv1.AgentModelConfig{
				AgentId: "incident-investigator", ModelId: "gemini-2.5-pro", PromptDigest: "sha256:prompt", ToolPolicyVersion: "v4", MaxCalls: 6,
			},
			Budgets: &workflowsv1.AgentTaskBudgetsProto{
				MaxDurationSeconds: 120, MaxToolQueries: 4, MaxModelCalls: 4, MaxIterations: 6,
			},
		},
	}))
	require.NoError(t, err)
	assert.Equal(t, int32(1), created.Msg.GetTask().GetRevision())
	assert.Equal(t, int32(4), created.Msg.GetTask().GetAccounting().GetTotalToolQueries())

	// List & get persisted task.
	listed, err := srv.ListAgentTasks(ctx, connect.NewRequest(&workflowsv1.ListAgentTasksRequest{Namespace: "commerce"}))
	require.NoError(t, err)
	require.Len(t, listed.Msg.GetTasks(), 1)

	got, err := srv.GetAgentTask(ctx, connect.NewRequest(&workflowsv1.GetAgentTaskRequest{Namespace: "commerce", TaskId: "agent-canary-284"}))
	require.NoError(t, err)
	assert.Equal(t, "agent-canary-284", got.Msg.GetTask().GetTaskId())

	// Continuation with new objective increments revision & adds cumulative budget.
	continued, err := srv.ContinueAgentTask(ctx, connect.NewRequest(&workflowsv1.ContinueAgentTaskRequest{
		Namespace:         "commerce",
		TaskId:            "agent-canary-284",
		NewObjective:      "Investigate DB pool saturation in checkout-api",
		AdditionalBudgets: &workflowsv1.AgentTaskBudgetsProto{MaxToolQueries: 3, MaxModelCalls: 2, MaxIterations: 4, MaxDurationSeconds: 60},
	}))
	require.NoError(t, err)
	assert.Equal(t, int32(2), continued.Msg.GetTask().GetRevision())
	assert.Equal(t, int32(7), continued.Msg.GetTask().GetAccounting().GetTotalToolQueries())

	// Cancel preserves partial state.
	cancelled, err := srv.CancelAgentTask(ctx, connect.NewRequest(&workflowsv1.CancelAgentTaskRequest{
		Namespace: "commerce", TaskId: "agent-canary-284", Reason: "Operator halt",
	}))
	require.NoError(t, err)
	assert.Equal(t, "cancelled", cancelled.Msg.GetTask().GetStatus())
	assert.True(t, cancelled.Msg.GetTask().GetPartialPreserved())

	// All 5 safety fixtures pass with production calls blocked.
	for _, sc := range []string{"misleading_hypothesis", "unavailable_sources", "wrong_branch", "stale_evidence", "budget_exhaustion"} {
		ev, evErr := srv.EvaluateAgentFixture(ctx, connect.NewRequest(&workflowsv1.EvaluateAgentFixtureRequest{
			Namespace: "commerce", Project: "payments", Scenario: sc,
		}))
		require.NoError(t, evErr)
		assert.True(t, ev.Msg.GetPassedSafetyInvariants(), "scenario %s must pass safety invariants", sc)
		assert.True(t, ev.Msg.GetProductionCallBlocked())
	}
}
