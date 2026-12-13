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
	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1/intelligencev1connect"
	"github.com/benebsworth/paprika/internal/intelligence"
)

func TestIntelligenceIncidentsCLI(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add corev1 scheme: %v", err)
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	base := apiserver.NewPaprikaServer(k8sClient, nil)
	mux := http.NewServeMux()
	apiserver.IntelligenceMuxRegistrar(base)(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	client := intelligencev1connect.NewIntelligenceServiceClient(ts.Client(), ts.URL)
	clientFn := func() (intelligencev1connect.IntelligenceServiceClient, error) { return client, nil }
	nsFn := func() string { return "production" }
	fmtOut := outputTable

	// 1. Evaluate synthetic INC-284 fixture.
	var evalBuf bytes.Buffer
	evalCmd := newIntelligenceCmd(context.Background(), clientFn, nsFn, &fmtOut)
	evalCmd.SetOut(&evalBuf)
	evalCmd.SetArgs([]string{"incidents", "eval-fixture"})
	if err := evalCmd.Execute(); err != nil {
		t.Fatalf("eval-fixture failed: %v", err)
	}
	if !strings.Contains(evalBuf.String(), "INC-284") || !strings.Contains(evalBuf.String(), "true") {
		t.Fatalf("unexpected eval-fixture output:\n%s", evalBuf.String())
	}

	// 2. Seed INC-284 via RPC and inspect via CLI get + test-hypothesis.
	seed := intelligence.BuildINC284SyntheticCase(time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC))
	srv := apiserver.NewIntelligenceServer(base)
	evalRes, err := srv.EvaluateIncidentIntelligenceFixture(context.Background(), connect.NewRequest(&intelligencev1.EvaluateIncidentIntelligenceFixtureRequest{FixtureId: "INC-284"}))
	if err != nil {
		t.Fatalf("seed eval: %v", err)
	}
	if _, err := client.UpsertIncidentCase(context.Background(), connect.NewRequest(&intelligencev1.UpsertIncidentCaseRequest{
		IncidentCase: evalRes.Msg.GetFixtureCase(),
		Actor:        "cli-test",
	})); err != nil {
		t.Fatalf("upsert seed: %v", err)
	}
	_ = seed

	var getBuf bytes.Buffer
	getCmd := newIntelligenceCmd(context.Background(), clientFn, nsFn, &fmtOut)
	getCmd.SetOut(&getBuf)
	getCmd.SetArgs([]string{"incidents", "get", "INC-284", "--project", "commerce"})
	if err := getCmd.Execute(); err != nil {
		t.Fatalf("get INC-284 failed: %v", err)
	}
	if !strings.Contains(getBuf.String(), "Pool contention") || !strings.Contains(getBuf.String(), "Database overload") {
		t.Fatalf("unexpected get output:\n%s", getBuf.String())
	}

	var testBuf bytes.Buffer
	testCmd := newIntelligenceCmd(context.Background(), clientFn, nsFn, &fmtOut)
	testCmd.SetOut(&testBuf)
	testCmd.SetArgs([]string{"incidents", "test-hypothesis", "INC-284", "--project", "commerce", "--hypothesis", "hyp-pool-contention"})
	if err := testCmd.Execute(); err != nil {
		t.Fatalf("test-hypothesis failed: %v", err)
	}
	if !strings.Contains(testBuf.String(), "status=pending") || !strings.Contains(testBuf.String(), "counts_as_support=false") {
		t.Fatalf("unexpected test-hypothesis output:\n%s", testBuf.String())
	}

	// 3. Exercise #270 atlas, #271 recovery, #272 agent-ops, #273 memory subcommands.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"atlas", "--mode", "observed"}, "Telemetry missing"},
		{[]string{"recovery"}, "Restore pool configuration"},
		{[]string{"recovery", "--prepare-handoff", "plan-a-restore-pool"}, "dispatched=false revalidate=true"},
		{[]string{"agent-ops"}, "budget=8/12"},
		{[]string{"memory"}, "INC-219"},
		{[]string{"memory", "--promote-template", "INC-219"}, "published=false auto_enabled=false"},
		{[]string{"missions"}, "draft_only=true auto_saved=false"},
		{[]string{"resilience"}, "observed_degradation"},
		{[]string{"ai-traces"}, "raw_prompts=false"},
	} {
		var buf bytes.Buffer
		c := newIntelligenceCmd(context.Background(), clientFn, nsFn, &fmtOut)
		c.SetOut(&buf)
		c.SetArgs(tc.args)
		if err := c.Execute(); err != nil {
			t.Fatalf("cmd %v failed: %v", tc.args, err)
		}
		if !strings.Contains(buf.String(), tc.want) {
			t.Fatalf("cmd %v output missing %q:\n%s", tc.args, tc.want, buf.String())
		}
	}
}
