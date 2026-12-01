package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/benebsworth/paprika/internal/insights/ascode"
)

// corpusDocument is one starter, catalogue dashboard or catalogue saved query, as JSON.
type corpusDocument struct {
	name  string
	doc   json.RawMessage
	query bool
}

// TestSynthRoundTripsTheCorpus prints every starter and every catalogue document as a TypeScript program, runs each
// program through synth, and compares the document it gives back with the one printed. It runs Node once per
// document, so it is gated on ASCODE_FULL_ROUNDTRIP=1.
func TestSynthRoundTripsTheCorpus(t *testing.T) {
	if os.Getenv("ASCODE_FULL_ROUNDTRIP") != "1" {
		t.Skip("set ASCODE_FULL_ROUNDTRIP=1 to run every starter and catalogue document through synth")
	}
	requireSynthNode(t)
	indexPath, err := filepath.Abs("../../sdk/typescript/src/index.ts")
	if err != nil {
		t.Fatal(err)
	}
	docs := corpusDocuments(t)
	dir := t.TempDir()
	passed, failed := 0, 0
	for i, doc := range docs {
		if err := roundTripOne(dir, i, indexPath, doc); err != nil {
			failed++
			t.Errorf("%s: %v", doc.name, err)
			continue
		}
		passed++
	}
	t.Logf("corpus: %d documents, %d passed, %d failed", len(docs), passed, failed)
	if failed > 0 {
		t.Fatalf("%d of %d documents did not round-trip through synth", failed, len(docs))
	}
}

// roundTripOne prints one document, writes its program with the package's absolute path, synthesises it, and compares.
func roundTripOne(dir string, index int, indexPath string, doc corpusDocument) error {
	printed, err := ascode.Print(doc.doc, ascode.FormatTypeScript)
	if err != nil {
		return fmt.Errorf("print: %w", err)
	}
	program := strings.Replace(string(printed), `"@paprika/insights"`, strconv.Quote(indexPath), 1)
	file := filepath.Join(dir, fmt.Sprintf("doc-%03d.ts", index))
	if err = os.WriteFile(file, []byte(program), 0o600); err != nil {
		return err
	}
	set, err := synthesise(context.Background(), file)
	if err != nil {
		return fmt.Errorf("synth: %w", err)
	}
	items := set.Dashboards
	if doc.query {
		items = set.SavedQueries
	}
	if len(items) != 1 || len(set.Dashboards)+len(set.SavedQueries) != 1 {
		return fmt.Errorf("synth gave %d dashboards and %d saved queries, want one document", len(set.Dashboards), len(set.SavedQueries))
	}
	return sameDocumentValue(items[0].Document, doc.doc)
}

// sameDocumentValue fails unless both are the same JSON value.
func sameDocumentValue(got, want json.RawMessage) error {
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		return fmt.Errorf("synth output is not JSON: %w", err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		return fmt.Errorf("document is not JSON: %w", err)
	}
	if !reflect.DeepEqual(g, w) {
		return fmt.Errorf("the document changed through synth\n got: %s\nwant: %s", got, want)
	}
	return nil
}

// corpusDocuments lists the starters, then each catalogue entry's sample and live dashboards and saved queries.
func corpusDocuments(t *testing.T) []corpusDocument {
	t.Helper()
	docs := make([]corpusDocument, 0, 512)
	starters, err := filepath.Glob("../../internal/insights/starters/*.json")
	if err != nil || len(starters) == 0 {
		t.Fatalf("no starters: %v", err)
	}
	for _, path := range starters {
		data, readErr := os.ReadFile(filepath.Clean(path))
		if readErr != nil {
			t.Fatal(readErr)
		}
		docs = append(docs, corpusDocument{name: path, doc: compactCorpus(t, data), query: isSavedQuery(t, data)})
	}
	data, err := os.ReadFile("../../ui/src/features/insights/repository-examples/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog []struct {
		ID     string          `json:"id"`
		Live   json.RawMessage `json:"live"`
		Sample json.RawMessage `json:"sample"`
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
			docs = append(docs, bundleDocuments(t, entry.ID+" "+part.name, part.bundle)...)
		}
	}
	return docs
}

// bundleDocuments lists a catalogue bundle's dashboards and saved queries, in order.
func bundleDocuments(t *testing.T, name string, bundle json.RawMessage) []corpusDocument {
	t.Helper()
	var b struct {
		Dashboards   []json.RawMessage `json:"dashboards"`
		SavedQueries []json.RawMessage `json:"savedQueries"`
	}
	if err := json.Unmarshal(bundle, &b); err != nil {
		t.Fatal(err)
	}
	docs := make([]corpusDocument, 0, len(b.Dashboards)+len(b.SavedQueries))
	for i, d := range b.Dashboards {
		docs = append(docs, corpusDocument{name: fmt.Sprintf("%s dashboard %d", name, i), doc: compactCorpus(t, d)})
	}
	for i, q := range b.SavedQueries {
		docs = append(docs, corpusDocument{name: fmt.Sprintf("%s saved query %d", name, i), doc: compactCorpus(t, q), query: true})
	}
	return docs
}

// compactCorpus returns a document as compact JSON with its keys in order.
func compactCorpus(t *testing.T, data []byte) json.RawMessage {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Compact(&buf, data); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// isSavedQuery reports whether a document is a saved query, which has neither widgets nor rows.
func isSavedQuery(t *testing.T, data []byte) bool {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	_, widgets := fields["widgets"]
	_, rows := fields["rows"]
	return !widgets && !rows
}
