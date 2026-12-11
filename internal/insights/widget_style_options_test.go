package insights

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// The styling tables are the Go copy of the Zod members. Each must have the published schema's type, choices and
// bounds, so a choice added to the Zod enum or a moved bound fails here until the validator follows.
func TestWidgetStyleOptionsMatchThePublishedSchema(t *testing.T) {
	options := schemaNode(t, publishedDashboardSchema(t), "properties", "widgets", "items", "properties", "options", "properties")
	fields := make([]string, 0, len(widgetStyleFlags)+len(widgetStyleChoices)+len(widgetStyleNumbers)+1)
	for _, field := range widgetStyleFlags {
		require.Equal(t, map[string]any{"type": "boolean"}, options[field], field)
		fields = append(fields, field)
	}
	for _, choice := range widgetStyleChoices {
		node := schemaNode(t, options, choice.field)
		enum, _ := node["enum"].([]any)
		got := make([]string, 0, len(enum))
		for _, value := range enum {
			text, ok := value.(string)
			require.True(t, ok, "%s enum value %v is not a string", choice.field, value)
			got = append(got, text)
		}
		require.Equal(t, choice.allowed, got, choice.field)
		fields = append(fields, choice.field)
	}
	for _, bound := range widgetStyleNumbers {
		node := schemaNode(t, options, bound.field)
		want := "number"
		if bound.integer {
			want = "integer"
		}
		require.Equal(t, want, node["type"], bound.field)
		require.Equal(t, bound.min, node["minimum"], bound.field)
		require.Equal(t, bound.max, node["maximum"], bound.field)
		fields = append(fields, bound.field)
	}
	slo := schemaNode(t, options, "sloColors")
	_, members := schemaMembers(slo)
	require.Equal(t, sortedStrings(sloColorFields), members)
	require.Equal(t, false, slo["additionalProperties"])
	for _, field := range sloColorFields {
		require.Equal(t, "^#[0-9a-fA-F]{6}$", schemaNode(t, slo, "properties", field)["pattern"], field)
	}
	fields = append(fields, "sloColors")
	for _, field := range fields {
		require.Contains(t, optionFields, field, "%s is checked but not a member of the options object", field)
	}
}

func TestWidgetStyleOptionsRefuseWhatZodRefuses(t *testing.T) {
	valid := `{"gridStyle":"dashed","showPoints":true,"palette":"ocean","barRadius":4,"barGap":0.8,"maxFields":0,"mapMaxZoom":16,"mapInitialZoom":1,"statTone":"accent","sloColors":{"ok":"#1f6f4a","track":"#E0E0E0"},"traceIconMode":"icons","traceIcons":[{"match":"postgres","target":"service","kind":"emoji","value":"🐘","label":"Postgres"}],"traceFaviconTemplate":"https://icons.example.com/{host}.png"}`
	require.NoError(t, validateWidgetOptions(json.RawMessage(valid)))
	for raw, pointer := range map[string]string{
		`{"showPoints":"yes"}`:                                     "/showPoints",
		`{"gridStyle":"wavy"}`:                                     "/gridStyle",
		`{"palette":null}`:                                         "/palette",
		`{"barRadius":13}`:                                         "/barRadius",
		`{"barGap":-0.1}`:                                          "/barGap",
		`{"maxFields":2.5}`:                                        "/maxFields",
		`{"maxFields":7}`:                                          "/maxFields",
		`{"mapMaxZoom":0}`:                                         "/mapMaxZoom",
		`{"mapInitialZoom":9}`:                                     "/mapInitialZoom",
		`{"mapRegion":"mars"}`:                                     "/mapRegion",
		`{"sloColors":{"ok":"green"}}`:                             "/sloColors/ok",
		`{"sloColors":{"breach":"#ff0000"}}`:                       "/sloColors/breach",
		`{"sloColors":"#ff0000"}`:                                  "/sloColors",
		`{"statLabelPosition":"bottom-left"}`:                      "/statLabelPosition",
		`{"resourceLabelTheme":"mono"}`:                            "/resourceLabelTheme",
		`{"traceView":"tree","pieCallout":true}`:                   "/traceView",
		`{"traceIconMode":"svg"}`:                                  "/traceIconMode",
		`{"traceIcons":[{"match":"pg","kind":"svg","value":"x"}]}`: "/traceIcons/0/kind",
		`{"traceIcons":[{"match":"","kind":"emoji","value":"x"}]}`: "/traceIcons/0/match",
		`{"traceIcons":[{"match":"pg","kind":"emoji","value":"x","extra":1}]}`: "/traceIcons/0/extra",
		`{"traceFaviconTemplate":"   "}`:                                       "/traceFaviconTemplate",
	} {
		err := validateWidgetOptions(json.RawMessage(raw))
		require.Error(t, err, raw)
		var pointed *pointedError
		require.ErrorAs(t, err, &pointed, raw)
		require.Equal(t, pointer, pointed.pointer, raw)
	}
}
