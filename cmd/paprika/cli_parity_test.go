package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fakeParityClient struct {
	v1connect.PaprikaServiceClient

	lastPatchReq      *paprikav1.ApplyResourcePatchRequest
	lastHoldReq       *paprikav1.HoldRolloutRequest
	lastResumeReq     *paprikav1.ResumeRolloutRequest
	lastRollbackReq   *paprikav1.RollbackReleaseRequest
	lastCancelPipeReq *paprikav1.CancelPipelineRequest
	lastSkipStepReq   *paprikav1.SkipStepRequest
	lastCreateObsReq  *paprikav1.CreateObservabilityProviderRequest
	lastTermWLReq     *paprikav1.TerminateWorkloadRequest
}

func (f *fakeParityClient) ListClusters(_ context.Context, _ *connect.Request[paprikav1.ListClustersRequest]) (*connect.Response[paprikav1.ListClustersResponse], error) {
	return connect.NewResponse(&paprikav1.ListClustersResponse{
		Clusters: []*paprikav1.Cluster{
			{
				Identity:          &paprikav1.FleetObjectKey{Namespace: "paprika-system", Name: "omega"},
				Mode:              paprikav1.ClusterMode_CLUSTER_MODE_IN_CLUSTER,
				Phase:             paprikav1.ClusterPhase_CLUSTER_PHASE_HEALTHY,
				KubernetesVersion: "v1.31.4",
				ApplicationCount:  7,
				Inventory:         &paprikav1.ClusterInventory{ReadyNodeCount: 3, NodeCount: 3},
			},
		},
	}), nil
}

func (f *fakeParityClient) GetCluster(_ context.Context, req *connect.Request[paprikav1.GetClusterRequest]) (*connect.Response[paprikav1.GetClusterResponse], error) {
	return connect.NewResponse(&paprikav1.GetClusterResponse{
		Cluster: &paprikav1.Cluster{
			Identity:          &paprikav1.FleetObjectKey{Namespace: req.Msg.GetNamespace(), Name: req.Msg.GetName()},
			Mode:              paprikav1.ClusterMode_CLUSTER_MODE_IN_CLUSTER,
			Phase:             paprikav1.ClusterPhase_CLUSTER_PHASE_HEALTHY,
			KubernetesVersion: "v1.31.4",
			Server:            "https://kubernetes.default.svc",
			ApplicationCount:  7,
			Inventory:         &paprikav1.ClusterInventory{ReadyNodeCount: 3, NodeCount: 3, RunningPodCount: 42, PodCount: 42},
		},
	}), nil
}

func (f *fakeParityClient) GetResourceLogs(_ context.Context, _ *connect.Request[paprikav1.GetResourceLogsRequest]) (*connect.Response[paprikav1.GetResourceLogsResponse], error) {
	return connect.NewResponse(&paprikav1.GetResourceLogsResponse{Logs: "line-1\nline-2\n"}), nil
}

func (f *fakeParityClient) GetResourceTreeDetailed(_ context.Context, _ *connect.Request[paprikav1.GetResourceTreeDetailedRequest]) (*connect.Response[paprikav1.GetResourceTreeDetailedResponse], error) {
	return connect.NewResponse(&paprikav1.GetResourceTreeDetailedResponse{
		Nodes: []*paprikav1.ResourceTreeNode{
			{Kind: "Deployment", Namespace: "prod", Name: "api", SyncStatus: "Synced", Health: "Healthy", Ready: 2, Total: 2},
			{Kind: "Pod", Namespace: "prod", Name: "api-abc", SyncStatus: "Synced", Health: "Healthy", ParentKind: "Deployment", ParentName: "api"},
		},
	}), nil
}

func (f *fakeParityClient) GetResource(_ context.Context, req *connect.Request[paprikav1.GetResourceRequest]) (*connect.Response[paprikav1.GetResourceResponse], error) {
	return connect.NewResponse(&paprikav1.GetResourceResponse{
		Kind:          req.Msg.GetResourceKind(),
		ApiVersion:    "apps/v1",
		Namespace:     req.Msg.GetResourceNamespace(),
		Name:          req.Msg.GetResourceName(),
		SyncStatus:    "Synced",
		HealthStatus:  "Healthy",
		HealthMessage: "2/2 ready",
		LiveManifest:  "apiVersion: apps/v1\nkind: Deployment",
		Diff:          "- replicas: 1\n+ replicas: 2",
	}), nil
}

func (f *fakeParityClient) ApplyResourcePatch(_ context.Context, req *connect.Request[paprikav1.ApplyResourcePatchRequest]) (*connect.Response[paprikav1.ApplyResourcePatchResponse], error) {
	f.lastPatchReq = req.Msg
	return connect.NewResponse(&paprikav1.ApplyResourcePatchResponse{
		Applied: req.Msg.GetConfirm(),
		DryRun:  !req.Msg.GetConfirm(),
		Warning: "Change outside Git will revert on next sync",
	}), nil
}

func (f *fakeParityClient) Investigate(_ context.Context, _ *connect.Request[paprikav1.InvestigateRequest]) (*connect.Response[paprikav1.InvestigateResponse], error) {
	return connect.NewResponse(&paprikav1.InvestigateResponse{
		Summary: "All probes healthy",
		Findings: []*paprikav1.InvestigationFinding{
			{Id: "f-1", Severity: paprikav1.Severity_INFO, Title: "Deployment ready"},
		},
	}), nil
}

func (f *fakeParityClient) GetPipeline(_ context.Context, req *connect.Request[paprikav1.GetPipelineRequest]) (*connect.Response[paprikav1.GetPipelineResponse], error) {
	return connect.NewResponse(&paprikav1.GetPipelineResponse{
		Pipeline: &paprikav1.Pipeline{
			Name:      req.Msg.GetName(),
			Namespace: req.Msg.GetNamespace(),
			Phase:     "Running",
			Steps: []*paprikav1.Step{
				{Name: "build", Image: "golang:1.25"},
				{Name: "test", Image: "golang:1.25"},
			},
			StepStatuses: []*paprikav1.StepStatus{
				{Name: "build", Phase: "Succeeded"},
			},
		},
	}), nil
}

func (f *fakeParityClient) GetStepLogs(_ context.Context, _ *connect.Request[paprikav1.GetStepLogsRequest]) (*connect.Response[paprikav1.GetStepLogsResponse], error) {
	return connect.NewResponse(&paprikav1.GetStepLogsResponse{Logs: "step ok\n"}), nil
}

func (f *fakeParityClient) CancelPipeline(_ context.Context, req *connect.Request[paprikav1.CancelPipelineRequest]) (*connect.Response[paprikav1.CancelPipelineResponse], error) {
	f.lastCancelPipeReq = req.Msg
	return connect.NewResponse(&paprikav1.CancelPipelineResponse{}), nil
}

func (f *fakeParityClient) SkipStep(_ context.Context, req *connect.Request[paprikav1.SkipStepRequest]) (*connect.Response[paprikav1.SkipStepResponse], error) {
	f.lastSkipStepReq = req.Msg
	return connect.NewResponse(&paprikav1.SkipStepResponse{}), nil
}

func (f *fakeParityClient) GetRollout(_ context.Context, req *connect.Request[paprikav1.GetRolloutRequest]) (*connect.Response[paprikav1.GetRolloutResponse], error) {
	return connect.NewResponse(&paprikav1.GetRolloutResponse{
		Rollout: &paprikav1.Rollout{
			Name:                req.Msg.GetName(),
			Namespace:           req.Msg.GetNamespace(),
			StrategyType:        "Canary",
			Phase:               "Progressing",
			CurrentStep:         1,
			CurrentWeight:       25,
			StableRs:            "api-stable",
			StableReadyReplicas: 3,
			CanaryRs:            "api-canary",
			CanaryReadyReplicas: 1,
		},
	}), nil
}

func (f *fakeParityClient) HoldRollout(_ context.Context, req *connect.Request[paprikav1.HoldRolloutRequest]) (*connect.Response[paprikav1.HoldRolloutResponse], error) {
	f.lastHoldReq = req.Msg
	return connect.NewResponse(&paprikav1.HoldRolloutResponse{
		Rollout: &paprikav1.Rollout{Name: req.Msg.GetName(), Phase: "Paused"},
	}), nil
}

func (f *fakeParityClient) ResumeRollout(_ context.Context, req *connect.Request[paprikav1.ResumeRolloutRequest]) (*connect.Response[paprikav1.ResumeRolloutResponse], error) {
	f.lastResumeReq = req.Msg
	return connect.NewResponse(&paprikav1.ResumeRolloutResponse{
		Rollout: &paprikav1.Rollout{Name: req.Msg.GetName(), Phase: "Progressing"},
	}), nil
}

func (f *fakeParityClient) ListRolloutHistory(_ context.Context, _ *connect.Request[paprikav1.ListRolloutHistoryRequest]) (*connect.Response[paprikav1.ListRolloutHistoryResponse], error) {
	return connect.NewResponse(&paprikav1.ListRolloutHistoryResponse{
		Entries: []*paprikav1.RolloutHistoryEntry{
			{
				Application: &paprikav1.FleetObjectKey{Namespace: "prod", Name: "api"},
				Stage:       "prod",
				Strategy:    "Canary",
				Outcome:     paprikav1.RolloutOutcome_ROLLOUT_OUTCOME_SUCCEEDED,
				FinalWeight: 100,
				Revision:    "abc1234",
			},
		},
	}), nil
}

func (f *fakeParityClient) ListReleases(_ context.Context, _ *connect.Request[paprikav1.ListReleasesRequest]) (*connect.Response[paprikav1.ListReleasesResponse], error) {
	return connect.NewResponse(&paprikav1.ListReleasesResponse{
		Releases: []*paprikav1.Release{
			{Namespace: "prod", Name: "rls-42", Phase: "Healthy", Target: "api", Pipeline: "main", CurrentStage: "prod"},
		},
	}), nil
}

func (f *fakeParityClient) RollbackRelease(_ context.Context, req *connect.Request[paprikav1.RollbackReleaseRequest]) (*connect.Response[paprikav1.RollbackReleaseResponse], error) {
	f.lastRollbackReq = req.Msg
	return connect.NewResponse(&paprikav1.RollbackReleaseResponse{
		RestoreReleaseName: "rls-41",
		SnapshotName:       "snap-41",
	}), nil
}

func (f *fakeParityClient) ListApplicationSets(_ context.Context, _ *connect.Request[paprikav1.ListApplicationSetsRequest]) (*connect.Response[paprikav1.ListApplicationSetsResponse], error) {
	return connect.NewResponse(&paprikav1.ListApplicationSetsResponse{
		Applicationsets: []*paprikav1.ApplicationSet{
			{Namespace: "prod", Name: "regional-apps", Phase: "Synced", Applications: 4},
		},
	}), nil
}

func (f *fakeParityClient) GetApplicationSet(_ context.Context, req *connect.Request[paprikav1.GetApplicationSetRequest]) (*connect.Response[paprikav1.GetApplicationSetResponse], error) {
	return connect.NewResponse(&paprikav1.GetApplicationSetResponse{
		Applicationset: &paprikav1.ApplicationSet{Namespace: req.Msg.GetNamespace(), Name: req.Msg.GetName(), Phase: "Synced", Applications: 4},
	}), nil
}

func (f *fakeParityClient) ListObservabilityProviders(_ context.Context, _ *connect.Request[paprikav1.ListObservabilityProvidersRequest]) (*connect.Response[paprikav1.ListObservabilityProvidersResponse], error) {
	return connect.NewResponse(&paprikav1.ListObservabilityProvidersResponse{
		Items: []*paprikav1.ObservabilityProviderItem{
			{Namespace: "paprika-system", Name: "prom", Type: "prometheus", State: "OK", Signals: []string{"metrics"}, Endpoint: "http://prom:9090"},
		},
	}), nil
}

func (f *fakeParityClient) ListObservabilityProviderTypes(_ context.Context, _ *connect.Request[paprikav1.ListObservabilityProviderTypesRequest]) (*connect.Response[paprikav1.ListObservabilityProviderTypesResponse], error) {
	return connect.NewResponse(&paprikav1.ListObservabilityProviderTypesResponse{
		Types: []*paprikav1.ProviderTypeSummary{
			{Type: "prometheus", Vendor: "Open source", Category: "metrics", Signals: []string{"metrics"}, DisplayName: "Prometheus"},
		},
	}), nil
}

func (f *fakeParityClient) ValidateObservabilityProvider(_ context.Context, _ *connect.Request[paprikav1.ValidateObservabilityProviderRequest]) (*connect.Response[paprikav1.ValidateObservabilityProviderResponse], error) {
	return connect.NewResponse(&paprikav1.ValidateObservabilityProviderResponse{
		State:          paprikav1.DataState_DATA_STATE_OK,
		ConnectorState: "OK",
		Reason:         "reachable",
	}), nil
}

func (f *fakeParityClient) CreateObservabilityProvider(_ context.Context, req *connect.Request[paprikav1.CreateObservabilityProviderRequest]) (*connect.Response[paprikav1.CreateObservabilityProviderResponse], error) {
	f.lastCreateObsReq = req.Msg
	return connect.NewResponse(&paprikav1.CreateObservabilityProviderResponse{
		Namespace: req.Msg.GetNamespace(),
		Name:      req.Msg.GetName(),
	}), nil
}

func (f *fakeParityClient) GetObservabilityUsage(_ context.Context, _ *connect.Request[paprikav1.GetObservabilityUsageRequest]) (*connect.Response[paprikav1.GetObservabilityUsageResponse], error) {
	return connect.NewResponse(&paprikav1.GetObservabilityUsageResponse{
		Tools: []*paprikav1.ObservabilityToolUsage{
			{Name: "query_metrics", Calls: 120, Errors: 1},
		},
	}), nil
}

func (f *fakeParityClient) ListWorkloads(_ context.Context, _ *connect.Request[paprikav1.ListWorkloadsRequest]) (*connect.Response[paprikav1.ListWorkloadsResponse], error) {
	return connect.NewResponse(&paprikav1.ListWorkloadsResponse{
		Workloads: []*paprikav1.Workload{
			{Namespace: "prod", Name: "runner-1", Phase: "Running", Adapter: "micropod", Image: "alpine:3.21", RequestedCpu: "500m", RequestedMemory: "512Mi"},
		},
	}), nil
}

func (f *fakeParityClient) GetWorkload(_ context.Context, req *connect.Request[paprikav1.GetWorkloadRequest]) (*connect.Response[paprikav1.GetWorkloadResponse], error) {
	return connect.NewResponse(&paprikav1.GetWorkloadResponse{
		Workload:  &paprikav1.Workload{Namespace: req.Msg.GetNamespace(), Name: req.Msg.GetName(), Phase: "Running", Adapter: "micropod", Image: "alpine:3.21", Region: "syd"},
		TotalRuns: 3,
	}), nil
}

func (f *fakeParityClient) TerminateWorkload(_ context.Context, req *connect.Request[paprikav1.TerminateWorkloadRequest]) (*connect.Response[paprikav1.TerminateWorkloadResponse], error) {
	f.lastTermWLReq = req.Msg
	return connect.NewResponse(&paprikav1.TerminateWorkloadResponse{}), nil
}

func (f *fakeParityClient) ListCompute(_ context.Context, _ *connect.Request[paprikav1.ListComputeRequest]) (*connect.Response[paprikav1.ListComputeResponse], error) {
	assigned := int32(4)
	return connect.NewResponse(&paprikav1.ListComputeResponse{
		Workers: []*paprikav1.ComputeWorker{
			{Name: "worker-syd-1", Provider: "vultr", Runtime: "micropod", Health: "Ready", AssignedPods: &assigned},
		},
	}), nil
}

func TestCLIParity_ControlPlaneCommands(t *testing.T) {
	t.Parallel()

	fc := &fakeParityClient{}
	clientFn := func() (v1connect.PaprikaServiceClient, error) { return fc, nil }
	nsFn := func() string { return "prod" }
	ctx := context.Background()

	run := func(format string, build func(out *string) *cobra.Command, args ...string) string {
		t.Helper()
		f := format
		cmd := build(&f)
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SetArgs(args)
		require.NoError(t, cmd.Execute())
		return buf.String()
	}

	// Clusters list & get.
	out := run(outputTable, func(o *string) *cobra.Command { return newClustersCmd(ctx, clientFn, nsFn, o) }, "list", "--capacity")
	require.Contains(t, out, "omega")
	require.Contains(t, out, "3/3")
	out = run(outputTable, func(o *string) *cobra.Command { return newClustersCmd(ctx, clientFn, nsFn, o) }, "get", "omega")
	require.Contains(t, out, "v1.31.4")
	require.Contains(t, out, "42/42 running")

	// Apps logs, tree, resource, scale (dry-run and --yes), investigate.
	out = run(outputTable, func(o *string) *cobra.Command { return newAppsCmd(ctx, clientFn, nsFn, o) }, "logs", "api")
	require.Contains(t, out, "line-1")
	out = run(outputTable, func(o *string) *cobra.Command { return newAppsCmd(ctx, clientFn, nsFn, o) }, "tree", "api")
	require.Contains(t, out, "Deployment/api")
	out = run(outputTable, func(o *string) *cobra.Command { return newAppsCmd(ctx, clientFn, nsFn, o) }, "resource", "api", "--kind", "Deployment", "--resource", "api", "--diff")
	require.Contains(t, out, "+ replicas: 2")
	out = run(outputTable, func(o *string) *cobra.Command { return newAppsCmd(ctx, clientFn, nsFn, o) }, "scale", "api", "--replicas", "3")
	require.Contains(t, out, "dry-run")
	require.False(t, fc.lastPatchReq.GetConfirm())
	out = run(outputTable, func(o *string) *cobra.Command { return newAppsCmd(ctx, clientFn, nsFn, o) }, "scale", "api", "--replicas", "3", "--yes", "--reason", "traffic spike")
	require.Contains(t, out, "applied")
	require.True(t, fc.lastPatchReq.GetConfirm())
	out = run(outputTable, func(o *string) *cobra.Command { return newAppsCmd(ctx, clientFn, nsFn, o) }, "investigate", "api")
	require.Contains(t, out, "All probes healthy")
	require.Contains(t, out, "Deployment ready")

	// Pipelines get, logs, cancel, skip.
	out = run(outputTable, func(o *string) *cobra.Command { return newPipelinesCmd(ctx, clientFn, nsFn, o) }, "get", "ci-main")
	require.Contains(t, out, "Succeeded")
	require.Contains(t, out, "Pending")
	out = run(outputTable, func(o *string) *cobra.Command { return newPipelinesCmd(ctx, clientFn, nsFn, o) }, "logs", "ci-main", "--step", "build")
	require.Contains(t, out, "step ok")
	out = run(outputTable, func(o *string) *cobra.Command { return newPipelinesCmd(ctx, clientFn, nsFn, o) }, "cancel", "ci-main")
	require.Contains(t, out, "Cancelled pipeline ci-main")
	require.Equal(t, "ci-main", fc.lastCancelPipeReq.GetName())
	out = run(outputTable, func(o *string) *cobra.Command { return newPipelinesCmd(ctx, clientFn, nsFn, o) }, "skip", "ci-main", "--step", "test")
	require.Contains(t, out, "Skipped step test")
	require.Equal(t, "test", fc.lastSkipStepReq.GetStepName())

	// Rollouts get, hold, resume, history.
	out = run(outputTable, func(o *string) *cobra.Command { return newRolloutsCmd(ctx, clientFn, nsFn, o) }, "get", "api-rollout")
	require.Contains(t, out, "25%")
	out = run(outputTable, func(o *string) *cobra.Command { return newRolloutsCmd(ctx, clientFn, nsFn, o) }, "hold", "api-rollout", "--reason", "check errors", "--duration", "15m")
	require.Contains(t, out, "Held rollout api-rollout")
	require.Equal(t, "check errors", fc.lastHoldReq.GetReason())
	out = run(outputTable, func(o *string) *cobra.Command { return newRolloutsCmd(ctx, clientFn, nsFn, o) }, "resume", "api-rollout", "--reason", "verified")
	require.Contains(t, out, "Resumed rollout api-rollout")
	require.Equal(t, "verified", fc.lastResumeReq.GetReason())
	out = run(outputTable, func(o *string) *cobra.Command { return newRolloutsCmd(ctx, clientFn, nsFn, o) }, "history", "api")
	require.Contains(t, out, "abc1234")

	// Releases get & rollback.
	out = run(outputTable, func(o *string) *cobra.Command { return newReleasesCmd(ctx, clientFn, nsFn, o) }, "get", "rls-42")
	require.Contains(t, out, "rls-42")
	out = run(outputTable, func(o *string) *cobra.Command { return newReleasesCmd(ctx, clientFn, nsFn, o) }, "rollback", "rls-42", "--restore", "rls-41")
	require.Contains(t, out, "restore=rls-41")
	require.Equal(t, "rls-41", fc.lastRollbackReq.GetRestoreReleaseName())

	// ApplicationSets list & get.
	out = run(outputTable, func(o *string) *cobra.Command { return newAppSetsCmd(ctx, clientFn, nsFn, o) }, "list")
	require.Contains(t, out, "regional-apps")
	out = run(outputJSON, func(o *string) *cobra.Command { return newAppSetsCmd(ctx, clientFn, nsFn, o) }, "get", "regional-apps")
	require.Contains(t, out, `"regional-apps"`)

	// Observability list, types, validate, create, usage.
	out = run(outputTable, func(o *string) *cobra.Command { return newObservabilityCmd(ctx, clientFn, nsFn, o) }, "list")
	require.Contains(t, out, "prometheus")
	out = run(outputTable, func(o *string) *cobra.Command { return newObservabilityCmd(ctx, clientFn, nsFn, o) }, "types")
	require.Contains(t, out, "Prometheus")
	out = run(outputTable, func(o *string) *cobra.Command { return newObservabilityCmd(ctx, clientFn, nsFn, o) }, "validate", "--type", "prometheus")
	require.Contains(t, out, "reachable")
	out = run(outputTable, func(o *string) *cobra.Command { return newObservabilityCmd(ctx, clientFn, nsFn, o) }, "create", "prom-prod", "--type", "prometheus", "--config", `{"url":"http://prom:9090"}`)
	require.Contains(t, out, "Created ObservabilityProvider prod/prom-prod")
	require.Equal(t, "prometheus", fc.lastCreateObsReq.GetType())
	out = run(outputTable, func(o *string) *cobra.Command { return newObservabilityCmd(ctx, clientFn, nsFn, o) }, "usage")
	require.Contains(t, out, "query_metrics")

	// Workloads list, get, terminate, compute.
	out = run(outputTable, func(o *string) *cobra.Command { return newWorkloadsCmd(ctx, clientFn, nsFn, o) }, "list")
	require.Contains(t, out, "runner-1")
	out = run(outputTable, func(o *string) *cobra.Command { return newWorkloadsCmd(ctx, clientFn, nsFn, o) }, "get", "runner-1")
	require.Contains(t, out, "micropod")
	out = run(outputTable, func(o *string) *cobra.Command { return newWorkloadsCmd(ctx, clientFn, nsFn, o) }, "terminate", "runner-1")
	require.Contains(t, out, "Terminated workload runner-1")
	require.Equal(t, "runner-1", fc.lastTermWLReq.GetName())
	out = run(outputTable, func(o *string) *cobra.Command { return newWorkloadsCmd(ctx, clientFn, nsFn, o) }, "compute")
	require.Contains(t, out, "worker-syd-1")
}

func TestCLIParity_InsightsOpsCommands(t *testing.T) {
	t.Parallel()

	var lastRestoreMsg string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == insightsAPIPath+"/dashboards":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"dashboards": []map[string]any{{"id": "fleet-slo", "title": "Fleet SLO", "folder": "Platform"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == insightsAPIPath+"/providers":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"providers": []map[string]any{{"id": "prom", "name": "Prometheus", "type": "prometheus", "capabilities": []string{"metrics"}, "state": "ok"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == insightsAPIPath+"/query":
			_ = json.NewEncoder(w).Encode(map[string]any{"series": []any{}})
		case r.Method == http.MethodGet && r.URL.Path == insightsAPIPath+"/dashboards/fleet-slo/revisions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"revisions": []map[string]any{{"revision": 3, "createdAt": "2026-12-15T00:00:00Z", "author": "ben", "message": "tighten SLO"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == insightsAPIPath+"/dashboards/fleet-slo/revisions/2/restore":
			lastRestoreMsg = r.Header.Get("X-Insights-Revision-Message")
			_ = json.NewEncoder(w).Encode(map[string]any{"restored": 2})
		case r.Method == http.MethodPost && r.URL.Path == insightsAPIPath+"/dashboards/validate":
			_ = json.NewEncoder(w).Encode(map[string]any{"valid": true, "issues": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	restFn := func() (*insightsREST, error) {
		return &insightsREST{base: srv.URL + insightsAPIPath, http: srv.Client()}, nil
	}
	ctx := context.Background()

	run := func(format string, args ...string) string {
		t.Helper()
		f := format
		cmd := newInsightsCmdWithOutput(ctx, restFn, &f)
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SetArgs(args)
		require.NoError(t, cmd.Execute())
		return buf.String()
	}

	out := run(outputTable, "list")
	require.Contains(t, out, "fleet-slo")
	require.Contains(t, out, "Platform")

	out = run(outputTable, "providers")
	require.Contains(t, out, "Prometheus")

	out = run(outputTable, "query", "--provider", "prom", "--query", "up")
	require.Contains(t, out, `"series"`)

	out = run(outputTable, "revisions", "fleet-slo")
	require.Contains(t, out, "tighten SLO")

	out = run(outputTable, "restore", "fleet-slo", "2", "--message", "rollback edit")
	require.Contains(t, out, "Restored dashboard fleet-slo to revision 2")
	require.Equal(t, "rollback edit", lastRestoreMsg)

	dashPath := filepath.Join(t.TempDir(), "dash.json")
	require.NoError(t, os.WriteFile(dashPath, []byte(testDashboardA), 0o600))
	out = run(outputTable, "validate", dashPath)
	require.Contains(t, out, `"valid": true`)
}
