package insights

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDashboardProjectSchemaAndScopeEnforcement(t *testing.T) {
	t.Parallel()

	store, err := OpenStore(t.TempDir())
	require.NoError(t, err)
	s, err := NewServer(Config{InsecureDev: true}, store)
	require.NoError(t, err)

	makeDash := func(id, title, project string) []byte {
		doc := map[string]any{
			"schemaVersion":   1,
			"id":              id,
			"title":           title,
			"timeRange":       "1h",
			"refreshInterval": 0,
			"widgets":         []any{},
		}
		if project != "" {
			doc["project"] = project
		}
		b, _ := json.Marshal(doc)
		return b
	}

	// 1. Invalid project name rejected by schema validation.
	badRec := request(t, s.Handler(), http.MethodPut, "/api/dashboards/bad-proj", makeDash("bad-proj", "Bad", "INVALID_PROJ"), nil)
	require.Equal(t, http.StatusBadRequest, badRec.Code)

	// 2. Global caller creates three dashboards: payments, billing, and global (unscoped).
	require.Equal(t, http.StatusOK, request(t, s.Handler(), http.MethodPut, "/api/dashboards/pay-slo", makeDash("pay-slo", "Payments SLO", "payments"), nil).Code)
	require.Equal(t, http.StatusOK, request(t, s.Handler(), http.MethodPut, "/api/dashboards/bill-slo", makeDash("bill-slo", "Billing SLO", "billing"), nil).Code)
	require.Equal(t, http.StatusOK, request(t, s.Handler(), http.MethodPut, "/api/dashboards/fleet", makeDash("fleet", "Fleet Global", ""), nil).Code)

	// 3. Global caller can filter by ?project=payments.
	rec := request(t, s.Handler(), http.MethodGet, "/api/dashboards?project=payments", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var listResp struct {
		Dashboards []struct {
			ID      string `json:"id"`
			Project string `json:"project"`
		} `json:"dashboards"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listResp))
	require.Len(t, listResp.Dashboards, 1)
	require.Equal(t, "pay-slo", listResp.Dashboards[0].ID)
	require.Equal(t, "payments", listResp.Dashboards[0].Project)

	// 4. Project-scoped caller (payments only) sees ONLY payments dashboards.
	payHeaders := map[string]string{InsightsProjectsHeader: "payments"}
	rec = request(t, s.Handler(), http.MethodGet, "/api/dashboards", nil, payHeaders)
	require.Equal(t, http.StatusOK, rec.Code)
	listResp.Dashboards = nil
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listResp))
	require.Len(t, listResp.Dashboards, 1)
	require.Equal(t, "pay-slo", listResp.Dashboards[0].ID)

	// 5. Project-scoped caller can read payments, but gets 403 on billing & global.
	require.Equal(t, http.StatusOK, request(t, s.Handler(), http.MethodGet, "/api/dashboards/pay-slo", nil, payHeaders).Code)
	require.Equal(t, http.StatusForbidden, request(t, s.Handler(), http.MethodGet, "/api/dashboards/bill-slo", nil, payHeaders).Code)
	require.Equal(t, http.StatusForbidden, request(t, s.Handler(), http.MethodGet, "/api/dashboards/fleet", nil, payHeaders).Code)
	require.Equal(t, http.StatusForbidden, request(t, s.Handler(), http.MethodGet, "/api/dashboards/bill-slo/revisions", nil, payHeaders).Code)

	// 6. Project-scoped caller can create/update within payments, but CANNOT save to billing or hijack global ID.
	require.Equal(t, http.StatusOK, request(t, s.Handler(), http.MethodPut, "/api/dashboards/pay-lat", makeDash("pay-lat", "Payments Latency", "payments"), payHeaders).Code)
	require.Equal(t, http.StatusForbidden, request(t, s.Handler(), http.MethodPut, "/api/dashboards/bill-new", makeDash("bill-new", "Billing New", "billing"), payHeaders).Code)
	require.Equal(t, http.StatusForbidden, request(t, s.Handler(), http.MethodPut, "/api/dashboards/unscoped-new", makeDash("unscoped-new", "Unscoped", ""), payHeaders).Code)
	require.Equal(t, http.StatusForbidden, request(t, s.Handler(), http.MethodPut, "/api/dashboards/fleet", makeDash("fleet", "Hijacked Fleet", "payments"), payHeaders).Code)

	// 7. Project-scoped caller CANNOT delete billing/global, CAN delete its own payments dashboard.
	require.Equal(t, http.StatusForbidden, request(t, s.Handler(), http.MethodDelete, "/api/dashboards/bill-slo", nil, payHeaders).Code)
	require.Equal(t, http.StatusForbidden, request(t, s.Handler(), http.MethodDelete, "/api/dashboards/fleet", nil, payHeaders).Code)
	require.Equal(t, http.StatusNoContent, request(t, s.Handler(), http.MethodDelete, "/api/dashboards/pay-lat", nil, payHeaders).Code)

	// 8. Project-scoped caller CANNOT release managed ownership on billing/global dashboards,
	//    but CAN release ownership on its own payments dashboard.
	managedHeaders := map[string]string{
		headerManagedBy:     "cli",
		headerManagedSource: "git/paprika",
	}
	require.Equal(t, http.StatusOK, request(t, s.Handler(), http.MethodPut, "/api/dashboards/bill-managed", makeDash("bill-managed", "Billing Managed", "billing"), managedHeaders).Code)
	require.Equal(t, http.StatusOK, request(t, s.Handler(), http.MethodPut, "/api/dashboards/pay-managed", makeDash("pay-managed", "Payments Managed", "payments"), managedHeaders).Code)

	require.Equal(t, http.StatusForbidden, request(t, s.Handler(), http.MethodDelete, "/api/dashboards/bill-managed/ownership", nil, payHeaders).Code)
	require.Equal(t, http.StatusForbidden, request(t, s.Handler(), http.MethodDelete, "/api/dashboards/fleet/ownership", nil, payHeaders).Code)
	// Ownership on bill-managed must remain intact.
	billCheck := request(t, s.Handler(), http.MethodGet, "/api/dashboards/bill-managed", nil, nil)
	require.Equal(t, http.StatusOK, billCheck.Code)
	require.Equal(t, "cli", billCheck.Header().Get(headerManagedBy))
	// Payments caller can release ownership of its own dashboard.
	require.Equal(t, http.StatusNoContent, request(t, s.Handler(), http.MethodDelete, "/api/dashboards/pay-managed/ownership", nil, payHeaders).Code)
	payCheck := request(t, s.Handler(), http.MethodGet, "/api/dashboards/pay-managed", nil, payHeaders)
	require.Equal(t, http.StatusOK, payCheck.Code)
	require.Empty(t, payCheck.Header().Get(headerManagedBy))

	// 9. Project-scoped caller CANNOT restore or probe revisions of out-of-scope dashboards.
	payRestoreHeaders := map[string]string{
		InsightsProjectsHeader: "payments",
		"If-Match":             `"dummy-etag"`,
	}
	require.Equal(t, http.StatusForbidden, request(t, s.Handler(), http.MethodPost, "/api/dashboards/bill-slo/revisions/1/restore", nil, payRestoreHeaders).Code)
	require.Equal(t, http.StatusForbidden, request(t, s.Handler(), http.MethodPost, "/api/dashboards/bill-slo/revisions/999/restore", nil, payRestoreHeaders).Code)
	require.Equal(t, http.StatusForbidden, request(t, s.Handler(), http.MethodPost, "/api/dashboards/fleet/revisions/1/restore", nil, payRestoreHeaders).Code)
}
