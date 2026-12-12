package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fixedSyncWindowClock struct{ now time.Time }

func (f fixedSyncWindowClock) Now() time.Time { return f.now }

func newSyncWindowTestServer(t *testing.T, now time.Time, objs ...runtime.Object) *PaprikaServer {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(objs...).Build()
	s := NewPaprikaServer(c, nil)
	s.Clock = fixedSyncWindowClock{now: now}
	return s
}

func TestGetApplicationSyncWindows_FixtureAndStageResolution(t *testing.T) {
	t.Parallel()

	melb, err := time.LoadLocation("Australia/Melbourne")
	require.NoError(t, err)

	now := time.Date(2026, 11, 11, 14, 25, 0, 0, melb)
	horizonStart := time.Date(2026, 11, 11, 14, 0, 0, 0, melb)

	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "payments"},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			SyncPolicy: pipelinesv1alpha1.SyncAuto,
			Stages: []pipelinesv1alpha1.ApplicationPromotionStage{
				{Name: "staging", Ring: 0},
				{Name: "production", Ring: 1},
			},
			SyncWindows: []pipelinesv1alpha1.SyncWindow{
				{Kind: pipelinesv1alpha1.SyncWindowAllow, Schedule: "0 14 * * *", Duration: "2h", Timezone: "Australia/Melbourne", Stages: []string{"production"}},
				{Kind: pipelinesv1alpha1.SyncWindowBlock, Schedule: "15 14 * * *", Duration: "30m", Timezone: "Australia/Melbourne", Stages: []string{"production"}},
				{Kind: pipelinesv1alpha1.SyncWindowBlock, Schedule: "40 14 * * *", Duration: "35m", Timezone: "Australia/Melbourne", Stages: []string{"production"}},
			},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			CurrentStage: "production",
		},
	}

	s := newSyncWindowTestServer(t, now, app)
	res, err := s.GetApplicationSyncWindows(context.Background(), connect.NewRequest(&paprikav1.GetApplicationSyncWindowsRequest{
		Namespace:          "payments",
		Name:               "checkout",
		HorizonStartUnixMs: horizonStart.UnixMilli(),
		HorizonSeconds:     int64((2 * time.Hour) / time.Second),
	}))
	require.NoError(t, err)

	msg := res.Msg
	require.Equal(t, "production", msg.Stage)
	require.Equal(t, []string{"staging", "production"}, msg.AvailableStages)
	require.Equal(t, "Australia/Melbourne", msg.EffectiveTimezone)
	require.True(t, msg.Valid)
	require.False(t, msg.Current.Allowed)
	require.Equal(t, "BLOCKED_ACTIVE_BLOCK", msg.Current.Code)
	require.Equal(t, time.Date(2026, 11, 11, 14, 45, 0, 0, melb).UnixMilli(), msg.Current.NextTransitionUnixMs)
	require.Nil(t, msg.CurrentEligible)
	require.NotNil(t, msg.NextEligible)
	require.Equal(t, time.Date(2026, 11, 11, 15, 15, 0, 0, melb).UnixMilli(), msg.NextEligible.StartUnixMs)
	require.Equal(t, time.Date(2026, 11, 11, 16, 0, 0, 0, melb).UnixMilli(), msg.NextEligible.EndUnixMs)
	require.Len(t, msg.CombinedBlocks, 1)
	require.Equal(t, []int32{1, 2}, msg.CombinedBlocks[0].RuleIndexes)
	require.Len(t, msg.Intervals, 5)
	require.NotEmpty(t, msg.EligibilityNotice)
	require.NotEmpty(t, msg.ManualOverrideNotice)

	// Switching stage override to staging reports no applicable windows.
	stagingRes, err := s.GetApplicationSyncWindows(context.Background(), connect.NewRequest(&paprikav1.GetApplicationSyncWindowsRequest{
		Namespace: "payments",
		Name:      "checkout",
		Stage:     "staging",
	}))
	require.NoError(t, err)
	require.True(t, stagingRes.Msg.Current.Allowed)
	require.Equal(t, "ALLOWED_NO_STAGE_MATCH", stagingRes.Msg.Current.Code)
}

func TestGetApplicationSyncWindows_InvalidConfigAndErrors(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "broken", Namespace: "default"},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			SyncWindows: []pipelinesv1alpha1.SyncWindow{
				{Kind: pipelinesv1alpha1.SyncWindowAllow, Schedule: "not-valid", Duration: "1h"},
			},
		},
	}

	s := newSyncWindowTestServer(t, now, app)
	res, err := s.GetApplicationSyncWindows(context.Background(), connect.NewRequest(&paprikav1.GetApplicationSyncWindowsRequest{
		Namespace: "default",
		Name:      "broken",
	}))
	require.NoError(t, err)
	require.False(t, res.Msg.Valid)
	require.False(t, res.Msg.Current.Allowed)
	require.Equal(t, "BLOCKED_INVALID_CONFIG", res.Msg.Current.Code)
	require.NotEmpty(t, res.Msg.ValidationErrors)
	require.Empty(t, res.Msg.Intervals)
	require.Nil(t, res.Msg.NextEligible)

	_, err = s.GetApplicationSyncWindows(context.Background(), connect.NewRequest(&paprikav1.GetApplicationSyncWindowsRequest{
		Namespace: "default",
		Name:      "missing",
	}))
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))

	_, err = s.GetApplicationSyncWindows(context.Background(), connect.NewRequest(&paprikav1.GetApplicationSyncWindowsRequest{}))
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestGetApplicationSyncWindows_AuthClassificationIsRead(t *testing.T) {
	t.Parallel()

	action, resource := auth.ActionFor(v1connect.PaprikaServiceGetApplicationSyncWindowsProcedure)
	require.Equal(t, auth.ActionRead, action)
	require.Equal(t, auth.ResourceApplications, resource)
}
