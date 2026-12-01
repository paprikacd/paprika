package provider

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// repoFile finds a file of the repository by walking up from the test's directory.
func repoFile(t *testing.T, rel string) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		candidate := filepath.Join(dir, rel)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("%s is not in any directory above the test", rel)
		}
		dir = parent
	}
}

// sortedKeys returns the keys of a set, sorted, for a readable failure message.
func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// TestDocumentKeysMatchTheSchema fails when the published schema has a top-level or widget property the ordered key
// table lacks, or when the table names a key the schema does not have.
func TestDocumentKeysMatchTheSchema(t *testing.T) {
	data, err := os.ReadFile(repoFile(t, filepath.Join("docs", "design", "insights", "dashboard.schema.json")))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Properties map[string]struct {
			Items struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"items"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	topSchema := map[string]bool{}
	for k := range doc.Properties {
		topSchema[k] = true
	}
	widgetSchema := map[string]bool{}
	for k := range doc.Properties["widgets"].Items.Properties {
		widgetSchema[k] = true
	}
	compare := func(where string, table []string, schemaKeys map[string]bool) {
		t.Helper()
		set := keySet(table)
		if len(set) != len(table) {
			t.Fatalf("%s: the ordered table repeats a key", where)
		}
		for _, k := range sortedKeys(schemaKeys) {
			if !set[k] {
				t.Errorf("%s: the schema has %q, which the ordered table lacks; the typed form must learn it", where, k)
			}
		}
		for _, k := range table {
			if !schemaKeys[k] {
				t.Errorf("%s: the ordered table names %q, which the schema lacks", where, k)
			}
		}
	}
	compare("top level", documentTopKeys, topSchema)
	compare("widget", documentWidgetKeys, widgetSchema)
}

// TestTypedAttributesAreInTheOrderedTable fails when a typed attribute writes a key the ordered table does not place,
// since such a key would be silently dropped from the document.
func TestTypedAttributesAreInTheOrderedTable(t *testing.T) {
	top := keySet(documentTopKeys)
	for _, m := range []map[string]string{topStringAttrs, topIntAttrs, topJSONAttrs} {
		for _, key := range m {
			if !top[key] {
				t.Errorf("the top-level key %q is typed but not in the ordered table", key)
			}
		}
	}
	widget := keySet(documentWidgetKeys)
	for _, m := range []map[string]string{widgetStringAttrs, widgetJSONAttrs} {
		for _, key := range m {
			if !widget[key] {
				t.Errorf("the widget key %q is typed but not in the ordered table", key)
			}
		}
	}
	if !widget["layout"] {
		t.Error("the widget key layout is not in the ordered table")
	}
}

// TestTypedDocumentWritesKeysInSchemaOrder checks the order of the written document: the typed keys in the schema's
// order, then the extra keys in the order written, with each free-form value's own text kept.
func TestTypedDocumentWritesKeysInSchemaOrder(t *testing.T) {
	attrs := memAttrs{}
	for _, n := range typedAttributeNames() {
		attrs[n] = nil
	}
	source := `{"widgets":[{"layout":{"h":2,"w":6,"y":0,"x":0},"type":"stat","providerId":"prom-main","id":"requests","options":{"decimals":1,"showSparkline":true},"unit":"req/s","title":"Request rate","query":"sum(rate(http_requests_total[5m]))"}],"refreshInterval":30,"timeRange":"6h","title":"Checkout health","id":"checkout-health","schemaVersion":1,"description":"d"}`
	if err := setTypedFromDocument(context.Background(), attrs, []byte(source)); err != nil {
		t.Fatal(err)
	}
	attrs[extraAttribute] = NewJSONValue(`{"zeta":1,"alpha":{"y":2,"x":1}}`)
	got, err := buildTypedDocument(context.Background(), attrs)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"schemaVersion":1,"id":"checkout-health","title":"Checkout health","description":"d","timeRange":"6h","refreshInterval":30,"widgets":[{"id":"requests","title":"Request rate","type":"stat","providerId":"prom-main","query":"sum(rate(http_requests_total[5m]))","unit":"req/s","options":{"decimals":1,"showSparkline":true},"layout":{"x":0,"y":0,"w":6,"h":2}}],"zeta":1,"alpha":{"y":2,"x":1}}`
	if got != want {
		t.Fatalf("the document is not in schema order\n got: %s\nwant: %s", got, want)
	}
}

// TestAdoptHintNamesThisResource adds the second sentence to both ownership refusals that ask for adopt, and leaves
// every other message alone.
func TestAdoptHintNamesThisResource(t *testing.T) {
	cases := map[string]string{
		"this dashboard exists and is not managed; adopt it to take it over":                  "this dashboard exists and is not managed; adopt it to take it over. Set adopt = true on this resource to take it over.",
		"this dashboard is managed by cli from other/repo; adopt it to take it over":          "this dashboard is managed by cli from other/repo; adopt it to take it over. Set adopt = true on this resource to take it over.",
		"this dashboard is managed by terraform from x; change it there, or release it first": "this dashboard is managed by terraform from x; change it there, or release it first",
	}
	for in, want := range cases {
		if got := withAdoptHint(in); got != want {
			t.Errorf("withAdoptHint(%q)\n got: %q\nwant: %q", in, got, want)
		}
	}
}
