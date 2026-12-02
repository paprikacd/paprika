package ascode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// maxDashboardBytes is the size of one dashboard as compact JSON, as the console and the server bound it.
	maxDashboardBytes = 256 << 10
	// maxSavedQueriesPerBundle is the most saved queries one bundle may hold, as the console refuses more.
	maxSavedQueriesPerBundle = 256
	// maxSourceFileBytes bounds one file read from disk.
	maxSourceFileBytes = 16 << 20
	bundleKind         = "PaprikaDashboardLibrary"
)

// Item is one saved document read from a source. Origin names where it came from: the
// file path as given, with " (document N)" for a YAML stream of several documents, "[N]"
// for a list position (counted from 0), and " dashboards[N]" for a bundle's dashboards.
// Document is compact JSON with its keys in source order.
type Item struct {
	ID       string
	Origin   string
	Document json.RawMessage
}

// Set is the saved documents read from one or more sources.
type Set struct {
	Dashboards   []Item
	SavedQueries []Item
}

// Envelope writes the set as one bundle, the envelope the console writes and reads.
func (s Set) Envelope() json.RawMessage {
	var buf bytes.Buffer
	buf.WriteString(`{"kind":"` + bundleKind + `","schemaVersion":1,"dashboards":[`)
	writeItems(&buf, s.Dashboards)
	buf.WriteString(`],"savedQueries":[`)
	writeItems(&buf, s.SavedQueries)
	buf.WriteString("]}")
	return buf.Bytes()
}

func writeItems(buf *bytes.Buffer, items []Item) {
	for i, item := range items {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(item.Document)
	}
}

// FormatForPath reports the data form a file's extension names.
func FormatForPath(path string) (Format, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		return FormatJSON, true
	case ".yaml", ".yml":
		return FormatYAML, true
	case ".tf":
		return FormatTerraform, true
	}
	return "", false
}

// ParseSource reads the dashboards and saved queries in one source. The source is one
// dashboard, one bundle, a list of either, or in YAML several documents of those. Rows
// are compiled. Nothing is checked beyond what reading needs: the caller checks each
// document with insights.CheckDocument and insights.CheckSavedQuery.
func ParseSource(origin string, data []byte, format Format) (Set, error) {
	parts, err := sourceParts(origin, data, format)
	if err != nil {
		return Set{}, err
	}
	var set Set
	for _, part := range parts {
		if err := addValue(&set, part.name, part.value); err != nil {
			return Set{}, err
		}
	}
	return set, nil
}

// sourcePart is one top-level value of a source, with the origin name it is reported under.
type sourcePart struct {
	name  string
	value json.RawMessage
}

// sourceParts splits a source into its top-level values. A YAML stream is read one
// document at a time, so a broken document is named by its number.
func sourceParts(origin string, data []byte, format Format) ([]sourcePart, error) {
	if format == FormatJSON {
		if !json.Valid(bytes.TrimSpace(data)) {
			return nil, fmt.Errorf("%s: not valid JSON", origin)
		}
		return []sourcePart{{name: origin, value: json.RawMessage(bytes.TrimSpace(data))}}, nil
	}
	if format == FormatTypeScript {
		return nil, fmt.Errorf("%s: %s", origin, tsSourceAdvice)
	}
	if format == FormatTerraform {
		return nil, fmt.Errorf("%s: %s", origin, tfSourceAdvice)
	}
	if format != FormatYAML {
		return nil, fmt.Errorf("%s: unknown format %q", origin, format)
	}
	values, err := yamlDocuments(origin, data)
	if err != nil {
		return nil, err
	}
	parts := make([]sourcePart, 0, len(values))
	for i, value := range values {
		name := origin
		if len(values) > 1 {
			name = fmt.Sprintf("%s (document %d)", origin, i+1)
		}
		parts = append(parts, sourcePart{name: name, value: value})
	}
	return parts, nil
}

// yamlDocuments reads each YAML document in the stream. An error names the document.
func yamlDocuments(origin string, data []byte) ([]json.RawMessage, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var out []json.RawMessage
	for number := 1; ; number++ {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s (document %d): yaml: %w", origin, number, err)
		}
		var buf bytes.Buffer
		if err := writeNode(&buf, &doc); err != nil {
			return nil, fmt.Errorf("%s (document %d): %w", origin, number, err)
		}
		out = append(out, json.RawMessage(buf.Bytes()))
	}
	if len(out) == 0 {
		out = append(out, json.RawMessage("null"))
	}
	return out, nil
}

// addValue reads one top-level value: a bundle, a list whose elements are dashboards or
// bundles, or one dashboard.
func addValue(set *Set, name string, value json.RawMessage) error {
	fields, isObject := objectFields(value)
	if isObject {
		return addObject(set, name, value, fields)
	}
	if !bytes.HasPrefix(value, []byte("[")) {
		return fmt.Errorf("%s: a dashboard or a bundle must be a JSON object", name)
	}
	var elements []json.RawMessage
	if err := json.Unmarshal(value, &elements); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	for i, element := range elements {
		elementName := fmt.Sprintf("%s[%d]", name, i)
		fields, isObject := objectFields(element)
		if !isObject {
			return fmt.Errorf("%s: a dashboard or a bundle must be a JSON object", elementName)
		}
		if err := addObject(set, elementName, element, fields); err != nil {
			return err
		}
	}
	return nil
}

// addObject reads an object that is a bundle or a dashboard.
func addObject(set *Set, name string, value json.RawMessage, fields map[string]json.RawMessage) error {
	if isBundle(fields) {
		return addBundle(set, name, fields)
	}
	return addDashboardTo(set, name, value)
}

// objectFields reads a value's member names when it is a JSON object. The map is only read.
func objectFields(value json.RawMessage) (map[string]json.RawMessage, bool) {
	var fields map[string]json.RawMessage
	if !bytes.HasPrefix(value, []byte("{")) || json.Unmarshal(value, &fields) != nil {
		return nil, false
	}
	return fields, true
}

// isBundle reports whether an object is the bundle envelope, by its kind.
func isBundle(fields map[string]json.RawMessage) bool {
	var kind string
	return json.Unmarshal(fields["kind"], &kind) == nil && kind == bundleKind
}

// addBundle reads an envelope, refusing what the console refuses: any key but the four it
// writes, a schemaVersion other than 1, dashboards that are not a list, and more than 256
// saved queries.
func addBundle(set *Set, name string, fields map[string]json.RawMessage) error {
	if err := checkBundleEnvelope(name, fields); err != nil {
		return err
	}
	dashboards, err := bundleList(name, "dashboards", fields["dashboards"])
	if err != nil {
		return err
	}
	for i, dashboard := range dashboards {
		if err := addDashboardTo(set, fmt.Sprintf("%s dashboards[%d]", name, i), dashboard); err != nil {
			return err
		}
	}
	if _, present := fields["savedQueries"]; !present {
		return nil
	}
	return addBundleQueries(set, name, fields["savedQueries"])
}

// checkBundleEnvelope refuses an envelope the console refuses: an unknown key or a schemaVersion other than 1.
func checkBundleEnvelope(name string, fields map[string]json.RawMessage) error {
	for key := range fields {
		switch key {
		case "kind", "schemaVersion", "dashboards", "savedQueries":
		default:
			return fmt.Errorf("%s: bundle has an unknown key %q", name, key)
		}
	}
	var version float64
	if json.Unmarshal(fields["schemaVersion"], &version) != nil || version != 1 {
		return fmt.Errorf("%s: bundle schemaVersion must be 1", name)
	}
	return nil
}

// addBundleQueries reads a bundle's saved queries, at most 256 of them.
func addBundleQueries(set *Set, name string, raw json.RawMessage) error {
	queries, err := bundleList(name, "savedQueries", raw)
	if err != nil {
		return err
	}
	if len(queries) > maxSavedQueriesPerBundle {
		return fmt.Errorf("%s: a bundle holds at most %d saved queries", name, maxSavedQueriesPerBundle)
	}
	for i, query := range queries {
		if err := addSavedQueryTo(set, fmt.Sprintf("%s savedQueries[%d]", name, i), query); err != nil {
			return err
		}
	}
	return nil
}

// bundleList reads a bundle member that must be a JSON array.
func bundleList(name, member string, raw json.RawMessage) ([]json.RawMessage, error) {
	if !bytes.HasPrefix(raw, []byte("[")) {
		return nil, fmt.Errorf("%s: bundle %s must be a list", name, member)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return items, nil
}

// addDashboardTo compiles rows, compacts a dashboard, bounds its size and adds it.
func addDashboardTo(set *Set, name string, value json.RawMessage) error {
	item, err := newItem(name, value)
	if err != nil {
		return err
	}
	return set.addDashboard(item)
}

// addSavedQueryTo compacts a saved query and adds it.
func addSavedQueryTo(set *Set, name string, value json.RawMessage) error {
	item, err := newItem(name, value)
	if err != nil {
		return err
	}
	return set.addSavedQuery(item)
}

// newItem reads a document's id and returns it compact, after compiling its rows. Keys
// keep their order: CompileRows and json.Compact both keep the bytes of every member.
func newItem(name string, value json.RawMessage) (Item, error) {
	compiled, err := CompileRows(value)
	if err != nil {
		return Item{}, fmt.Errorf("%s: %w", name, err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, compiled); err != nil {
		return Item{}, fmt.Errorf("%s: %w", name, err)
	}
	fields, _ := objectFields(compact.Bytes())
	var id string
	if err := json.Unmarshal(fields["id"], &id); err != nil || id == "" {
		return Item{}, fmt.Errorf("%s: id must be a non-empty string", name)
	}
	return Item{ID: id, Origin: name, Document: compact.Bytes()}, nil
}

// addDashboard adds a dashboard, refusing one over 256 KiB and one whose id another
// source already gave.
func (s *Set) addDashboard(item Item) error {
	if len(item.Document) > maxDashboardBytes {
		return fmt.Errorf("%s: a dashboard must be at most 256 KiB as compact JSON", item.Origin)
	}
	if other := findItem(s.Dashboards, item.ID); other != nil {
		return fmt.Errorf("dashboard id %q is defined by %s and %s", item.ID, other.Origin, item.Origin)
	}
	s.Dashboards = append(s.Dashboards, item)
	return nil
}

// addSavedQuery adds a saved query, refusing one whose id another source already gave.
func (s *Set) addSavedQuery(item Item) error {
	if other := findItem(s.SavedQueries, item.ID); other != nil {
		return fmt.Errorf("saved query id %q is defined by %s and %s", item.ID, other.Origin, item.Origin)
	}
	s.SavedQueries = append(s.SavedQueries, item)
	return nil
}

func findItem(items []Item, id string) *Item {
	for i := range items {
		if items[i].ID == id {
			return &items[i]
		}
	}
	return nil
}

// ReadPaths reads files and directories into one set. A directory is read recursively for
// .json, .yaml and .yml files in name order; any other file must have one of those
// extensions when it is named directly.
func ReadPaths(paths []string) (Set, error) {
	var total Set
	for _, path := range paths {
		found, err := readPath(path)
		if err != nil {
			return Set{}, err
		}
		for _, item := range found.Dashboards {
			if err := total.addDashboard(item); err != nil {
				return Set{}, err
			}
		}
		for _, item := range found.SavedQueries {
			if err := total.addSavedQuery(item); err != nil {
				return Set{}, err
			}
		}
	}
	return total, nil
}

func readPath(path string) (Set, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Set{}, fmt.Errorf("read %s: %w", path, err)
	}
	if !info.IsDir() {
		return readFile(path)
	}
	var total Set
	err = filepath.WalkDir(path, func(p string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if format, ok := FormatForPath(p); !ok || format == FormatTerraform {
			return nil
		}
		found, readErr := readFile(p)
		if readErr != nil {
			return readErr
		}
		return mergeSet(&total, found)
	})
	if err != nil {
		return Set{}, fmt.Errorf("read directory %s: %w", path, err)
	}
	return total, nil
}

func mergeSet(total *Set, found Set) error {
	for _, item := range found.Dashboards {
		if err := total.addDashboard(item); err != nil {
			return err
		}
	}
	for _, item := range found.SavedQueries {
		if err := total.addSavedQuery(item); err != nil {
			return err
		}
	}
	return nil
}

// readFile reads one source file, bounded in size, and parses it by its extension.
func readFile(path string) (Set, error) {
	if err := TypeScriptSourceError(path); err != nil {
		return Set{}, err
	}
	if err := TerraformSourceError(path); err != nil {
		return Set{}, err
	}
	format, ok := FormatForPath(path)
	if !ok {
		return Set{}, fmt.Errorf("%s: unsupported file type; use .json, .yaml or .yml", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return Set{}, fmt.Errorf("read %s: %w", path, err)
	}
	if info.Size() > maxSourceFileBytes {
		return Set{}, fmt.Errorf("%s: file exceeds the source size limit", path)
	}
	data, err := os.ReadFile(path) //nolint:gosec // The operator names the sources on the command line.
	if err != nil {
		return Set{}, fmt.Errorf("read %s: %w", path, err)
	}
	return ParseSource(path, data, format)
}
