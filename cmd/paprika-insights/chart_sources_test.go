package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"testing"

	"github.com/benebsworth/paprika/internal/insights/ascode"
)

// chartSourcesPath is the file the chart browser loads for its TypeScript form. chartSourcesCatalog is the example
// library it is generated from.
const (
	chartSourcesPath    = "../../ui/src/features/insights/chart-browser/chart-sources.generated.json"
	chartSourcesCatalog = "../../ui/src/features/insights/repository-examples/catalog.json"
)

var update = flag.Bool("update", false, "rewrite the generated chart browser sources")

// chartSource is one widget's source in the forms the chart browser shows. Terraform is empty, and left out of the file,
// for a widget the Terraform printer cannot write as a block.
type chartSource struct {
	TypeScript string `json:"typescript"`
	Terraform  string `json:"terraform,omitempty"`
}

// TestChartSourcesAreFresh holds the generated chart browser sources to the example library: every widget of every
// sample dashboard has its TypeScript program and, where the Terraform printer can write it, its Terraform block in the
// file, and nothing else is there. Run with -update to rewrite it.
func TestChartSourcesAreFresh(t *testing.T) {
	want := chartSourcesContent(t)
	if *update {
		if err := os.WriteFile(chartSourcesPath, want, 0o644); err != nil { //nolint:gosec // A committed data file that the browser build reads.
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(chartSourcesPath)
	if err != nil {
		t.Fatalf("read %s: %v; rewrite it with: go test ./cmd/paprika-insights/ -run TestChartSourcesAreFresh -update", chartSourcesPath, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is out of date with %s; rewrite it with: go test ./cmd/paprika-insights/ -run TestChartSourcesAreFresh -update", chartSourcesPath, chartSourcesCatalog)
	}
}

// chartSourcesContent is the generated file: a JSON object keyed by "<dashboard id>/<widget id>", keys sorted, two-space
// indent and a trailing newline.
func chartSourcesContent(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(chartSourcesCatalog)
	if err != nil {
		t.Fatal(err)
	}
	var catalog []struct {
		Sample *struct {
			Dashboards []struct {
				ID      string            `json:"id"`
				Widgets []json.RawMessage `json:"widgets"`
			} `json:"dashboards"`
		} `json:"sample"`
	}
	if err = json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	sources := map[string]chartSource{}
	for _, entry := range catalog {
		if entry.Sample == nil {
			continue
		}
		for _, dashboard := range entry.Sample.Dashboards {
			for _, raw := range dashboard.Widgets {
				var widget struct {
					ID string `json:"id"`
				}
				if err = json.Unmarshal(raw, &widget); err != nil {
					t.Fatal(err)
				}
				program, printErr := ascode.PrintWidget(raw, ascode.FormatTypeScript)
				if printErr != nil {
					t.Fatalf("%s/%s: %v", dashboard.ID, widget.ID, printErr)
				}
				key := dashboard.ID + "/" + widget.ID
				if _, dup := sources[key]; dup {
					t.Fatalf("%s is in the example library twice", key)
				}
				source := chartSource{TypeScript: string(program)}
				// A widget whose layout is not four whole numbers has no Terraform block. The browser says so for it.
				if block, tfErr := ascode.PrintWidget(raw, ascode.FormatTerraform); tfErr == nil {
					source.Terraform = string(block)
				} else {
					t.Logf("%s/%s has no Terraform block: %v", dashboard.ID, widget.ID, tfErr)
				}
				sources[key] = source
			}
		}
	}
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(sources); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
