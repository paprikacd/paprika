// Package insightsschema embeds the published authoring contracts. The UI's
// schema-artifacts tests compare these exact files with the canonical Zod models.
package insightsschema

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
)

//go:embed dashboard.schema.json
var dashboardSchema []byte

//go:embed saved-query.schema.json
var savedQuerySchema []byte

// pluginConfigSchemaBundle holds one configuration schema per built-in plugin id, under $defs.
//
//go:embed widget-plugin-configs.schema.json
var pluginConfigSchemaBundle []byte

// PluginConfigSchemas returns the published built-in plugin configuration bundle. Each plugin's schema is at
// $defs/<plugin id>, and every bundled plugin declares its data kind in x-dataKind. The caller gets its own copy.
func PluginConfigSchemas() json.RawMessage {
	return append(json.RawMessage(nil), pluginConfigSchemaBundle...)
}

// widgetPluginList is the committed list of plugin ids the UI registers by
// default. The UI test widget-plugin-list.contract.test.ts regenerates and checks it.
//
//go:embed widget-plugins.json
var widgetPluginList []byte

// statusTokensDocument mirrors the --gamma-status-* tokens in
// ui/packages/insights/src/gamma/gamma-theme.module.css (verified by
// insights-theme.contract.test.tsx).
//
//go:embed status-tokens.json
var statusTokensDocument []byte

// StatusTokens returns the published Gamma status token map.
func StatusTokens() json.RawMessage {
	return append(json.RawMessage(nil), statusTokensDocument...)
}

// BuiltInWidgetPlugins returns the plugin ids the Insights UI registers by
// default, sorted. Hosts may register further plugins, so a plugin id outside this
// list is not an error by itself.
func BuiltInWidgetPlugins() ([]string, error) {
	list, err := decodeWidgetPluginList()
	if err != nil {
		return nil, err
	}
	return list.PluginIDs, nil
}

// BuiltInWidgetPluginCapabilities returns the document capabilities of the built-in
// plugins, keyed by plugin id and then by capability name ("annotations",
// "tooltipView", "selection"). Only supported capabilities appear. It is generated
// from ui/packages/insights/src/plugins/plugin-capabilities.ts.
func BuiltInWidgetPluginCapabilities() (map[string]map[string]bool, error) {
	list, err := decodeWidgetPluginList()
	if err != nil {
		return nil, err
	}
	return list.Capabilities, nil
}

type widgetPluginListDocument struct {
	SchemaVersion int                        `json:"schemaVersion"`
	PluginIDs     []string                   `json:"pluginIds"`
	Capabilities  map[string]map[string]bool `json:"capabilities"`
}

func decodeWidgetPluginList() (widgetPluginListDocument, error) {
	var list widgetPluginListDocument
	if err := json.Unmarshal(widgetPluginList, &list); err != nil {
		return list, fmt.Errorf("decode embedded widget plugin list: %w", err)
	}
	if list.SchemaVersion != 1 || len(list.PluginIDs) == 0 {
		return list, errors.New("embedded widget plugin list has no plugin ids")
	}
	return list, nil
}

var ErrUnknownKind = errors.New("schema kind must be dashboard, widget, saved_query, or plugin")

// Document returns an independent, compact schema. Widget extraction retains
// the root definitions because recursive plugin configuration refers to them.
func Document(kind string) (json.RawMessage, error) {
	var source []byte
	switch kind {
	case "dashboard":
		source = dashboardSchema
	case "saved_query":
		source = savedQuerySchema
	case "plugin":
		source = pluginConfigSchemaBundle
	case "widget":
		return widgetDocument()
	default:
		return nil, ErrUnknownKind
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, source); err != nil {
		return nil, fmt.Errorf("decode embedded authoring schema: %w", err)
	}
	return json.RawMessage(compact.Bytes()), nil
}

func widgetDocument() (json.RawMessage, error) {
	var root struct {
		Dialect     json.RawMessage `json:"$schema"`
		Definitions json.RawMessage `json:"$defs"`
		Comment     json.RawMessage `json:"$comment"`
		Properties  struct {
			Widgets struct {
				Items map[string]json.RawMessage `json:"items"`
			} `json:"widgets"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(dashboardSchema, &root); err != nil {
		return nil, fmt.Errorf("decode embedded dashboard schema: %w", err)
	}
	widget := root.Properties.Widgets.Items
	if len(widget) == 0 || len(root.Dialect) == 0 {
		return nil, errors.New("embedded dashboard schema has no widget contract")
	}
	widget["$schema"] = root.Dialect
	if len(root.Definitions) > 0 {
		widget["$defs"] = root.Definitions
	}
	if len(root.Comment) > 0 {
		widget["$comment"] = root.Comment
	}
	encoded, err := json.Marshal(widget)
	if err != nil {
		return nil, fmt.Errorf("encode embedded widget schema: %w", err)
	}
	return encoded, nil
}
