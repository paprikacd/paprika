package insights

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAlertRulesCRUDAndPersistence(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	require.NoError(t, err)
	srv, err := NewServer(Config{InsecureDev: true}, store)
	require.NoError(t, err)
	handler := srv.Handler()

	// Empty list returns 200 with empty array.
	listReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/alert-rules", http.NoBody)
	listRec := httptest.NewRecorder()
	handler.ServeHTTP(listRec, listReq)
	require.Equal(t, http.StatusOK, listRec.Code)
	var listResp struct {
		Rules []AlertRule `json:"rules"`
	}
	require.NoError(t, json.Unmarshal(listRec.Body.Bytes(), &listResp))
	require.Empty(t, listResp.Rules)

	// Save a rule.
	payload := AlertRule{
		ID:              "rule-high-error-rate",
		Name:            "High 5xx Error Rate",
		ProviderID:      "prometheus-main",
		Query:           `sum(rate(http_requests_total{status=~"5.."}[5m]))`,
		Kind:            "metrics",
		Operator:        ">",
		Threshold:       0.05,
		ForMinutes:      5,
		Severity:        "critical",
		Channels:        []string{"slack"},
		EmitChartEvents: true,
		Enabled:         true,
		State:           "normal",
		Labels:          map[string]string{"team": "platform"},
	}
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	putReq := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/alert-rules/rule-high-error-rate", bytes.NewReader(raw))
	putRec := httptest.NewRecorder()
	handler.ServeHTTP(putRec, putReq)
	require.Equal(t, http.StatusOK, putRec.Code)

	// Re-open store and server to verify durable disk persistence.
	store2, err := OpenStore(dir)
	require.NoError(t, err)
	srv2, err := NewServer(Config{InsecureDev: true}, store2)
	require.NoError(t, err)

	listRec2 := httptest.NewRecorder()
	srv2.Handler().ServeHTTP(listRec2, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/alert-rules", http.NoBody))
	require.Equal(t, http.StatusOK, listRec2.Code)
	require.NoError(t, json.Unmarshal(listRec2.Body.Bytes(), &listResp))
	require.Len(t, listResp.Rules, 1)
	require.Equal(t, "rule-high-error-rate", listResp.Rules[0].ID)
	require.Equal(t, "High 5xx Error Rate", listResp.Rules[0].Name)

	// Delete the rule.
	delRec := httptest.NewRecorder()
	srv2.Handler().ServeHTTP(delRec, httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/alert-rules/rule-high-error-rate", http.NoBody))
	require.Equal(t, http.StatusNoContent, delRec.Code)

	// Deleting again returns 404.
	delRec2 := httptest.NewRecorder()
	srv2.Handler().ServeHTTP(delRec2, httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/alert-rules/rule-high-error-rate", http.NoBody))
	require.Equal(t, http.StatusNotFound, delRec2.Code)
}
