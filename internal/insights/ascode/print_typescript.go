package ascode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// tsModule is the module a printed program imports its builders from.
const tsModule = "@paprika/insights"

// tsLineWidth is the widest line a printed program writes, when the line can be broken.
const tsLineWidth = 100

// tsImportOrder is the order the import line names the package's exports in.
var tsImportOrder = []string{"Dashboard", "bundle", "savedQuery", "stat", "timeseries", "table", "bar", "heatmap", "traces", "plugin"}

// tsBuilders maps the widget types that have a builder to the builder's name.
var tsBuilders = map[string]bool{"stat": true, "timeseries": true, "table": true, "bar": true, "heatmap": true, "traces": true}

// tsIdentifier is a property name that can be written without quotes.
var tsIdentifier = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// tsReserved are the words a property name may not be written as without quotes.
var tsReserved = map[string]bool{
	"await": true, "break": true, "case": true, "catch": true, "class": true, "const": true, "continue": true,
	"debugger": true, "default": true, "delete": true, "do": true, "else": true, "enum": true, "export": true,
	"extends": true, "false": true, "finally": true, "for": true, "function": true, "if": true, "implements": true,
	"import": true, "in": true, "instanceof": true, "interface": true, "let": true, "new": true, "null": true,
	"package": true, "private": true, "protected": true, "public": true, "return": true, "static": true,
	"super": true, "switch": true, "this": true, "throw": true, "true": true, "try": true, "typeof": true,
	"var": true, "void": true, "while": true, "with": true, "yield": true,
}

// tsSourceAdvice is what a TypeScript file gets where a data form is read: it is run with synth.
const tsSourceAdvice = "TypeScript is run with paprika-insights synth, not read as a data form"

// TypeScriptSourceError reports a TypeScript file named where a data form is read. It returns nil for any other path.
func TypeScriptSourceError(path string) error {
	if strings.EqualFold(filepath.Ext(path), ".ts") {
		return fmt.Errorf("%s: %s", path, tsSourceAdvice)
	}
	return nil
}

// printTypeScript writes one document as a TypeScript program that builds it. A document with widgets or rows is a
// dashboard, a document with kind PaprikaDashboardLibrary is a bundle, and anything else is a saved query.
func printTypeScript(document json.RawMessage) ([]byte, error) {
	root, err := readJSONNode(newNumberDecoder(document))
	if err != nil {
		return nil, err
	}
	expr, err := tsDocument(root)
	if err != nil {
		return nil, err
	}
	return tsProgram("export default ", expr), nil
}

// newNumberDecoder reads JSON tokens and keeps each number as the text it was written in.
func newNumberDecoder(data []byte) *json.Decoder {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec
}

// PrintWidget writes one widget in a form. JSON and YAML write the widget as a document. TypeScript writes the
// builder that makes it, and a widget no builder covers is written as an object literal. Terraform writes one widget
// block.
func PrintWidget(widget json.RawMessage, format Format) ([]byte, error) {
	switch format {
	case FormatJSON, FormatYAML:
		return Print(widget, format)
	case FormatTerraform:
		return printTerraformWidget(widget)
	case FormatTypeScript:
		root, err := readJSONNode(newNumberDecoder(widget))
		if err != nil {
			return nil, err
		}
		return tsProgram("export const widget = ", tsWidget(root)), nil
	}
	return nil, fmt.Errorf("unknown format %q", format)
}

// jkind is the kind of a JSON value read from its tokens.
type jkind int

const (
	jScalar jkind = iota
	jObject
	jArray
)

// jnode is one JSON value read from its tokens, in source order. A scalar keeps the TypeScript text it prints as.
type jnode struct {
	kind     jkind
	text     string
	str      string
	isString bool
	keys     []string
	items    []*jnode
}

// readJSONNode reads one JSON value. Numbers keep their written text, which is valid TypeScript as it is.
func readJSONNode(dec *json.Decoder) (*jnode, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("print typescript: %w", err)
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			return readJSONObject(dec)
		case '[':
			return readJSONArray(dec)
		}
	case string:
		return &jnode{text: tsString(t), str: t, isString: true}, nil
	case json.Number:
		return &jnode{text: t.String()}, nil
	case bool:
		return &jnode{text: strconv.FormatBool(t)}, nil
	case nil:
		return &jnode{text: "null"}, nil
	}
	return nil, fmt.Errorf("print typescript: unexpected token %v", tok)
}

func readJSONObject(dec *json.Decoder) (*jnode, error) {
	n := &jnode{kind: jObject}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("print typescript: %w", err)
		}
		key, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("print typescript: key %v is not a string", tok)
		}
		child, err := readJSONNode(dec)
		if err != nil {
			return nil, err
		}
		n.keys = append(n.keys, key)
		n.items = append(n.items, child)
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("print typescript: %w", err)
	}
	return n, nil
}

func readJSONArray(dec *json.Decoder) (*jnode, error) {
	n := &jnode{kind: jArray}
	for dec.More() {
		child, err := readJSONNode(dec)
		if err != nil {
			return nil, err
		}
		n.items = append(n.items, child)
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("print typescript: %w", err)
	}
	return n, nil
}

// member returns an object's member by name, or nil when it has none.
func (n *jnode) member(name string) *jnode {
	if n.kind != jObject {
		return nil
	}
	for i, key := range n.keys {
		if key == name {
			return n.items[i]
		}
	}
	return nil
}

// stringMember returns a string member's value.
func (n *jnode) stringMember(name string) (string, bool) {
	m := n.member(name)
	if m == nil || !m.isString {
		return "", false
	}
	return m.str, true
}

// tsKind is the kind of a node in the printed program.
type tsKind int

const (
	tsScalar tsKind = iota
	tsObject
	tsArray
	tsCall
)

// tsValue is one expression of the printed program. A call names the import it needs, when it needs one.
type tsValue struct {
	kind   tsKind
	text   string
	keys   []string
	items  []*tsValue
	callee string
	name   string
}

// tsDocument turns one document into the expression that builds it.
func tsDocument(root *jnode) (*tsValue, error) {
	if root.kind != jObject {
		return nil, errors.New("print typescript: a document must be a JSON object")
	}
	if kind, ok := root.stringMember("kind"); ok && kind == bundleKind {
		return tsBundle(root)
	}
	if root.member("widgets") != nil || root.member("rows") != nil {
		return tsDashboard(root)
	}
	return tsSavedQuery(root)
}

// tsBundle writes the bundle envelope as bundle(...) of its dashboards and then its saved queries.
func tsBundle(root *jnode) (*tsValue, error) {
	if err := checkBundleKeys(root); err != nil {
		return nil, err
	}
	if err := checkTSSchemaVersion(root, "bundle"); err != nil {
		return nil, err
	}
	call := &tsValue{kind: tsCall, callee: "bundle", name: "bundle"}
	for _, part := range []struct {
		member string
		write  func(*jnode) (*tsValue, error)
	}{{"dashboards", tsDashboard}, {"savedQueries", tsSavedQuery}} {
		list := root.member(part.member)
		if list == nil {
			continue
		}
		for _, item := range list.items {
			written, err := part.write(item)
			if err != nil {
				return nil, err
			}
			call.items = append(call.items, written)
		}
	}
	return call, nil
}

// checkBundleKeys refuses a bundle with a key the envelope does not have.
func checkBundleKeys(root *jnode) error {
	for _, key := range root.keys {
		switch key {
		case "kind", "schemaVersion", "dashboards", "savedQueries":
		default:
			return fmt.Errorf("print typescript: bundle has an unknown key %q", key)
		}
	}
	return nil
}

// tsDashboard writes new Dashboard(id, props). The props are the document's other keys, in order, and the widgets
// are written with their builders.
func tsDashboard(n *jnode) (*tsValue, error) {
	id, err := tsIDArg(n, "dashboard")
	if err != nil {
		return nil, err
	}
	if err := checkTSSchemaVersion(n, "dashboard"); err != nil {
		return nil, err
	}
	props := &tsValue{kind: tsObject}
	for i, key := range n.keys {
		if key == "schemaVersion" || key == "id" {
			continue
		}
		var value *tsValue
		if key == "widgets" && n.items[i].kind == jArray {
			value = tsWidgetList(n.items[i])
		} else {
			value = tsGeneric(n.items[i])
		}
		props.keys = append(props.keys, tsKey(key))
		props.items = append(props.items, value)
	}
	return &tsValue{kind: tsCall, callee: "new Dashboard", name: "Dashboard", items: []*tsValue{id, props}}, nil
}

// tsSavedQuery writes savedQuery(id, props) with the document's other keys, in order.
func tsSavedQuery(n *jnode) (*tsValue, error) {
	id, err := tsIDArg(n, "saved query")
	if err != nil {
		return nil, err
	}
	if err := checkTSSchemaVersion(n, "saved query"); err != nil {
		return nil, err
	}
	props := tsMembers(n, "schemaVersion", "id")
	return &tsValue{kind: tsCall, callee: "savedQuery", name: "savedQuery", items: []*tsValue{id, props}}, nil
}

// tsIDArg returns the document's id as an argument. The id must be a string.
func tsIDArg(n *jnode, what string) (*tsValue, error) {
	id := n.member("id")
	if id == nil || !id.isString {
		return nil, fmt.Errorf("print typescript: the %s has no string id", what)
	}
	return &tsValue{kind: tsScalar, text: id.text}, nil
}

// checkTSSchemaVersion refuses a document whose schemaVersion is not 1. The class writes that version, so any other
// would not come back as it was written.
func checkTSSchemaVersion(n *jnode, what string) error {
	v := n.member("schemaVersion")
	if v == nil || v.kind != jScalar || v.text != "1" {
		return fmt.Errorf("print typescript: the %s schemaVersion must be 1; the TypeScript form writes only version 1", what)
	}
	return nil
}

// tsWidgetList writes an array of widgets, each with its builder where it has one.
func tsWidgetList(n *jnode) *tsValue {
	list := &tsValue{kind: tsArray}
	for _, item := range n.items {
		list.items = append(list.items, tsWidget(item))
	}
	return list
}

// tsWidget writes one widget as its builder call. A widget that lacks a string id or title, or whose type no builder
// covers, is written as an object literal.
func tsWidget(n *jnode) *tsValue {
	if call := tsWidgetCall(n); call != nil {
		return call
	}
	return tsGeneric(n)
}

// tsWidgetCall writes a widget as stat(id, title, props) or plugin(pluginId, id, title, props), or returns nil.
func tsWidgetCall(n *jnode) *tsValue {
	if n.kind != jObject {
		return nil
	}
	_, okID := n.stringMember("id")
	_, okTitle := n.stringMember("title")
	typ, okType := n.stringMember("type")
	if !okID || !okTitle || !okType {
		return nil
	}
	idArg := &tsValue{kind: tsScalar, text: n.member("id").text}
	titleArg := &tsValue{kind: tsScalar, text: n.member("title").text}
	if typ == "plugin" {
		if _, ok := n.stringMember("pluginId"); !ok {
			return nil
		}
		pluginArg := &tsValue{kind: tsScalar, text: n.member("pluginId").text}
		props := tsMembers(n, "id", "title", "type", "pluginId")
		return &tsValue{kind: tsCall, callee: "plugin", name: "plugin", items: []*tsValue{pluginArg, idArg, titleArg, props}}
	}
	if !tsBuilders[typ] {
		return nil
	}
	props := tsMembers(n, "id", "title", "type")
	return &tsValue{kind: tsCall, callee: typ, name: typ, items: []*tsValue{idArg, titleArg, props}}
}

// tsMembers writes an object's members in order, leaving out the named ones.
func tsMembers(n *jnode, skip ...string) *tsValue {
	v := &tsValue{kind: tsObject}
	for i, key := range n.keys {
		if containsString(skip, key) {
			continue
		}
		v.keys = append(v.keys, tsKey(key))
		v.items = append(v.items, tsGeneric(n.items[i]))
	}
	return v
}

// tsGeneric writes any JSON value as a plain TypeScript literal, keeping every key in order.
func tsGeneric(n *jnode) *tsValue {
	switch n.kind {
	case jObject:
		return tsMembers(n)
	case jArray:
		list := &tsValue{kind: tsArray}
		for _, item := range n.items {
			list.items = append(list.items, tsGeneric(item))
		}
		return list
	case jScalar:
		return &tsValue{kind: tsScalar, text: n.text}
	}
	return &tsValue{kind: tsScalar, text: n.text}
}

func containsString(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// tsKey writes an object key: bare when it is an identifier that is not a reserved word, quoted otherwise. A key of
// __proto__ is written in brackets, since a quoted one would set the prototype instead of making a property.
func tsKey(key string) string {
	if key == "__proto__" {
		return `["__proto__"]`
	}
	if tsIdentifier.MatchString(key) && !tsReserved[key] {
		return key
	}
	return tsString(key)
}

// tsStringEscapes are the characters a string literal writes with a backslash escape.
var tsStringEscapes = map[rune]string{'"': `\"`, '\\': `\\`, '\n': `\n`, '\r': `\r`, '\t': `\t`, '\b': `\b`, '\f': `\f`}

// tsString writes a string as a double-quoted TypeScript literal. It is JSON string escaping, with the line
// separators and "</" also escaped, so the text is safe inside a script.
func tsString(s string) string {
	var buf strings.Builder
	buf.WriteByte('"')
	prev := rune(-1)
	for _, r := range s {
		writeTSRune(&buf, r, prev)
		prev = r
	}
	buf.WriteByte('"')
	return buf.String()
}

// writeTSRune writes one character of a string literal. prev is the character before it.
func writeTSRune(buf *strings.Builder, r, prev rune) {
	if escape, ok := tsStringEscapes[r]; ok {
		buf.WriteString(escape)
		return
	}
	switch {
	case r < 0x20 || r == 0x2028 || r == 0x2029:
		fmt.Fprintf(buf, `\u%04x`, r)
	case r == '/' && prev == '<':
		buf.WriteString(`\/`)
	default:
		buf.WriteRune(r)
	}
}

// flatText writes a value on one line when it can: a scalar, an object or array of scalars, or a call whose
// arguments can each be on one line. It reports false for anything with a nested object or array in it.
func flatText(v *tsValue) (string, bool) {
	switch v.kind {
	case tsScalar:
		return v.text, true
	case tsObject:
		return flatObject(v)
	case tsArray:
		if len(v.items) == 0 {
			return "[]", true
		}
		parts, ok := flatList(v.items)
		if !ok {
			return "", false
		}
		return "[" + parts + "]", true
	case tsCall:
		args, ok := flatList(v.items)
		if !ok {
			return "", false
		}
		return v.callee + "(" + args + ")", true
	}
	return "", false
}

// flatObject writes an object on one line when every member is a scalar.
func flatObject(v *tsValue) (string, bool) {
	if len(v.items) == 0 {
		return "{}", true
	}
	parts := make([]string, 0, len(v.items))
	for i, item := range v.items {
		if item.kind != tsScalar {
			return "", false
		}
		parts = append(parts, v.keys[i]+": "+item.text)
	}
	return "{ " + strings.Join(parts, ", ") + " }", true
}

// flatList writes each item on one line, joined by commas, when every item can be.
func flatList(items []*tsValue) (string, bool) {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := flatText(item)
		if !ok {
			return "", false
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, ", "), true
}

// tsRenderer writes the expression tree with two-space indentation.
type tsRenderer struct {
	buf bytes.Buffer
}

// value writes v, which starts at column col of a line indented by indent. tail counts the characters that follow it
// on the same line, so a value that fills the line with them is broken.
func (r *tsRenderer) value(v *tsValue, col, indent, tail int) {
	if flat, ok := flatText(v); ok && col+utf8.RuneCountInString(flat)+tail <= tsLineWidth {
		r.buf.WriteString(flat)
		return
	}
	switch v.kind {
	case tsObject, tsArray:
		r.container(v, indent)
	case tsCall:
		r.call(v, col, indent, tail)
	case tsScalar:
		r.buf.WriteString(v.text)
	}
}

// container writes a non-empty object or array one member to a line, with a trailing comma on each.
func (r *tsRenderer) container(v *tsValue, indent int) {
	open, closing := "[", "]"
	if v.kind == tsObject {
		open, closing = "{", "}"
	}
	r.buf.WriteString(open + "\n")
	for i, item := range v.items {
		prefix := ""
		if v.kind == tsObject {
			prefix = v.keys[i] + ": "
		}
		r.buf.WriteString(strings.Repeat(" ", indent+2) + prefix)
		r.value(item, indent+2+utf8.RuneCountInString(prefix), indent+2, 1)
		r.buf.WriteString(",\n")
	}
	r.buf.WriteString(strings.Repeat(" ", indent) + closing)
}

// call writes a call. When its last argument is an object and the arguments before it fit on the line, the object
// opens on the same line. Otherwise each argument has a line of its own.
func (r *tsRenderer) call(v *tsValue, col, indent, tail int) {
	last := v.items[len(v.items)-1]
	if before, ok := flatList(v.items[:len(v.items)-1]); ok && last.kind == tsObject {
		head := v.callee + "(" + before
		if len(v.items) > 1 {
			head += ", "
		}
		r.buf.WriteString(head)
		r.value(last, col+utf8.RuneCountInString(head), indent, tail+1)
		r.buf.WriteString(")")
		return
	}
	r.buf.WriteString(v.callee + "(\n")
	for _, arg := range v.items {
		r.buf.WriteString(strings.Repeat(" ", indent+2))
		r.value(arg, indent+2, indent+2, 1)
		r.buf.WriteString(",\n")
	}
	r.buf.WriteString(strings.Repeat(" ", indent) + ")")
}

// tsProgram writes a module: the import line for the names the expression uses, a blank line, and the statement
// that begins with prefix and holds the expression.
func tsProgram(prefix string, expr *tsValue) []byte {
	used := map[string]bool{}
	collectTSNames(expr, used)
	var names []string
	for _, name := range tsImportOrder {
		if used[name] {
			names = append(names, name)
		}
	}
	var buf bytes.Buffer
	if len(names) > 0 {
		buf.WriteString("import { " + strings.Join(names, ", ") + " } from \"" + tsModule + "\"\n\n")
	}
	buf.WriteString(prefix)
	r := &tsRenderer{}
	r.value(expr, utf8.RuneCountInString(prefix), 0, 0)
	buf.Write(r.buf.Bytes())
	buf.WriteByte('\n')
	return buf.Bytes()
}

// collectTSNames records each import a call needs.
func collectTSNames(v *tsValue, used map[string]bool) {
	if v.name != "" {
		used[v.name] = true
	}
	for _, item := range v.items {
		collectTSNames(item, used)
	}
}
