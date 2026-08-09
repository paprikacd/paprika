package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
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
