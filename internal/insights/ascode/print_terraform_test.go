package ascode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tfPrintedPath is the Terraform fixture. The provider module's printed_fixture_test.go runs the same cases through
// terraform fmt and applies them against the in-memory server.
const tfPrintedPath = conformanceDir + "/terraform-printed.json"

// tfCorpusEnv names the file the opt-in corpus test writes: every starter and catalogue document, printed.
const tfCorpusEnv = "ASCODE_TERRAFORM_CORPUS_OUT"

type tfPrintedFile struct {
	Comment string          `json:"$comment"`
	Cases   []tfPrintedCase `json:"cases"`
}

type tfPrintedCase struct {
	Name      string          `json:"name"`
	JSON      json.RawMessage `json:"json"`
	Terraform string          `json:"terraform"`
}

// tfExtraCases are the cases the Terraform fixture adds to the TypeScript fixture's documents: the escapes, the keys
// that need quoting, extra, the fallback, a saved query, names, and a bundle whose dashboards collide.
var tfExtraCases = []struct {
	name string
	doc  string
}{
	{"escapes/templates", `{"schemaVersion":1,"id":"templates","title":"Price ${unit} and %{if ready} kept $${literal} and %%{kept}","description":"quote \" backslash \\ newline\nend and tab\tend, control \u0001 and line sep","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"w","title":"Query ${x}","type":"stat","providerId":"prom","query":"rate(a{b=\"c\"}[5m]) \\ path\n\ttail %{x}","unit":"${u}","layout":{"x":0,"y":0,"w":6,"h":2}}]}`},
	{"keys/quoted", `{"schemaVersion":1,"id":"keys","title":"Keys","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"w","title":"W","type":"stat","providerId":"prom","query":"up","options":{"a-b":1,"1st":2,"a b":3,"for":4,"if":5,"$x":6,"true":7,"null":8,"ok_name":9,"else":10},"layout":{"x":0,"y":0,"w":6,"h":2}}]}`},
	{"extra/top-and-widget", `{"schemaVersion":1,"id":"extra","title":"Extra","owner":"payments","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"w","title":"W","type":"stat","providerId":"prom","query":"up","futureField":{"nested":{"deep":[1,"two",null,true]}},"layout":{"x":0,"y":0,"w":6,"h":2}}]}`},
	{"fallback/layout", `{"schemaVersion":1,"id":"fallback-layout","title":"Fallback","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"w","title":"W","type":"stat","providerId":"prom","query":"up","layout":{"x":0,"y":0,"w":6.5,"h":2}}]}`},
	{"fallback/refresh-interval", `{"schemaVersion":1,"id":"fallback-refresh","title":"Fallback","timeRange":"1h","refreshInterval":30.5,"widgets":[]}`},
	{"names/digit-first", `{"schemaVersion":1,"id":"2024-Report","title":"Report","timeRange":"1h","refreshInterval":30,"widgets":[]}`},
	{"saved-query/templates", `{"schemaVersion":1,"id":"template-query","name":"Template ${x}","providerId":"prometheus","kind":"metrics","query":"sum(rate(${metric}[5m])) %{ x }"}`},
	{"bundle/collisions", `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,"dashboards":[{"schemaVersion":1,"id":"Checkout-Health","title":"Checkout (hyphen)","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"a","title":"A","type":"stat","providerId":"prom","query":"up","layout":{"x":0,"y":0,"w":6,"h":2}}]},{"schemaVersion":1,"id":"checkout_health","title":"Checkout (underscore)","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"a","title":"A","type":"stat","providerId":"prom","query":"up","layout":{"x":0,"y":0,"w":6,"h":2}}]}],"savedQueries":[{"schemaVersion":1,"id":"requests","name":"Requests","providerId":"prometheus","kind":"metrics","query":"up"}]}`},
}

// TestTerraformPrintedFixture holds the printer to the fixture. With -update it rewrites the fixture instead.
func TestTerraformPrintedFixture(t *testing.T) {
	if *update {
		writeTFPrintedFixture(t)
		return
	}
	data, err := os.ReadFile(tfPrintedPath)
	if err != nil {
		t.Fatal(err)
	}
	var fixture tfPrintedFile
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("the fixture holds no cases")
	}
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			got, err := Print(c.JSON, FormatTerraform)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.Terraform {
				t.Fatalf("printed\n%s\nwant\n%s", got, c.Terraform)
			}
		})
	}
}

// writeTFPrintedFixture takes the documents of the TypeScript fixture, adds the extra cases, prints each and writes the
// Terraform fixture.
func writeTFPrintedFixture(t *testing.T) {
	t.Helper()
	data, err := os.ReadFile(tsPrintedPath)
	if err != nil {
		t.Fatal(err)
	}
	var ts tsPrintedFile
	if err := json.Unmarshal(data, &ts); err != nil {
		t.Fatal(err)
	}
	cases := make([]tfPrintedCase, 0, len(ts.Cases)+len(tfExtraCases))
	for _, c := range ts.Cases {
		cases = append(cases, tfPrintedCase{Name: c.Name, JSON: c.JSON})
	}
	for _, c := range tfExtraCases {
		cases = append(cases, tfPrintedCase{Name: c.name, JSON: compactJSON(t, []byte(c.doc))})
	}
	printAll(t, cases)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	fixture := tfPrintedFile{
		Comment: "Shared by the Go printer (internal/insights/ascode, print_terraform.go) and the provider test terraform/provider/internal/provider/printed_fixture_test.go. Each terraform text is the printed HCL for its json: the Go test checks the text, and the provider test runs it through terraform fmt, applies it against the in-memory server, and compares each document the server stores with json. Regenerate with: go test ./internal/insights/ascode -run TestTerraformPrintedFixture -args -update",
		Cases:   cases,
	}
	if err := enc.Encode(fixture); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tfPrintedPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// printAll fills in the Terraform text of each case from its document.
func printAll(t *testing.T, cases []tfPrintedCase) {
	t.Helper()
	for i := range cases {
		printed, err := Print(cases[i].JSON, FormatTerraform)
		if err != nil {
			t.Fatalf("%s: %v", cases[i].Name, err)
		}
		cases[i].Terraform = string(printed)
	}
}

// tfSchemaPath is the published schema of a dashboard, which the printer's covered keys must match.
const tfSchemaPath = conformanceDir + "/../dashboard.schema.json"

// TestTerraformCoversEverySchemaKey is the drift guard: a top-level or widget property the schema has that the printer
// does not cover fails here, so the printer and the provider cannot drift apart silently. It also fails the other way.
func TestTerraformCoversEverySchemaKey(t *testing.T) {
	data, err := os.ReadFile(tfSchemaPath)
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]struct {
			Items struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"items"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	compare := func(where string, covered map[string]bool, props map[string]json.RawMessage) {
		t.Helper()
		for key := range props {
			if !covered[key] {
				t.Errorf("%s: the schema has %q, which the Terraform printer does not cover", where, key)
			}
		}
		for key := range covered {
			if _, ok := props[key]; !ok {
				t.Errorf("%s: the Terraform printer covers %q, which the schema does not have", where, key)
			}
		}
	}
	topProps := map[string]json.RawMessage{}
	for key := range schema.Properties {
		topProps[key] = nil
	}
	compare("top level", tfCoveredTopKeys(), topProps)
	compare("widget", tfCoveredWidgetKeys(), schema.Properties["widgets"].Items.Properties)
}

func TestTerraformResourceNames(t *testing.T) {
	cases := map[string]string{
		"checkout-health": "checkout_health",
		"Checkout.Health": "checkout_health",
		"2024-report":     "d_2024_report",
		"_private":        "_private",
		"a b/c":           "a_b_c",
		"ünïcode":         "_n_code",
	}
	for in, want := range cases {
		if got := tfResourceName(in); got != want {
			t.Fatalf("tfResourceName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTerraformNamesCountCollisions(t *testing.T) {
	names := newTFNames()
	got := []string{
		names.claim(tfDashboardType, "a-b"),
		names.claim(tfDashboardType, "a_b"),
		names.claim(tfDashboardType, "A-B"),
		names.claim(tfSavedQueryType, "a_b"),
	}
	want := []string{"a_b", "a_b_2", "a_b_3", "a_b"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("names %v, want %v", got, want)
		}
	}
}

func TestTerraformStringsAreEscaped(t *testing.T) {
	cases := map[string]string{
		"a${x}":      `"a$${x}"`,
		"a%{x}":      `"a%%{x}"`,
		"$${x}":      `"$$${x}"`,
		"%%{x}":      `"%%%{x}"`,
		`say "hi"`:   `"say \"hi\""`,
		`a\b`:        `"a\\b"`,
		"a\nb\tc\rd": `"a\nb\tc\rd"`,
		"\x01":       `"\u0001"`,
		" ":          "\" \"",
		"it's `x`":   "\"it's `x`\"",
	}
	for in, want := range cases {
		if got := hclString(in); got != want {
			t.Fatalf("hclString(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestTerraformKeysAreQuotedWhenNeeded(t *testing.T) {
	cases := map[string]string{
		"title":   "title",
		"_x9":     "_x9",
		"a-b":     `"a-b"`,
		"1st":     `"1st"`,
		"a b":     `"a b"`,
		"for":     `"for"`,
		"if":      `"if"`,
		"endfor":  `"endfor"`,
		"null":    `"null"`,
		"$x":      `"$x"`,
		"":        `""`,
		"a${b}":   `"a$${b}"`,
		"default": "default",
	}
	for in, want := range cases {
		if got := hclKey(in); got != want {
			t.Fatalf("hclKey(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestTerraformFallsBackToTheWholeDocument(t *testing.T) {
	cases := map[string]string{
		"a layout that is not whole numbers": `{"schemaVersion":1,"id":"x","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"a","layout":{"x":0,"y":0,"w":6.5,"h":2}}]}`,
		"a layout with another key":          `{"schemaVersion":1,"id":"x","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"a","layout":{"x":0,"y":0,"w":6,"h":2,"z":1}}]}`,
		"a covered scalar of another type":   `{"schemaVersion":1,"id":"x","title":5,"timeRange":"1h","refreshInterval":30,"widgets":[]}`,
		"a whole number written as a float":  `{"schemaVersion":1,"id":"x","timeRange":"1h","refreshInterval":30.0,"widgets":[]}`,
		"widgets that are not a list":        `{"schemaVersion":1,"id":"x","timeRange":"1h","widgets":{}}`,
		"another schema version":             `{"schemaVersion":2,"id":"x","timeRange":"1h","widgets":[]}`,
	}
	for name, doc := range cases {
		got, err := Print(json.RawMessage(doc), FormatTerraform)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(string(got), "\n  document = jsonencode({\n") {
			t.Fatalf("%s: not written as a whole document:\n%s", name, got)
		}
		if strings.Contains(string(got), "widget {") {
			t.Fatalf("%s: a fallback dashboard has a widget block:\n%s", name, got)
		}
	}
}

func TestTerraformBundlePrintsSavedQueriesThenDashboards(t *testing.T) {
	bundle := `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,"dashboards":[` + tsCleanDashboard + `],"savedQueries":[` + tsSavedQueryJSON + `]}`
	got, err := Print(json.RawMessage(bundle), FormatTerraform)
	if err != nil {
		t.Fatal(err)
	}
	text := string(got)
	query := strings.Index(text, `resource "paprika_insights_saved_query" "requests" {`)
	dashboard := strings.Index(text, `resource "paprika_insights_dashboard" "clean" {`)
	if query < 0 || dashboard < 0 || query > dashboard {
		t.Fatalf("the bundle does not print its saved query, then its dashboard:\n%s", text)
	}
	if !strings.Contains(text, "}\n\nresource ") {
		t.Fatalf("resources are not separated by one blank line:\n%s", text)
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "provider ") || strings.HasPrefix(line, "terraform ") {
			t.Fatalf("the output holds a provider or terraform block:\n%s", text)
		}
	}
}

func TestTerraformWidgetIsOneWidgetBlock(t *testing.T) {
	widget := json.RawMessage(`{"id":"a","title":"A","type":"stat","providerId":"prometheus","query":"up","unit":"req/s","layout":{"x":0,"y":0,"w":6,"h":4}}`)
	got, err := PrintWidget(widget, FormatTerraform)
	if err != nil {
		t.Fatal(err)
	}
	want := "widget {\n  id       = \"a\"\n  title    = \"A\"\n  type     = \"stat\"\n  provider = \"prometheus\"\n  query    = \"up\"\n  unit     = \"req/s\"\n  layout   = { x = 0, y = 0, w = 6, h = 4 }\n}\n"
	if string(got) != want {
		t.Fatalf("printed\n%s\nwant\n%s", got, want)
	}
}

func TestTerraformLayoutBreaksOnlyWhenTheLineIsFull(t *testing.T) {
	// A flat options object holding scalars fits in the line, so it stays on one line.
	fits := `{"schemaVersion":1,"id":"x","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"a","type":"stat","providerId":"p","query":"up","options":{"decimals":1,"showSparkline":true},"layout":{"x":0,"y":0,"w":6,"h":2}}]}`
	got, err := Print(json.RawMessage(fits), FormatTerraform)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `options  = jsonencode({ decimals = 1, showSparkline = true })`) {
		t.Fatalf("a short flat value was broken:\n%s", got)
	}
	// The same object with a long string runs past 100 columns, so its entries go one to a line.
	long := strings.Repeat("abcdefghij", 10)
	broken := fmt.Sprintf(`{"schemaVersion":1,"id":"x","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"a","type":"stat","providerId":"p","query":"up","options":{"decimals":1,"label":"%s"},"layout":{"x":0,"y":0,"w":6,"h":2}}]}`, long)
	got, err = Print(json.RawMessage(broken), FormatTerraform)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "    options = jsonencode({\n      decimals = 1\n      label    = \""+long+"\"\n    })\n") {
		t.Fatalf("a long value was not broken one entry to a line:\n%s", got)
	}
	for _, line := range strings.Split(string(got), "\n") {
		if n := len([]rune(line)); n > tfLineWidth && !strings.Contains(line, long) {
			t.Fatalf("a line is %d columns: %q", n, line)
		}
	}
}

func TestTerraformIsNotReadAsASource(t *testing.T) {
	if _, err := ParseSource("x.tf", []byte(tsCleanDashboard), FormatTerraform); err == nil || !strings.Contains(err.Error(), "terraform apply") {
		t.Fatalf("ParseSource on Terraform: %v", err)
	}
	if format, ok := FormatForPath("main.TF"); !ok || format != FormatTerraform {
		t.Fatalf("FormatForPath(.tf) = %q, %v", format, ok)
	}
	if err := TerraformSourceError("dir/main.tf"); err == nil || !strings.Contains(err.Error(), "does not read them") {
		t.Fatalf("TerraformSourceError: %v", err)
	}
	if err := TerraformSourceError("dashboard.json"); err != nil {
		t.Fatalf("a json file is not refused: %v", err)
	}
}

func TestParseFormatAcceptsTerraform(t *testing.T) {
	for _, name := range []string{"terraform", "tf", "hcl"} {
		if got, err := ParseFormat(name); err != nil || got != FormatTerraform {
			t.Fatalf("ParseFormat(%q) = %q, %v", name, got, err)
		}
	}
}

// TestTerraformCorpusOut writes every starter and catalogue document as a Terraform fixture, for the provider's
// corpus run. It does nothing unless ASCODE_TERRAFORM_CORPUS_OUT names the file to write.
func TestTerraformCorpusOut(t *testing.T) {
	out := os.Getenv(tfCorpusEnv)
	if out == "" {
		t.Skipf("set %s to write every starter and catalogue document as a Terraform fixture", tfCorpusEnv)
	}
	cases := terraformCorpus(t)
	printAll(t, cases)
	dashboards, fallback := 0, 0
	for _, c := range cases {
		if !strings.Contains(c.Terraform, `resource "paprika_insights_dashboard"`) {
			continue
		}
		dashboards++
		if strings.Contains(c.Terraform, "\n  document = jsonencode(") {
			fallback++
		}
	}
	t.Logf("corpus: %d documents printed (%d dashboards, %d of them in the document form)", len(cases), dashboards, fallback)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(tfPrintedFile{Comment: "The starter and catalogue corpus, printed by TestTerraformCorpusOut.", Cases: cases}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, buf.Bytes(), 0o600); err != nil { //nolint:gosec // The test writes the file the environment names.
		t.Fatal(err)
	}
}

// terraformCorpus lists the starters, then each catalogue entry's sample and live documents, one case per document.
func terraformCorpus(t *testing.T) []tfPrintedCase {
	t.Helper()
	var cases []tfPrintedCase
	for _, path := range mustGlob(t, "../starters/*.json") {
		data, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, tfPrintedCase{Name: "starter/" + strings.TrimSuffix(filepath.Base(path), ".json"), JSON: compactJSON(t, data)})
	}
	data, err := os.ReadFile("../../../ui/packages/insights/src/repository-examples/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog []struct {
		ID     string          `json:"id"`
		Sample json.RawMessage `json:"sample"`
		Live   json.RawMessage `json:"live"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	for _, entry := range catalog {
		for _, part := range []struct {
			name   string
			bundle json.RawMessage
		}{{"sample", entry.Sample}, {"live", entry.Live}} {
			if len(part.bundle) == 0 {
				continue
			}
			var b struct {
				Dashboards   []json.RawMessage `json:"dashboards"`
				SavedQueries []json.RawMessage `json:"savedQueries"`
			}
			if err := json.Unmarshal(part.bundle, &b); err != nil {
				t.Fatal(err)
			}
			for i, d := range b.Dashboards {
				cases = append(cases, tfPrintedCase{Name: fmt.Sprintf("catalogue/%s/%s/dashboard-%d", entry.ID, part.name, i), JSON: compactJSON(t, d)})
			}
			for i, q := range b.SavedQueries {
				cases = append(cases, tfPrintedCase{Name: fmt.Sprintf("catalogue/%s/%s/saved-query-%d", entry.ID, part.name, i), JSON: compactJSON(t, q)})
			}
		}
	}
	return cases
}
