package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

func TestExportCloudGuardianEvidence(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	input := filepath.Join(directory, "samples.ndjson")
	writeCollectSamples(t, input, fitProfileSamples(start))
	policy := writeProfilePolicy(t, directory)
	output := filepath.Join(directory, "cloudguardian.json")

	command := newExportCommand()
	command.SetOut(&bytes.Buffer{})
	command.SetArgs([]string{
		"--input", input,
		"--policy", policy,
		"--window", latestCompleteWindow,
		"--connector-account-key", "acct-vultr",
		"--cluster-id", "cluster-vultr",
		"--source-pool", "core",
		"--pool-id", "pool-vultr",
		"--plan-id", "vc2-4c-8gb",
		"--target-node-count", "2",
		"--provider-min-node-count", "1",
		"--provider-max-node-count", "100",
		"--output", output,
	})
	require.NoError(t, command.Execute())

	data, err := os.ReadFile(output) //nolint:gosec // Test path is contained in t.TempDir.
	require.NoError(t, err)
	require.LessOrEqual(t, len(data), 32<<20)
	require.NotContains(t, string(data), "core-a", "raw node identities must remain private")
	var envelope map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &envelope))
	require.Len(t, envelope, 20, "the versioned envelope must not gain undeclared fields")
	var got cloudGuardianEvidence
	require.NoError(t, json.Unmarshal(data, &got))
	require.Equal(t, "cloudguardian.vke-sizing/v1", got.Schema)
	require.Equal(t, "cluster-uid", got.ClusterUID)
	require.Equal(t, "acct-vultr", got.ConnectorAccountKey)
	require.Equal(t, "cluster-vultr", got.ClusterID)
	require.Equal(t, "pool-vultr", got.PoolID)
	require.Equal(t, "vc2-4c-8gb", got.ObservedPlanID)
	require.Equal(t, int64(3), got.ObservedNodeCount)
	require.Equal(t, int64(2), got.TargetNodeCount)
	require.Equal(t, int64(300), got.IntervalSeconds)
	require.Equal(t, 289, got.SampleCount)
	require.Equal(t, 289, got.ExpectedSampleCount)
	require.Equal(t, int64(1), got.ProviderMinNodeCount)
	require.Equal(t, int64(100), got.ProviderMaxNodeCount)
	require.Len(t, got.SampleTimestamps, 289)
	require.Len(t, got.SurvivorNodeKeys, 2)
	require.Len(t, got.Workloads, 1)
	require.Len(t, got.Workloads[0].CPUUsageMillicoresBySample, 289)
	require.Len(t, got.Workloads[0].MemoryUsageBytesBySample, 289)
	require.Len(t, got.Workloads[0].DesiredReplicasBySample, 289)
	require.Len(t, got.Workloads[0].ReadyReplicasBySample, 289)
	require.Len(t, got.Workloads[0].TemplateDigestBySample, 289)
	require.Equal(t, int64(100), *got.Workloads[0].RequestCPUMillicores)
	require.Equal(t, int64(128<<20), *got.Workloads[0].RequestMemoryBytes)
	require.Len(t, got.Nodes, 3)
	nodeKeys := make(map[string]struct{}, len(got.Nodes))
	for _, node := range got.Nodes {
		require.Regexp(t, `^sha256:[0-9a-f]{64}$`, node.NodeKey)
		require.Equal(t, "pool-vultr", node.PoolID)
		require.Equal(t, "core", node.Labels["cloudguardian.io/pool-role"])
		nodeKeys[node.NodeKey] = struct{}{}
	}
	for _, survivor := range got.SurvivorNodeKeys {
		_, exists := nodeKeys[survivor]
		require.True(t, exists)
	}
	require.Equal(t, int64(100), got.Nodes[0].RequestedCPUMillicores+got.Nodes[1].RequestedCPUMillicores+got.Nodes[2].RequestedCPUMillicores)
	require.Equal(t, int64(128<<20), got.Nodes[0].RequestedMemoryBytes+got.Nodes[1].RequestedMemoryBytes+got.Nodes[2].RequestedMemoryBytes)
	require.Zero(t, got.Nodes[0].DaemonSetCPUMillicores+got.Nodes[1].DaemonSetCPUMillicores+got.Nodes[2].DaemonSetCPUMillicores)
	require.Zero(t, got.Nodes[0].DaemonSetMemoryBytes+got.Nodes[1].DaemonSetMemoryBytes+got.Nodes[2].DaemonSetMemoryBytes)
}

func TestExportRejectsIncompleteAndUnsupportedEvidence(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name    string
		mutate  func([]vkeprofile.Sample) []vkeprofile.Sample
		message string
	}{
		{name: "incomplete", mutate: func(samples []vkeprofile.Sample) []vkeprofile.Sample { return samples[:288] }, message: "289"},
		{name: "unrepresentable scheduling", mutate: func(samples []vkeprofile.Sample) []vkeprofile.Sample {
			for index := range samples {
				samples[index].Controllers[0].Scheduling.RequiresDistinctHost = true
			}
			return samples
		}, message: "not representable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			input := filepath.Join(directory, "samples.ndjson")
			writeCollectSamples(t, input, test.mutate(fitProfileSamples(start)))
			output := filepath.Join(directory, "cloudguardian.json")
			command := newExportCommand()
			command.SetArgs(exportTestArgs(input, writeProfilePolicy(t, directory), output))
			err := command.Execute()
			require.ErrorContains(t, err, test.message)
			_, statErr := os.Stat(output)
			require.ErrorIs(t, statErr, os.ErrNotExist)
		})
	}
}

func exportTestArgs(input, policy, output string) []string {
	return []string{
		"--input", input, "--policy", policy, "--window", latestCompleteWindow,
		"--connector-account-key", "acct-vultr", "--cluster-id", "cluster-vultr",
		"--source-pool", "core", "--pool-id", "pool-vultr", "--plan-id", "vc2-4c-8gb",
		"--target-node-count", "2", "--provider-min-node-count", "1", "--provider-max-node-count", "100",
		"--output", output,
	}
}

func TestRootRegistersCloudGuardianExport(t *testing.T) {
	t.Parallel()
	root := newRootCommand(commandDeps{}, &bytes.Buffer{}, &bytes.Buffer{})
	command, _, err := root.Find([]string{"export"})
	require.NoError(t, err)
	require.Equal(t, "export", command.Name())
}
