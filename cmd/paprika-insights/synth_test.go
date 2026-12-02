package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// requireSynthNode points PAPRIKA_NODE at a Node 22.18 or later: the one named by PAPRIKA_NODE, then the one on PATH,
// then the version the repository's .nvmrc names under ~/.nvm. It skips the test when none is found.
func requireSynthNode(t *testing.T) {
	t.Helper()
	candidates := []string{os.Getenv(synthNodeEnv)}
	if path, err := exec.LookPath("node"); err == nil {
		candidates = append(candidates, path)
	}
	if version := nvmrcVersion(); version != "" {
		if home, err := os.UserHomeDir(); err == nil {
			candidates = append(candidates, filepath.Join(home, ".nvm", "versions", "node", "v"+version, "bin", "node"))
		}
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if path, err := checkSynthNode(context.Background(), candidate); err == nil {
			t.Setenv(synthNodeEnv, path)
			return
		}
	}
	t.Skip("no Node 22.18 or later found: set PAPRIKA_NODE to one to run the synth tests")
}

// nvmrcVersion reads the Node version the repository pins in .nvmrc, or returns "" when it cannot.
func nvmrcVersion() string {
	data, err := os.ReadFile("../../.nvmrc")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// synthRun runs synth with the given arguments and returns its exit code and output.
func synthRun(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runSynth(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// captureSynthStderr routes the source's standard error into a buffer for the test.
func captureSynthStderr(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := synthStderr
	synthStderr = &buf
	t.Cleanup(func() { synthStderr = previous })
	return &buf
}

func TestSynthDashboard(t *testing.T) {
	requireSynthNode(t)
	code, stdout, stderr := synthRun(t, "testdata/synth/dashboard.ts")
	if code != exitClean {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	var document struct {
		SchemaVersion int    `json:"schemaVersion"`
		ID            string `json:"id"`
		Widgets       []struct {
			ID     string `json:"id"`
			Layout struct {
				W int `json:"w"`
			} `json:"layout"`
		} `json:"widgets"`
	}
	if err := json.Unmarshal([]byte(stdout), &document); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if document.SchemaVersion != 1 || document.ID != "synth-stat" || len(document.Widgets) != 1 || document.Widgets[0].Layout.W != 6 {
		t.Fatalf("document = %s", stdout)
	}
}

func TestSynthFlagsStandAfterThePath(t *testing.T) {
	requireSynthNode(t)
	code, stdout, stderr := synthRun(t, "testdata/synth/dashboard.ts", "--to", "yaml")
	if code != exitClean {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "id: synth-stat") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestSynthRowsAndBundle(t *testing.T) {
	requireSynthNode(t)
	code, stdout, stderr := synthRun(t, "testdata/synth/rows-and-bundle.ts")
	if code != exitClean {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	var envelope struct {
		Kind       string `json:"kind"`
		Dashboards []struct {
			ID      string `json:"id"`
			Widgets []struct {
				Layout json.RawMessage `json:"layout"`
			} `json:"widgets"`
		} `json:"dashboards"`
		SavedQueries []struct {
			ID string `json:"id"`
		} `json:"savedQueries"`
	}
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if envelope.Kind != "PaprikaDashboardLibrary" || len(envelope.Dashboards) != 1 || len(envelope.SavedQueries) != 1 {
		t.Fatalf("envelope = %s", stdout)
	}
	if envelope.SavedQueries[0].ID != "requests" || len(envelope.Dashboards[0].Widgets) != 2 || len(envelope.Dashboards[0].Widgets[1].Layout) == 0 {
		t.Fatalf("envelope = %s", stdout)
	}
	if strings.Contains(stdout, `"rows"`) {
		t.Fatalf("rows must be compiled away: %s", stdout)
	}
}

func TestSynthNamesAMissingDefaultExport(t *testing.T) {
	requireSynthNode(t)
	code, stdout, stderr := synthRun(t, "testdata/synth/missing-default.ts")
	if code != exitUsage || stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "the default export is undefined: export a Dashboard, a document, a saved query or a bundle") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestSynthReportsAThrow(t *testing.T) {
	requireSynthNode(t)
	code, stdout, stderr := synthRun(t, "testdata/synth/throws.ts")
	if code != exitUsage || stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "no provider named prometheus") {
		t.Fatalf("stderr lacks the error message: %q", stderr)
	}
	if !strings.Contains(stderr, "throws.ts") {
		t.Fatalf("stderr lacks the source's stack line: %q", stderr)
	}
}

func TestSynthStopsARunawaySource(t *testing.T) {
	requireSynthNode(t)
	previous := synthTimeout
	synthTimeout = 2 * time.Second
	t.Cleanup(func() { synthTimeout = previous })
	started := time.Now()
	code, stdout, stderr := synthRun(t, "testdata/synth/runaway.ts")
	if code != exitUsage || stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "the source did not finish in 2s") {
		t.Fatalf("stderr = %q", stderr)
	}
	if elapsed := time.Since(started); elapsed > 20*time.Second {
		t.Fatalf("the run took %s; the limit did not stop it", elapsed)
	}
}

func TestSynthIgnoresStandardOutput(t *testing.T) {
	requireSynthNode(t)
	stderr := captureSynthStderr(t)
	code, stdout, _ := synthRun(t, "testdata/synth/stdout.ts")
	if code != exitClean {
		t.Fatalf("exit %d", code)
	}
	var document map[string]any
	if err := json.Unmarshal([]byte(stdout), &document); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if document["id"] != "noisy" {
		t.Fatalf("document = %s", stdout)
	}
	if !strings.Contains(stderr.String(), "hello from the source") || !strings.Contains(stderr.String(), "raw output") {
		t.Fatalf("the source's output did not reach standard error: %q", stderr.String())
	}
}

func TestSynthRefusesADashboardTheServerWould(t *testing.T) {
	requireSynthNode(t)
	code, stdout, stderr := synthRun(t, "testdata/synth/overlap.ts")
	if code != exitFindings {
		t.Fatalf("exit = %d, want %d; stderr %q", code, exitFindings, stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout must be empty, got %q", stdout)
	}
	if !strings.Contains(stderr, "error layout.overlap") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestSynthNeedsNodeAtLeast2218(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "node")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho v22.10.0\n"), 0o700); err != nil { //nolint:gosec // The test runs a fake Node it wrote itself.
		t.Fatal(err)
	}
	t.Setenv(synthNodeEnv, fake)
	code, stdout, stderr := synthRun(t, "testdata/synth/dashboard.ts")
	if code != exitUsage || stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "v22.10.0") || !strings.Contains(stderr, "22.18") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestParseNodeVersion(t *testing.T) {
	for version, want := range map[string][2]int{"v22.18.0": {22, 18}, "v26.13.1": {26, 13}, "v22.9.0": {22, 9}} {
		major, minor, ok := parseNodeVersion(version)
		if !ok || major != want[0] || minor != want[1] {
			t.Fatalf("parseNodeVersion(%q) = %d, %d, %v", version, major, minor, ok)
		}
	}
	if _, _, ok := parseNodeVersion("node"); ok {
		t.Fatal("a word is not a version")
	}
}

func TestCombineSynthItemsWrapsASavedQuery(t *testing.T) {
	query := json.RawMessage(`{"schemaVersion":1,"id":"requests","name":"Requests","providerId":"prometheus","kind":"metrics","query":"up"}`)
	dashboard := json.RawMessage(`{"schemaVersion":1,"id":"d","title":"D","timeRange":"1h","widgets":[]}`)
	combined, err := combineSynthItems([]json.RawMessage{query})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(combined), `{"kind":"PaprikaDashboardLibrary"`) || !strings.Contains(string(combined), `"savedQueries":[{"schemaVersion":1,"id":"requests"`) {
		t.Fatalf("a lone saved query must be wrapped in a bundle: %s", combined)
	}
	combined, err = combineSynthItems([]json.RawMessage{dashboard, dashboard})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(combined), "[") {
		t.Fatalf("several dashboards are a list: %s", combined)
	}
	if _, err := combineSynthItems(nil); err == nil {
		t.Fatal("no documents is an error")
	}
}

func TestSynthFindsThePackageThroughThePackageFlag(t *testing.T) {
	requireSynthNode(t)
	t.Setenv(synthPackageEnv, "")
	code, stdout, stderr := synthRun(t, "--package", "../../sdk/typescript", "testdata/synth/bare-import.ts")
	if code != exitClean {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, `"id": "synth-bare"`) && !strings.Contains(stdout, `"id":"synth-bare"`) {
		t.Fatalf("stdout = %s", stdout)
	}
}

func TestSynthReadsThePackageFromTheEnvironment(t *testing.T) {
	requireSynthNode(t)
	t.Setenv(synthPackageEnv, "../../sdk/typescript")
	code, stdout, stderr := synthRun(t, "testdata/synth/bare-import.ts")
	if code != exitClean {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "synth-bare") {
		t.Fatalf("stdout = %s", stdout)
	}
}

func TestSynthNamesBothWaysToFindAMissingPackage(t *testing.T) {
	requireSynthNode(t)
	t.Setenv(synthPackageEnv, "")
	code, stdout, stderr := synthRun(t, "testdata/synth/bare-import.ts")
	if code != exitUsage || stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	for _, want := range []string{"@paprika/insights", "could not be found", "npm install", "--package DIR", "PAPRIKA_INSIGHTS_PACKAGE"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr lacks %q: %q", want, stderr)
		}
	}
}

func TestSynthRefusesABadPackage(t *testing.T) {
	t.Setenv(synthPackageEnv, "")
	for _, dir := range []string{"testdata/synth", "testdata/synth/dashboard.ts"} {
		code, stdout, stderr := synthRun(t, "--package", dir, "testdata/synth/bare-import.ts")
		if code != exitUsage || stdout != "" {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", dir, code, stdout, stderr)
		}
		if !strings.Contains(stderr, dir) {
			t.Fatalf("%s: stderr does not name the path: %q", dir, stderr)
		}
	}
}
