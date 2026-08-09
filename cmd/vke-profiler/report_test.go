package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

func TestReportLatestComplete24hUsesInclusive289Slots(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	input := filepath.Join(directory, "samples.ndjson")
	writeCollectSamples(t, input, profileSamples(start, 289, start, start.Add(24*time.Hour)))
	policy := writeProfilePolicy(t, directory)
	output := filepath.Join(directory, "report.md")
	command := newReportCommand()
	command.SetOut(&bytes.Buffer{})
	command.SetArgs([]string{"--input", input, "--policy", policy, "--window", "latest-complete-24h", "--output", output})
	require.NoError(t, command.Execute())
	content, err := os.ReadFile(output) //nolint:gosec // Test path is contained in t.TempDir.
	require.NoError(t, err)
	require.Contains(t, string(content), "289/289")
	require.Contains(t, string(content), start.Format(time.RFC3339))
	require.Contains(t, string(content), start.Add(24*time.Hour).Format(time.RFC3339))
	require.Contains(t, string(content), "Raw evidence SHA-256")
	require.Contains(t, string(content), "**Fit status:** blocked")
	require.Contains(t, string(content), `unproven\_omega\_topology`)
	require.NotContains(t, string(content), `phase\_a\_stop`)
}

func TestReportProjectsPassForProvenOmegaTopology(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	input := filepath.Join(directory, "fit-samples.ndjson")
	writeCollectSamples(t, input, fitProfileSamples(start))
	policy := writeProfilePolicy(t, directory)
	output := filepath.Join(directory, "fit-report.md")
	command := newReportCommand()
	command.SetOut(&bytes.Buffer{})
	command.SetArgs([]string{"--input", input, "--policy", policy, "--window", "latest-complete-24h", "--output", output})
	require.NoError(t, command.Execute())
	content, err := os.ReadFile(output) //nolint:gosec // Test path is contained in t.TempDir.
	require.NoError(t, err)
	require.Contains(t, string(content), "**Fit status:** pass")
	require.NotContains(t, string(content), `phase\_a\_stop`)
	require.Contains(t, string(content), `core\-a`)
	require.Contains(t, string(content), `search\-a`)
}

func TestOmegaFitOptionsInfersDeploymentSpecificPoolNames(t *testing.T) {
	t.Parallel()
	nodes := []vkeprofile.NodeObservation{
		{Name: "core-c", Pool: "omega-workers"},
		{Name: "search-a", Pool: "greenveil-search"},
		{Name: "core-a", Pool: "omega-workers"},
		{Name: "core-b", Pool: "omega-workers"},
	}
	options, ok := omegaFitOptions(nodes)
	require.True(t, ok)
	require.Equal(t, "omega-workers", options.CorePool)
	require.Equal(t, "greenveil-search", options.SearchPool)
	require.Equal(t, []string{"core-a", "core-b", "core-c"}, options.CandidateCoreNodes)
	require.Equal(t, 2, options.SurvivingCoreNodes)

	for _, changed := range [][]vkeprofile.NodeObservation{
		{{Name: "a", Pool: "left"}, {Name: "b", Pool: "left"}, {Name: "c", Pool: "right"}, {Name: "d", Pool: "right"}},
		{{Name: "a", Pool: ""}, {Name: "b", Pool: "core"}, {Name: "c", Pool: "core"}, {Name: "d", Pool: "search"}},
		{{Name: "a", Pool: "core"}, {Name: "a", Pool: "core"}, {Name: "c", Pool: "core"}, {Name: "d", Pool: "search"}},
	} {
		_, ok := omegaFitOptions(changed)
		require.False(t, ok)
	}
}

func TestReportRejectsUnsafePaths(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	input := filepath.Join(directory, "samples.ndjson")
	writeCollectSamples(t, input, profileSamples(start, 289, start, start.Add(24*time.Hour)))
	policy := writeProfilePolicy(t, directory)
	target := filepath.Join(directory, "target.md")
	require.NoError(t, os.WriteFile(target, []byte("preserve"), 0o600))
	symlink := filepath.Join(directory, "report.md")
	require.NoError(t, os.Symlink(target, symlink))
	for _, output := range []string{symlink, directory + "/nested/../escaped.md"} {
		command := newReportCommand()
		command.SetArgs([]string{"--input", input, "--policy", policy, "--window", "latest-complete-24h", "--output", output})
		require.Error(t, command.Execute())
	}
	content, err := os.ReadFile(target) //nolint:gosec // Test path is contained in t.TempDir.
	require.NoError(t, err)
	require.Equal(t, "preserve", string(content))

	inputSymlink := filepath.Join(directory, "input-link.ndjson")
	require.NoError(t, os.Symlink(input, inputSymlink))
	command := newReportCommand()
	command.SetArgs([]string{"--input", inputSymlink, "--policy", policy, "--window", "latest-complete-24h", "--output", filepath.Join(directory, "safe.md")})
	require.Error(t, command.Execute())
}

func TestReportNewestIncompleteCohortBlocksOlderCompleteCohort(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	older := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	newer := older.Add(48 * time.Hour)
	input := filepath.Join(directory, "cohorts.ndjson")
	samples := append(profileSamples(older, 289, older, older.Add(24*time.Hour)), profileSamples(newer, 2, newer, newer.Add(24*time.Hour))...)
	writeCollectSamples(t, input, samples)
	policy := writeProfilePolicy(t, directory)
	output := filepath.Join(directory, "report.md")
	command := newReportCommand()
	command.SetArgs([]string{"--input", input, "--policy", policy, "--window", "latest-complete-24h", "--output", output})
	err := command.Execute()
	require.ErrorContains(t, err, "newest cohort is incomplete")
	_, statErr := os.Stat(output)
	require.ErrorIs(t, statErr, os.ErrNotExist)
	require.NotContains(t, err.Error(), strings.Repeat("a", 64))
}

func fitProfileSamples(start time.Time) []vkeprofile.Sample {
	samples := profileSamples(start, 289, start, start.Add(24*time.Hour))
	cpuRequest, cpuLimit := int64(100), int64(500)
	memoryRequest, memoryLimit := int64(128<<20), int64(512<<20)
	usageCPU, usageMemory := int64(50), int64(64<<20)
	allocCPU, allocMemory := int64(4000), int64(8<<30)
	replica := "sha256:" + strings.Repeat("1", 64)
	for index := range samples {
		sample := &samples[index]
		sample.Controllers[0].Ready = 1
		sample.Controllers[0].Containers[0].Requests = vkeprofile.Quantity{MilliCPU: &cpuRequest, MemoryBytes: &memoryRequest}
		sample.Controllers[0].Containers[0].Limits = vkeprofile.Quantity{MilliCPU: &cpuLimit, MemoryBytes: &memoryLimit}
		sample.Containers = []vkeprofile.ContainerObservation{{
			Workload: sample.Controllers[0].Workload, ReplicaKey: replica, ContainerName: "api", ContainerType: "regular",
			TemplateDigest: sample.Controllers[0].TemplateDigest, Ready: true,
			Usage:    vkeprofile.Quantity{MilliCPU: &usageCPU, MemoryBytes: &usageMemory},
			Requests: vkeprofile.Quantity{MilliCPU: &cpuRequest, MemoryBytes: &memoryRequest}, Limits: vkeprofile.Quantity{MilliCPU: &cpuLimit, MemoryBytes: &memoryLimit},
			NodeName: "core-a", NodePool: "core",
		}}
		sample.PodSchedulerRequests = []vkeprofile.PodSchedulerRequest{{Namespace: "apps", ReplicaKey: replica, Workload: sample.Controllers[0].Workload, Effective: vkeprofile.Quantity{MilliCPU: &cpuRequest, MemoryBytes: &memoryRequest}}}
		sample.Nodes = []vkeprofile.NodeObservation{
			{Name: "core-c", Pool: "core", Allocatable: vkeprofile.Quantity{MilliCPU: &allocCPU, MemoryBytes: &allocMemory}, Ready: true},
			{Name: "search-a", Pool: "search", Allocatable: vkeprofile.Quantity{MilliCPU: &allocCPU, MemoryBytes: &allocMemory}, Ready: true},
			{Name: "core-a", Pool: "core", Allocatable: vkeprofile.Quantity{MilliCPU: &allocCPU, MemoryBytes: &allocMemory}, Ready: true},
			{Name: "core-b", Pool: "core", Allocatable: vkeprofile.Quantity{MilliCPU: &allocCPU, MemoryBytes: &allocMemory}, Ready: true},
		}
	}
	return samples
}
