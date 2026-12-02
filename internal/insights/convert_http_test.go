package insights

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// convertBody builds a convert request. The source is a string, so its text is escaped by encoding/json.
func convertBody(t *testing.T, source, from, to string) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]string{"source": source, "from": from, "to": to})
	require.NoError(t, err)
	return body
}

const convertRowsYAML = `schemaVersion: 1
id: rows-demo
title: Rows demo
timeRange: 1h
refreshInterval: 30
rows:
  - h: 2
    widgets:
      - { id: requests, title: Requests, type: stat }
      - { id: errors, title: Errors, type: stat }
`

// YAML with rows goes in, and JSON with explicit layouts comes out, with the counts.
func TestConvertEndpoint(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()

	w := request(t, h, "POST", "/api/dashboards/convert", convertBody(t, convertRowsYAML, "yaml", "json"), nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got convertResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, 1, got.Dashboards)
	require.Equal(t, 0, got.SavedQueries)
	require.NotContains(t, got.Output, `"rows"`)
	require.Contains(t, got.Output, `"layout"`)
	var compiled struct {
		Widgets []struct {
			ID     string `json:"id"`
			Layout struct {
				W int `json:"w"`
				H int `json:"h"`
			} `json:"layout"`
		} `json:"widgets"`
	}
	require.NoError(t, json.Unmarshal([]byte(got.Output), &compiled))
	require.Len(t, compiled.Widgets, 2)
	require.Equal(t, 6, compiled.Widgets[0].Layout.W, "two widgets in a row share twelve columns")
	require.Equal(t, 2, compiled.Widgets[0].Layout.H, "the widget takes its row's height")

	// A JSON document written back as YAML keeps its key order.
	document := `{"schemaVersion":1,"id":"plain","title":"Plain","timeRange":"1h","refreshInterval":30,"widgets":[]}`
	w = request(t, h, "POST", "/api/dashboards/convert", convertBody(t, document, "json", "yaml"), nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	require.True(t, strings.HasPrefix(got.Output, "schemaVersion: 1\nid: plain\n"), got.Output)
}

func TestConvertEndpointRefusesBadRequests(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()

	cases := map[string][]byte{
		"unreadable source": convertBody(t, "id: [", "yaml", "json"),
		"unknown from":      convertBody(t, convertRowsYAML, "xml", "json"),
		"unknown to":        convertBody(t, convertRowsYAML, "yaml", "toml"),
	}
	for name, body := range cases {
		w := request(t, h, "POST", "/api/dashboards/convert", body, nil)
		require.Equal(t, http.StatusBadRequest, w.Code, "%s: %s", name, w.Body)
	}
	w := request(t, h, "POST", "/api/dashboards/convert", convertBody(t, convertRowsYAML, "xml", "json"), nil)
	require.Contains(t, w.Body.String(), "json or yaml")

	w = request(t, h, "POST", "/api/dashboards/convert", convertBody(t, convertRowsYAML, "yaml", "toml"), nil)
	require.Contains(t, w.Body.String(), "json, yaml, typescript or terraform")
}

// TypeScript is a form the endpoint writes, as a program; the endpoint never runs one.
func TestConvertEndpointWritesTypeScript(t *testing.T) {
	s, _ := testService(t)
	w := request(t, s.Handler(), "POST", "/api/dashboards/convert", convertBody(t, convertRowsYAML, "yaml", "typescript"), nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got convertResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	require.True(t, strings.HasPrefix(got.Output, `import { Dashboard, stat } from "@paprika/insights"`), got.Output)
	require.Contains(t, got.Output, "export default new Dashboard(")
	require.NotContains(t, got.Output, `"rows"`)
}

// A body past the dry run's limit is refused before it is decoded.
func TestConvertEndpointRefusesAnOversizeBody(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()
	body := convertBody(t, strings.Repeat("a", maxCheckRequestBytes), "yaml", "json")

	w := request(t, h, "POST", "/api/dashboards/convert", body, nil)

	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "invalid dashboard convert request")
}
