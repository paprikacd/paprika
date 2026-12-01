package provider

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// rowsFixtureCase is one case of docs/design/insights/conformance/rows.json.
type rowsFixtureCase struct {
	Name     string          `json:"name"`
	Source   json.RawMessage `json:"source"`
	Document json.RawMessage `json:"document"`
	Refused  string          `json:"refused"`
}

type rowsFixture struct {
	Cases []rowsFixtureCase `json:"cases"`
}

// rowsCompact returns the value as compact JSON, keeping key order and the
// text of every string and number, so two values compare equal only when
// their keys and their bytes match.
func rowsCompact(t *testing.T, value []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := json.Compact(&out, value); err != nil {
		t.Fatalf("json.Compact: %v\n%s", err, value)
	}
	return out.Bytes()
}

func TestRowsConformance(t *testing.T) {
	data, err := os.ReadFile("../../../../docs/design/insights/conformance/rows.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture rowsFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("the fixture holds no cases")
	}
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			got, err := CompileRows(c.Source)
			if c.Refused != "" {
				if err == nil {
					t.Fatalf("want a refusal containing %q, got %s", c.Refused, got)
				}
				if !strings.Contains(err.Error(), c.Refused) {
					t.Fatalf("refusal %q does not contain %q", err.Error(), c.Refused)
				}
				return
			}
			if len(c.Document) == 0 {
				t.Fatal("a case needs either a document or a refused text")
			}
			if err != nil {
				t.Fatalf("CompileRows: %v", err)
			}
			want := rowsCompact(t, c.Document)
			gotCompact := rowsCompact(t, got)
			if !bytes.Equal(gotCompact, want) {
				t.Fatalf("compiled document differs (JSON values and key order must match)\n got: %s\nwant: %s", gotCompact, want)
			}
		})
	}
}

func TestCompileRowsLeavesOtherSourcesUntouched(t *testing.T) {
	sources := []string{
		// Widgets with layouts, span and h keys that rows would give meaning to.
		`{"schemaVersion":1,  "id":"plain", "widgets":[{"id":"a","span":3,"h":9,"layout":{"x":0,"y":0,"w":12,"h":4}}]}`,
		// Odd spacing and escaped text must come back byte for byte.
		"{\n  \"schemaVersion\": 1,\n  \"id\": \"<escaped>\\u00e9\",\n  \"title\": \"a\\tb\",\n  \"widgets\": []\n}",
		// Not an object at all.
		`[1, 2.50, "x"]`,
	}
	for _, source := range sources {
		got, err := CompileRows(json.RawMessage(source))
		if err != nil {
			t.Fatalf("CompileRows(%s): %v", source, err)
		}
		if !bytes.Equal(got, []byte(source)) {
			t.Fatalf("source without rows changed:\n got: %s\nwant: %s", got, source)
		}
	}
}
