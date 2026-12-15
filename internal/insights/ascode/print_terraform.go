package ascode

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The Terraform form prints a document as the resources the paprika_insights provider manages. A dashboard is
// written in the typed form, one attribute per key the provider's typed form covers, with each widget as a widget
// block, when the typed form can hold it exactly. Anything else is written whole as document = jsonencode({...}).
// The text is laid out as terraform fmt lays it out: a value is one line when it holds only scalars and fits in
// tfLineWidth columns, and otherwise has one entry to a line; the = signs of consecutive one-line entries are aligned.

// tfLineWidth is the widest line a printed value takes when the value can be broken across lines.
const tfLineWidth = 100

const (
	tfDashboardType  = "paprika_insights_dashboard"
	tfSavedQueryType = "paprika_insights_saved_query"
	tfWidgetBlock    = "widget"
	tfSchemaKey      = "schemaVersion"
	tfWidgetsKey     = "widgets"
	tfLayoutKey      = "layout"
	tfExtraAttr      = "extra"
	tfDocumentAttr   = "document"
	tfSourceAdvice   = "Terraform files are applied with terraform apply; convert prints them but does not read them"
)

// TerraformSourceError reports a Terraform file named where a data form is read. It returns nil for any other path.
func TerraformSourceError(path string) error {
	if strings.EqualFold(filepath.Ext(path), ".tf") {
		return fmt.Errorf("%s: %s", path, tfSourceAdvice)
	}
	return nil
}

// tfKind is how a typed attribute reads its document value.
type tfKind int

const (
	tfString tfKind = iota // a JSON string
	tfInt                  // a whole number
	tfFree                 // any JSON value, written with jsonencode()
)

// tfField maps one document key to the attribute that writes it.
type tfField struct {
	key  string
	attr string
	kind tfKind
}

// tfTopFields are the top-level keys the typed form covers, in the order they are printed.
var tfTopFields = []tfField{
	{key: "id", attr: "dashboard_id", kind: tfString},
	{key: "title", attr: "title", kind: tfString},
	{key: "description", attr: "description", kind: tfString},
	{key: "folder", attr: "folder", kind: tfString},
	{key: "project", attr: "project", kind: tfString},
	{key: "timeRange", attr: "time_range", kind: tfString},
	{key: "refreshInterval", attr: "refresh_interval", kind: tfInt},
	{key: "timeZone", attr: "time_zone", kind: tfString},
	{key: "customTimeRange", attr: "custom_time_range", kind: tfFree},
	{key: "variables", attr: "variables", kind: tfFree},
	{key: "annotationSource", attr: "annotation_source", kind: tfFree},
	{key: "covers", attr: "covers", kind: tfFree},
	{key: "traceCapture", attr: "trace_capture", kind: tfFree},
}

// tfWidgetFields are the widget keys the typed form covers, in the order they are printed. The layout follows extra
// and is not listed here, since it is printed from its four numbers.
var tfWidgetFields = []tfField{
	{key: "id", attr: "id", kind: tfString},
	{key: "title", attr: "title", kind: tfString},
	{key: "description", attr: "description", kind: tfString},
	{key: "type", attr: "type", kind: tfString},
	{key: "pluginId", attr: "plugin_id", kind: tfString},
	{key: "providerId", attr: "provider", kind: tfString},
	{key: "query", attr: "query", kind: tfString},
	{key: "queryRef", attr: "query_ref", kind: tfFree},
	{key: "dataKind", attr: "data_kind", kind: tfString},
	{key: "unit", attr: "unit", kind: tfString},
	{key: "color", attr: "color", kind: tfString},
	{key: "options", attr: "options", kind: tfFree},
	{key: "config", attr: "config", kind: tfFree},
	{key: "annotationSource", attr: "annotation_source", kind: tfFree},
	{key: "drilldowns", attr: "drilldowns", kind: tfFree},
	{key: "selectionBindings", attr: "selection_bindings", kind: tfFree},
}

// tfLayoutNames are the four numbers of a layout, in the order they are printed.
var tfLayoutNames = []string{"x", "y", "w", "h"}

// tfCoveredTopKeys is the set of top-level keys the printer covers: the typed attributes, the widgets, and the schema
// version, which the provider writes and the printer leaves out. Every other key is written to extra.
func tfCoveredTopKeys() map[string]bool {
	covered := map[string]bool{tfSchemaKey: true, tfWidgetsKey: true}
	for _, f := range tfTopFields {
		covered[f.key] = true
	}
	return covered
}

// tfCoveredWidgetKeys is the set of widget keys the printer covers: the typed attributes and the layout.
func tfCoveredWidgetKeys() map[string]bool {
	covered := map[string]bool{tfLayoutKey: true}
	for _, f := range tfWidgetFields {
		covered[f.key] = true
	}
	return covered
}

var hclIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// hclReserved are the words an object key may not be written as without quotes.
var hclReserved = map[string]bool{
	"for": true, "if": true, "else": true, "endif": true, "endfor": true, "in": true, "true": true, "false": true, "null": true,
}

// hclKind is the kind of a value of the printed HCL.
type hclKind int

const (
	hclScalar hclKind = iota
	hclObject
	hclList
	hclCall // jsonencode(items[0])
)

// hclNode is one value of the printed HCL. A scalar keeps its HCL text. layout marks the grid position, which is always
// one line.
type hclNode struct {
	kind   hclKind
	text   string
	keys   []string
	items  []*hclNode
	layout bool
}

// hclFromJSON writes a JSON value as an HCL value, keeping its keys in order and its numbers as written.
func hclFromJSON(n *jnode) *hclNode {
	switch n.kind {
	case jObject:
		return hclFromObject(n)
	case jArray:
		v := &hclNode{kind: hclList}
		for _, item := range n.items {
			v.items = append(v.items, hclFromJSON(item))
		}
		return v
	case jScalar:
	}
	if n.isString {
		return &hclNode{kind: hclScalar, text: hclString(n.str)}
	}
	return &hclNode{kind: hclScalar, text: n.text}
}

// hclFromObject writes a JSON object as an HCL object, keys in order.
func hclFromObject(n *jnode) *hclNode {
	v := &hclNode{kind: hclObject}
	for i, key := range n.keys {
		v.keys = append(v.keys, hclKey(key))
		v.items = append(v.items, hclFromJSON(n.items[i]))
	}
	return v
}

// hclKey writes an object key: bare when it is an identifier that is not a reserved word, quoted otherwise.
func hclKey(key string) string {
	if hclIdentifier.MatchString(key) && !hclReserved[key] {
		return key
	}
	return hclString(key)
}

// hclString writes a string as a double-quoted HCL literal. Every template opener is doubled, so it stays literal, and
// each control character is written as a \u escape.
func hclString(s string) string {
	s = strings.ReplaceAll(s, "${", "$${")
	s = strings.ReplaceAll(s, "%{", "%%{")
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case unicode.IsControl(r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// hclFlat writes a value on one line when it can: a scalar, a call of a flat value, or an object or list whose members
// are all scalars. It reports false for anything with a nested container in it. Width is not considered here.
func hclFlat(v *hclNode) (string, bool) {
	switch v.kind {
	case hclScalar:
		return v.text, true
	case hclCall:
		arg, ok := hclFlat(v.items[0])
		if !ok {
			return "", false
		}
		return "jsonencode(" + arg + ")", true
	case hclObject:
		return hclFlatObject(v)
	case hclList:
		return hclFlatList(v)
	}
	return "", false
}

// hclFlatObject writes an object on one line when every member is a scalar.
func hclFlatObject(v *hclNode) (string, bool) {
	if len(v.items) == 0 {
		return "{}", true
	}
	parts := make([]string, 0, len(v.items))
	for i, item := range v.items {
		if item.kind != hclScalar {
			return "", false
		}
		parts = append(parts, v.keys[i]+" = "+item.text)
	}
	return "{ " + strings.Join(parts, ", ") + " }", true
}

// hclFlatList writes a list on one line when every item is a scalar.
func hclFlatList(v *hclNode) (string, bool) {
	if len(v.items) == 0 {
		return "[]", true
	}
	parts := make([]string, 0, len(v.items))
	for _, item := range v.items {
		if item.kind != hclScalar {
			return "", false
		}
		parts = append(parts, item.text)
	}
	return "[" + strings.Join(parts, ", ") + "]", true
}

// hclWriter writes the printed HCL with terraform fmt's layout.
type hclWriter struct {
	b strings.Builder
}

func (w *hclWriter) pad(n int) {
	w.b.WriteString(strings.Repeat(" ", n))
}

// entries writes attributes or object members, one to a line, at indent. A one-line entry is aligned with the one-line
// entries next to it, and a multi-line entry stands alone: terraform fmt aligns neither a multi-line entry nor the
// entries across one.
func (w *hclWriter) entries(keys []string, items []*hclNode, indent int) {
	single := make([]bool, len(items))
	flat := make([]string, len(items))
	for i, item := range items {
		flat[i], single[i] = hclFlat(item)
	}
	// Taking an entry out of a run of one-line entries can only narrow the run's key column, so this settles.
	for changed := true; changed; {
		changed = false
		pads := hclRunPads(keys, single)
		for i, item := range items {
			if !single[i] || item.kind == hclScalar || item.layout {
				continue
			}
			if indent+pads[i]+len(" = ")+utf8.RuneCountInString(flat[i]) > tfLineWidth {
				single[i] = false
				changed = true
			}
		}
	}
	pads := hclRunPads(keys, single)
	for i, item := range items {
		w.pad(indent)
		if single[i] {
			w.b.WriteString(keys[i] + strings.Repeat(" ", pads[i]-utf8.RuneCountInString(keys[i])) + " = " + flat[i] + "\n")
			continue
		}
		w.b.WriteString(keys[i] + " = ")
		w.value(item, indent, indent+utf8.RuneCountInString(keys[i])+len(" = "), 0, false)
		w.b.WriteString("\n")
	}
}

// hclRunPads returns, for each one-line entry, the width of the key column of its run: the longest key of the run of
// consecutive one-line entries it is in. Other entries get zero.
func hclRunPads(keys []string, single []bool) []int {
	pads := make([]int, len(keys))
	for start := 0; start < len(keys); {
		if !single[start] {
			start++
			continue
		}
		end, width := start, 0
		for end < len(keys) && single[end] {
			width = max(width, utf8.RuneCountInString(keys[end]))
			end++
		}
		for i := start; i < end; i++ {
			pads[i] = width
		}
		start = end
	}
	return pads
}

// value writes v, which begins at column col of a line indented by indent. tail counts the characters that follow it
// on its line. A container is written on one line only when allowFlat is set and it fits.
func (w *hclWriter) value(v *hclNode, indent, col, tail int, allowFlat bool) {
	switch v.kind {
	case hclScalar:
		w.b.WriteString(v.text)
	case hclCall:
		w.b.WriteString("jsonencode(")
		w.value(v.items[0], indent, col+len("jsonencode("), tail+1, allowFlat)
		w.b.WriteString(")")
	case hclObject, hclList:
		w.container(v, indent, col, tail, allowFlat)
	}
}

// container writes an object or a list: empty, on one line when it fits, or one entry to a line.
func (w *hclWriter) container(v *hclNode, indent, col, tail int, allowFlat bool) {
	if len(v.items) == 0 {
		if v.kind == hclObject {
			w.b.WriteString("{}")
		} else {
			w.b.WriteString("[]")
		}
		return
	}
	if text, ok := hclFlat(v); ok && (v.layout || (allowFlat && col+utf8.RuneCountInString(text)+tail <= tfLineWidth)) {
		w.b.WriteString(text)
		return
	}
	if v.kind == hclObject {
		w.b.WriteString("{\n")
		w.entries(v.keys, v.items, indent+2)
		w.pad(indent)
		w.b.WriteString("}")
		return
	}
	w.b.WriteString("[\n")
	for _, item := range v.items {
		w.pad(indent + 2)
		w.value(item, indent+2, indent+2, 1, true)
		w.b.WriteString(",\n")
	}
	w.pad(indent)
	w.b.WriteString("]")
}

// tfBody is the entries of one resource or widget block.
type tfBody struct {
	keys  []string
	items []*hclNode
}

func (b *tfBody) add(key string, v *hclNode) {
	b.keys = append(b.keys, key)
	b.items = append(b.items, v)
}

// addExtra adds the keys of obj that covered does not hold, as one extra attribute, when there are any.
func (b *tfBody) addExtra(obj *jnode, covered map[string]bool) {
	extra := &hclNode{kind: hclObject}
	for i, key := range obj.keys {
		if covered[key] {
			continue
		}
		extra.keys = append(extra.keys, hclKey(key))
		extra.items = append(extra.items, hclFromJSON(obj.items[i]))
	}
	if len(extra.items) > 0 {
		b.add(tfExtraAttr, &hclNode{kind: hclCall, items: []*hclNode{extra}})
	}
}

// resource writes one resource with its body and then its widget blocks, a blank line before each block.
func (w *hclWriter) resource(kind, name string, body tfBody, blocks []tfBody) {
	w.b.WriteString(`resource "` + kind + `" "` + name + `" {` + "\n")
	w.entries(body.keys, body.items, 2)
	for _, block := range blocks {
		w.b.WriteString("\n")
		w.pad(2)
		w.b.WriteString(tfWidgetBlock + " {\n")
		w.entries(block.keys, block.items, 4)
		w.pad(2)
		w.b.WriteString("}\n")
	}
	w.b.WriteString("}\n")
}

// tfNames gives each resource of one printed program its name: unique per resource type.
type tfNames struct {
	used map[string]bool
}

func newTFNames() *tfNames {
	return &tfNames{used: map[string]bool{}}
}

// claim names a resource of a type after its id. A name already taken gets _2, then _3, and so on.
func (n *tfNames) claim(kind, id string) string {
	base := tfResourceName(id)
	name := base
	for i := 2; n.used[kind+" "+name]; i++ {
		name = fmt.Sprintf("%s_%d", base, i)
	}
	n.used[kind+" "+name] = true
	return name
}

// tfResourceName is the id lower-cased, with each character outside [a-z0-9_] replaced by an underscore, and prefixed
// with d_ when it does not start with a letter or an underscore.
func tfResourceName(id string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(id) {
		if tfNameRune(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	name := b.String()
	if !tfNameStart(name) {
		name = "d_" + name
	}
	return name
}

// tfNameRune reports whether a character may appear in a resource name.
func tfNameRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_'
}

// tfNameStart reports whether a resource name starts with a letter or an underscore.
func tfNameStart(name string) bool {
	return name != "" && (name[0] == '_' || (name[0] >= 'a' && name[0] <= 'z'))
}

// printTerraform writes a document as Terraform resources: a dashboard as paprika_insights_dashboard, a saved query as
// paprika_insights_saved_query, and a bundle as its saved queries, then its dashboards.
func printTerraform(document json.RawMessage) ([]byte, error) {
	root, err := readJSONNode(newNumberDecoder(document))
	if err != nil {
		return nil, err
	}
	if root.kind != jObject {
		return nil, errors.New("print terraform: a document must be a JSON object")
	}
	resources, err := tfResources(root, newTFNames())
	if err != nil {
		return nil, err
	}
	return []byte(strings.Join(resources, "\n")), nil
}

// tfResources writes the resources of one top-level document, in the order they are printed.
func tfResources(root *jnode, names *tfNames) ([]string, error) {
	if kind, ok := root.stringMember("kind"); ok && kind == bundleKind {
		return tfBundleResources(root, names)
	}
	var (
		text string
		err  error
	)
	if root.member("widgets") != nil || root.member("rows") != nil {
		text, err = tfDashboardResource(root, names)
	} else {
		text, err = tfSavedQueryResource(root, names)
	}
	if err != nil {
		return nil, err
	}
	return []string{text}, nil
}

// tfBundleResources writes a bundle's saved queries, then its dashboards.
func tfBundleResources(root *jnode, names *tfNames) ([]string, error) {
	if err := checkTFBundleEnvelope(root); err != nil {
		return nil, err
	}
	var out []string
	for _, part := range []struct {
		member string
		write  func(*jnode, *tfNames) (string, error)
	}{{"savedQueries", tfSavedQueryResource}, {"dashboards", tfDashboardResource}} {
		texts, err := tfBundlePart(root, part.member, part.write, names)
		if err != nil {
			return nil, err
		}
		out = append(out, texts...)
	}
	return out, nil
}

// checkTFBundleEnvelope refuses a bundle with a key the envelope does not have, or a schemaVersion other than 1.
func checkTFBundleEnvelope(root *jnode) error {
	for _, key := range root.keys {
		switch key {
		case "kind", tfSchemaKey, "dashboards", "savedQueries":
		default:
			return fmt.Errorf("print terraform: bundle has an unknown key %q", key)
		}
	}
	if sv := root.member(tfSchemaKey); sv == nil || sv.kind != jScalar || sv.text != "1" {
		return errors.New("print terraform: bundle schemaVersion must be 1")
	}
	return nil
}

// tfBundlePart writes each object of one bundle member, which must be a list.
func tfBundlePart(root *jnode, member string, write func(*jnode, *tfNames) (string, error), names *tfNames) ([]string, error) {
	list := root.member(member)
	if list == nil {
		return nil, nil
	}
	if list.kind != jArray {
		return nil, fmt.Errorf("print terraform: bundle %s must be a list", member)
	}
	out := make([]string, 0, len(list.items))
	for _, item := range list.items {
		if item.kind != jObject {
			return nil, fmt.Errorf("print terraform: each bundle %s must be an object", member)
		}
		text, err := write(item, names)
		if err != nil {
			return nil, err
		}
		out = append(out, text)
	}
	return out, nil
}

// tfDocumentID returns a document's id, which names its resource.
func tfDocumentID(root *jnode, what string) (string, error) {
	id := root.member("id")
	if id == nil || !id.isString || id.str == "" {
		return "", fmt.Errorf("print terraform: the %s needs a non-empty string id", what)
	}
	return id.str, nil
}

// tfSavedQueryResource writes a saved query as a resource whose document is the whole saved query.
func tfSavedQueryResource(root *jnode, names *tfNames) (string, error) {
	id, err := tfDocumentID(root, "saved query")
	if err != nil {
		return "", err
	}
	var w hclWriter
	body := tfBody{keys: []string{tfDocumentAttr}, items: []*hclNode{{kind: hclCall, items: []*hclNode{hclFromJSON(root)}}}}
	w.resource(tfSavedQueryType, names.claim(tfSavedQueryType, id), body, nil)
	return w.b.String(), nil
}

// tfDashboardResource writes a dashboard in the typed form when the typed form holds it exactly, and as its whole
// document otherwise.
func tfDashboardResource(root *jnode, names *tfNames) (string, error) {
	id, err := tfDocumentID(root, "dashboard")
	if err != nil {
		return "", err
	}
	name := names.claim(tfDashboardType, id)
	var w hclWriter
	if !tfTypedFits(root) {
		body := tfBody{keys: []string{tfDocumentAttr}, items: []*hclNode{{kind: hclCall, items: []*hclNode{hclFromJSON(root)}}}}
		w.resource(tfDashboardType, name, body, nil)
		return w.b.String(), nil
	}
	body, blocks := tfDashboardBody(root)
	w.resource(tfDashboardType, name, body, blocks)
	return w.b.String(), nil
}

// tfDashboardBody writes a dashboard's typed attributes and its widget blocks.
func tfDashboardBody(root *jnode) (top tfBody, widgets []tfBody) {
	for _, f := range tfTopFields {
		if v := root.member(f.key); v != nil {
			top.add(f.attr, tfFieldValue(f, v))
		}
	}
	top.addExtra(root, tfCoveredTopKeys())
	widgets = make([]tfBody, 0, len(root.member(tfWidgetsKey).items))
	for _, w := range root.member(tfWidgetsKey).items {
		widgets = append(widgets, tfWidgetBody(w))
	}
	return top, widgets
}

// tfWidgetBody writes one widget's typed attributes, its extra, and its layout, in that order.
func tfWidgetBody(w *jnode) tfBody {
	var b tfBody
	for _, f := range tfWidgetFields {
		if v := w.member(f.key); v != nil {
			b.add(f.attr, tfFieldValue(f, v))
		}
	}
	b.addExtra(w, tfCoveredWidgetKeys())
	if l := w.member(tfLayoutKey); l != nil {
		b.add(tfLayoutKey, tfLayoutValue(l))
	}
	return b
}

// tfFieldValue writes one covered value: a string, a whole number, or a free-form value written with jsonencode().
func tfFieldValue(f tfField, v *jnode) *hclNode {
	switch f.kind {
	case tfString:
		return &hclNode{kind: hclScalar, text: hclString(v.str)}
	case tfInt:
		return &hclNode{kind: hclScalar, text: v.text}
	case tfFree:
	}
	return &hclNode{kind: hclCall, items: []*hclNode{hclFromJSON(v)}}
}

// tfLayoutValue writes a layout as { x = 0, y = 0, w = 6, h = 2 }.
func tfLayoutValue(l *jnode) *hclNode {
	v := &hclNode{kind: hclObject, layout: true}
	for _, name := range tfLayoutNames {
		v.keys = append(v.keys, name)
		v.items = append(v.items, &hclNode{kind: hclScalar, text: l.member(name).text})
	}
	return v
}

// tfTypedFits reports whether the typed form holds a dashboard exactly: schemaVersion is 1, widgets is a list, each
// covered scalar has its attribute's type, and each layout holds four whole numbers.
func tfTypedFits(root *jnode) bool {
	sv := root.member(tfSchemaKey)
	if sv == nil || sv.kind != jScalar || sv.text != "1" {
		return false
	}
	widgets := root.member(tfWidgetsKey)
	if widgets == nil || widgets.kind != jArray {
		return false
	}
	for _, f := range tfTopFields {
		if !tfFieldFits(root, f) {
			return false
		}
	}
	for _, w := range widgets.items {
		if !tfWidgetFits(w) {
			return false
		}
	}
	return true
}

// tfWidgetFits reports whether the typed form holds a widget exactly.
func tfWidgetFits(w *jnode) bool {
	if w.kind != jObject {
		return false
	}
	for _, f := range tfWidgetFields {
		if !tfFieldFits(w, f) {
			return false
		}
	}
	l := w.member(tfLayoutKey)
	return l == nil || tfLayoutFits(l)
}

// tfFieldFits reports whether a covered value, when present, has its attribute's type. A free-form value fits any type.
func tfFieldFits(obj *jnode, f tfField) bool {
	v := obj.member(f.key)
	if v == nil || f.kind == tfFree {
		return true
	}
	if f.kind == tfString {
		return v.isString
	}
	_, ok := tfWholeNumber(v)
	return ok
}

// tfLayoutFits reports whether a layout holds exactly x, y, w and h as whole numbers.
func tfLayoutFits(l *jnode) bool {
	if l.kind != jObject || len(l.keys) != len(tfLayoutNames) {
		return false
	}
	for _, name := range tfLayoutNames {
		if _, ok := tfWholeNumber(l.member(name)); !ok {
			return false
		}
	}
	return true
}

// tfWholeNumber reads a JSON number that is a whole number that fits in 64 bits.
func tfWholeNumber(v *jnode) (int64, bool) {
	if v == nil || v.kind != jScalar || v.isString {
		return 0, false
	}
	n, err := strconv.ParseInt(v.text, 10, 64)
	return n, err == nil
}

// printTerraformWidget writes one widget as a widget block. A widget the typed form cannot hold is refused, since a
// widget has no document form to fall back to.
func printTerraformWidget(widget json.RawMessage) ([]byte, error) {
	root, err := readJSONNode(newNumberDecoder(widget))
	if err != nil {
		return nil, err
	}
	if !tfWidgetFits(root) {
		return nil, errors.New("print terraform: the widget's layout must hold x, y, w and h as whole numbers")
	}
	body := tfWidgetBody(root)
	var w hclWriter
	w.b.WriteString(tfWidgetBlock + " {\n")
	w.entries(body.keys, body.items, 2)
	w.b.WriteString("}\n")
	return []byte(w.b.String()), nil
}
