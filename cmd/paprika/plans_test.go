package main

import (
	"bytes"
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fakePlansClient struct {
	v1connect.PaprikaServiceClient
	listResp   *paprikav1.ListReleaseTrainPlansResponse
	detailResp *paprikav1.ReleaseTrainPlanDetail
	lastSave   *paprikav1.SaveReleaseTrainPlanRequest
}

func (f *fakePlansClient) ListReleaseTrainPlans(
	_ context.Context,
	_ *connect.Request[paprikav1.ListReleaseTrainPlansRequest],
) (*connect.Response[paprikav1.ListReleaseTrainPlansResponse], error) {
	return connect.NewResponse(f.listResp), nil
}

func (f *fakePlansClient) GetReleaseTrainPlan(
	_ context.Context,
	_ *connect.Request[paprikav1.GetReleaseTrainPlanRequest],
) (*connect.Response[paprikav1.GetReleaseTrainPlanResponse], error) {
	return connect.NewResponse(&paprikav1.GetReleaseTrainPlanResponse{Plan: f.detailResp}), nil
}

func (f *fakePlansClient) SaveReleaseTrainPlan(
	_ context.Context,
	req *connect.Request[paprikav1.SaveReleaseTrainPlanRequest],
) (*connect.Response[paprikav1.SaveReleaseTrainPlanResponse], error) {
	f.lastSave = req.Msg
	return connect.NewResponse(&paprikav1.SaveReleaseTrainPlanResponse{
		Plan:            f.detailResp,
		RevisionCreated: true,
	}), nil
}

func TestPlansCmd_ListGetAndSave(t *testing.T) {
	t.Parallel()

	detail := &paprikav1.ReleaseTrainPlanDetail{
		Namespace:          "production",
		Name:               "train-2026.11",
		Project:            "commerce",
		Revision:           3,
		TargetLabel:        "mel-prod / production",
		PrimaryOwnerLabel:  "commerce-prod · RollingSync",
		PlanState:          paprikav1.ReleaseTrainPlanState_RELEASE_TRAIN_PLAN_STATE_NEEDS_REVIEW,
		PlanStateLabel:     "Needs review",
		PlanningOnlyNotice: "Planning only — no Deploy all.",
		Members: []*paprikav1.ReleaseTrainEvaluatedMember{
			{
				Pinned: &paprikav1.ReleaseTrainPinnedMember{
					Namespace: "production", Name: "checkout", Version: "v2.8.1", ReleaseName: "rel-281",
					OwnerName: "commerce-prod", OwnerController: "RollingSync",
				},
				ReadinessLabel: "Verifying",
			},
			{
				Pinned: &paprikav1.ReleaseTrainPinnedMember{
					Namespace: "production", Name: "payments", Version: "v1.14.0", ReleaseName: "rel-pay-114",
					OwnerName: "commerce-prod", OwnerController: "RollingSync",
				},
				ReadinessLabel: "Ready",
			},
		},
	}

	fake := &fakePlansClient{
		listResp: &paprikav1.ListReleaseTrainPlansResponse{
			Plans: []*paprikav1.ReleaseTrainPlanSummary{{
				Namespace: "production", Name: "train-2026.11", Project: "commerce",
				Revision: 3, MemberCount: 2, ReadyCount: 1, PlanStateLabel: "Needs review",
				PrimaryOwnerLabel: "commerce-prod · RollingSync",
			}},
		},
		detailResp: detail,
	}

	outFmt := outputTable
	cmd := newPlansCmd(context.Background(),
		func() (v1connect.PaprikaServiceClient, error) { return fake, nil },
		func() string { return "production" },
		&outFmt,
	)

	var listBuf bytes.Buffer
	cmd.SetOut(&listBuf)
	cmd.SetArgs([]string{"list", "--project", "commerce"})
	require.NoError(t, cmd.Execute())
	require.Contains(t, listBuf.String(), "train-2026.11")
	require.Contains(t, listBuf.String(), "Needs review")

	var saveBuf bytes.Buffer
	cmd.SetOut(&saveBuf)
	cmd.SetArgs([]string{
		"save", "train-2026.11",
		"--project", "commerce",
		"--apps", "checkout,payments",
		"--compat", "checkout:payments=compatible:API v2 checked",
		"--expected-revision", "2",
	})
	require.NoError(t, cmd.Execute())
	require.NotNil(t, fake.lastSave)
	require.Len(t, fake.lastSave.Members, 2)
	require.Len(t, fake.lastSave.CompatibilityAssumptions, 1)
	require.Equal(t, uint32(2), fake.lastSave.ExpectedRevision)
	require.Contains(t, saveBuf.String(), "Saved revision 03")
	require.Contains(t, saveBuf.String(), "Planning only")
}
