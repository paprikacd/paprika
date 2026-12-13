package cicontract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readAuditFile(t *testing.T, root string, elem ...string) string {
	t.Helper()
	path := filepath.Join(append([]string{root}, elem...)...)
	raw, err := os.ReadFile(path) // #nosec G304 -- test reads fixed repository paths relative to repo root
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

func TestCIAuditOptimizationsContracts(t *testing.T) {
	root := repositoryRoot(t)
	t.Run("A1 Dockerfiles avoid forced full rebuild (-a) and set explicit build inputs", func(t *testing.T) {
		assertA1Dockerfiles(t, root)
	})
	t.Run("A3 Makefile separates verify-generated from test-race-only", func(t *testing.T) {
		assertA3MakefileTargets(t, root)
	})
	t.Run("A5 Git HTTP tests use native CGI fixture without Docker container image", func(t *testing.T) {
		assertA5NativeGitHTTP(t, root)
	})
	t.Run("A6 pure webhook unit suite is decoupled from real envtest admission integration", func(t *testing.T) {
		assertA6WebhookSplit(t, root)
	})
	t.Run("A4 A7 A8 A9 scripts and V1-V6 evidence ledger exist", func(t *testing.T) {
		assertCIAuditArtifacts(t, root)
	})
}

func assertA1Dockerfiles(t *testing.T, root string) {
	t.Helper()
	for _, name := range []string{"Dockerfile", "Dockerfile.e2e-core"} {
		body := readAuditFile(t, root, name)
		if strings.Contains(body, "go build -a") {
			t.Errorf("%s must not use forced full rebuild flag 'go build -a'", name)
		}
		if !strings.Contains(body, "CGO_ENABLED=0") {
			t.Errorf("%s must declare explicit CGO_ENABLED=0", name)
		}
		if !strings.Contains(body, "GOOS=") || !strings.Contains(body, "GOARCH=") {
			t.Errorf("%s must declare explicit GOOS and GOARCH", name)
		}
	}
	dockerfile := readAuditFile(t, root, "Dockerfile")
	if !strings.Contains(dockerfile, "--mount=type=cache,target=/root/.cache/go-build") {
		t.Error("Dockerfile must mount persistent Go compiler cache")
	}
	if !strings.Contains(dockerfile, "--mount=type=cache,target=/go/pkg/mod") {
		t.Error("Dockerfile must mount persistent Go module cache")
	}
}

func assertA3MakefileTargets(t *testing.T, root string) {
	t.Helper()
	body := readAuditFile(t, root, "Makefile")
	for _, target := range []string{"verify-generated:", "test-race-only:", "test-race-core:", "test-race-insights:", "test-race-envtest:"} {
		if !strings.Contains(body, target) {
			t.Errorf("Makefile missing required separated target %q", target)
		}
	}
}

func assertA5NativeGitHTTP(t *testing.T, root string) {
	t.Helper()
	body := readAuditFile(t, root, "internal", "source", "git_http_test.go")
	if strings.Contains(body, "castlemilk/git-http-backend") {
		t.Error("internal/source/git_http_test.go must not depend on mutable castlemilk/git-http-backend Docker image")
	}
	if !strings.Contains(body, "net/http/cgi") || !strings.Contains(body, "http.receivepack") {
		t.Error("internal/source/git_http_test.go must serve real smart-HTTP CGI with receivepack support")
	}
}

func assertA6WebhookSplit(t *testing.T, root string) {
	t.Helper()
	unitBody := readAuditFile(t, root, "internal", "webhook", "pipelines", "v1alpha1", "webhook_suite_test.go")
	if strings.Contains(unitBody, "envtest") {
		t.Error("internal/webhook/pipelines/v1alpha1/webhook_suite_test.go must not start envtest for pure unit tests")
	}
	admBody := readAuditFile(t, root, "internal", "webhook", "pipelines", "v1alpha1", "admissiontest", "admission_integration_test.go")
	for _, want := range []string{"envtest.Environment", "tls.Dialer", "SetupPipelineWebhookWithManager"} {
		if !strings.Contains(admBody, want) {
			t.Errorf("admission_integration_test.go missing real admission requirement %q", want)
		}
	}
}

func assertCIAuditArtifacts(t *testing.T, root string) {
	t.Helper()
	required := []string{
		"hack/publish-helm-chart.sh",
		"hack/test-publish-helm-chart.sh",
		"hack/verify-image-promotion.sh",
		"hack/test-verify-image-promotion.sh",
		"hack/ci-select-lanes.mjs",
		"hack/ci-select-lanes.test.mjs",
		"hack/ci-phase-receipt.sh",
		"hack/test-ci-phase-receipt.sh",
		"ui/e2e/insights-suites.test.mjs",
		"docs/ci/audit-v1-v6-evidence.md",
	}
	for _, rel := range required {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("expected CI audit artifact %s: %v", rel, err)
		}
	}
}
