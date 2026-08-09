package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	clocktesting "k8s.io/utils/clock/testing"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

func TestRootHelpRequiredFlagsAndReadOnlySurface(t *testing.T) {
	t.Parallel()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command := newRootCommand(commandDeps{}, stdout, stderr)
	command.SetArgs([]string{"--help"})
	require.NoError(t, command.Execute())
	help := strings.ToLower(stdout.String() + stderr.String())
	for _, name := range []string{"inventory", "collect", "validate", "report"} {
		require.Contains(t, help, name)
	}
	for _, forbidden := range []string{"mutate", "apply", "patch", "drain", "terraform", "vultr", "delete", "cleanup"} {
		require.NotContains(t, help, forbidden)
	}

	for _, test := range []struct {
		args    []string
		missing string
	}{
		{args: []string{"inventory"}, missing: "kubeconfig"},
		{args: []string{"collect"}, missing: "kubeconfig"},
		{args: []string{"validate"}, missing: "input"},
		{args: []string{"report"}, missing: "input"},
	} {
		stdout.Reset()
		stderr.Reset()
		command = newRootCommand(commandDeps{}, stdout, stderr)
		command.SetArgs(test.args)
		err := command.Execute()
		require.Error(t, err)
		require.Contains(t, strings.ToLower(err.Error()), test.missing)
	}
}

func TestRootLoadsExactContextWithoutLeakingCredentials(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "wanted", "https://fixture.invalid", "root-fixture-token")
	output := filepath.Join(directory, "inventory.md")
	var got *rest.Config
	deps := commandDeps{
		Clock: &staticClock{now: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)},
		NewCollector: func(config *rest.Config) (*vkeprofile.Collector, error) {
			got = rest.CopyConfig(config)
			return emptyCollector("cluster-uid"), nil
		},
	}
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command := newRootCommand(deps, stdout, stderr)
	command.SetArgs([]string{"inventory", "--kubeconfig", kubeconfig, "--context", "wanted", "--output", output})
	require.NoError(t, command.Execute())
	require.NotNil(t, got)
	require.Equal(t, "https://fixture.invalid", got.Host)
	require.Equal(t, "root-fixture-token", got.BearerToken)
	require.NotContains(t, stdout.String()+stderr.String(), "root-fixture-token")
	require.NotContains(t, stdout.String()+stderr.String(), "clusters:")

	stdout.Reset()
	stderr.Reset()
	command = newRootCommand(deps, stdout, stderr)
	command.SetArgs([]string{"inventory", "--kubeconfig", kubeconfig, "--context", "wrong", "--output", output})
	err := command.Execute()
	require.ErrorContains(t, err, "context")
	require.NotContains(t, stdout.String()+stderr.String()+err.Error(), "root-fixture-token")
}

func TestRootKubeconfigSnapshotSurvivesPathReplacement(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "wanted", "https://original.invalid", "original-token")
	replacement := strings.ReplaceAll(
		"apiVersion: v1\nkind: Config\ncurrent-context: wanted\nclusters:\n- name: cluster\n  cluster:\n    server: https://replacement.invalid\ncontexts:\n- name: wanted\n  context:\n    cluster: cluster\n    user: operator\nusers:\n- name: operator\n  user:\n    token: replacement-token\n",
		"replacement-token", "replacement-secret-never-disclose",
	)
	config, err := loadRESTConfigWithSnapshotHook(kubeconfig, "wanted", func() {
		require.NoError(t, os.Rename(kubeconfig, kubeconfig+".original"))
		require.NoError(t, os.WriteFile(kubeconfig, []byte(replacement), 0o600))
	})
	require.NoError(t, err)
	require.Equal(t, "https://original.invalid", config.Host)
	require.Equal(t, "original-token", config.BearerToken)
	require.NotContains(t, errString(err), "original-token")
	require.NotContains(t, errString(err), "replacement-secret-never-disclose")
}

func TestRootKubeconfigSnapshotResolvesRelativeCredentialFiles(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	for _, name := range []string{"ca.pem", "client.pem", "client-key.pem", "token.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(directory, name), []byte("fixture"), 0o600))
	}
	kubeconfig := filepath.Join(directory, "kubeconfig")
	document := "apiVersion: v1\nkind: Config\ncurrent-context: wanted\nclusters:\n- name: cluster\n  cluster:\n    server: https://fixture.invalid\n    certificate-authority: ca.pem\ncontexts:\n- name: wanted\n  context:\n    cluster: cluster\n    user: operator\nusers:\n- name: operator\n  user:\n    client-certificate: client.pem\n    client-key: client-key.pem\n    tokenFile: token.txt\n"
	require.NoError(t, os.WriteFile(kubeconfig, []byte(document), 0o600))
	config, err := loadRESTConfig(kubeconfig, "wanted")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(directory, "ca.pem"), config.CAFile)
	require.Equal(t, filepath.Join(directory, "client.pem"), config.CertFile)
	require.Equal(t, filepath.Join(directory, "client-key.pem"), config.KeyFile)
	require.Equal(t, filepath.Join(directory, "token.txt"), config.BearerTokenFile)
}

func TestRootRejectsNonPrivateOrOversizedKubeconfig(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	for _, test := range []struct {
		name string
		data []byte
		mode os.FileMode
	}{
		{name: "non-private", data: []byte("apiVersion: v1\nkind: Config\n"), mode: 0o644},
		{name: "oversized", data: []byte(strings.Repeat("x", int(maxAuxiliaryInputBytes)+1)), mode: 0o600},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(directory, test.name)
			require.NoError(t, os.WriteFile(path, test.data, test.mode))
			_, err := loadRESTConfig(path, "wanted")
			require.Error(t, err)
			require.NotContains(t, err.Error(), string(test.data))
		})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestRootRejectsUnsafeOutputPaths(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "wanted", "https://fixture.invalid", "unsafe-token")
	target := filepath.Join(directory, "target.md")
	require.NoError(t, os.WriteFile(target, []byte("do not overwrite"), 0o600))
	symlink := filepath.Join(directory, "output.md")
	require.NoError(t, os.Symlink(target, symlink))
	deps := commandDeps{Clock: &staticClock{now: time.Now().UTC()}, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) {
		return emptyCollector("cluster-uid"), nil
	}}
	for _, output := range []string{symlink, directory + string(filepath.Separator) + "nested" + string(filepath.Separator) + ".." + string(filepath.Separator) + "escaped.md"} {
		command := newRootCommand(deps, &bytes.Buffer{}, &bytes.Buffer{})
		command.SetArgs([]string{"inventory", "--kubeconfig", kubeconfig, "--context", "wanted", "--output", output})
		require.Error(t, command.Execute())
	}
	content, err := os.ReadFile(target) //nolint:gosec // Test path is contained in t.TempDir.
	require.NoError(t, err)
	require.Equal(t, "do not overwrite", string(content))
}

func TestRootRejectsSymlinkAncestorsAndPinsOpenedParents(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	realParent := filepath.Join(directory, "real")
	require.NoError(t, os.Mkdir(realParent, 0o700))
	input := filepath.Join(realParent, "policy.yaml")
	require.NoError(t, os.WriteFile(input, []byte("original"), 0o600))
	linkedParent := filepath.Join(directory, "linked")
	require.NoError(t, os.Symlink(realParent, linkedParent))
	_, err := openBoundedInput(filepath.Join(linkedParent, "policy.yaml"), maxAuxiliaryInputBytes)
	require.Error(t, err)
	_, err = createPrivateOutput(filepath.Join(linkedParent, "report.md"))
	require.Error(t, err)

	swapParent := filepath.Join(directory, "swap")
	require.NoError(t, os.Mkdir(swapParent, 0o700))
	swapInput := filepath.Join(swapParent, "input")
	require.NoError(t, os.WriteFile(swapInput, []byte("trusted"), 0o600))
	originalParent := swapParent + "-original"
	file, err := openBoundedInputWithHook(swapInput, maxAuxiliaryInputBytes, func() {
		require.NoError(t, os.Rename(swapParent, originalParent))
		require.NoError(t, os.Mkdir(swapParent, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(swapParent, "input"), []byte("attacker"), 0o600))
	})
	require.NoError(t, err)
	data, err := io.ReadAll(file)
	require.NoError(t, err)
	require.NoError(t, file.Close())
	require.Equal(t, "trusted", string(data))

	outputParent := filepath.Join(directory, "output-swap")
	require.NoError(t, os.Mkdir(outputParent, 0o700))
	originalOutputParent := outputParent + "-original"
	output, err := createPrivateOutputWithHook(filepath.Join(outputParent, "report.md"), func() {
		require.NoError(t, os.Rename(outputParent, originalOutputParent))
		require.NoError(t, os.Mkdir(outputParent, 0o700))
	})
	require.NoError(t, err)
	require.NoError(t, output.Close())
	_, err = os.Stat(filepath.Join(originalOutputParent, "report.md"))
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(outputParent, "report.md"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestRootSanitizesEveryExternalReadErrorForInventoryAndCollect(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "wanted", "https://fixture.invalid", "kubeconfig-secret")
	externalMessages := []string{
		"Secret value super-secret-value",
		`  { "kind": "Status", "message": "raw status body" }  `,
		`["raw","json","array"]`,
		`Kubernetes Status Forbidden: response body credential-value`,
		`https://operator:password@example.invalid/api?token=query-secret`,
		"ordinary arbitrary sentinel details",
	}
	for messageIndex, message := range externalMessages {
		for _, subcommand := range []string{"inventory", "collect"} {
			t.Run(fmt.Sprintf("%s-%d", subcommand, messageIndex), func(t *testing.T) {
				reader := &emptyReader{clusterUID: "cluster-uid", metricsFailOn: 1, metricsErr: errors.New(message)}
				deps := commandDeps{Clock: &staticClock{now: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)}, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) {
					return &vkeprofile.Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC))}, nil
				}}
				stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
				command := newRootCommand(deps, stdout, stderr)
				output := filepath.Join(directory, fmt.Sprintf("%s-%d.out", subcommand, messageIndex))
				args := []string{subcommand, "--kubeconfig", kubeconfig, "--context", "wanted", "--output", output}
				if subcommand == "collect" {
					args = append(args, "--duration", "24h")
				}
				command.SetArgs(args)
				err := command.Execute()
				require.Error(t, err)
				captured := stdout.String() + stderr.String() + err.Error()
				require.Contains(t, captured, "vke_api_read_failed")
				require.NotContains(t, captured, message)
				for _, secret := range []string{"super-secret-value", "raw status body", `"raw"`, "credential-value", "password", "query-secret", "ordinary arbitrary sentinel details", "kubeconfig-secret"} {
					require.NotContains(t, captured, secret)
				}
			})
		}
	}

	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command := newRootCommand(commandDeps{NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) {
		return nil, errors.New("factory-secret-value")
	}}, stdout, stderr)
	command.SetArgs([]string{"inventory", "--kubeconfig", kubeconfig, "--context", "wanted", "--output", filepath.Join(directory, "factory.md")})
	err := command.Execute()
	require.Error(t, err)
	captured := stdout.String() + stderr.String() + err.Error()
	require.Contains(t, captured, "vke_api_read_failed")
	require.NotContains(t, captured, "factory-secret-value")
}

type staticClock struct{ now time.Time }

func (clock *staticClock) Now() time.Time { return clock.now }

func (clock *staticClock) NewTicker(time.Duration) Ticker {
	return &closedTicker{channel: make(chan time.Time)}
}

type closedTicker struct{ channel chan time.Time }

func (ticker *closedTicker) C() <-chan time.Time { return ticker.channel }
func (ticker *closedTicker) Stop()               {}

type emptyReader struct {
	clusterUID          types.UID
	deployments         []appsv1.Deployment
	metricsCalls        int
	metricsFailOn       int
	metricsErr          error
	cancel              context.CancelFunc
	cancelOnMetricsCall int
}

func (reader *emptyReader) GetNamespace(context.Context, string) (*corev1.Namespace, error) {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kube-system", UID: reader.clusterUID, ResourceVersion: "1"}}, nil
}
func (*emptyReader) ListPods(context.Context, string, metav1.ListOptions) (*corev1.PodList, error) {
	return &corev1.PodList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}
func (*emptyReader) ListNodes(context.Context, metav1.ListOptions) (*corev1.NodeList, error) {
	return &corev1.NodeList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}
func (reader *emptyReader) ListDeployments(context.Context, string, metav1.ListOptions) (*appsv1.DeploymentList, error) {
	return &appsv1.DeploymentList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}, Items: reader.deployments}, nil
}
func (*emptyReader) ListStatefulSets(context.Context, string, metav1.ListOptions) (*appsv1.StatefulSetList, error) {
	return &appsv1.StatefulSetList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}
func (*emptyReader) ListDaemonSets(context.Context, string, metav1.ListOptions) (*appsv1.DaemonSetList, error) {
	return &appsv1.DaemonSetList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}
func (*emptyReader) ListReplicaSets(context.Context, string, metav1.ListOptions) (*appsv1.ReplicaSetList, error) {
	return &appsv1.ReplicaSetList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}
func (*emptyReader) ListJobs(context.Context, string, metav1.ListOptions) (*batchv1.JobList, error) {
	return &batchv1.JobList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}
func (*emptyReader) ListCronJobs(context.Context, string, metav1.ListOptions) (*batchv1.CronJobList, error) {
	return &batchv1.CronJobList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}

func (reader *emptyReader) ListPodMetrics(context.Context, string, metav1.ListOptions) (*metricsv1beta1.PodMetricsList, error) {
	reader.metricsCalls++
	if reader.metricsFailOn == reader.metricsCalls && reader.metricsErr != nil {
		return nil, reader.metricsErr
	}
	if reader.cancel != nil && (reader.cancelOnMetricsCall == 0 || reader.metricsCalls == reader.cancelOnMetricsCall) {
		reader.cancel()
		reader.cancel = nil
	}
	return &metricsv1beta1.PodMetricsList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}

func emptyCollector(uid string) *vkeprofile.Collector {
	when := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	return &vkeprofile.Collector{Reader: &emptyReader{clusterUID: types.UID(uid)}, Clock: clocktesting.NewFakeClock(when)}
}

func writeTestKubeconfig(t *testing.T, directory, contextName, server, token string) string {
	t.Helper()
	path := filepath.Join(directory, "kubeconfig")
	document := "apiVersion: v1\nkind: Config\ncurrent-context: " + contextName + "\nclusters:\n- name: cluster\n  cluster:\n    server: " + server + "\ncontexts:\n- name: " + contextName + "\n  context:\n    cluster: cluster\n    user: operator\nusers:\n- name: operator\n  user:\n    token: " + token + "\n"
	require.NoError(t, os.WriteFile(path, []byte(document), 0o600))
	return path
}
