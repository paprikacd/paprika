package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPublicBrowserTracingConfig(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "Authorization=private")
	for _, tc := range []struct {
		path, ratio string
		enabled     bool
	}{
		{"/telemetry/v1/traces", "0.1", true},
		{"https://foreign.test/v1/traces", "1", false},
		{"//foreign.test/v1/traces", "1", false},
		{"/v1/traces?key=private", "1", false},
		{"/telemetry/v1/traces", "NaN", false},
		{"/telemetry/v1/traces", "0", false},
	} {
		t.Setenv("PAPRIKA_BROWSER_OTLP_PATH", tc.path)
		t.Setenv("PAPRIKA_BROWSER_TRACE_RATIO", tc.ratio)
		w := httptest.NewRecorder()
		PublicConfigHandler(Config{}, nil)(w, httptest.NewRequestWithContext(t.Context(), "GET", "/auth/config", http.NoBody))
		require.Equal(t, 200, w.Code)
		var doc map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &doc))
		if tc.enabled {
			require.Equal(t, map[string]any{"endpoint": tc.path, "sampleRatio": 0.1}, doc["browserTracing"])
		} else {
			require.Nil(t, doc["browserTracing"])
		}
		require.NotContains(t, w.Body.String(), "private")
	}
}
