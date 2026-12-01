package ascode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func sourceDashboard(id string) string {
	return `{"schemaVersion":1,"id":"` + id + `","title":"T","timeRange":"1h","refreshInterval":30,"widgets":[]}`
}

func sourceSavedQuery(id string) string {
	return `{"schemaVersion":1,"id":"` + id + `","name":"Q","providerId":"metrics","kind":"metrics","query":"up"}`
}

func sourceIDs(items []Item) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids
}

func requireJSONEqual(t *testing.T, got, want []byte) {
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

func TestParseSourceSingleDashboard(t *testing.T) {
	set, err := ParseSource("one.json", []byte(sourceDashboard("a")), FormatJSON)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Dashboards) != 1 || len(set.SavedQueries) != 0 {
		t.Fatalf("set = %+v", set)
	}
	item := set.Dashboards[0]
	if item.ID != "a" || item.Origin != "one.json" {
		t.Fatalf("item = %+v", item)
	}
	if string(item.Document) != sourceDashboard("a") {
		t.Fatalf("document = %s", item.Document)
	}
}

func TestParseSourceBundle(t *testing.T) {
	source := `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,"dashboards":[` + sourceDashboard("a") + `],"savedQueries":[` + sourceSavedQuery("q") + `]}`
	set, err := ParseSource("bundle.json", []byte(source), FormatJSON)
	if err != nil {
		t.Fatal(err)
	}
	if got := sourceIDs(set.Dashboards); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("dashboards = %v", got)
	}
	if got := sourceIDs(set.SavedQueries); !reflect.DeepEqual(got, []string{"q"}) {
		t.Fatalf("saved queries = %v", got)
	}
	if !strings.Contains(set.Dashboards[0].Origin, "bundle.json") || !strings.Contains(set.Dashboards[0].Origin, "dashboards[0]") {
		t.Fatalf("origin = %q", set.Dashboards[0].Origin)
	}
}

func TestParseSourceBundleRefusesWhatTheConsoleRefuses(t *testing.T) {
	dash := sourceDashboard("a")
	manyQueries := make([]string, 257)
	for i := range manyQueries {
		manyQueries[i] = sourceSavedQuery("q" + strings.Repeat("x", i%3))
	}
	cases := map[string]string{
		"an unknown key":        `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,"dashboards":[` + dash + `],"extra":true}`,
		"schemaVersion 2":       `{"kind":"PaprikaDashboardLibrary","schemaVersion":2,"dashboards":[` + dash + `]}`,
		"dashboards not a list": `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,"dashboards":{}}`,
		"null saved queries":    `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,"dashboards":[` + dash + `],"savedQueries":null}`,
		"too many queries":      `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,"dashboards":[` + dash + `],"savedQueries":[` + strings.Join(manyQueries, ",") + `]}`,
	}
	for name, source := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseSource("bundle.json", []byte(source), FormatJSON); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

func TestParseSourceYAMLStream(t *testing.T) {
	source := "id: a\nwidgets: []\n---\nkind: PaprikaDashboardLibrary\nschemaVersion: 1\ndashboards:\n  - id: b\n    widgets: []\n---\nid: c\nwidgets: []\n"
	set, err := ParseSource("stream.yaml", []byte(source), FormatYAML)
	if err != nil {
		t.Fatal(err)
	}
	if got := sourceIDs(set.Dashboards); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("ids = %v", got)
	}
	if set.Dashboards[0].Origin != "stream.yaml (document 1)" {
		t.Fatalf("origin = %q", set.Dashboards[0].Origin)
	}
	requireJSONEqual(t, set.Dashboards[0].Document, []byte(`{"id":"a","widgets":[]}`))
}

func TestParseSourceCompilesRows(t *testing.T) {
	source := `{"schemaVersion":1,"id":"r","rows":[{"h":2,"widgets":[{"id":"x","span":6},{"id":"y"}]}]}`
	set, err := ParseSource("rows.json", []byte(source), FormatJSON)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"schemaVersion":1,"id":"r","widgets":[{"id":"x","layout":{"x":0,"y":0,"w":6,"h":2}},{"id":"y","layout":{"x":6,"y":0,"w":6,"h":2}}]}`
	if string(set.Dashboards[0].Document) != want {
		t.Fatalf("document = %s", set.Dashboards[0].Document)
	}
}

func TestParseSourceNamesTheBrokenDocument(t *testing.T) {
	source := "id: a\nwidgets: []\n---\nid: b\nid: c\nwidgets: []\n---\nid: d\nwidgets: []\n"
	set, err := ParseSource("three.yaml", []byte(source), FormatYAML)
	if err == nil {
		t.Fatal("want an error")
	}
	if !strings.Contains(err.Error(), "three.yaml") || !strings.Contains(err.Error(), "document 2") {
		t.Fatalf("error = %v", err)
	}
	if len(set.Dashboards) != 0 || len(set.SavedQueries) != 0 {
		t.Fatalf("set = %+v, want empty", set)
	}
}

func TestParseSourceRefusesOversizeDashboard(t *testing.T) {
	title := strings.Repeat("x", 256<<10)
	source := `{"schemaVersion":1,"id":"big","title":"` + title + `","widgets":[]}`
	if _, err := ParseSource("big.json", []byte(source), FormatJSON); err == nil || !strings.Contains(err.Error(), "256 KiB") {
		t.Fatalf("error = %v", err)
	}
}

func TestParseSourceRefusesADashboardWithoutAnID(t *testing.T) {
	if _, err := ParseSource("noid.json", []byte(`{"title":"x"}`), FormatJSON); err == nil {
		t.Fatal("want an error")
	}
}

func TestReadPathsWalksDirectoriesInNameOrder(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Mkdir(filepath.Join(dir, "sub"), 0o700))
	must(os.WriteFile(filepath.Join(dir, "b.yaml"), []byte("id: b\nwidgets: []\n"), 0o600))
	must(os.WriteFile(filepath.Join(dir, "a.json"), []byte(sourceDashboard("a")), 0o600))
	must(os.WriteFile(filepath.Join(dir, "c.txt"), []byte("ignored"), 0o600))
	must(os.WriteFile(filepath.Join(dir, "sub", "z.yml"), []byte("id: z\nwidgets: []\n"), 0o600))
	set, err := ReadPaths([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	if got := sourceIDs(set.Dashboards); !reflect.DeepEqual(got, []string{"a", "b", "z"}) {
		t.Fatalf("ids = %v", got)
	}
}

func TestReadPathsRefusesDuplicateIDs(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.json")
	second := filepath.Join(dir, "second.json")
	if err := os.WriteFile(first, []byte(sourceDashboard("same")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte(sourceDashboard("same")), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := ReadPaths([]string{first, second})
	if err == nil || !strings.Contains(err.Error(), first) || !strings.Contains(err.Error(), second) {
		t.Fatalf("error = %v, want both files named", err)
	}
}

func TestReadPathsRefusesAnUnknownExtension(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPaths([]string{path}); err == nil {
		t.Fatal("want an error")
	}
}

func TestSetEnvelope(t *testing.T) {
	set := Set{
		Dashboards:   []Item{{ID: "a", Document: json.RawMessage(`{"id":"a"}`)}},
		SavedQueries: []Item{{ID: "q", Document: json.RawMessage(`{"id":"q"}`)}},
	}
	want := `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,"dashboards":[{"id":"a"}],"savedQueries":[{"id":"q"}]}`
	if got := string(set.Envelope()); got != want {
		t.Fatalf("envelope = %s", got)
	}
}

func TestFormatForPath(t *testing.T) {
	for path, want := range map[string]Format{"a.json": FormatJSON, "dir/b.yaml": FormatYAML, "c.yml": FormatYAML} {
		if got, ok := FormatForPath(path); !ok || got != want {
			t.Fatalf("FormatForPath(%q) = %q, %v", path, got, ok)
		}
	}
	if _, ok := FormatForPath("d.txt"); ok {
		t.Fatal("d.txt has no format")
	}
}
