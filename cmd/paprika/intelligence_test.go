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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	observabilityv1alpha1 "github.com/benebsworth/paprika/api/observability/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	apiserver "github.com/benebsworth/paprika/internal/api"
	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1/intelligencev1connect"
	"github.com/benebsworth/paprika/internal/intelligence"
)

func TestIntelligenceIncidentsCLI(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		corev1.AddToScheme,
		pipelinesv1alpha1.AddToScheme,
		rolloutsv1alpha1.AddToScheme,
		clustersv1alpha1.AddToScheme,
		observabilityv1alpha1.AddToScheme,
	} {
		if err := add(scheme); err != nil {
			t.Fatalf("add scheme: %v", err)
		}
	}
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "orders-api", Namespace: "production", UID: types.UID("uid-app-1"), ResourceVersion: "12"},
		Spec:       pipelinesv1alpha1.ApplicationSpec{Project: "commerce"},
		Status:     pipelinesv1alpha1.ApplicationStatus{Phase: pipelinesv1alpha1.ApplicationDegraded, OutOfSync: 1, ReleaseRef: "orders-r2"},
	}
	prevRel := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{Name: "orders-r1", Namespace: "production", UID: types.UID("uid-rel-1"), ResourceVersion: "5", Labels: map[string]string{"app.paprika.io/name": "orders-api", "paprika.io/project": "commerce"}},
		Spec:       pipelinesv1alpha1.ReleaseSpec{Target: "production"},
		Status:     pipelinesv1alpha1.ReleaseStatus{Phase: pipelinesv1alpha1.ReleaseComplete},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app, prevRel).Build()
	base := apiserver.NewPaprikaServer(k8sClient, nil)
	mux := http.NewServeMux()
	apiserver.IntelligenceMuxRegistrar(base)(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	client := intelligencev1connect.NewIntelligenceServiceClient(ts.Client(), ts.URL)
	clientFn := func() (intelligencev1connect.IntelligenceServiceClient, error) { return client, nil }
	nsFn := func() string { return "production" }
	fmtOut := outputTable

	// 1. Evaluate synthetic INC-284 fixture (explicit fixture RPC).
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

	// 2. Seed two real incident cases via RPC so get, test-hypothesis, and memory comparison run on persisted cases.
	_ = intelligence.BuildINC284SyntheticCase(time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC))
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
	prior := evalRes.Msg.GetFixtureCase()
	prior.CaseId = "INC-219"
	prior.OpenQuestionsCount = 0
	if _, err := client.UpsertIncidentCase(context.Background(), connect.NewRequest(&intelligencev1.UpsertIncidentCaseRequest{
		IncidentCase: prior,
		Actor:        "cli-test",
	})); err != nil {
		t.Fatalf("upsert prior seed: %v", err)
	}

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

	// 3. Exercise live #270-#276 CLI subcommands against the seeded cluster & persisted cases.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"atlas", "--mode", "observed"}, "orders-api"},
		{[]string{"recovery"}, "Rollback orders-api to release orders-r1"},
		{[]string{"recovery", "--prepare-handoff", "plan-rollback-production-orders-api"}, "dispatched=false revalidate=true"},
		{[]string{"agent-ops"}, "state=idle"},
		{[]string{"memory", "--project", "commerce"}, "INC-219"},
		{[]string{"memory", "--project", "commerce", "--promote-template", "INC-219"}, "published=false auto_enabled=false"},
		{[]string{"missions"}, "draft_only=true auto_saved=false"},
		{[]string{"resilience"}, "observed_degradation"},
		{[]string{"ai-traces"}, "raw_prompts=false spans=0"},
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
