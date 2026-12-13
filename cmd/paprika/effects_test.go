package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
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

func TestEffectsCmdLifecycleAndScenarios(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add corev1: %v", err)
	}
	k8s := fake.NewClientBuilder().WithScheme(scheme).Build()
	base := apiserver.NewPaprikaServer(k8s, nil, apiserver.WithClock(clock.NewFake(time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC))))
	mux := http.NewServeMux()
	apiserver.WorkflowPlatformMuxRegistrar(base)(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	clientFn := func() (workflowsv1connect.WorkflowPlatformServiceClient, error) {
		return workflowsv1connect.NewWorkflowPlatformServiceClient(ts.Client(), ts.URL), nil
	}
	nsFn := func() string { return "commerce" }
	output := "table"

	run := func(args ...string) string {
		t.Helper()
		cmd := newEffectsCmd(context.Background(), clientFn, nsFn, &output)
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SetErr(&buf)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("effects %v failed: %v\n%s", args, err, buf.String())
		}
		return buf.String()
	}

	if out := run("list"); !strings.Contains(out, "No effect invocations found") {
		t.Fatalf("expected empty list, got: %s", out)
	}
	if out := run("eval-scenario", "--scenario", "desired_state_without_attribution"); !strings.Contains(out, "passed=true") {
		t.Fatalf("expected passing safety scenario, got: %s", out)
	}
}
