package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const starterPath = "../../internal/insights/starters/service-overview.json"

const rowsDocument = `{"schemaVersion":1,"id":"tiles","title":"Tiles","timeRange":"1h","refreshInterval":30,"rows":[{"h":4,"widgets":[{"id":"a","title":"A","type":"timeseries","providerId":"prometheus","query":"up","unit":"req/s","span":6},{"id":"b","title":"B","type":"timeseries","providerId":"prometheus","query":"up","unit":"req/s"}]}]}`

const requestsQuery = `{"schemaVersion":1,"id":"requests","name":"Requests","providerId":"prometheus","kind":"metrics","query":"up"}`

// convertRun runs convert with the given standard input and returns its exit code and output.
func convertRun(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runConvert(args, strings.NewReader(stdin), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// sameJSONValue fails unless both texts are the same JSON value.
func sameJSONValue(t *testing.T, got, want []byte) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not JSON: %v\n%s", err, got)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("want is not JSON: %v\n%s", err, want)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("JSON values differ\n got: %s\nwant: %s", got, want)
	}
}

func TestConvertYAMLToJSONAndBack(t *testing.T) {
	starter, err := os.ReadFile(starterPath)
	if err != nil {
		t.Fatal(err)
	}
	code, yamlOut, stderr := convertRun(t, "", "--to", "yaml", starterPath)
	if code != 0 {
		t.Fatalf("to yaml: exit %d, stderr %q", code, stderr)
	}
	path := filepath.Join(t.TempDir(), "service-overview.yaml")
	if err := os.WriteFile(path, []byte(yamlOut), 0o600); err != nil {
		t.Fatal(err)
	}
	code, jsonOut, stderr := convertRun(t, "", "--to", "json", path)
	if code != 0 {
		t.Fatalf("to json: exit %d, stderr %q", code, stderr)
	}
	sameJSONValue(t, []byte(jsonOut), starter)
}

func TestConvertStdinNeedsFrom(t *testing.T) {
	if code, _, _ := convertRun(t, cleanDocument, "--to", "yaml", "-"); code != exitUsage {
		t.Fatalf("exit = %d, want %d", code, exitUsage)
	}
}

func TestConvertReadsStandardInput(t *testing.T) {
	code, stdout, stderr := convertRun(t, cleanDocument, "--from", "json", "--to", "yaml", "-")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "id: clean") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestConvertRefusesADashboardTheServerWould(t *testing.T) {
	path := writeLintFile(t, t.TempDir(), "overlap.json", overlappingDocument)
	code, stdout, stderr := convertRun(t, "", "--to", "yaml", path)
	if code != exitFindings {
		t.Fatalf("exit = %d, want %d", code, exitFindings)
	}
	if stdout != "" {
		t.Fatalf("stdout must be empty, got %q", stdout)
	}
	if !strings.Contains(stderr, "error layout.overlap") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestConvertWarningsDoNotStop(t *testing.T) {
	path := writeLintFile(t, t.TempDir(), "warn.json", warningDocument)
	code, stdout, stderr := convertRun(t, "", "--to", "yaml", path)
	if code != 0 {
		t.Fatalf("exit = %d, stderr %q", code, stderr)
	}
	if stdout == "" || !strings.Contains(stderr, "warning stat.density") {
		t.Fatalf("stdout %q, stderr %q", stdout, stderr)
	}
}

func TestConvertBundlePrintsEnvelope(t *testing.T) {
	bundle := `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,"dashboards":[` + cleanDocument + `],"savedQueries":[` + requestsQuery + `]}`
	path := writeLintFile(t, t.TempDir(), "bundle.json", bundle)
	code, stdout, stderr := convertRun(t, "", "--to", "json", path)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	var envelope struct {
		Kind         string            `json:"kind"`
		Dashboards   []json.RawMessage `json:"dashboards"`
		SavedQueries []json.RawMessage `json:"savedQueries"`
	}
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Kind != "PaprikaDashboardLibrary" || len(envelope.Dashboards) != 1 || len(envelope.SavedQueries) != 1 {
		t.Fatalf("envelope = %s", stdout)
	}
}

func TestConvertRefusesAnInvalidSavedQuery(t *testing.T) {
	yamlBundle := "kind: PaprikaDashboardLibrary\nschemaVersion: 1\ndashboards:\n  - " + cleanDocument + "\nsavedQueries:\n  - {schemaVersion: 1, id: requests, name: Requests, providerId: prometheus, kind: metrics}\n"
	path := writeLintFile(t, t.TempDir(), "bundle.yaml", yamlBundle)
	code, stdout, stderr := convertRun(t, "", "--to", "json", path)
	if code != exitFindings || stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "error saved-query.invalid") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestConvertRowsSourcePrintsLayouts(t *testing.T) {
	path := writeLintFile(t, t.TempDir(), "rows.json", rowsDocument)
	code, stdout, stderr := convertRun(t, "", "--to", "json", path)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if strings.Contains(stdout, `"rows"`) || !strings.Contains(stdout, `"layout"`) {
		t.Fatalf("stdout = %s", stdout)
	}
}

func TestConvertOutRefusesItsOwnInput(t *testing.T) {
	path := writeLintFile(t, t.TempDir(), "clean.json", cleanDocument)
	code, _, stderr := convertRun(t, "", "--to", "json", "--out", path, path)
	if code != exitUsage {
		t.Fatalf("exit = %d, want %d; stderr %q", code, exitUsage, stderr)
	}
	after, err := os.ReadFile(path) //nolint:gosec // The test reads back the file it wrote.
	if err != nil || string(after) != cleanDocument {
		t.Fatalf("input changed: %v %q", err, after)
	}
}

func TestConvertOutWritesTheFile(t *testing.T) {
	dir := t.TempDir()
	input := writeLintFile(t, dir, "clean.json", cleanDocument)
	out := filepath.Join(dir, "converted.yaml")
	code, stdout, stderr := convertRun(t, "", "--to", "yaml", "--out", out, input)
	if code != 0 || stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %v", info.Mode())
	}
	written, err := os.ReadFile(out) //nolint:gosec // The test reads back the file it wrote.
	if err != nil || !strings.Contains(string(written), "id: clean") {
		t.Fatalf("written = %q, %v", written, err)
	}
}

func TestConvertTakesFlagsAfterThePath(t *testing.T) {
	dir := t.TempDir()
	path := writeLintFile(t, dir, "clean.json", cleanDocument)
	out := filepath.Join(dir, "clean.yaml")
	code, stdout, stderr := convertRun(t, "", path, "--to", "yaml", "--out", out)
	if code != exitClean || stdout != "" {
		t.Fatalf("exit = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	written, err := os.ReadFile(out) //nolint:gosec // The test reads back the file it wrote.
	if err != nil || !strings.Contains(string(written), "schemaVersion: 1") {
		t.Fatalf("output: %v %q", err, written)
	}
	// The input may also be refused as its own output when --out comes last.
	if code, _, _ := convertRun(t, "", path, "--to", "json", "--out", path); code != exitUsage {
		t.Fatalf("own input after the path: exit = %d, want %d", code, exitUsage)
	}
	// Two paths are still a usage error.
	if code, _, _ := convertRun(t, "", path, "--to", "yaml", path); code != exitUsage {
		t.Fatalf("two paths: exit = %d, want %d", code, exitUsage)
	}
}

// TestConvertWritesTerraformButNeverReadsIt: convert prints a document as Terraform resources under any of its three
// names, and refuses a .tf file named as its input.
func TestConvertWritesTerraformButNeverReadsIt(t *testing.T) {
	for _, name := range []string{"terraform", "tf", "hcl"} {
		code, stdout, stderr := convertRun(t, "", "--to", name, starterPath)
		if code != 0 {
			t.Fatalf("to %s: exit %d, stderr %q", name, code, stderr)
		}
		if !strings.Contains(stdout, "resource \"paprika_insights_dashboard\" \"service_overview\" {\n") {
			t.Fatalf("to %s: the output is not a dashboard resource:\n%s", name, stdout)
		}
	}
	path := filepath.Join(t.TempDir(), "main.tf")
	if err := os.WriteFile(path, []byte("resource \"paprika_insights_dashboard\" \"x\" {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := convertRun(t, "", "--to", "json", path)
	if code != exitUsage || !strings.Contains(stderr, "terraform apply") {
		t.Fatalf("a .tf input: exit %d, stderr %q; want usage and the terraform apply advice", code, stderr)
	}
}
