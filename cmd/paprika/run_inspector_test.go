package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	apiserver "github.com/benebsworth/paprika/internal/api"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/api/paprika/workflows/v1/workflowsv1connect"
	"github.com/benebsworth/paprika/internal/clock"
)

func TestRunInspectorSubcommands(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add corev1: %v", err)
	}
	k8s := fake.NewClientBuilder().WithScheme(scheme).Build()
	base := apiserver.NewPaprikaServer(k8s, nil, apiserver.WithClock(clock.NewFake(time.Date(2026, 12, 13, 11, 30, 0, 0, time.UTC))))

	runRes, err := base.CreateWorkflowRun(context.Background(), connect.NewRequest(&paprikav1.CreateWorkflowRunRequest{
		Namespace:   "commerce",
		Project:     "checkout",
		Application: "checkout-api",
		PinnedWorkflow: &paprikav1.PinnedWorkflowVersionProto{
			WorkflowId: "canary-recovery",
			Title:      "Canary recovery",
			Version:    7,
			Digest:     "sha256:v7",
		},
		Trigger: &paprikav1.WorkflowTriggerDeliveryProto{
			SourceEventId: "evt-cli-268",
			TriggerId:     "trig-268",
		},
		Steps: []*paprikav1.WorkflowStepDefProto{
			{Name: "collect-diff", Kind: "action", ActionId: "inspect-release-diff"},
			{Name: "apply-config", Kind: "action", ActionId: "apply-config-change", DependsOn: []string{"collect-diff"}, HasExternalSide: true},
		},
	}))
	if err != nil {
		t.Fatalf("seed run: %v", err)
	}
	runID := runRes.Msg.GetRun().GetRunId()

	mux := http.NewServeMux()
	apiserver.WorkflowPlatformMuxRegistrar(base)(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	paprikaClientFn := func() (v1connect.PaprikaServiceClient, error) {
		return v1connect.NewPaprikaServiceClient(ts.Client(), ts.URL), nil
	}
	wfClientFn := func() (workflowsv1connect.WorkflowPlatformServiceClient, error) {
		return workflowsv1connect.NewWorkflowPlatformServiceClient(ts.Client(), ts.URL), nil
	}
	nsFn := func() string { return "commerce" }
	output := "table"

	run := func(args ...string) string {
		t.Helper()
		cmd := newRunsCmd(context.Background(), paprikaClientFn, nsFn, &output)
		attachRunInspectorSubcommands(context.Background(), cmd, wfClientFn, nsFn, &output)
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SetErr(&buf)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("runs %v failed: %v\n%s", args, err, buf.String())
		}
		return buf.String()
	}

	if out := run("inspect", runID); !strings.Contains(out, "dispatched_live=0") {
		t.Fatalf("expected inspect output, got: %s", out)
	}
	if out := run("test-inputs", runID); !strings.Contains(out, "production_blocked=true") {
		t.Fatalf("expected stubbed test-inputs output, got: %s", out)
	}
	if out := run("fork", runID, "--new-run-id", "fork-cli-1"); !strings.Contains(out, "Forked "+runID) {
		t.Fatalf("expected fork output, got: %s", out)
	}
	if out := run("promote-template", runID, "--draft-id", "canary-template-draft"); !strings.Contains(out, "published=false, auto_enabled=false") {
		t.Fatalf("expected unpublished disabled template draft output, got: %s", out)
	}
}
