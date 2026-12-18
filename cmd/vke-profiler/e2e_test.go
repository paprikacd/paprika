//go:build vke_profiler_e2e

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

const e2eFixtureSecret = "fixture-secret-never-print"

type e2eRequest struct {
	method       string
	path         string
	continuation string
}

type e2eServerState struct {
	mu            sync.Mutex
	requests      []e2eRequest
	metricsStarts int
	failMetricsAt int
	paginate      bool
}

func TestProfilerE2E(t *testing.T) {
	state := &e2eServerState{paginate: true}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		state.serve(t, writer, request)
	}))
	defer server.Close()

	repositoryRoot, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	directory := t.TempDir()
	binary := filepath.Join(directory, "vke-profiler")
	build := exec.CommandContext(t.Context(), "go", "build", "-tags=vke_profiler_e2e", "-o", binary, "./cmd/vke-profiler") //nolint:gosec // The test invokes the fixed Go tool with a temp-dir output.
	build.Dir = repositoryRoot
	buildOutput, err := build.CombinedOutput()
	require.NoError(t, err, "tagged build failed:\n%s", buildOutput)
	marker := filepath.Join(directory, "credential-helper-ran")
	helper := filepath.Join(directory, "credential-helper")
	require.NoError(t, os.WriteFile(helper, []byte("#!/bin/sh\nprintf ran > '"+marker+"'\n"), 0o700)) //nolint:gosec // Executable permission proves the rejected helper is never launched.
	for _, rejected := range []struct {
		name, auth string
	}{
		{name: "exec", auth: "    exec:\n      apiVersion: client.authentication.k8s.io/v1\n      command: " + helper + "\n      interactiveMode: Never\n      env:\n      - name: EXEC_FIXTURE_SECRET\n        value: exec-fixture-secret\n"},
		{name: "auth-provider", auth: "    auth-provider:\n      name: oidc\n      config:\n        id-token: provider-fixture-secret\n"},
	} {
		path := filepath.Join(directory, rejected.name+"-kubeconfig")
		document := "apiVersion: v1\nkind: Config\ncurrent-context: operator\nclusters:\n- name: cluster\n  cluster:\n    server: " + server.URL + "\ncontexts:\n- name: operator\n  context:\n    cluster: cluster\n    user: operator\nusers:\n- name: operator\n  user:\n" + rejected.auth
		require.NoError(t, os.WriteFile(path, []byte(document), 0o600))
		rejectedOutput := filepath.Join(directory, rejected.name+"-inventory.md")
		captured, rejectedErr := runProfiler(t.Context(), binary, "inventory", "--kubeconfig", path, "--context", "operator", "--output", rejectedOutput)
		require.Error(t, rejectedErr)
		require.NotContains(t, captured, "exec-fixture-secret")
		require.NotContains(t, captured, "provider-fixture-secret")
		require.NoFileExists(t, rejectedOutput)
		require.NoFileExists(t, marker)
	}

	kubeconfig := writeTestKubeconfig(t, directory, "operator", server.URL, e2eFixtureSecret)
	policy := writeProfilePolicy(t, directory)
	inventory := filepath.Join(directory, "inventory.md")
	evidence := filepath.Join(directory, "evidence.ndjson")
	report := filepath.Join(directory, "report.md")
	roundtripInventory := filepath.Join(directory, "roundtrip-inventory.md")
	allOutput := strings.Builder{}

	output, err := runProfiler(t.Context(), binary, "inventory", "--kubeconfig", kubeconfig, "--context", "operator", "--output", inventory, "--policy", policy)
	allOutput.WriteString(output)
	require.NoError(t, err, output)

	state.mu.Lock()
	state.paginate = false
	state.failMetricsAt = state.metricsStarts + 2
	state.mu.Unlock()
	output, err = runProfiler(t.Context(), binary, "collect", "--kubeconfig", kubeconfig, "--context", "operator", "--output", evidence, "--duration", "24h", "--interval", "5m")
	allOutput.WriteString(output)
	require.Error(t, err, "the injected whole-list interruption must stop the first collection")
	first, readErr := vkeprofile.ReadSamples(evidence)
	require.NoError(t, readErr)
	require.Len(t, first, 1)

	output, err = runProfiler(t.Context(), binary, "collect", "--kubeconfig", kubeconfig, "--context", "operator", "--output", evidence, "--duration", "24h", "--interval", "5m", "--resume")
	allOutput.WriteString(output)
	require.NoError(t, err, output)
	samples, readErr := vkeprofile.ReadSamples(evidence)
	require.NoError(t, readErr)
	require.Len(t, samples, 289)
	seen := make(map[string]struct{}, len(samples))
	for _, sample := range samples {
		key := sample.ObservedAt.Format(time.RFC3339Nano)
		_, duplicate := seen[key]
		require.False(t, duplicate)
		seen[key] = struct{}{}
	}

	output, err = runProfiler(t.Context(), binary, "validate", "--input", evidence, "--policy", policy, "--output", "json")
	allOutput.WriteString(output)
	require.NoError(t, err, output)
	var validation validationStatus
	require.NoError(t, json.Unmarshal([]byte(output), &validation))
	require.Equal(t, "complete", validation.Status)
	require.Equal(t, 289, validation.SampleCount)
	require.Equal(t, 289, validation.ExpectedCount)

	output, err = runProfiler(t.Context(), binary, "report", "--input", evidence, "--policy", policy, "--window", latestCompleteWindow, "--output", report)
	allOutput.WriteString(output)
	require.NoError(t, err, output)
	golden, err := os.ReadFile(report) //nolint:gosec // The test reads its own private output.
	require.NoError(t, err)
	require.Contains(t, string(golden), "289/289")
	require.Contains(t, string(golden), "**Fit status:** blocked")
	require.NotContains(t, string(golden), `phase\_a\_stop`)
	require.NotContains(t, string(golden), `unproven\_omega\_topology`)
	require.Contains(t, string(golden), `omega\-workers`)
	require.Contains(t, string(golden), `greenveil\-search`)
	secondReport := filepath.Join(directory, "report-second.md")
	output, err = runProfiler(t.Context(), binary, "report", "--input", evidence, "--policy", policy, "--window", latestCompleteWindow, "--output", secondReport)
	allOutput.WriteString(output)
	require.NoError(t, err, output)
	second, err := os.ReadFile(secondReport) //nolint:gosec // The test reads its own private output.
	require.NoError(t, err)
	require.Equal(t, golden, second, "report output must be deterministic")

	cloudGuardianInput := filepath.Join(directory, "cloudguardian-source.ndjson")
	writeCollectSamples(t, cloudGuardianInput, fitProfileSamples(time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)))
	cloudGuardianOutput := filepath.Join(directory, "cloudguardian-vke-sizing-v1.json")
	output, err = runProfiler(t.Context(), binary, "export",
		"--input", cloudGuardianInput, "--policy", policy, "--window", latestCompleteWindow,
		"--connector-account-key", "acct-vultr", "--cluster-id", "cluster-vultr",
		"--source-pool", "core", "--pool-id", "pool-vultr", "--plan-id", "vc2-4c-8gb",
		"--target-node-count", "2", "--provider-min-node-count", "1", "--provider-max-node-count", "100",
		"--output", cloudGuardianOutput,
	)
	allOutput.WriteString(output)
	require.NoError(t, err, output)
	cloudGuardianJSON, err := os.ReadFile(cloudGuardianOutput) //nolint:gosec // Test reads its own private output.
	require.NoError(t, err)
	var exported cloudGuardianEvidence
	require.NoError(t, json.Unmarshal(cloudGuardianJSON, &exported))
	require.Equal(t, cloudGuardianSchema, exported.Schema)
	require.Equal(t, int64(3), exported.ObservedNodeCount)
	require.Equal(t, int64(2), exported.TargetNodeCount)
	require.Len(t, exported.SurvivorNodeKeys, 2)
	require.Len(t, exported.Workloads, 1)
	require.Len(t, exported.Nodes, 3)
	require.NotContains(t, string(cloudGuardianJSON), "core-a")

	output, err = runProfiler(t.Context(), binary, "inventory", "--kubeconfig", kubeconfig, "--context", "operator", "--output", roundtripInventory, "--policy", policy, "--compare-matrix", report)
	allOutput.WriteString(output)
	require.NoError(t, err, output)
	for _, path := range []string{inventory, evidence, report, secondReport, cloudGuardianOutput, roundtripInventory} {
		info, statErr := os.Stat(path)
		require.NoError(t, statErr)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "%s must remain private", filepath.Base(path))
	}
	entries, err := os.ReadDir(directory)
	require.NoError(t, err)
	for _, entry := range entries {
		require.False(t, strings.HasPrefix(entry.Name(), ".vke-profiler-output-"), "transactional output temp leaked: %s", entry.Name())
		require.False(t, strings.HasPrefix(entry.Name(), ".vke-profiler-sample-"), "sample temp leaked: %s", entry.Name())
	}

	require.NotContains(t, allOutput.String(), e2eFixtureSecret)
	state.mu.Lock()
	defer state.mu.Unlock()
	require.NotEmpty(t, state.requests)
	paginatedPaths := make(map[string]bool)
	for _, request := range state.requests {
		require.Equal(t, http.MethodGet, request.method)
		require.NotContains(t, request.path, "/namespaces//")
		if request.continuation == "next" {
			paginatedPaths[request.path] = true
		}
	}
	for _, path := range []string{
		"/api/v1/pods",
		"/api/v1/nodes",
		"/apis/apps/v1/deployments",
		"/apis/apps/v1/statefulsets",
		"/apis/apps/v1/daemonsets",
		"/apis/apps/v1/replicasets",
		"/apis/batch/v1/jobs",
		"/apis/batch/v1/cronjobs",
		"/apis/metrics.k8s.io/v1beta1/pods",
	} {
		require.Truef(t, paginatedPaths[path], "expected a second page request for %s", path)
	}
}

func TestFixtureClockAdvancesActualTimeWhenTickerWakes(t *testing.T) {
	start := time.Date(2026, time.August, 1, 0, 0, 0, 0, time.UTC)
	clock := &fixtureClock{start: start}
	ticker := clock.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	<-ticker.C()
	require.Equal(t, start.Add(5*time.Minute), clock.Now())
	<-ticker.C()
	require.Equal(t, start.Add(10*time.Minute), clock.Now())
}

func runProfiler(ctx context.Context, binary string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, binary, args...) //nolint:gosec // Binary is built by this test into its private temporary directory.
	output, err := command.CombinedOutput()
	return string(output), err
}

func (state *e2eServerState) serve(t *testing.T, writer http.ResponseWriter, request *http.Request) {
	t.Helper()
	continuation := request.URL.Query().Get("continue")
	state.mu.Lock()
	state.requests = append(state.requests, e2eRequest{method: request.Method, path: request.URL.Path, continuation: continuation})
	paginate := state.paginate
	if request.URL.Path == "/apis/metrics.k8s.io/v1beta1/pods" && continuation == "" {
		state.metricsStarts++
		if state.failMetricsAt != 0 && state.metricsStarts == state.failMetricsAt {
			state.failMetricsAt = 0
			state.mu.Unlock()
			http.Error(writer, "fixture collection interruption", http.StatusServiceUnavailable)
			return
		}
	}
	state.mu.Unlock()
	if request.Method != http.MethodGet {
		http.Error(writer, "read-only fixture", http.StatusMethodNotAllowed)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	if request.URL.Path == "/api/v1/namespaces/kube-system" {
		require.NoError(t, json.NewEncoder(writer).Encode(map[string]any{
			"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "kube-system", "uid": "e2e-cluster-uid", "resourceVersion": "rv"},
		}))
		return
	}
	apiVersion, kind := inventoryListType(request.URL.Path)
	metadata := map[string]any{"resourceVersion": "rv"}
	items := []any{}
	if continuation == "" && paginate {
		metadata["continue"] = "next"
	} else if continuation == "next" || !paginate {
		switch request.URL.Path {
		case "/apis/apps/v1/deployments":
			items = append(items, map[string]any{
				"apiVersion": "apps/v1", "kind": "Deployment",
				"metadata": map[string]any{"namespace": "apps", "name": "api", "uid": "deployment-uid", "resourceVersion": "rv"},
				"spec": map[string]any{"replicas": 1, "selector": map[string]any{"matchLabels": map[string]any{"app": "api"}}, "template": map[string]any{
					"metadata": map[string]any{"labels": map[string]any{"app": "api"}}, "spec": map[string]any{"containers": []any{map[string]any{"name": "api", "image": "example.invalid/api"}}},
				}},
			})
		case "/api/v1/nodes":
			for _, node := range []struct{ name, pool string }{{"core-c", "omega-workers"}, {"search-a", "greenveil-search"}, {"core-a", "omega-workers"}, {"core-b", "omega-workers"}} {
				items = append(items, map[string]any{
					"apiVersion": "v1", "kind": "Node", "metadata": map[string]any{"name": node.name, "resourceVersion": "rv", "labels": map[string]any{"vke.vultr.com/node-pool": node.pool}},
					"status": map[string]any{"allocatable": map[string]any{"cpu": "4", "memory": "8Gi"}, "conditions": []any{map[string]any{"type": "Ready", "status": "True"}}},
				})
			}
		}
	} else if continuation != "next" && paginate {
		http.Error(writer, fmt.Sprintf("unexpected continuation %q", continuation), http.StatusBadRequest)
		return
	}
	require.NoError(t, json.NewEncoder(writer).Encode(map[string]any{
		"apiVersion": apiVersion, "kind": kind, "metadata": metadata, "items": items,
	}))
}
