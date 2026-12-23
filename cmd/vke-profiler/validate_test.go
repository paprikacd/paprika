package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

func TestValidateJSONIncludesIntegrityBoundsCountsAndCoverage(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	input := filepath.Join(directory, "samples.ndjson")
	writeCollectSamples(t, input, profileSamples(start, 289, start, start.Add(24*time.Hour)))
	policy := writeProfilePolicy(t, directory)
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command := newValidateCommand()
	command.SetOut(stdout)
	command.SetErr(stderr)
	command.SetArgs([]string{"--input", input, "--policy", policy, "--output", "json"})
	require.NoError(t, command.Execute())
	var status map[string]any
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &status))
	raw, err := os.ReadFile(input) //nolint:gosec // Test path is contained in t.TempDir.
	require.NoError(t, err)
	digest := sha256.Sum256(raw)
	require.Equal(t, hex.EncodeToString(digest[:]), status["sha256"])
	require.Equal(t, "cluster-uid", status["cluster_uid"])
	require.EqualValues(t, 300, status["interval_seconds"])
	require.Equal(t, start.Format(time.RFC3339), status["inclusive_start"])
	require.Equal(t, start.Add(24*time.Hour).Format(time.RFC3339), status["inclusive_end"])
	require.EqualValues(t, 289, status["sample_count"])
	require.EqualValues(t, 289, status["expected_count"])
	require.Equal(t, "none", status["duplicate_status"])
	require.Contains(t, status, "minimum_per_container_coverage")
	require.Equal(t, "complete", status["status"])
	require.Empty(t, stderr.String())
}

func TestValidateIncompleteRequiresActiveAllowIncomplete(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	start := time.Now().UTC().Truncate(5 * time.Minute)
	input := filepath.Join(directory, "active.ndjson")
	writeCollectSamples(t, input, profileSamples(start, 2, start, start.Add(24*time.Hour)))
	policy := writeProfilePolicy(t, directory)

	command := newValidateCommand()
	command.SetOut(&bytes.Buffer{})
	command.SetArgs([]string{"--input", input, "--policy", policy, "--output", "json"})
	require.ErrorContains(t, command.Execute(), "incomplete")

	stdout := &bytes.Buffer{}
	command = newValidateCommand()
	command.SetOut(stdout)
	command.SetArgs([]string{"--input", input, "--policy", policy, "--output", "json", "--allow-incomplete"})
	require.NoError(t, command.Execute())
	require.Contains(t, stdout.String(), `"status":"growing"`)

	oldStart := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	oldInput := filepath.Join(directory, "old.ndjson")
	writeCollectSamples(t, oldInput, profileSamples(oldStart, 2, oldStart, oldStart.Add(24*time.Hour)))
	command = newValidateCommand()
	command.SetOut(&bytes.Buffer{})
	command.SetArgs([]string{"--input", oldInput, "--policy", policy, "--output", "json", "--allow-incomplete"})
	require.ErrorContains(t, command.Execute(), "not actively growing")

	staleStart := time.Now().UTC().Add(-12 * time.Hour).Truncate(5 * time.Minute)
	staleInput := filepath.Join(directory, "stalled.ndjson")
	writeCollectSamples(t, staleInput, profileSamples(staleStart, 2, staleStart, staleStart.Add(24*time.Hour)))
	command = newValidateCommand()
	command.SetOut(&bytes.Buffer{})
	command.SetArgs([]string{"--input", staleInput, "--policy", policy, "--output", "json", "--allow-incomplete"})
	require.ErrorContains(t, command.Execute(), "not actively growing")
}

func TestValidateAllowIncompleteNeverWaivesStructuralFailures(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	start := time.Now().UTC().Truncate(5 * time.Minute)
	policy := writeProfilePolicy(t, directory)
	tests := []struct {
		name   string
		create func(string)
	}{
		{name: "permission", create: func(path string) {
			writeCollectSamples(t, path, profileSamples(start, 2, start, start.Add(24*time.Hour)))
			require.NoError(t, os.Chmod(path, 0o644)) //nolint:gosec // Deliberately tests rejection of broad permissions.
		}},
		{name: "schema", create: func(path string) {
			line := validSampleLine(t, profileSamples(start, 1, start, start.Add(24*time.Hour))[0])
			require.NoError(t, os.WriteFile(path, []byte(strings.Replace(line, `"schema_version":1`, `"schema_version":2`, 1)), 0o600))
		}},
		{name: "duplicate", create: func(path string) {
			samples := profileSamples(start, 2, start, start.Add(24*time.Hour))
			samples[1].ObservedAt = samples[0].ObservedAt
			writeCollectSamples(t, path, samples)
		}},
		{name: "header", create: func(path string) {
			samples := profileSamples(start, 2, start, start.Add(24*time.Hour))
			samples[1].Header.ClusterUID = "changed"
			writeCollectSamples(t, path, samples)
		}},
		{name: "integrity", create: func(path string) {
			require.NoError(t, os.WriteFile(path, []byte("{}\n"), 0o600))
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := filepath.Join(directory, test.name+".ndjson")
			test.create(input)
			command := newValidateCommand()
			command.SetOut(&bytes.Buffer{})
			command.SetArgs([]string{"--input", input, "--policy", policy, "--output", "json", "--allow-incomplete"})
			require.Error(t, command.Execute())
		})
	}
}

func profileSamples(observedStart time.Time, count int, collectionStart, collectionEnd time.Time) []vkeprofile.Sample {
	cpu, memory := int64(100), int64(128<<20)
	digest := "sha256:" + strings.Repeat("a", 64)
	samples := make([]vkeprofile.Sample, count)
	for index := range samples {
		observed := observedStart.Add(time.Duration(index) * 5 * time.Minute)
		samples[index] = vkeprofile.Sample{
			SchemaVersion: vkeprofile.SampleSchemaVersion,
			Header:        vkeprofile.SampleHeader{ClusterUID: "cluster-uid", IntervalSeconds: 300, NamespaceScope: []string{"*"}, CollectionStartedAt: collectionStart, CollectionEndsAt: collectionEnd},
			ObservedAt:    observed, CollectionGeneration: "sha256:" + strings.Repeat("0", 64),
			Controllers: []vkeprofile.ControllerObservation{{
				Workload:       vkeprofile.WorkloadRef{Namespace: "apps", ControllerKind: "Deployment", ControllerName: "api"},
				TemplateDigest: digest, Desired: 1, Ready: 0,
				Containers: []vkeprofile.DeclaredContainer{{Name: "api", Type: "regular", Requests: vkeprofile.Quantity{MilliCPU: &cpu, MemoryBytes: &memory}, Limits: vkeprofile.Quantity{MemoryBytes: &memory}}},
			}},
		}
	}
	return samples
}

func writeProfilePolicy(t *testing.T, directory string) string {
	t.Helper()
	path := filepath.Join(directory, "policy.yaml")
	document := strings.Replace(validInventoryPolicy(), "controller_name: stale", "controller_name: api", 1)
	require.NoError(t, os.WriteFile(path, []byte(document), 0o600))
	return path
}
