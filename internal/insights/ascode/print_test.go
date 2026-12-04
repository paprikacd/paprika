package ascode

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// update rewrites goYaml in yaml-printed.json: go test -run TestYAMLPrintedFixture -args -update
var update = flag.Bool("update", false, "rewrite goYaml in the printed YAML fixture")

type printedFile struct {
	Comment string        `json:"$comment"`
	Cases   []printedCase `json:"cases"`
}

type printedCase struct {
	Name        string          `json:"name"`
	JSON        json.RawMessage `json:"json"`
	GoYAML      string          `json:"goYaml"`
	ConsoleYAML string          `json:"consoleYaml"`
}

func TestYAMLPrintedFixture(t *testing.T) {
	path := conformanceDir + "/yaml-printed.json"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fixture printedFile
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for i := range fixture.Cases {
		c := &fixture.Cases[i]
		t.Run(c.Name, func(t *testing.T) {
			got, err := Print(c.JSON, FormatYAML)
			if err != nil {
				t.Fatal(err)
			}
			if *update {
				c.GoYAML = string(got)
				return
			}
			if string(got) != c.GoYAML {
				t.Fatalf("printed\n%s\nwant\n%s", got, c.GoYAML)
			}
			back, err := YAMLDocumentToJSON([]byte(c.GoYAML))
			if err != nil {
				t.Fatalf("goYaml does not read: %v", err)
			}
			assertSameJSON(t, back, c.JSON)
			if c.ConsoleYAML == "" {
				t.Fatal("consoleYaml is empty: run the console test with UPDATE_CONFORMANCE=1")
			}
			consoleBack, err := YAMLDocumentToJSON([]byte(c.ConsoleYAML))
			if err != nil {
				t.Fatalf("consoleYaml does not read: %v", err)
			}
			assertSameJSON(t, consoleBack, c.JSON)
		})
	}
	if *update {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(fixture); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPrintRoundTripsEveryDocument(t *testing.T) {
	starters, err := filepath.Glob("../starters/*.json")
	if err != nil || len(starters) == 0 {
		t.Fatalf("no starters: %v", err)
	}
	docs := make([]json.RawMessage, 0, len(starters))
	for _, path := range starters {
		data, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, data)
	}
	docs = append(docs, catalogDocuments(t)...)
	for _, doc := range docs {
		for _, format := range []Format{FormatJSON, FormatYAML} {
			printed, err := Print(doc, format)
			if err != nil {
				t.Fatalf("%s: %v", format, err)
			}
			back := printed
			if format == FormatYAML {
				back, err = YAMLDocumentToJSON(printed)
				if err != nil {
					t.Fatalf("%s does not read back: %v\n%s", format, err, printed)
				}
			}
			assertSameJSON(t, back, doc)
		}
	}
}

// catalogDocuments returns each dashboard and saved query in the example catalogue,
// in both its sample and its live bundle.
func catalogDocuments(t *testing.T) []json.RawMessage {
	t.Helper()
	data, err := os.ReadFile("../../../ui/packages/insights/src/repository-examples/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog []struct {
		Sample json.RawMessage `json:"sample"`
		Live   json.RawMessage `json:"live"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	docs := []json.RawMessage{}
	for _, entry := range catalog {
		for _, bundle := range []json.RawMessage{entry.Sample, entry.Live} {
			if len(bundle) == 0 {
				continue
			}
			var b struct {
				Dashboards   []json.RawMessage `json:"dashboards"`
				SavedQueries []json.RawMessage `json:"savedQueries"`
			}
			if err := json.Unmarshal(bundle, &b); err != nil {
				t.Fatal(err)
			}
			docs = append(docs, b.Dashboards...)
			docs = append(docs, b.SavedQueries...)
		}
	}
	if len(docs) == 0 {
		t.Fatal("the catalogue holds no documents")
	}
	return docs
}

func TestPrintNeverWraps(t *testing.T) {
	sentence := strings.TrimSpace(strings.Repeat("checkout error ratio by region, ", 12)) + " done"
	for _, value := range []string{sentence, " " + sentence} {
		doc, err := json.Marshal(map[string]string{"value": value})
		if err != nil {
			t.Fatal(err)
		}
		out, err := Print(doc, FormatYAML)
		if err != nil {
			t.Fatal(err)
		}
		if lines := strings.Count(string(out), "\n"); lines != 1 {
			t.Fatalf("a one-key document printed on %d lines:\n%s", lines, out)
		}
	}
}

func TestPrintJSONKeepsOrderAndEndsWithNewline(t *testing.T) {
	out, err := Print(json.RawMessage(`{"b":1,"a":{"d":2,"c":[3]}}`), FormatJSON)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"b\": 1,\n  \"a\": {\n    \"d\": 2,\n    \"c\": [\n      3\n    ]\n  }\n}\n"
	if string(out) != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
}

func TestParseFormat(t *testing.T) {
	for name, want := range map[string]Format{"json": FormatJSON, "yaml": FormatYAML, "yml": FormatYAML} {
		got, err := ParseFormat(name)
		if err != nil || got != want {
			t.Fatalf("ParseFormat(%q) = %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := ParseFormat("toml"); err == nil {
		t.Fatal("toml is not a format")
	}
}
