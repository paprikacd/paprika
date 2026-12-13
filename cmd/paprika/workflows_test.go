package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	apiserver "github.com/benebsworth/paprika/internal/api"
	"github.com/benebsworth/paprika/internal/api/paprika/workflows/v1/workflowsv1connect"
	"github.com/benebsworth/paprika/internal/clock"
)

func TestWorkflowsCmdLifecycle(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add corev1: %v", err)
	}
	k8s := fake.NewClientBuilder().WithScheme(scheme).Build()
	base := apiserver.NewPaprikaServer(k8s, nil, apiserver.WithClock(clock.NewFake(time.Date(2026, 12, 13, 9, 45, 0, 0, time.UTC))))
	mux := http.NewServeMux()
	apiserver.WorkflowPlatformMuxRegistrar(base)(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	clientFn := func() (workflowsv1connect.WorkflowPlatformServiceClient, error) {
		return workflowsv1connect.NewWorkflowPlatformServiceClient(ts.Client(), ts.URL), nil
	}
	nsFn := func() string { return "default" }
	output := "table"

	draftPath := filepath.Join(t.TempDir(), "draft.json")
	draftJSON := `{
  "schemaVersion": 1,
  "title": "Canary recovery",
  "nodes": [
    {"id": "incident-trigger", "title": "Incident trigger", "kind": "trigger", "order": 1, "position": {"x": 280, "y": 40, "manual": true}},
    {"id": "plan-ready", "title": "Plan ready?", "kind": "condition", "order": 2, "dependsOn": ["incident-trigger"], "condition": {"expression": "ready == true", "trueTarget": "apply-change", "falseTarget": "noop", "unknownTarget": "capture-evidence", "unknownLabel": "Needs evidence"}},
    {"id": "apply-change", "title": "Apply change", "kind": "action", "order": 3, "dependsOn": ["plan-ready"], "actionRef": {"actionId": "apply-config", "version": 1, "effectType": "mutate_config"}},
    {"id": "noop", "title": "Record noop", "kind": "action", "order": 4, "dependsOn": ["plan-ready"], "actionRef": {"actionId": "record-note", "version": 1, "effectType": "read"}},
    {"id": "capture-evidence", "title": "Capture evidence", "kind": "action", "order": 5, "dependsOn": ["plan-ready"], "actionRef": {"actionId": "capture-casebook", "version": 1, "effectType": "read"}}
  ]
}`
	if err := os.WriteFile(draftPath, []byte(draftJSON), 0o600); err != nil {
		t.Fatalf("write draft file: %v", err)
	}

	run := func(args ...string) string {
		t.Helper()
		cmd := newWorkflowsCmd(context.Background(), clientFn, nsFn, &output)
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SetErr(&buf)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("workflows %v failed: %v\n%s", args, err, buf.String())
		}
		return buf.String()
	}

	if out := run("list"); !strings.Contains(out, "No workflow definitions found") {
		t.Fatalf("expected empty list, got: %s", out)
	}
	if out := run("save", "canary-recovery", "--project", "checkout", "--file", draftPath); !strings.Contains(out, "valid=true") {
		t.Fatalf("expected valid save, got: %s", out)
	}
	if out := run("publish", "canary-recovery", "--expected-revision", "1", "--note", "v1"); !strings.Contains(out, "Published canary-recovery v1") {
		t.Fatalf("expected publish v1, got: %s", out)
	}
	if out := run("propose", "canary-recovery", "--prompt", "Add approval review gate"); !strings.Contains(out, "Proposal prop-") {
		t.Fatalf("expected AI proposal, got: %s", out)
	}
	if out := run("test", "canary-recovery", "--branch", "unknown"); !strings.Contains(out, "production_blocked=true") {
		t.Fatalf("expected stubbed test preview, got: %s", out)
	}
	if out := run("get", "canary-recovery", "--source"); !strings.Contains(out, "Canary recovery") {
		t.Fatalf("expected detail output, got: %s", out)
	}
}
