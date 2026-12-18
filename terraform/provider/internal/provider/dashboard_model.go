package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

// The typed form writes a dashboard from attributes and widget blocks. Typed attributes map to the document key they
// write. Free-form values are JSON strings written with jsonencode(): each is written into the document as it was
// written, with its key order and its numbers kept. The terraform-plugin-framework refuses a dynamic type inside a
// repeated block, which is why the widget values are JSON strings rather than dynamic attributes.

// errUnknownValue marks a value that is not known until apply. A plan that holds one is not built.
var errUnknownValue = errors.New("a value is not known until apply")

const (
	widgetBlock    = "widget"
	widgetsKey     = "widgets"
	extraAttribute = "extra"
	schemaVersion  = "schemaVersion"
	layoutAttr     = "layout"
)

// documentTopKeys and documentWidgetKeys are the order in which the saved document writes its keys, as the published
// schema lists them. The typed form writes its keys in this order, then the keys of extra in the order written. A
// test reads the schema and fails when a key of it is missing here, or when a key here is not in the schema.
var (
	documentTopKeys = []string{
		"schemaVersion", "id", "title", "description", "folder", "project", "customTimeRange", "timeZone", "covers",
		"traceCapture", "annotationSource", "variables", "timeRange", "refreshInterval", "widgets",
	}
	documentWidgetKeys = []string{
		"id", "title", "type", "providerId", "query", "unit", "queryRef", "annotationSource", "description", "color",
		"options", "pluginId", "dataKind", "config", "drilldowns", "selectionBindings", "layout",
	}
)

var (
	topStringAttrs = map[string]string{
		"dashboard_id": "id",
		"title":        "title",
		"description":  "description",
		"folder":       "folder",
		"project":      "project",
		"time_range":   "timeRange",
		"time_zone":    "timeZone",
	}
	topIntAttrs  = map[string]string{"refresh_interval": "refreshInterval"}
	topJSONAttrs = map[string]string{
		"custom_time_range": "customTimeRange",
		"variables":         "variables",
		"annotation_source": "annotationSource",
		"covers":            "covers",
		"trace_capture":     "traceCapture",
	}
	widgetStringAttrs = map[string]string{
		"id":          "id",
		"title":       "title",
		"type":        "type",
		"provider":    "providerId",
		"query":       "query",
		"unit":        "unit",
		"description": "description",
		"color":       "color",
		"plugin_id":   "pluginId",
		"data_kind":   "dataKind",
	}
	widgetJSONAttrs = map[string]string{
		"query_ref":          "queryRef",
		"annotation_source":  "annotationSource",
		"options":            "options",
		"config":             "config",
		"drilldowns":         "drilldowns",
		"selection_bindings": "selectionBindings",
	}
	layoutNames = []string{"x", "y", "w", "h"}
)

var (
	layoutAttrTypes = map[string]attr.Type{
		"x": types.Int64Type, "y": types.Int64Type, "w": types.Int64Type, "h": types.Int64Type,
	}
	// widgetAttrTypes is the object type of one widget block.
	widgetAttrTypes = func() map[string]attr.Type {
		m := map[string]attr.Type{layoutAttr: types.ObjectType{AttrTypes: layoutAttrTypes}, extraAttribute: JSONType{}}
		for name := range widgetStringAttrs {
			m[name] = types.StringType
		}
		for name := range widgetJSONAttrs {
			m[name] = JSONType{}
		}
		return m
	}()
	widgetObjectType = types.ObjectType{AttrTypes: widgetAttrTypes}
)

// typedSchemaAttributes are the typed top-level attributes of the dashboard resource.
func typedSchemaAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"dashboard_id":      schema.StringAttribute{Optional: true, Description: "The dashboard's id. Setting it, or any typed attribute or widget block, selects the typed form."},
		"title":             schema.StringAttribute{Optional: true, Description: "The dashboard's title."},
		"description":       schema.StringAttribute{Optional: true, Description: "The dashboard's description."},
		"folder":            schema.StringAttribute{Optional: true, Description: "The folder the dashboard is listed in."},
		"project":           schema.StringAttribute{Optional: true, Description: "The Paprika project that owns and scopes access to this dashboard."},
		"time_range":        schema.StringAttribute{Optional: true, Description: "The default time range, such as 6h."},
		"time_zone":         schema.StringAttribute{Optional: true, Description: "The IANA time zone."},
		"refresh_interval":  schema.Int64Attribute{Optional: true, Description: "The refresh interval in seconds."},
		"custom_time_range": jsonAttribute("The custom time range, a JSON value written with jsonencode()."),
		"variables":         jsonAttribute("The dashboard variables, a JSON value written with jsonencode()."),
		"annotation_source": jsonAttribute("The annotation source, a JSON value written with jsonencode()."),
		"covers":            jsonAttribute("The covers, a JSON value written with jsonencode()."),
		"trace_capture":     jsonAttribute("The recorded traces (traceCapture), a JSON value written with jsonencode()."),
		extraAttribute:      jsonAttribute("A JSON object merged into the document last, written with jsonencode(). A key the typed form writes is refused."),
	}
}

// jsonAttribute is an optional free-form attribute holding one JSON value. It is computed too, so that ModifyPlan may
// plan the prior text when the configured value is equal to it: Terraform allows a computed attribute to plan either its
// configured value or its prior value.
func jsonAttribute(description string) schema.StringAttribute {
	return schema.StringAttribute{Optional: true, Computed: true, CustomType: JSONType{}, Description: description}
}

// typedSchemaBlocks are the widget blocks, in order.
func typedSchemaBlocks() map[string]schema.Block {
	attrs := map[string]schema.Attribute{
		layoutAttr: schema.SingleNestedAttribute{
			Optional:    true,
			Description: "The grid position: x, y, w and h as whole numbers.",
			Attributes: map[string]schema.Attribute{
				"x": schema.Int64Attribute{Required: true},
				"y": schema.Int64Attribute{Required: true},
				"w": schema.Int64Attribute{Required: true},
				"h": schema.Int64Attribute{Required: true},
			},
		},
		extraAttribute: jsonAttribute("A JSON object merged into the widget last, written with jsonencode(). A key the widget writes is refused."),
	}
	descriptions := map[string]string{
		"id": "The widget's id.", "title": "The widget's title.", "type": "The widget type, such as stat or timeseries.",
		"provider": "The provider id the query runs against (providerId).", "query": "The query text.",
		"unit": "The unit shown with the value.", "description": "The widget's description.",
		"color": "The widget's colour.", "plugin_id": "The plugin id for a plugin widget.", "data_kind": "The data kind (dataKind).",
	}
	for name := range widgetStringAttrs {
		attrs[name] = schema.StringAttribute{Optional: true, Description: descriptions[name]}
	}
	for name := range widgetJSONAttrs {
		attrs[name] = jsonAttribute("A JSON value written with jsonencode(), passed through as written.")
	}
	return map[string]schema.Block{
		widgetBlock: schema.ListNestedBlock{NestedObject: schema.NestedBlockObject{Attributes: attrs}},
	}
}

// reconcileJSON is the planned value of a free-form attribute. An unset value plans null. A value equal to the prior
// one plans the prior text, so formatting never plans a change. Otherwise the configured text is planned.
func reconcileJSON(ctx context.Context, cfg, prior JSONValue) JSONValue {
	if cfg.IsUnknown() {
		return cfg
	}
	if cfg.IsNull() {
		return NewJSONNull()
	}
	if prior.IsNull() || prior.IsUnknown() {
		return cfg
	}
	if equal, diags := prior.StringSemanticEquals(ctx, cfg); !diags.HasError() && equal {
		return prior
	}
	return cfg
}

// planTypedFields plans the free-form attributes of the typed form from the configuration and the prior state, which
// is nil on create. The widget blocks are matched to the prior blocks by position.
func planTypedFields(ctx context.Context, config, prior attrReader, plan attrWriter) diag.Diagnostics {
	diags := make(diag.Diagnostics, 0, 8)
	priorJSON := func(name string) JSONValue {
		if prior == nil {
			return NewJSONNull()
		}
		var v JSONValue
		diags.Append(prior.GetAttribute(ctx, path.Root(name), &v)...)
		return v
	}
	for _, name := range append([]string{extraAttribute}, topJSONNames()...) {
		var cfg JSONValue
		diags.Append(config.GetAttribute(ctx, path.Root(name), &cfg)...)
		diags.Append(plan.SetAttribute(ctx, path.Root(name), reconcileJSON(ctx, cfg, priorJSON(name)))...)
	}
	if diags.HasError() {
		return diags
	}
	return append(diags, planWidgets(ctx, config, prior, plan)...)
}

// planWidgets plans the free-form attributes of each widget block.
func planWidgets(ctx context.Context, config, prior attrReader, plan attrWriter) diag.Diagnostics {
	var cfgList types.List
	diags := config.GetAttribute(ctx, path.Root(widgetBlock), &cfgList)
	if diags.HasError() || cfgList.IsNull() || cfgList.IsUnknown() {
		return diags
	}
	priorElements := priorWidgetElements(ctx, prior, &diags)
	elements := make([]attr.Value, 0, len(cfgList.Elements()))
	for i, element := range cfgList.Elements() {
		object, ok := element.(basetypes.ObjectValue)
		if !ok {
			diags.AddError("Invalid widget", fmt.Sprintf("widget block has type %T", element))
			return diags
		}
		var priorAttrs map[string]attr.Value
		if i < len(priorElements) {
			if po, ok := priorElements[i].(basetypes.ObjectValue); ok {
				priorAttrs = po.Attributes()
			}
		}
		planned, d := planWidget(ctx, object, priorAttrs)
		diags.Append(d...)
		elements = append(elements, planned)
	}
	list, d := types.ListValue(widgetObjectType, elements)
	diags.Append(d...)
	diags.Append(plan.SetAttribute(ctx, path.Root(widgetBlock), list)...)
	return diags
}

// priorWidgetElements returns the widget blocks of the prior state, or none on create.
func priorWidgetElements(ctx context.Context, prior attrReader, diags *diag.Diagnostics) []attr.Value {
	if prior == nil {
		return nil
	}
	var priorList types.List
	diags.Append(prior.GetAttribute(ctx, path.Root(widgetBlock), &priorList)...)
	if priorList.IsNull() || priorList.IsUnknown() {
		return nil
	}
	return priorList.Elements()
}

// planWidget plans the free-form attributes of one widget block against the prior block with the same position.
func planWidget(ctx context.Context, object basetypes.ObjectValue, priorAttrs map[string]attr.Value) (attr.Value, diag.Diagnostics) {
	attrs := map[string]attr.Value{}
	for name, v := range object.Attributes() {
		attrs[name] = v
	}
	for name := range widgetJSONAttrs {
		attrs[name] = reconcileJSON(ctx, jsonOf(attrs[name]), jsonOf(priorAttrs[name]))
	}
	attrs[extraAttribute] = reconcileJSON(ctx, jsonOf(attrs[extraAttribute]), jsonOf(priorAttrs[extraAttribute]))
	return types.ObjectValue(widgetAttrTypes, attrs)
}

// jsonOf returns a free-form value, or null when the attribute is absent.
func jsonOf(v attr.Value) JSONValue {
	if j, ok := v.(JSONValue); ok {
		return j
	}
	return NewJSONNull()
}

// topJSONNames lists the top-level free-form attributes, other than extra.
func topJSONNames() []string {
	names := make([]string, 0, len(topJSONAttrs))
	for name := range topJSONAttrs {
		names = append(names, name)
	}
	return names
}

// typedFormUsed says whether a configuration, plan or state uses the typed form: any typed attribute, extra, or a
// widget block is set. An unknown value counts as set, so the check waits for the value.
func typedFormUsed(ctx context.Context, src attrReader) (bool, diag.Diagnostics) {
	used, diags := typedValuesSet(ctx, src)
	if used {
		return true, diags
	}
	var widgets types.List
	diags.Append(src.GetAttribute(ctx, path.Root(widgetBlock), &widgets)...)
	if widgets.IsNull() {
		return false, diags
	}
	return widgets.IsUnknown() || len(widgets.Elements()) > 0, diags
}

// typedValuesSet says whether any top-level typed attribute, free-form attribute or extra is set or unknown.
func typedValuesSet(ctx context.Context, src attrReader) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	for name := range topStringAttrs {
		var v types.String
		diags.Append(src.GetAttribute(ctx, path.Root(name), &v)...)
		if v.IsUnknown() || !v.IsNull() {
			return true, diags
		}
	}
	for name := range topIntAttrs {
		var v types.Int64
		diags.Append(src.GetAttribute(ctx, path.Root(name), &v)...)
		if v.IsUnknown() || !v.IsNull() {
			return true, diags
		}
	}
	for _, name := range append([]string{extraAttribute}, topJSONNames()...) {
		var v JSONValue
		diags.Append(src.GetAttribute(ctx, path.Root(name), &v)...)
		if v.IsUnknown() || !v.IsNull() {
			return true, diags
		}
	}
	return false, diags
}

// keySet returns the keys of a table as a set.
func keySet(keys []string) map[string]bool {
	set := make(map[string]bool, len(keys))
	for _, k := range keys {
		set[k] = true
	}
	return set
}

// members collects the keys of one JSON object. The keys of the table are written in the table's order, then the keys
// of extra in the order they were written.
type members struct {
	values     map[string]any
	extraOrder []string
}

func newMembers() *members {
	return &members{values: map[string]any{}}
}

// jsonMember is one member of a JSON object, with its value's text kept as written.
type jsonMember struct {
	key   string
	value json.RawMessage
}

// jsonMembers reads a JSON object's members in the order written. A repeated key is an error.
func jsonMembers(raw json.RawMessage) ([]jsonMember, error) {
	if !isObject(raw) {
		return nil, errors.New("must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("read the object: %w", err)
	}
	var out []jsonMember
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("read a key: %w", err)
		}
		key, ok := tok.(string)
		if !ok {
			return nil, errors.New("a key must be a string")
		}
		if seen[key] {
			return nil, fmt.Errorf("the key %q is repeated", key)
		}
		seen[key] = true
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, fmt.Errorf("read the value of %q: %w", key, err)
		}
		out = append(out, jsonMember{key: key, value: value})
	}
	return out, nil
}

// merge adds the members of an extra object. A key the table covers is refused, whatever its value.
func (m *members) merge(extra []jsonMember, table []string, where string) error {
	covered := keySet(table)
	for _, e := range extra {
		if covered[e.key] {
			return fmt.Errorf("extra sets %q, which %s already writes", e.key, where)
		}
		m.values[e.key] = e.value
		m.extraOrder = append(m.extraOrder, e.key)
	}
	return nil
}

// encode writes the object: the keys of table that are set, in table order, then the extra keys in the order written.
func (m *members) encode(table []string) (json.RawMessage, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	first := true
	write := func(key string) error {
		value, ok := m.values[key]
		if !ok {
			return nil
		}
		name, err := json.Marshal(key)
		if err != nil {
			return fmt.Errorf("encode key %q: %w", key, err)
		}
		v, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("encode %q: %w", key, err)
		}
		if !first {
			buf.WriteByte(',')
		}
		first = false
		buf.Write(name)
		buf.WriteByte(':')
		buf.Write(v)
		return nil
	}
	for _, key := range table {
		if err := write(key); err != nil {
			return nil, err
		}
	}
	for _, key := range m.extraOrder {
		if err := write(key); err != nil {
			return nil, err
		}
	}
	buf.WriteByte('}')
	return json.RawMessage(buf.Bytes()), nil
}

// buildTypedDocument writes the typed values as a document, in the order of the published schema.
func buildTypedDocument(ctx context.Context, src attrReader) (string, error) {
	top := newMembers()
	if err := buildTopScalars(ctx, src, top.values); err != nil {
		return "", err
	}
	for name, key := range topJSONAttrs {
		raw, present, err := readJSON(ctx, src, name)
		if err != nil {
			return "", err
		}
		if present {
			top.values[key] = raw
		}
	}
	widgets, err := buildWidgets(ctx, src)
	if err != nil {
		return "", err
	}
	top.values[widgetsKey] = widgets
	top.values[schemaVersion] = json.RawMessage("1")
	if mergeErr := mergeTopExtra(ctx, src, top); mergeErr != nil {
		return "", mergeErr
	}
	doc, err := top.encode(documentTopKeys)
	if err != nil {
		return "", err
	}
	return string(doc), nil
}

// buildTopScalars writes the set string and whole-number attributes into the top-level document.
func buildTopScalars(ctx context.Context, src attrReader, top map[string]any) error {
	for name, key := range topStringAttrs {
		v, err := readString(ctx, src, name)
		if err != nil {
			return err
		}
		if !v.IsNull() {
			top[key] = v.ValueString()
		}
	}
	for name, key := range topIntAttrs {
		var v types.Int64
		if err := getAttr(ctx, src, name, &v); err != nil {
			return err
		}
		if v.IsUnknown() {
			return errUnknownValue
		}
		if !v.IsNull() {
			top[key] = v.ValueInt64()
		}
	}
	return nil
}

// mergeTopExtra merges the extra object of the top level into the document, refusing a key the typed form writes.
func mergeTopExtra(ctx context.Context, src attrReader, top *members) error {
	raw, present, err := readJSON(ctx, src, extraAttribute)
	if err != nil || !present {
		return err
	}
	extra, err := jsonMembers(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", extraAttribute, err)
	}
	return top.merge(extra, documentTopKeys, "a typed attribute")
}

// readString reads a string attribute, refusing an unknown value.
func readString(ctx context.Context, src attrReader, name string) (types.String, error) {
	var v types.String
	if err := getAttr(ctx, src, name, &v); err != nil {
		return v, err
	}
	if v.IsUnknown() {
		return v, errUnknownValue
	}
	return v, nil
}

// readJSON reads a free-form attribute as one JSON value. present is false when it is null.
func readJSON(ctx context.Context, src attrReader, name string) (raw json.RawMessage, present bool, err error) {
	var v JSONValue
	if err := getAttr(ctx, src, name, &v); err != nil {
		return nil, false, err
	}
	return jsonText(v, name)
}

// jsonText returns the text of a free-form value after checking that it is one JSON value.
func jsonText(v JSONValue, name string) (raw json.RawMessage, present bool, err error) {
	if v.IsUnknown() {
		return nil, false, errUnknownValue
	}
	if v.IsNull() {
		return nil, false, nil
	}
	trimmed := bytes.TrimSpace([]byte(v.ValueString()))
	if !json.Valid(trimmed) {
		return nil, false, fmt.Errorf("%s is not valid JSON; write it with jsonencode()", name)
	}
	return json.RawMessage(trimmed), true, nil
}

// buildWidgets writes each widget block, in order.
func buildWidgets(ctx context.Context, src attrReader) ([]json.RawMessage, error) {
	var list types.List
	if err := getAttr(ctx, src, widgetBlock, &list); err != nil {
		return nil, err
	}
	if list.IsUnknown() {
		return nil, errUnknownValue
	}
	out := []json.RawMessage{}
	if list.IsNull() {
		return out, nil
	}
	for _, element := range list.Elements() {
		object, ok := element.(basetypes.ObjectValue)
		if !ok {
			return nil, fmt.Errorf("widget block has type %T", element)
		}
		if object.IsUnknown() {
			return nil, errUnknownValue
		}
		widget, err := widgetToJSON(object.Attributes())
		if err != nil {
			return nil, err
		}
		out = append(out, widget)
	}
	return out, nil
}

// widgetLabel names a widget in an error message, by its id when it is known.
func widgetLabel(id string) string {
	if id == "" {
		return ""
	}
	return fmt.Sprintf("widget %q: ", id)
}

// widgetID returns the id of a widget block, or empty when it is null or unknown.
func widgetID(attrs map[string]attr.Value) string {
	if s, ok := attrs["id"].(basetypes.StringValue); ok && !s.IsNull() && !s.IsUnknown() {
		return s.ValueString()
	}
	return ""
}

// widgetToJSON writes one widget block in the order of the published schema.
func widgetToJSON(attrs map[string]attr.Value) (json.RawMessage, error) {
	id := widgetID(attrs)
	w := newMembers()
	if err := widgetScalars(attrs, w.values); err != nil {
		return nil, fmt.Errorf("%s%w", widgetLabel(id), err)
	}
	for name, key := range widgetJSONAttrs {
		v, ok := attrs[name].(JSONValue)
		if !ok {
			continue
		}
		raw, present, err := jsonText(v, name)
		if err != nil {
			return nil, fmt.Errorf("%s%w", widgetLabel(id), err)
		}
		if present {
			w.values[key] = raw
		}
	}
	if err := widgetExtra(attrs, w, id); err != nil {
		return nil, err
	}
	return w.encode(documentWidgetKeys)
}

// widgetExtra merges the extra object of one widget, refusing a key the widget writes.
func widgetExtra(attrs map[string]attr.Value, w *members, id string) error {
	v, ok := attrs[extraAttribute].(JSONValue)
	if !ok {
		return nil
	}
	raw, present, err := jsonText(v, extraAttribute)
	if err != nil {
		return fmt.Errorf("%s%w", widgetLabel(id), err)
	}
	if !present {
		return nil
	}
	extra, err := jsonMembers(raw)
	if err != nil {
		return fmt.Errorf("%s%s: %w", widgetLabel(id), extraAttribute, err)
	}
	if err := w.merge(extra, documentWidgetKeys, "a widget attribute"); err != nil {
		return fmt.Errorf("%s%w", widgetLabel(id), err)
	}
	return nil
}

// widgetScalars writes the set string attributes and the layout of one widget. The layout keeps x, y, w, h in order.
func widgetScalars(attrs map[string]attr.Value, widget map[string]any) error {
	for name, key := range widgetStringAttrs {
		value, present, err := valueToJSON(attrs[name])
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if present {
			widget[key] = value
		}
	}
	layout, ok := attrs[layoutAttr].(basetypes.ObjectValue)
	if !ok || layout.IsNull() {
		return nil
	}
	if layout.IsUnknown() {
		return errUnknownValue
	}
	parts := make([]string, 0, len(layoutNames))
	for _, name := range layoutNames {
		n, ok := layout.Attributes()[name].(basetypes.Int64Value)
		if !ok || n.IsUnknown() {
			return errUnknownValue
		}
		parts = append(parts, fmt.Sprintf("%q:%d", name, n.ValueInt64()))
	}
	widget[layoutAttr] = json.RawMessage("{" + joinComma(parts) + "}")
	return nil
}

func joinComma(parts []string) string {
	var buf bytes.Buffer
	for i, p := range parts {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteString(p)
	}
	return buf.String()
}

// checkFreeFormConfig checks each free-form value whose own configured value is known, without waiting for the rest of
// the configuration: it parses as one JSON value, extra is an object, and no key of extra is one the typed form writes.
func checkFreeFormConfig(ctx context.Context, src attrReader) diag.Diagnostics {
	var diags diag.Diagnostics
	for _, name := range append([]string{extraAttribute}, topJSONNames()...) {
		var v JSONValue
		diags.Append(src.GetAttribute(ctx, path.Root(name), &v)...)
		if diags.HasError() {
			return diags
		}
		var table []string
		if name == extraAttribute {
			table = documentTopKeys
		}
		checkFreeFormValue(v, path.Root(name), "", name, table, &diags)
	}
	checkWidgetsConfig(ctx, src, &diags)
	return diags
}

// checkWidgetsConfig runs checkFreeFormConfig over each widget block whose attributes are known.
func checkWidgetsConfig(ctx context.Context, src attrReader, diags *diag.Diagnostics) {
	var list types.List
	diags.Append(src.GetAttribute(ctx, path.Root(widgetBlock), &list)...)
	if list.IsNull() || list.IsUnknown() {
		return
	}
	for i, element := range list.Elements() {
		object, ok := element.(basetypes.ObjectValue)
		if !ok || object.IsUnknown() {
			continue
		}
		attrs := object.Attributes()
		id := widgetID(attrs)
		block := path.Root(widgetBlock).AtListIndex(i)
		for name := range widgetJSONAttrs {
			checkFreeFormValue(jsonOf(attrs[name]), block.AtName(name), id, name, nil, diags)
		}
		checkFreeFormValue(jsonOf(attrs[extraAttribute]), block.AtName(extraAttribute), id, extraAttribute, documentWidgetKeys, diags)
	}
}

// checkFreeFormValue reports a value that does not parse, or an extra whose keys the typed form writes. table is the
// keys the enclosing object writes; nil means the value is not extra, so only its JSON is checked.
func checkFreeFormValue(v JSONValue, at path.Path, id, name string, table []string, diags *diag.Diagnostics) {
	if v.IsUnknown() || v.IsNull() {
		return
	}
	raw, _, err := jsonText(v, name)
	if err != nil {
		diags.AddAttributeError(at, "Invalid JSON value", widgetLabel(id)+err.Error())
		return
	}
	if table == nil {
		return
	}
	extra, err := jsonMembers(raw)
	if err != nil {
		diags.AddAttributeError(at, "Invalid extra", widgetLabel(id)+name+": "+err.Error())
		return
	}
	if clash, found := firstCovered(extra, table); found {
		diags.AddAttributeError(at, "Clashing extra key",
			fmt.Sprintf("%sextra sets %q, which the typed form already writes", widgetLabel(id), clash))
	}
}

// firstCovered returns the first key of extra that the table covers.
func firstCovered(extra []jsonMember, table []string) (string, bool) {
	covered := keySet(table)
	for _, e := range extra {
		if covered[e.key] {
			return e.key, true
		}
	}
	return "", false
}

// valueToJSON writes a typed framework value as its JSON value. present is false for null.
func valueToJSON(v attr.Value) (value any, present bool, err error) {
	if v == nil || v.IsNull() {
		return nil, false, nil
	}
	if v.IsUnknown() {
		return nil, false, errUnknownValue
	}
	switch t := v.(type) {
	case basetypes.StringValue:
		return t.ValueString(), true, nil
	case basetypes.Int64Value:
		return t.ValueInt64(), true, nil
	}
	return nil, false, fmt.Errorf("unsupported value of type %T", v)
}

// setTypedFromDocument writes the typed attributes from a saved document. Each key a typed attribute covers moves into
// that attribute, as compact JSON for a free-form one; a key nothing covers goes to extra; an absent key is null.
// Building a document from the result gives the same document.
func setTypedFromDocument(ctx context.Context, dst attrWriter, raw []byte) error {
	value, err := decodeNumbers(raw)
	if err != nil {
		return err
	}
	doc, ok := value.(map[string]any)
	if !ok {
		return errors.New("the saved document is not an object")
	}
	if n, ok := doc[schemaVersion].(json.Number); ok && n == "1" {
		delete(doc, schemaVersion)
	}
	if err = setTopFromDocument(ctx, dst, doc); err != nil {
		return err
	}
	widgets, err := widgetsFromDocument(doc)
	if err != nil {
		return err
	}
	if err = setTyped(ctx, dst, widgetBlock, widgets); err != nil {
		return err
	}
	extra, err := remainderJSON(doc)
	if err != nil {
		return err
	}
	return setTyped(ctx, dst, extraAttribute, extra)
}

// setTopFromDocument moves the top-level keys the typed attributes cover out of the document, and writes them.
func setTopFromDocument(ctx context.Context, dst attrWriter, doc map[string]any) error {
	for name, key := range topStringAttrs {
		s, ok := doc[key].(string)
		if ok {
			delete(doc, key)
		}
		if err := setTyped(ctx, dst, name, stringOrNull(s, ok)); err != nil {
			return err
		}
	}
	for name, key := range topIntAttrs {
		i, ok := intFrom(doc[key])
		if ok {
			delete(doc, key)
		}
		if err := setTyped(ctx, dst, name, int64OrNull(i, ok)); err != nil {
			return err
		}
	}
	for name, key := range topJSONAttrs {
		if err := setTopJSON(ctx, dst, doc, name, key); err != nil {
			return err
		}
	}
	return nil
}

// setTopJSON moves one free-form top-level key out of the document and writes it as compact JSON.
func setTopJSON(ctx context.Context, dst attrWriter, doc map[string]any, name, key string) error {
	v, present := doc[key]
	if present {
		delete(doc, key)
	}
	text, err := jsonValueOrNull(v, present)
	if err != nil {
		return err
	}
	return setTyped(ctx, dst, name, text)
}

// widgetsFromDocument reads the widgets key into the widget block list, and removes it from the document. A document
// without widgets has an empty list, as a configuration without blocks does.
func widgetsFromDocument(doc map[string]any) (types.List, error) {
	items, ok := doc[widgetsKey].([]any)
	if !ok {
		if _, present := doc[widgetsKey]; present {
			return types.ListNull(widgetObjectType), errors.New("widgets must be a list")
		}
		return types.ListValueMust(widgetObjectType, []attr.Value{}), nil
	}
	delete(doc, widgetsKey)
	elements := make([]attr.Value, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			return types.ListNull(widgetObjectType), errors.New("a widget must be an object")
		}
		widget, err := widgetFromJSON(m)
		if err != nil {
			return types.ListNull(widgetObjectType), err
		}
		elements = append(elements, widget)
	}
	list, diags := types.ListValue(widgetObjectType, elements)
	if diags.HasError() {
		return types.ListNull(widgetObjectType), fmt.Errorf("widget list: %s", diags[0].Detail())
	}
	return list, nil
}

// widgetFromJSON reads one widget object into a widget block value.
func widgetFromJSON(m map[string]any) (attr.Value, error) {
	values := map[string]attr.Value{}
	for name, key := range widgetStringAttrs {
		s, ok := m[key].(string)
		if ok {
			delete(m, key)
		}
		values[name] = stringOrNull(s, ok)
	}
	for name, key := range widgetJSONAttrs {
		v, present := m[key]
		if present {
			delete(m, key)
		}
		text, err := jsonValueOrNull(v, present)
		if err != nil {
			return nil, err
		}
		values[name] = text
	}
	layout, err := widgetLayout(m)
	if err != nil {
		return nil, err
	}
	values[layoutAttr] = layout
	extra, err := remainderJSON(m)
	if err != nil {
		return nil, err
	}
	values[extraAttribute] = extra
	object, diags := types.ObjectValue(widgetAttrTypes, values)
	if diags.HasError() {
		return nil, fmt.Errorf("widget: %s", diags[0].Detail())
	}
	return object, nil
}

// widgetLayout takes the layout key out of a widget. A layout that is not x, y, w and h as whole numbers cannot be
// read into the typed form, so the dashboard is kept in its document form.
func widgetLayout(m map[string]any) (attr.Value, error) {
	raw, present := m[layoutAttr]
	if !present {
		return types.ObjectNull(layoutAttrTypes), nil
	}
	layout, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("a widget layout must be an object of x, y, w and h; keep this dashboard in its document form")
	}
	l, fits := layoutFromJSON(layout)
	if !fits {
		return nil, errors.New("a widget layout must hold x, y, w and h as whole numbers; keep this dashboard in its document form")
	}
	delete(m, layoutAttr)
	return l, nil
}

// layoutFromJSON reads a layout that holds exactly x, y, w and h as whole numbers.
func layoutFromJSON(layout map[string]any) (attr.Value, bool) {
	if len(layout) != len(layoutNames) {
		return nil, false
	}
	values := map[string]attr.Value{}
	for _, name := range layoutNames {
		i, ok := intFrom(layout[name])
		if !ok {
			return nil, false
		}
		values[name] = types.Int64Value(i)
	}
	object, diags := types.ObjectValue(layoutAttrTypes, values)
	if diags.HasError() {
		return nil, false
	}
	return object, true
}

// remainderJSON returns the keys no typed attribute covers as an extra JSON object, or null when there are none.
func remainderJSON(m map[string]any) (JSONValue, error) {
	if len(m) == 0 {
		return NewJSONNull(), nil
	}
	text, err := compactJSON(m)
	if err != nil {
		return NewJSONNull(), err
	}
	return NewJSONValue(text), nil
}

// jsonValueOrNull writes a value the document holds as compact JSON. A missing value is null.
func jsonValueOrNull(v any, present bool) (JSONValue, error) {
	if !present || v == nil {
		return NewJSONNull(), nil
	}
	text, err := compactJSON(v)
	if err != nil {
		return NewJSONNull(), err
	}
	return NewJSONValue(text), nil
}

// compactJSON writes a decoded value as compact JSON, keeping its numbers as they were written.
func compactJSON(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", fmt.Errorf("encode the value: %w", err)
	}
	return string(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}

// intFrom reads a JSON number that is a whole number.
func intFrom(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := strconv.ParseInt(string(n), 10, 64)
	return i, err == nil
}

func stringOrNull(s string, present bool) types.String {
	if !present {
		return types.StringNull()
	}
	return types.StringValue(s)
}

func int64OrNull(i int64, present bool) types.Int64 {
	if !present {
		return types.Int64Null()
	}
	return types.Int64Value(i)
}

func getAttr(ctx context.Context, src attrReader, name string, target any) error {
	return diagsError(src.GetAttribute(ctx, path.Root(name), target), name)
}

func setTyped(ctx context.Context, dst attrWriter, name string, value any) error {
	return diagsError(dst.SetAttribute(ctx, path.Root(name), value), name)
}

func diagsError(diags diag.Diagnostics, name string) error {
	if !diags.HasError() {
		return nil
	}
	return fmt.Errorf("%s: %s", name, diags[0].Detail())
}
