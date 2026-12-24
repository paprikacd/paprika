package health

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/testutil"
)

func TestNewCELEvaluator(t *testing.T) {
	t.Parallel()

	eval := NewCELEvaluator()
	if eval == nil {
		t.Fatal("expected non-nil evaluator")
	}
}

func TestEvaluate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		app        *paprikav1.Application
		check      paprikav1.HealthCheck
		wantStatus paprikav1.HealthStatus
		wantMsg    string
	}{
		{
			name:       "true bool expression",
			app:        &paprikav1.Application{},
			check:      paprikav1.HealthCheck{Name: "test-bool", Expression: "true"},
			wantStatus: paprikav1.HealthHealthy,
		},
		{
			name:       "false bool expression",
			app:        &paprikav1.Application{},
			check:      paprikav1.HealthCheck{Name: "test-bool", Expression: "false"},
			wantStatus: paprikav1.HealthDegraded,
		},
		{
			name:       "string healthy expression",
			app:        &paprikav1.Application{},
			check:      paprikav1.HealthCheck{Name: "test-string", Expression: "'Healthy'"},
			wantStatus: paprikav1.HealthHealthy,
			wantMsg:    "Healthy",
		},
		{
			name:       "string degraded expression",
			app:        &paprikav1.Application{},
			check:      paprikav1.HealthCheck{Name: "test-string", Expression: "'Degraded'"},
			wantStatus: paprikav1.HealthDegraded,
			wantMsg:    "Degraded",
		},
		{
			name:       "string progressing expression",
			app:        &paprikav1.Application{},
			check:      paprikav1.HealthCheck{Name: "test-string", Expression: "'Progressing'"},
			wantStatus: paprikav1.HealthProgressing,
		},
		{
			name:       "compile error",
			app:        &paprikav1.Application{},
			check:      paprikav1.HealthCheck{Name: "compile-error", Expression: "invalid{syntax("},
			wantStatus: paprikav1.HealthUnknown,
		},
		{
			name: "access app fields",
			app: &paprikav1.Application{
				Spec: paprikav1.ApplicationSpec{
					Strategy: paprikav1.StrategyCanary,
				},
			},
			check:      paprikav1.HealthCheck{Name: "test-app-fields", Expression: `app.strategy == "Canary"`},
			wantStatus: paprikav1.HealthHealthy,
		},
		{
			name: "access status fields",
			app: &paprikav1.Application{
				Status: paprikav1.ApplicationStatus{
					SourceHash: "abc123",
				},
			},
			check:      paprikav1.HealthCheck{Name: "status-access", Expression: `status.sourceHash != ""`},
			wantStatus: paprikav1.HealthHealthy,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			eval := NewCELEvaluator()
			result := eval.Evaluate(context.Background(), tc.check, tc.app)
			require.Equal(t, tc.wantStatus, result.Status)
			if tc.wantMsg != "" {
				require.Contains(t, result.Message, tc.wantMsg)
			}
		})
	}
}

func TestEvalExpression_HTTPResult(t *testing.T) {
	t.Parallel()

	app := &paprikav1.Application{}
	httpResult := &HTTPResult{
		StatusCode: 200,
		Body:       `{"status":"degraded","components":{"database":{"status":"healthy"},"queries":{"status":"degraded","response_time_ms":764}}}`,
		Headers:    map[string]string{"Content-Type": "application/json"},
	}

	tests := []struct {
		name       string
		expr       string
		httpResult *HTTPResult
		wantStatus paprikav1.HealthStatus
	}{
		{
			name:       "http status match",
			expr:       "http.statusCode == 200",
			httpResult: httpResult,
			wantStatus: paprikav1.HealthHealthy,
		},
		{
			name:       "http status mismatch",
			expr:       "http.statusCode != 200",
			httpResult: httpResult,
			wantStatus: paprikav1.HealthDegraded,
		},
		{
			name:       "http body contains",
			expr:       `http.statusCode == 200 && http.body.contains('"status":"degraded"')`,
			httpResult: httpResult,
			wantStatus: paprikav1.HealthHealthy,
		},
		{
			name:       "http body json nested fields",
			expr:       `http.statusCode == 200 && http.bodyJson.components.database.status == "healthy"`,
			httpResult: httpResult,
			wantStatus: paprikav1.HealthHealthy,
		},
		{
			name:       "http body json detects degraded fields",
			expr:       `http.statusCode == 200 && http.bodyJson.status == "healthy" && http.bodyJson.components.queries.status == "healthy"`,
			httpResult: httpResult,
			wantStatus: paprikav1.HealthDegraded,
		},
		{
			name:       "http json alias",
			expr:       `http.json.components.queries.response_time_ms < 1000`,
			httpResult: httpResult,
			wantStatus: paprikav1.HealthHealthy,
		},
		{
			name:       "http index access to bodyJson",
			expr:       `http["bodyJson"]["components"]["database"]["status"] == "healthy"`,
			httpResult: httpResult,
			wantStatus: paprikav1.HealthHealthy,
		},
		{
			name:       "has http json check",
			expr:       `has(http.json) && http.statusCode == 200`,
			httpResult: httpResult,
			wantStatus: paprikav1.HealthHealthy,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			eval := NewCELEvaluator()
			status, _ := eval.evalExpression(tc.expr, app, tc.httpResult)
			require.Equal(t, tc.wantStatus, status)
		})
	}
}

func TestEvaluate_WithHTTPProbe(t *testing.T) {
	t.Parallel()

	eval := NewCELEvaluator()
	app := &paprikav1.Application{}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	check := paprikav1.HealthCheck{
		Name:       "bad-url",
		Expression: "http.statusCode == 200",
		HTTPProbe: &paprikav1.HTTPProbe{
			URL:     "http://127.0.0.1:1/nonexistent",
			Timeout: 1,
		},
	}

	result := eval.Evaluate(ctx, check, app)
	if result.HTTPResult == nil {
		t.Error("expected HTTP result to be populated")
	}
	if result.HTTPResult.StatusCode != 0 {
		t.Logf("got statusCode=%d (expected 0 for failed connection)", result.HTTPResult.StatusCode)
	}
}

func TestAggregateHealth(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		results  []EvalResult
		expected paprikav1.HealthStatus
	}{
		{
			"all healthy",
			[]EvalResult{
				{Name: "a", Status: paprikav1.HealthHealthy},
				{Name: "b", Status: paprikav1.HealthHealthy},
			},
			paprikav1.HealthHealthy,
		},
		{
			"one degraded",
			[]EvalResult{
				{Name: "a", Status: paprikav1.HealthHealthy},
				{Name: "b", Status: paprikav1.HealthDegraded},
			},
			paprikav1.HealthDegraded,
		},
		{
			"unknown takes precedence over progressing",
			[]EvalResult{
				{Name: "a", Status: paprikav1.HealthProgressing},
				{Name: "b", Status: paprikav1.HealthUnknown},
			},
			paprikav1.HealthUnknown,
		},
		{
			"progressing when no degraded or unknown",
			[]EvalResult{
				{Name: "a", Status: paprikav1.HealthProgressing},
				{Name: "b", Status: paprikav1.HealthHealthy},
			},
			paprikav1.HealthProgressing,
		},
		{
			"empty results",
			[]EvalResult{},
			paprikav1.HealthUnknown,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := AggregateHealth(tc.results)
			if got != tc.expected {
				t.Errorf("expected %s, got %s", tc.expected, got)
			}
		})
	}
}

func benchmarkHealthApp() *paprikav1.Application {
	resources := make([]paprikav1.ResourceSync, 20)
	for i := range resources {
		resources[i] = paprikav1.ResourceSync{
			Kind:      "Deployment",
			Name:      "service-component",
			Namespace: "production",
			Status:    "Synced",
		}
	}
	return &paprikav1.Application{
		Spec: paprikav1.ApplicationSpec{
			Project:  "platform",
			Strategy: paprikav1.StrategyCanary,
			Source: paprikav1.ApplicationSource{
				Type:     paprikav1.SourceTypeGit,
				RepoURL:  "https://github.com/paprikacd/example.git",
				Revision: "main",
				Path:     "deploy/chart",
			},
			Parameters: map[string]string{
				"imageTag":    "v1.2.3",
				"replicas":    "3",
				"environment": "production",
			},
		},
		Status: paprikav1.ApplicationStatus{
			Phase:          paprikav1.ApplicationHealthy,
			Synced:         true,
			SourceHash:     "abcdef1234567890:0123456789abcdef",
			SourceRevision: "abcdef1234567890abcdef1234567890abcdef12",
			Resources:      resources,
		},
	}
}

func BenchmarkCELEvaluator_EvalExpression_HTTPStatus(b *testing.B) {
	eval := NewCELEvaluator()
	app := benchmarkHealthApp()
	httpRes := &HTTPResult{
		StatusCode: 200,
		Body:       `{"status":"healthy","version":"1.2.3","uptimeSeconds":86400}`,
		Headers:    map[string]string{"Content-Type": "application/json"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		status, _ := eval.evalExpression("http.statusCode == 200", app, httpRes)
		if status != paprikav1.HealthHealthy {
			b.Fatalf("unexpected status: %s", status)
		}
	}
}

func BenchmarkCELEvaluator_EvalExpression_HTTPJSON(b *testing.B) {
	eval := NewCELEvaluator()
	app := benchmarkHealthApp()
	httpRes := &HTTPResult{
		StatusCode: 200,
		Body:       `{"status":"healthy","components":{"database":{"status":"healthy"},"cache":{"status":"healthy"}}}`,
		Headers:    map[string]string{"Content-Type": "application/json"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		status, _ := eval.evalExpression(`http.statusCode == 200 && http.bodyJson.status == "healthy" && http.bodyJson.components.database.status == "healthy"`, app, httpRes)
		if status != paprikav1.HealthHealthy {
			b.Fatalf("unexpected status: %s", status)
		}
	}
}

func BenchmarkCELEvaluator_EvalExpression_AppAndStatus(b *testing.B) {
	eval := NewCELEvaluator()
	app := benchmarkHealthApp()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		status, _ := eval.evalExpression(`app.strategy == "Canary" && status.sourceHash != ""`, app, nil)
		if status != paprikav1.HealthHealthy {
			b.Fatalf("unexpected status: %s", status)
		}
	}
}

// TestCELEvaluator_FastPath_AllocRegression guards the lazy CEL activation
// fast paths so HTTP-only and app/status checks never regress to marshaling
// full Application structs or HTTP JSON bodies when unused by the expression.
func TestCELEvaluator_FastPath_AllocRegression(t *testing.T) {
	testutil.SkipIfRace(t, "allocation counts are not stable under -race instrumentation")

	eval := NewCELEvaluator()
	app := benchmarkHealthApp()
	httpRes := &HTTPResult{
		StatusCode: 200,
		Body:       `{"status":"healthy","version":"1.2.3","uptimeSeconds":86400}`,
		Headers:    map[string]string{"Content-Type": "application/json"},
	}

	// Warm expression compilation cache.
	if status, _ := eval.evalExpression("http.statusCode == 200", app, httpRes); status != paprikav1.HealthHealthy {
		t.Fatalf("unexpected warmup status: %s", status)
	}
	jsonExpr := `http.statusCode == 200 && http.bodyJson.status == "healthy"`
	if status, _ := eval.evalExpression(jsonExpr, app, httpRes); status != paprikav1.HealthHealthy {
		t.Fatalf("unexpected json warmup status: %s", status)
	}
	appExpr := `app.strategy == "Canary" && status.sourceHash != ""`
	if status, _ := eval.evalExpression(appExpr, app, nil); status != paprikav1.HealthHealthy {
		t.Fatalf("unexpected app/status warmup status: %s", status)
	}
	failedHTTP := &HTTPResult{
		StatusCode: 503,
		Body:       `{"status":"unhealthy","components":{"database":{"status":"down"}}}`,
		Headers:    map[string]string{"Content-Type": "application/json"},
	}

	testutil.AssertMaxAllocs(t, 50, 12, "http.statusCode fast path", func() {
		_, _ = eval.evalExpression("http.statusCode == 200", app, httpRes)
	})
	// Short-circuited http.bodyJson branch must perform zero JSON unmarshaling on non-200 probes.
	testutil.AssertMaxAllocs(t, 50, 12, "http.bodyJson short-circuit on 503", func() {
		_, _ = eval.evalExpression(jsonExpr, app, failedHTTP)
	})
	// Parsing http.bodyJson must still skip marshaling app.Spec and app.Status.
	testutil.AssertMaxAllocs(t, 50, 45, "http.bodyJson CEL evaluation", func() {
		_, _ = eval.evalExpression(jsonExpr, app, httpRes)
	})
	// Native lazy app/status activation must avoid JSON-marshaling ApplicationSpec/Status (was ~343 allocs).
	testutil.AssertMaxAllocs(t, 50, 16, "app/status native lazy activation", func() {
		_, _ = eval.evalExpression(appExpr, app, nil)
	})
}

func TestCELEvaluator_LazyActivationParity(t *testing.T) {
	t.Parallel()
	eval := NewCELEvaluator()
	app := benchmarkHealthApp()
	httpRes := &HTTPResult{
		StatusCode: 200,
		Body:       `{"status":"healthy"}`,
		Headers:    map[string]string{"Content-Type": "application/json"},
	}

	cases := []struct {
		name       string
		expr       string
		wantStatus paprikav1.HealthStatus
	}{
		{name: "app fast fields", expr: `app.project == "platform" && app.strategy == "Canary" && app.source.type == "git" && app.source.revision == "main"`, wantStatus: paprikav1.HealthHealthy},
		{name: "app parameters map", expr: `app.parameters["environment"] == "production"`, wantStatus: paprikav1.HealthHealthy},
		{name: "status fast fields", expr: `status.phase == "Healthy" && status.synced == true && status.sourceHash != ""`, wantStatus: paprikav1.HealthHealthy},
		{name: "status nested fallback", expr: `size(status.resources) == 20`, wantStatus: paprikav1.HealthHealthy},
		{name: "omitempty absent field", expr: `!has(app.canary) && !has(status.lastReleaseError)`, wantStatus: paprikav1.HealthHealthy},
		{name: "http headers and bodyJson", expr: `http.headers["Content-Type"] == "application/json" && http.json.status == "healthy"`, wantStatus: paprikav1.HealthHealthy},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, msg := eval.evalExpression(tc.expr, app, httpRes)
			require.Equal(t, tc.wantStatus, got, "expr=%q msg=%q", tc.expr, msg)
		})
	}
}
