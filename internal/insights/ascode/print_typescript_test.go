package ascode

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tsSavedQueryJSON is a saved query written as JSON.
const tsSavedQueryJSON = `{"schemaVersion":1,"id":"requests","name":"Requests","providerId":"prometheus","kind":"metrics","query":"up"}`

// tsPrintedPath is the TypeScript fixture. The Node test in sdk/typescript runs the same cases through the builders.
const tsPrintedPath = conformanceDir + "/typescript-printed.json"

// tsEscapes holds the strings the Review Focus names: a backtick, ${x}, a backslash, both quotes, a newline, a tab,
// </script>, U+2028 and an emoji. The hand-written case writes it in JSON, where \u0060 is a backtick.
const tsEscapes = "Back\u0060tick ${x} back\\slash \"double\" 'single'\nnew line\ttab </script> \u2028 😀"

// tsHandWritten is the dashboard built for the escaping cases. Its widget carries futureField, a key the builders do
// not name, which must survive printing and synthesis untouched. It need not pass the schema check.
var tsHandWritten = `{"schemaVersion":1,"id":"escapes","title":"` + jsonEscape(tsEscapes) + `","description":"` + jsonEscape(tsEscapes) + `","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"w","title":"` + jsonEscape(tsEscapes) + `","type":"stat","providerId":"prometheus","query":"` + jsonEscape(tsEscapes) + `","unit":"req/s","layout":{"x":0,"y":0,"w":6,"h":4},"description":"` + jsonEscape(tsEscapes) + `","futureField":{"nested":{"deep":[1,"two",null,true]}}}]}`

// tsTargetTypes and tsTargetPlugins are what the catalogue cases must cover: every widget type, with plugin counted as
// one, and at least this many plugin ids.
const (
	tsTargetTypes   = 7
	tsTargetPlugins = 10
)

type tsPrintedFile struct {
	Comment string          `json:"$comment"`
	Cases   []tsPrintedCase `json:"cases"`
}

type tsPrintedCase struct {
	Name       string          `json:"name"`
	JSON       json.RawMessage `json:"json"`
	TypeScript string          `json:"typescript"`
}

// TestTypeScriptPrintedFixture holds the printer to the fixture. With -update it rewrites the fixture instead.
func TestTypeScriptPrintedFixture(t *testing.T) {
	if *update {
		writeTSPrintedFixture(t)
		return
	}
	data, err := os.ReadFile(tsPrintedPath)
	if err != nil {
		t.Fatal(err)
	}
	var fixture tsPrintedFile
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("the fixture holds no cases")
	}
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			got, err := Print(c.JSON, FormatTypeScript)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.TypeScript {
				t.Fatalf("printed\n%s\nwant\n%s", got, c.TypeScript)
			}
		})
	}
	checkTSCatalogueCoverage(t, fixture)
}

// checkTSCatalogueCoverage fails unless the catalogue dashboards in the fixture cover every widget type and enough
// plugins.
func checkTSCatalogueCoverage(t *testing.T, fixture tsPrintedFile) {
	t.Helper()
	types := map[string]bool{}
	plugins := map[string]bool{}
	for _, c := range fixture.Cases {
		if !strings.HasPrefix(c.Name, "catalogue/") {
			continue
		}
		widgetTypes, pluginIDs := widgetKinds(t, c.JSON)
		for _, typ := range widgetTypes {
			types[typ] = true
		}
		for _, id := range pluginIDs {
			plugins[id] = true
		}
	}
	if len(types) != tsTargetTypes {
		t.Fatalf("the catalogue cases cover %d widget types, want %d", len(types), tsTargetTypes)
	}
	if len(plugins) < tsTargetPlugins {
		t.Fatalf("the catalogue cases cover %d plugins, want at least %d", len(plugins), tsTargetPlugins)
	}
}

// widgetKinds returns a dashboard's widget types, counting a plugin as "plugin", and its plugin ids.
func widgetKinds(t *testing.T, document json.RawMessage) ([]string, []string) {
	t.Helper()
	var doc struct {
		Widgets []struct {
			Type     string `json:"type"`
			PluginID string `json:"pluginId"`
		} `json:"widgets"`
	}
	if err := json.Unmarshal(document, &doc); err != nil {
		t.Fatal(err)
	}
	types := make([]string, 0, len(doc.Widgets))
	var plugins []string
	for _, w := range doc.Widgets {
		types = append(types, w.Type)
		if w.Type == "plugin" && w.PluginID != "" {
			plugins = append(plugins, w.PluginID)
		}
	}
	return types, plugins
}

// writeTSPrintedFixture builds the cases from the starters, the catalogue and the hand-written document, prints each and
// writes the fixture. Catalogue dashboards are taken in catalogue order whenever one adds a widget type or plugin not
// yet covered, until the targets are met. It logs when more than six were needed.
func writeTSPrintedFixture(t *testing.T) {
	t.Helper()
	cases := make([]tsPrintedCase, 0, 32)
	for _, path := range mustGlob(t, "../starters/*.json") {
		data, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, tsPrintedCase{Name: "starter/" + strings.TrimSuffix(filepath.Base(path), ".json"), JSON: compactJSON(t, data)})
	}
	catalog := readTSCatalog(t)
	chosen := chooseCatalogueDashboards(t, catalog)
	if len(chosen) > 6 {
		t.Logf("the catalogue targets needed %d dashboards, more than six", len(chosen))
	}
	for _, c := range chosen {
		cases = append(cases, tsPrintedCase{Name: "catalogue/" + c.entry + "/" + c.id, JSON: c.document})
	}
	cases = append(cases, tsPrintedCase{Name: "bundle/saved-query", JSON: firstBundleWithQuery(t, catalog)})
	cases = append(cases, tsPrintedCase{Name: "hand-written/escapes", JSON: json.RawMessage(tsHandWritten)})
	for i := range cases {
		printed, err := Print(cases[i].JSON, FormatTypeScript)
		if err != nil {
			t.Fatalf("%s: %v", cases[i].Name, err)
		}
		cases[i].TypeScript = string(printed)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	fixture := tsPrintedFile{
		Comment: "Shared by the Go printer (internal/insights/ascode, print_typescript.go) and the Node test sdk/typescript/test/printed.test.ts. Each typescript text is the printed program for its json: the Go test checks the text, and the Node test runs the text through the builders and compares the result with json. Regenerate with: go test ./internal/insights/ascode -run TestTypeScriptPrintedFixture -args -update",
		Cases:   cases,
	}
	if err := enc.Encode(fixture); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tsPrintedPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// tsCatalogEntry is one catalogue dashboard chosen for the fixture.
type tsCatalogEntry struct {
	entry    string
	id       string
	document json.RawMessage
}

// chooseCatalogueDashboards walks the catalogue in order and takes each sample dashboard that adds a widget type or
// plugin not yet covered, until every target is met.
func chooseCatalogueDashboards(t *testing.T, catalog []tsCatalog) []tsCatalogEntry {
	t.Helper()
	types := map[string]bool{}
	plugins := map[string]bool{}
	var chosen []tsCatalogEntry
	for _, entry := range catalog {
		for _, dashboard := range entry.Sample.Dashboards {
			widgetTypes, pluginIDs := widgetKinds(t, dashboard)
			if !addsCoverage(types, plugins, widgetTypes, pluginIDs) {
				continue
			}
			for _, typ := range widgetTypes {
				types[typ] = true
			}
			for _, id := range pluginIDs {
				plugins[id] = true
			}
			chosen = append(chosen, tsCatalogEntry{entry: entry.ID, id: documentID(t, dashboard), document: dashboard})
			if len(types) == tsTargetTypes && len(plugins) >= tsTargetPlugins {
				return chosen
			}
		}
	}
	if len(types) != tsTargetTypes || len(plugins) < tsTargetPlugins {
		t.Fatalf("the catalogue covers %d types and %d plugins; the fixture needs %d and %d", len(types), len(plugins), tsTargetTypes, tsTargetPlugins)
	}
	return chosen
}

// addsCoverage reports whether a dashboard has a widget type or plugin not yet covered.
func addsCoverage(types, plugins map[string]bool, widgetTypes, pluginIDs []string) bool {
	for _, typ := range widgetTypes {
		if !types[typ] {
			return true
		}
	}
	for _, id := range pluginIDs {
		if !plugins[id] {
			return true
		}
	}
	return false
}

// documentID reads a document's id.
func documentID(t *testing.T, document json.RawMessage) string {
	t.Helper()
	var doc struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(document, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.ID
}

// tsCatalog is the part of the repository-examples catalogue the fixture reads.
type tsCatalog struct {
	ID     string `json:"id"`
	Sample struct {
		Dashboards   []json.RawMessage `json:"dashboards"`
		SavedQueries []json.RawMessage `json:"savedQueries"`
	} `json:"sample"`
}

func readTSCatalog(t *testing.T) []tsCatalog {
	t.Helper()
	data, err := os.ReadFile("../../../ui/src/features/insights/repository-examples/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog []tsCatalog
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	return catalog
}

// firstBundleWithQuery makes a bundle of the first sample dashboard and the first saved query of the first catalogue
// entry that has a saved query.
func firstBundleWithQuery(t *testing.T, catalog []tsCatalog) json.RawMessage {
	t.Helper()
	for _, entry := range catalog {
		if len(entry.Sample.SavedQueries) == 0 || len(entry.Sample.Dashboards) == 0 {
			continue
		}
		bundle := struct {
			Kind          string            `json:"kind"`
			SchemaVersion int               `json:"schemaVersion"`
			Dashboards    []json.RawMessage `json:"dashboards"`
			SavedQueries  []json.RawMessage `json:"savedQueries"`
		}{Kind: bundleKind, SchemaVersion: 1, Dashboards: entry.Sample.Dashboards[:1], SavedQueries: entry.Sample.SavedQueries[:1]}
		out, err := json.Marshal(bundle)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	t.Fatal("no catalogue entry holds a saved query")
	return nil
}

// mustGlob lists the files a pattern matches, failing when there are none.
func mustGlob(t *testing.T, pattern string) []string {
	t.Helper()
	paths, err := filepath.Glob(pattern)
	if err != nil || len(paths) == 0 {
		t.Fatalf("no files match %s: %v", pattern, err)
	}
	return paths
}

// compactJSON returns a document's bytes as compact JSON with its keys in source order.
func compactJSON(t *testing.T, data []byte) json.RawMessage {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Compact(&buf, data); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// jsonEscape writes s as the body of a JSON string.
func jsonEscape(s string) string {
	out, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(out[1 : len(out)-1])
}

func TestTypeScriptPrintsEveryDocument(t *testing.T) {
	docs := make([]json.RawMessage, 0, 512)
	for _, path := range mustGlob(t, "../starters/*.json") {
		data, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, data)
	}
	docs = append(docs, catalogDocuments(t)...)
	for i, doc := range docs {
		first, err := Print(doc, FormatTypeScript)
		if err != nil {
			t.Fatalf("document %d: %v", i, err)
		}
		second, err := Print(doc, FormatTypeScript)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first, second) {
			t.Fatalf("document %d prints differently the second time", i)
		}
		if !strings.HasPrefix(string(first), "import ") && !strings.HasPrefix(string(first), "export ") {
			t.Fatalf("document %d prints as %q", i, first)
		}
	}
}

func TestTypeScriptStringsAreEscaped(t *testing.T) {
	cases := map[string]string{
		"a`b":       "\"a`b\"",
		"${x}":      "\"${x}\"",
		`a\b`:       `"a\\b"`,
		`say "hi"`:  `"say \"hi\""`,
		"</script>": `"<\/script>"`,
		"\u2028":    `"\u2028"`,
		"\u2029":    `"\u2029"`,
		"a\nb\tc\r": `"a\nb\tc\r"`,
		"it's":      `"it's"`,
		"😀":         `"😀"`,
		"\x01":      `"\u0001"`,
	}
	for in, want := range cases {
		if got := tsString(in); got != want {
			t.Fatalf("tsString(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestTypeScriptKeysAreQuotedWhenNeeded(t *testing.T) {
	cases := map[string]string{
		"title":     "title",
		"$x":        "$x",
		"_private":  "_private",
		"default":   `"default"`,
		"class":     `"class"`,
		"a-b":       `"a-b"`,
		"1st":       `"1st"`,
		"__proto__": `["__proto__"]`,
		"":          `""`,
	}
	for in, want := range cases {
		if got := tsKey(in); got != want {
			t.Fatalf("tsKey(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestTypeScriptLayoutBreaksLinesAtOneHundredColumns(t *testing.T) {
	doc := `{"schemaVersion":1,"id":"x","title":"t","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"a","title":"A","type":"stat","providerId":"p","query":"up","unit":"u","layout":{"x":0,"y":0,"w":6,"h":2}}]}`
	got, err := Print(json.RawMessage(doc), FormatTypeScript)
	if err != nil {
		t.Fatal(err)
	}
	want := `import { Dashboard, stat } from "@paprika/insights"

export default new Dashboard("x", {
  title: "t",
  timeRange: "1h",
  refreshInterval: 30,
  widgets: [
    stat("a", "A", {
      providerId: "p",
      query: "up",
      unit: "u",
      layout: { x: 0, y: 0, w: 6, h: 2 },
    }),
  ],
})
`
	if string(got) != want {
		t.Fatalf("printed\n%s\nwant\n%s", got, want)
	}
	for _, line := range strings.Split(string(got), "\n") {
		if n := len([]rune(line)); n > tsLineWidth && !strings.Contains(line, "\"") {
			t.Fatalf("a line is %d columns: %q", n, line)
		}
	}
}

func TestTypeScriptSavedQueryStaysOnOneLine(t *testing.T) {
	got, err := Print(json.RawMessage(`{"schemaVersion":1,"id":"q","name":"Q","providerId":"p","kind":"metrics","query":"up"}`), FormatTypeScript)
	if err != nil {
		t.Fatal(err)
	}
	want := `import { savedQuery } from "@paprika/insights"

export default savedQuery("q", { name: "Q", providerId: "p", kind: "metrics", query: "up" })
`
	if string(got) != want {
		t.Fatalf("printed\n%s\nwant\n%s", got, want)
	}
}

func TestTypeScriptBundlePrintsBundleOfTheParts(t *testing.T) {
	bundle := `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,"dashboards":[` + tsCleanDashboard + `],"savedQueries":[` + tsSavedQueryJSON + `]}`
	got, err := Print(json.RawMessage(bundle), FormatTypeScript)
	if err != nil {
		t.Fatal(err)
	}
	text := string(got)
	for _, want := range []string{"import { Dashboard, bundle, savedQuery, stat } from \"@paprika/insights\"", "export default bundle(\n  new Dashboard(\"clean\", {", "\n  savedQuery(\"requests\", {", "\n)\n"} {
		if !strings.Contains(text, want) {
			t.Fatalf("bundle program lacks %q:\n%s", want, text)
		}
	}
}

// tsCleanDashboard is a dashboard with one widget, written as JSON.
const tsCleanDashboard = `{"schemaVersion":1,"id":"clean","title":"Clean","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"a","title":"A","type":"stat","providerId":"prometheus","query":"up","unit":"req/s","layout":{"x":0,"y":0,"w":6,"h":4}}]}`

func TestTypeScriptRejectsWhatItCannotWrite(t *testing.T) {
	cases := map[string]string{
		"not an object":  `[1]`,
		"no id":          `{"schemaVersion":1,"title":"x","widgets":[]}`,
		"other version":  `{"schemaVersion":2,"id":"x","title":"x","widgets":[]}`,
		"unknown bundle": `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,"dashboards":[],"extra":true}`,
	}
	for name, doc := range cases {
		if _, err := Print(json.RawMessage(doc), FormatTypeScript); err == nil {
			t.Fatalf("%s: printed without an error", name)
		}
	}
}

func TestPrintWidgetAllFormats(t *testing.T) {
	widget := json.RawMessage(`{"id":"a","title":"A","type":"stat","providerId":"prometheus","query":"up","unit":"req/s","layout":{"x":0,"y":0,"w":6,"h":4}}`)
	jsonOut, err := PrintWidget(widget, FormatJSON)
	if err != nil || !strings.Contains(string(jsonOut), `"type": "stat"`) {
		t.Fatalf("json: %v %s", err, jsonOut)
	}
	yamlOut, err := PrintWidget(widget, FormatYAML)
	if err != nil || !strings.Contains(string(yamlOut), "type: stat") {
		t.Fatalf("yaml: %v %s", err, yamlOut)
	}
	tsOut, err := PrintWidget(widget, FormatTypeScript)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(tsOut), `import { stat } from "@paprika/insights"`+"\n\nexport const widget = stat(\"a\", \"A\", {") {
		t.Fatalf("typescript:\n%s", tsOut)
	}
}

func TestPrintWidgetWithoutABuilderIsAnObjectLiteral(t *testing.T) {
	widget := json.RawMessage(`{"id":"a","title":"A","type":"sparkbar","query":"up"}`)
	got, err := PrintWidget(widget, FormatTypeScript)
	if err != nil {
		t.Fatal(err)
	}
	want := "export const widget = { id: \"a\", title: \"A\", type: \"sparkbar\", query: \"up\" }\n"
	if string(got) != want {
		t.Fatalf("printed %q, want %q", got, want)
	}
}

func TestTypeScriptIsNotReadAsASource(t *testing.T) {
	if _, err := ParseSource("x.ts", []byte(tsCleanDashboard), FormatTypeScript); err == nil || !strings.Contains(err.Error(), "synth") {
		t.Fatalf("ParseSource on TypeScript: %v", err)
	}
	if _, ok := FormatForPath("x.ts"); ok {
		t.Fatal("a .ts file is not a data form")
	}
	if err := TypeScriptSourceError("dir/Dashboard.TS"); err == nil || !strings.Contains(err.Error(), "synth") {
		t.Fatalf("TypeScriptSourceError: %v", err)
	}
	if err := TypeScriptSourceError("dashboard.json"); err != nil {
		t.Fatalf("a json file is not refused: %v", err)
	}
}

func TestParseFormatAcceptsTypeScript(t *testing.T) {
	for _, name := range []string{"typescript", "ts"} {
		if got, err := ParseFormat(name); err != nil || got != FormatTypeScript {
			t.Fatalf("ParseFormat(%q) = %q, %v", name, got, err)
		}
	}
}
