package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

func TestInventoryUsesKubeSystemUIDAndRendersPrivateEvidence(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "operator", "https://context-name-must-not-be-uid.invalid", "inventory-token")
	output := filepath.Join(directory, "inventory.md")
	deps := commandDeps{Clock: &staticClock{now: time.Now().UTC()}, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) {
		return emptyCollector("stable-kube-system-uid"), nil
	}}
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command := newRootCommand(deps, stdout, stderr)
	command.SetArgs([]string{"inventory", "--kubeconfig", kubeconfig, "--context", "operator", "--output", output})
	require.NoError(t, command.Execute())
	stat, err := os.Stat(output)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), stat.Mode().Perm())
	content, err := os.ReadFile(output) //nolint:gosec // Test path is contained in t.TempDir.
	require.NoError(t, err)
	require.Contains(t, string(content), "VKE workload inventory")
	require.Contains(t, stdout.String(), "stable-kube-system-uid")
	allOutput := stdout.String() + stderr.String()
	for _, secret := range []string{"inventory-token", "context-name-must-not-be-uid", "Secret", "pod-uid", "{\"raw\""} {
		require.NotContains(t, allOutput, secret)
	}
}

func TestInventoryPolicyAndMatrixExactDiffs(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "operator", "https://fixture.invalid", "diff-token")
	policy := filepath.Join(directory, "policy.yaml")
	require.NoError(t, os.WriteFile(policy, []byte(validInventoryPolicy()), 0o600))
	matrix := filepath.Join(directory, "matrix.md")
	require.NoError(t, os.WriteFile(matrix, []byte("| namespace | controller_kind | controller_name | container_name | container_type |\n|---|---|---|---|---|\n| apps | Deployment | stale | api | regular |\n"), 0o600))
	deps := commandDeps{Clock: &staticClock{now: time.Now().UTC()}, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) {
		collector := emptyCollector("cluster-uid")
		collector.Reader = inventoryReader()
		return collector, nil
	}}

	for _, test := range []struct {
		flag string
		path string
		want []string
	}{
		{flag: "--policy", path: policy, want: []string{"missing live key", "stale"}},
		{flag: "--compare-matrix", path: matrix, want: []string{"missing live key", "stale"}},
	} {
		stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
		command := newRootCommand(deps, stdout, stderr)
		command.SetArgs([]string{"inventory", "--kubeconfig", kubeconfig, "--context", "operator", "--output", filepath.Join(directory, strings.TrimPrefix(test.flag, "--")+".md"), test.flag, test.path})
		err := command.Execute()
		require.Error(t, err)
		for _, wanted := range test.want {
			require.Contains(t, strings.ToLower(err.Error()), wanted)
		}
		require.NotContains(t, stdout.String()+stderr.String()+err.Error(), "diff-token")
	}
}

func TestInventoryMatrixRoundTripsRenderedTwentyColumnReport(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	samples := fitProfileSamples(start)
	analysis, err := vkeprofile.Analyze(samples, vkeprofile.AnalysisOptions{Start: start, End: start.Add(24 * time.Hour), Interval: 5 * time.Minute})
	require.NoError(t, err)
	policy, err := vkeprofile.LoadPolicy(strings.NewReader(strings.Replace(validInventoryPolicy(), "controller_name: stale", "controller_name: api", 1)))
	require.NoError(t, err)
	policy.Entries[0].RiskRationale = "hostile | <script> line\\path"
	provenance := vkeprofile.Provenance{
		ClusterUID: "cluster-uid", Interval: 5 * time.Minute, Start: start, End: start.Add(24 * time.Hour), SampleCount: 289, ExpectedSamples: 289,
		MinimumCPUCoverage: 289, MinimumMemoryCoverage: 289, RawEvidenceSHA256: strings.Repeat("a", 64), PolicySHA256: strings.Repeat("b", 64),
	}
	var rendered bytes.Buffer
	require.NoError(t, vkeprofile.RenderMarkdown(&rendered, analysis, policy, vkeprofile.FitResult{Status: "blocked", BlockedReasons: []string{"unproven_omega_topology"}}, provenance))
	matrix := filepath.Join(directory, "rendered.md")
	require.NoError(t, os.WriteFile(matrix, rendered.Bytes(), 0o600))
	keys, err := loadMatrixKeys(matrix)
	require.NoError(t, err)
	require.Equal(t, []vkeprofile.PolicyKey{{Namespace: "apps", ControllerKind: "Deployment", ControllerName: "api", ContainerName: "api", ContainerType: "regular"}}, keys)

	rendered.Reset()
	provenance.MinimumCPUCoverage = 0
	provenance.MinimumMemoryCoverage = 0
	require.NoError(t, vkeprofile.RenderMarkdown(&rendered, vkeprofile.Analysis{}, vkeprofile.Policy{}, vkeprofile.FitResult{Status: "blocked", BlockedReasons: []string{"unproven_omega_topology"}}, provenance))
	emptyMatrix := filepath.Join(directory, "empty.md")
	require.NoError(t, os.WriteFile(emptyMatrix, rendered.Bytes(), 0o600))
	keys, err = loadMatrixKeys(emptyMatrix)
	require.NoError(t, err)
	require.Empty(t, keys)

	malformed := filepath.Join(directory, "malformed.md")
	document := "## Workload sizing matrix\n\n| namespace | controller | container/type | replicas | owner repo/path | resource class | placement class | risk/rationale | current request/limit | P95 CPU | P99 memory | peak memory | coverage/window | template/cohort | restarts/OOM | proposed request/limit | action | short-lived/fit concurrency | confidence | blocked reasons |\n|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|\n| apps | Deployment/api/extra | api/regular | 1/1 | x | x | x | x | x | x | x | x | x | x | x | x | x | x | x | x |\n"
	require.NoError(t, os.WriteFile(malformed, []byte(document), 0o600))
	_, err = loadMatrixKeys(malformed)
	require.ErrorContains(t, err, "controller")

	duplicate := filepath.Join(directory, "duplicate.md")
	row := "| apps | Deployment/api | api/regular | 1/1 | x | x | x | x | x | x | x | x | x | x | x | x | x | x | x | x |\n"
	document = strings.Replace(document, "| apps | Deployment/api/extra | api/regular | 1/1 | x | x | x | x | x | x | x | x | x | x | x | x | x | x | x | x |\n", row+row, 1)
	require.NoError(t, os.WriteFile(duplicate, []byte(document), 0o600))
	_, err = loadMatrixKeys(duplicate)
	require.ErrorContains(t, err, "duplicate")
}

func TestInventoryUsesClusterWideListURLsAndObjects(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	paths := make([]string, 0)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		paths = append(paths, request.URL.Path)
		mu.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/namespaces/kube-system" {
			require.NoError(t, json.NewEncoder(writer).Encode(map[string]any{
				"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "kube-system", "uid": "all-cluster-uid", "resourceVersion": "rv"},
			}))
			return
		}
		apiVersion, kind := inventoryListType(request.URL.Path)
		items := []any{}
		if request.URL.Path == "/apis/apps/v1/deployments" {
			for _, namespace := range []string{"apps", "system"} {
				items = append(items, map[string]any{
					"apiVersion": "apps/v1", "kind": "Deployment",
					"metadata": map[string]any{"namespace": namespace, "name": "api", "uid": namespace + "-uid", "resourceVersion": "rv"},
					"spec": map[string]any{"replicas": 1, "selector": map[string]any{"matchLabels": map[string]any{"app": "api"}}, "template": map[string]any{
						"metadata": map[string]any{"labels": map[string]any{"app": "api"}}, "spec": map[string]any{"containers": []any{map[string]any{"name": "api", "image": "example.invalid/api"}}},
					}},
				})
			}
		}
		require.NoError(t, json.NewEncoder(writer).Encode(map[string]any{
			"apiVersion": apiVersion, "kind": kind, "metadata": map[string]any{"resourceVersion": "rv"}, "items": items,
		}))
	}))
	defer server.Close()

	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "operator", server.URL, "all-namespace-secret")
	output := filepath.Join(directory, "inventory.md")
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command := newRootCommand(defaultDeps(), stdout, stderr)
	command.SetArgs([]string{"inventory", "--kubeconfig", kubeconfig, "--context", "operator", "--output", output})
	require.NoError(t, command.Execute())
	content, err := os.ReadFile(output) //nolint:gosec // Test path is contained in t.TempDir.
	require.NoError(t, err)
	require.Contains(t, string(content), "apps")
	require.Contains(t, string(content), "system")
	mu.Lock()
	defer mu.Unlock()
	require.Contains(t, paths, "/api/v1/pods")
	require.Contains(t, paths, "/apis/apps/v1/deployments")
	require.Contains(t, paths, "/apis/metrics.k8s.io/v1beta1/pods")
	for _, path := range paths {
		require.NotContains(t, path, "/namespaces/default/")
	}
	require.NotContains(t, stdout.String()+stderr.String(), "all-namespace-secret")
}

func inventoryListType(path string) (string, string) {
	switch {
	case path == "/api/v1/pods":
		return "v1", "PodList"
	case path == "/api/v1/nodes":
		return "v1", "NodeList"
	case strings.Contains(path, "/apps/v1/"):
		kind := map[string]string{"deployments": "DeploymentList", "statefulsets": "StatefulSetList", "daemonsets": "DaemonSetList", "replicasets": "ReplicaSetList"}[filepath.Base(path)]
		return "apps/v1", kind
	case strings.Contains(path, "/batch/v1/"):
		kind := map[string]string{"jobs": "JobList", "cronjobs": "CronJobList"}[filepath.Base(path)]
		return "batch/v1", kind
	case strings.Contains(path, "/metrics.k8s.io/"):
		return "metrics.k8s.io/v1beta1", "PodMetricsList"
	default:
		return "v1", "List"
	}
}

func inventoryReader() *emptyReader {
	replicas := int32(1)
	return &emptyReader{clusterUID: "cluster-uid", deployments: []appsv1.Deployment{{
		ObjectMeta: metav1.ObjectMeta{Name: "live", Namespace: "apps", UID: "deployment-live", ResourceVersion: "1"},
		Spec:       appsv1.DeploymentSpec{Replicas: &replicas, Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "api"}}}}},
	}}}
}

func validInventoryPolicy() string {
	return "entries:\n" +
		"  - key:\n" +
		"      namespace: apps\n" +
		"      controller_kind: Deployment\n" +
		"      controller_name: stale\n" +
		"      container_name: api\n" +
		"      container_type: regular\n" +
		"    resource_class: stateless\n" +
		"    placement_class: core_only\n" +
		"    cpu_limit_policy: bounded\n" +
		"    memory_limit_policy: default_150\n" +
		"    risk: low\n" +
		"    risk_rationale: reviewed\n" +
		"    short_lived: false\n" +
		"    owner_kind: source\n" +
		"    owner_repository: github.com/example/repo\n" +
		"    owner_path: deploy/app.yaml\n"
}
