package shorted

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/dataframe"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
)

func housingFixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name)) // #nosec G304 -- tests pass only repository-controlled fixture names.
	require.NoError(t, err)
	return string(raw)
}

func mutateHousingFixture(t *testing.T, raw string, mutate func(map[string]any)) string {
	t.Helper()
	var response map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &response))
	mutate(response)
	encoded, err := json.Marshal(response)
	require.NoError(t, err)
	return string(encoded)
}

func queryHousing(t *testing.T, fixture, operation string, limit int) (*dataframe.Frame, string) {
	t.Helper()
	s, calls := backend(t, 200, fixture)
	res, err := New().Query(context.Background(), connector.QueryRequest{
		Signal:      connector.SignalRecords,
		Config:      configured(t, s.URL, s.URL),
		Credentials: []byte(`{"apiToken":"public-token","adminToken":"admin-secret"}`),
		Limit:       limit,
		Query:       `{"operation":"` + operation + `"}`,
	})
	f := frameResult(t, res, err)
	call := <-calls
	require.Equal(t, "GET", call.method)
	require.Equal(t, "/api/admin/housing-crawl", call.path)
	require.Empty(t, call.body)
	require.Equal(t, "Bearer admin-secret", call.auth)
	require.NotEqual(t, "Bearer public-token", call.auth)
	require.Empty(t, calls)
	for _, forbidden := range []string{
		"RAW_BACKEND_NOTE", "RAW_SOURCE_DETAIL", "RAW_PARTIAL_", "raw_collector_revision",
		"raw_alarm_detail", "raw_schedule_name_not_projected", "public-token", "admin-secret",
	} {
		require.NotContains(t, string(res.Data), forbidden)
	}
	return f, string(res.Data)
}

func requireHousingBase(t *testing.T, f *dataframe.Frame, row int, complete bool, sectionStatus, sourceStatus string) {
	t.Helper()
	require.Equal(t, "2026-12-05T04:03:02Z", cell(t, f, row, "generated_at"))
	require.Equal(t, complete, cell(t, f, row, "complete"))
	require.Equal(t, sectionStatus, cell(t, f, row, "section_status"))
	require.Equal(t, sourceStatus, cell(t, f, row, "source_status"))
}

func TestAdminHousingOperationsAreFixedAndRequireAdminCredential(t *testing.T) {
	t.Parallel()
	for _, name := range housingOperationNames {
		op, ok := operations()[name]
		require.True(t, ok, name)
		require.Equal(t, "/api/admin/housing-crawl", op.path, name)
		require.True(t, op.admin, name)
		require.Empty(t, op.args, name)
		require.Empty(t, op.defaults, name)
		require.NotEmpty(t, op.fields, name)

		s, calls := backend(t, 200, housingFixture(t, "housing_status_partial.json"))
		res, err := New().Query(context.Background(), connector.QueryRequest{
			Signal:      connector.SignalRecords,
			Config:      configured(t, s.URL, s.URL),
			Credentials: []byte(`{"apiToken":"public-token"}`),
			Query:       `{"operation":"` + name + `"}`,
		})
		require.NoError(t, err, name)
		require.Equal(t, connector.StateNotConfigured, res.State, name)
		require.Empty(t, calls, name)
	}
}

func TestAdminHousingRigsFull(t *testing.T) {
	t.Parallel()
	f, _ := queryHousing(t, housingFixture(t, "housing_status_full.json"), "admin_housing_rigs", 0)
	require.Len(t, f.Rows, 3, "two portal rows for rig-1 and one portal-null row for rig-2")
	for row := range f.Rows {
		requireHousingBase(t, f, row, true, "available", "available")
	}
	require.Equal(t, "rig-1", cell(t, f, 0, "rig_id"))
	require.Equal(t, "rea", cell(t, f, 0, "portal_source"))
	require.Equal(t, true, cell(t, f, 0, "portal_blocked"))
	require.Equal(t, true, cell(t, f, 0, "last_drain_dry_run"))
	require.Equal(t, json.Number("0"), cell(t, f, 0, "last_drain_failed"))
	require.Equal(t, json.Number("12"), cell(t, f, 0, "last_drain_listings"))
	require.Equal(t, json.Number("0"), cell(t, f, 0, "in_flight_listings"))
	require.Equal(t, "warm", cell(t, f, 0, "chrome_state"))
	require.Equal(t, "installed", cell(t, f, 0, "driver_state"))
	require.Equal(t, "domain", cell(t, f, 1, "portal_source"))
	require.Equal(t, false, cell(t, f, 1, "portal_blocked"))
	require.Equal(t, json.Number("0"), cell(t, f, 1, "portal_backoff_seconds"))

	require.Equal(t, "rig-2", cell(t, f, 2, "rig_id"))
	require.Equal(t, false, cell(t, f, 2, "drain_enabled"))
	require.Equal(t, false, cell(t, f, 2, "last_drain_dry_run"))
	require.Equal(t, json.Number("0"), cell(t, f, 2, "last_drain_listings"))
	for _, key := range []string{"portal_source", "portal_state", "portal_status", "portal_blocked", "portal_consecutive_blocked", "portal_backoff_seconds", "portal_open_until", "portal_updated_at", "in_flight_job", "in_flight_round", "in_flight_listings", "chrome_state", "driver_state", "ingest_probe"} {
		require.Nil(t, cell(t, f, 2, key), key)
	}
}

func TestAdminHousingRigsPreserveNullDryRun(t *testing.T) {
	t.Parallel()
	fixture := mutateHousingFixture(t, housingFixture(t, "housing_status_full.json"), func(response map[string]any) {
		rigs, ok := response["rigs"].([]any)
		require.True(t, ok)
		rig, ok := rigs[1].(map[string]any)
		require.True(t, ok)
		lastDrain, ok := rig["last_drain"].(map[string]any)
		require.True(t, ok)
		lastDrain["dry_run"] = nil
	})
	f, _ := queryHousing(t, fixture, "admin_housing_rigs", 0)
	require.Len(t, f.Rows, 3)
	require.Nil(t, cell(t, f, 2, "last_drain_dry_run"))
	require.Equal(t, false, cell(t, f, 2, "drain_enabled"), "an unrelated explicit false remains false")
}

func TestAdminHousingQueueFull(t *testing.T) {
	t.Parallel()
	f, _ := queryHousing(t, housingFixture(t, "housing_status_full.json"), "admin_housing_queue", 0)
	require.Len(t, f.Rows, 4)
	for row := range f.Rows {
		requireHousingBase(t, f, row, true, "available", "available")
		require.Equal(t, "queue_rows", cell(t, f, row, "measure"))
		require.Equal(t, false, cell(t, f, row, "current_catalog"))
	}
	require.Equal(t, "pending", cell(t, f, 0, "status"))
	require.Equal(t, "rea", cell(t, f, 0, "source"))
	require.Equal(t, json.Number("0"), cell(t, f, 0, "count"), "a real empty queue cell is not unknown")
	require.Equal(t, "in_progress", cell(t, f, 1, "status"))
	require.Equal(t, json.Number("2"), cell(t, f, 1, "count"))
	require.Equal(t, "failed", cell(t, f, 3, "status"))
}

func TestAdminHousingCoverageFull(t *testing.T) {
	t.Parallel()
	f, _ := queryHousing(t, housingFixture(t, "housing_status_full.json"), "admin_housing_coverage", 0)
	require.Len(t, f.Rows, 3, "one overall row and one row per state")
	for row := range f.Rows {
		requireHousingBase(t, f, row, true, "available", "available")
		require.Equal(t, json.Number("24"), cell(t, f, row, "ttl_hours"))
	}
	require.Equal(t, "overall", cell(t, f, 0, "scope"))
	require.Nil(t, cell(t, f, 0, "state"))
	require.Equal(t, json.Number("4"), cell(t, f, 0, "catalog_total"))
	require.Equal(t, json.Number("3"), cell(t, f, 0, "observed"))
	require.Equal(t, json.Number("1"), cell(t, f, 0, "never_observed"))
	require.Equal(t, json.Number("2"), cell(t, f, 0, "fresh"))
	require.Equal(t, json.Number("1"), cell(t, f, 0, "stale"))
	require.Equal(t, json.Number("0"), cell(t, f, 0, "freshest_age_seconds"))
	require.Equal(t, json.Number("3600"), cell(t, f, 0, "median_age_seconds"))
	require.Equal(t, "state", cell(t, f, 1, "scope"))
	require.Equal(t, "NSW", cell(t, f, 1, "state"))
	require.Equal(t, json.Number("0"), cell(t, f, 1, "never_observed"))
	require.Nil(t, cell(t, f, 1, "freshest_age_seconds"))
	require.Equal(t, "VIC", cell(t, f, 2, "state"))
	require.Equal(t, json.Number("1"), cell(t, f, 2, "stale"))
}

func TestAdminHousingIngestFull(t *testing.T) {
	t.Parallel()
	f, _ := queryHousing(t, housingFixture(t, "housing_status_full.json"), "admin_housing_ingest", 0)
	require.Len(t, f.Rows, 8, "summary, five receipt cells and two quarantine cells")
	for row := range f.Rows {
		requireHousingBase(t, f, row, true, "available", "available")
	}
	require.Equal(t, "summary", cell(t, f, 0, "record_type"))
	require.Nil(t, cell(t, f, 0, "window"))
	require.Equal(t, json.Number("0"), cell(t, f, 0, "dispatch_open"))
	require.Equal(t, json.Number("2"), cell(t, f, 0, "dispatch_expiring_within_24h"))
	require.Equal(t, json.Number("1"), cell(t, f, 0, "dispatch_expired"))
	require.Equal(t, "2026-12-05T03:43:02Z", cell(t, f, 0, "latest_accepted_receipt_at"))
	require.Equal(t, "2026-12-05T02:03:02Z", cell(t, f, 0, "finalize_watermark"))
	require.Equal(t, "2026-12-05T03:33:02Z", cell(t, f, 0, "finalize_updated_at"))
	require.Nil(t, cell(t, f, 0, "receipt_count"))

	require.Equal(t, "receipt", cell(t, f, 1, "record_type"))
	require.Equal(t, "1h", cell(t, f, 1, "window"))
	require.Equal(t, "rea", cell(t, f, 1, "receipt_source"))
	require.Equal(t, "complete", cell(t, f, 1, "applied_status"))
	require.Equal(t, json.Number("0"), cell(t, f, 1, "receipt_count"))
	require.Equal(t, "24h", cell(t, f, 3, "window"))
	require.Equal(t, json.Number("8"), cell(t, f, 3, "receipt_count"))
	require.Equal(t, "quarantine", cell(t, f, 6, "record_type"))
	require.Equal(t, "24h", cell(t, f, 6, "window"))
	require.Equal(t, "mass_delist", cell(t, f, 6, "quarantine_reason"))
	require.Equal(t, json.Number("0"), cell(t, f, 6, "quarantine_count"))
	require.Equal(t, "poisoned", cell(t, f, 7, "quarantine_reason"))
}

func TestAdminHousingEvidenceLabelsAreCanonicalAndUnique(t *testing.T) {
	t.Parallel()
	f, _ := queryHousing(t, housingFixture(t, "housing_status_full.json"), "admin_housing_ingest", 0)
	labels := make([]string, len(f.Rows))
	for row := range f.Rows {
		label, ok := cell(t, f, row, "evidence").(string)
		require.True(t, ok)
		labels[row] = label
	}
	require.Equal(t, []string{
		"Summary",
		"1h rea complete",
		"1h domain blocked",
		"24h rea complete",
		"24h domain partial",
		"24h domain blocked",
		"mass_delist",
		"poisoned",
	}, labels)
	require.Len(t, labels, 8)
	seen := make(map[string]bool, len(labels))
	for _, label := range labels {
		require.NotEmpty(t, label)
		require.False(t, seen[label], "duplicate evidence label %q", label)
		seen[label] = true
	}

	partial, _ := queryHousing(t, housingFixture(t, "housing_status_partial.json"), "admin_housing_ingest", 0)
	require.Equal(t, "Summary", cell(t, partial, 0, "evidence"))
	require.Equal(t, "1h unavailable", cell(t, partial, 1, "evidence"))
	require.Equal(t, "24h empty", cell(t, partial, 2, "evidence"))
	require.Equal(t, "Quarantine unknown", cell(t, partial, 3, "evidence"))
}

func TestAdminHousingDrainOutcomesPreserveCanonicalValues(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"queue_empty", "budget", "no_progress", "max_rounds", "cancelled", "lock_held", "preflight_failed", "stopped", "hung", "internal_error"} {
		t.Run(outcome, func(t *testing.T) {
			fixture := mutateHousingFixture(t, housingFixture(t, "housing_status_full.json"), func(response map[string]any) {
				rigs, ok := response["rigs"].([]any)
				require.True(t, ok)
				rig, ok := rigs[0].(map[string]any)
				require.True(t, ok)
				drain, ok := rig["last_drain"].(map[string]any)
				require.True(t, ok)
				drain["outcome"] = outcome
			})
			f, _ := queryHousing(t, fixture, "admin_housing_rigs", 0)
			require.Equal(t, outcome, cell(t, f, 0, "last_drain_outcome"))
		})
	}
}

func TestAdminHousingSourcesFull(t *testing.T) {
	t.Parallel()
	f, _ := queryHousing(t, housingFixture(t, "housing_status_full.json"), "admin_housing_sources", 0)
	require.Len(t, f.Rows, 4)
	for row, name := range []string{"brandbrain_rigs", "brandbrain_queue", "shorted_db", "house_price_collector_schedules"} {
		requireHousingBase(t, f, row, true, "available", "available")
		require.Equal(t, name, cell(t, f, row, "source"))
	}
}

func TestAdminHousingPartialSectionsEmitOneUnknownRow(t *testing.T) {
	t.Parallel()
	fixture := housingFixture(t, "housing_status_partial.json")
	for _, tc := range []struct {
		operation, sourceStatus string
	}{
		{operation: "admin_housing_rigs", sourceStatus: "unconfigured"},
		{operation: "admin_housing_queue", sourceStatus: "degraded"},
		{operation: "admin_housing_coverage", sourceStatus: "degraded"},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			f, _ := queryHousing(t, fixture, tc.operation, 0)
			require.Len(t, f.Rows, 1)
			requireHousingBase(t, f, 0, false, "unknown", tc.sourceStatus)
			for i, column := range f.Columns {
				if i >= 4 {
					require.Nil(t, f.Rows[0][i], "%s must remain unknown, not zero-valued", column.Key)
				}
			}
		})
	}
}

func TestAdminHousingPartialIngestPreservesNullAndEmptyWindows(t *testing.T) {
	t.Parallel()
	f, _ := queryHousing(t, housingFixture(t, "housing_status_partial.json"), "admin_housing_ingest", 0)
	require.Len(t, f.Rows, 4, "summary, explicit 1h/24h receipt evidence and unknown quarantine evidence")
	for row := range f.Rows {
		require.Equal(t, "2026-12-05T04:03:02Z", cell(t, f, row, "generated_at"))
		require.Equal(t, false, cell(t, f, row, "complete"))
		require.Equal(t, "degraded", cell(t, f, row, "source_status"))
	}
	require.Equal(t, "available", cell(t, f, 0, "section_status"))
	require.Equal(t, "summary", cell(t, f, 0, "record_type"))
	for _, key := range []string{"dispatch_open", "dispatch_expiring_within_24h", "dispatch_expired", "latest_accepted_receipt_at", "finalize_updated_at"} {
		require.Nil(t, cell(t, f, 0, key), key)
	}
	require.Equal(t, "2026-12-05T02:03:02Z", cell(t, f, 0, "finalize_watermark"))
	require.Equal(t, "receipt", cell(t, f, 1, "record_type"))
	require.Equal(t, "1h", cell(t, f, 1, "window"))
	require.Equal(t, "unknown", cell(t, f, 1, "section_status"))
	require.Nil(t, cell(t, f, 1, "receipt_count"))
	require.Equal(t, "24h", cell(t, f, 2, "window"))
	require.Equal(t, "available", cell(t, f, 2, "section_status"), "an available empty window is not a failed read")
	require.Nil(t, cell(t, f, 2, "receipt_source"))
	require.Nil(t, cell(t, f, 2, "receipt_count"))
	require.Equal(t, "quarantine", cell(t, f, 3, "record_type"))
	require.Equal(t, "24h", cell(t, f, 3, "window"))
	require.Equal(t, "unknown", cell(t, f, 3, "section_status"))
	require.Nil(t, cell(t, f, 3, "quarantine_count"))
}

func TestAdminHousingSourcesPartialRemainHTTP200(t *testing.T) {
	t.Parallel()
	f, _ := queryHousing(t, housingFixture(t, "housing_status_partial.json"), "admin_housing_sources", 0)
	require.Len(t, f.Rows, 4)
	for row, status := range []string{"unconfigured", "degraded", "degraded", "unknown"} {
		requireHousingBase(t, f, row, false, "available", status)
	}
}

func TestAdminHousingAvailableEmptySectionsStayVisible(t *testing.T) {
	t.Parallel()
	full := housingFixture(t, "housing_status_full.json")
	t.Run("rigs", func(t *testing.T) {
		fixture := mutateHousingFixture(t, full, func(response map[string]any) { response["rigs"] = []any{} })
		f, _ := queryHousing(t, fixture, "admin_housing_rigs", 0)
		require.Len(t, f.Rows, 1)
		requireHousingBase(t, f, 0, true, "available", "available")
		require.Nil(t, cell(t, f, 0, "rig_id"))
	})
	t.Run("queue", func(t *testing.T) {
		fixture := mutateHousingFixture(t, full, func(response map[string]any) {
			queue, ok := response["queue"].(map[string]any)
			require.True(t, ok)
			queue["by_status_source"] = []any{}
		})
		f, _ := queryHousing(t, fixture, "admin_housing_queue", 0)
		require.Len(t, f.Rows, 1)
		requireHousingBase(t, f, 0, true, "available", "available")
		require.Equal(t, "queue_rows", cell(t, f, 0, "measure"))
		require.Equal(t, false, cell(t, f, 0, "current_catalog"))
		require.Nil(t, cell(t, f, 0, "count"))
	})
	t.Run("whole ingest unavailable", func(t *testing.T) {
		fixture := mutateHousingFixture(t, full, func(response map[string]any) { response["ingest"] = nil })
		f, _ := queryHousing(t, fixture, "admin_housing_ingest", 0)
		require.Len(t, f.Rows, 1)
		requireHousingBase(t, f, 0, true, "unknown", "available")
		require.Equal(t, "Ingest unavailable", cell(t, f, 0, "evidence"))
		for i, column := range f.Columns {
			if i >= 4 && column.Key != "evidence" {
				require.Nil(t, f.Rows[0][i], column.Key)
			}
		}
	})
}

func TestAdminHousingRowsRetainDataframeTruncation(t *testing.T) {
	t.Parallel()
	f, _ := queryHousing(t, housingFixture(t, "housing_status_full.json"), "admin_housing_rigs", 1)
	require.Len(t, f.Rows, 1)
	require.True(t, f.Truncated)
}

func TestDeniedShapesHousingOperationsNeverReachBackend(t *testing.T) {
	t.Parallel()
	queries := []string{
		`{"operation":"admin_housing_rigs","args":{"path":"/api/admin/jobs"}}`,
		`{"operation":"admin_housing_queue","args":{"headers":{"Authorization":"Bearer other"}}}`,
		`{"operation":"admin_housing_coverage","path":"/api/admin/housing-crawl","args":{"state":"NSW"}}`,
		`{"operation":"admin_housing_ingest","args":{"limit":1}}`,
		`{"operation":"admin_housing_sources","headers":{"x-test":"raw"},"args":{"operation":"admin_jobs"}}`,
		`{"operation":"admin_housing_execute"}`,
		`{"operation":"housing_crawl_status"}`,
	}
	s, calls := backend(t, 200, `{}`)
	for _, raw := range queries {
		res, err := New().Query(context.Background(), connector.QueryRequest{
			Signal: connector.SignalRecords, Config: configured(t, s.URL, ""),
			Credentials: []byte(`{"adminToken":"admin-secret"}`), Query: raw,
		})
		require.ErrorIs(t, err, connector.ErrUnsupported, raw)
		require.Equal(t, connector.StateNotAvailable, res.State, raw)
	}
	require.Empty(t, calls)
}

func TestAdminHousingRejectsInvalidResponsesWithoutRawText(t *testing.T) {
	t.Parallel()
	full := housingFixture(t, "housing_status_full.json")
	cases := map[string]string{
		"malformed JSON":             `{"generated_at":"RAW_BACKEND_TEXT"`,
		"duplicate top-level key":    strings.Replace(full, `"complete": true`, `"complete": true, "complete": false`, 1),
		"duplicate nested key":       strings.Replace(full, `"count": 0`, `"count": 0, "count": 1`, 1),
		"nested Count alias":         strings.Replace(full, `"count": 0`, `"Count": 0`, 1),
		"count and Count duplicate":  strings.Replace(full, `"count": 0`, `"count": 0, "Count": 1`, 1),
		"rig case alias":             strings.Replace(full, `"rig_id": "rig-1"`, `"RIG_ID": "rig-1"`, 1),
		"rig logical duplicate":      strings.Replace(full, `"rig_id": "rig-1"`, `"rig_id": "rig-1", "Rig_Id": "rig-other"`, 1),
		"queue case alias":           strings.Replace(full, `"current_catalog": false`, `"Current_Catalog": false`, 1),
		"queue logical duplicate":    strings.Replace(full, `"current_catalog": false`, `"current_catalog": false, "CURRENT_CATALOG": false`, 1),
		"coverage case alias":        strings.Replace(full, `"catalog_total": 4`, `"Catalog_Total": 4`, 1),
		"coverage logical duplicate": strings.Replace(full, `"catalog_total": 4`, `"catalog_total": 4, "CATALOG_TOTAL": 5`, 1),
		"ingest case alias":          strings.Replace(full, `"dispatch_open": 0`, `"Dispatch_Open": 0`, 1),
		"ingest logical duplicate":   strings.Replace(full, `"dispatch_open": 0`, `"dispatch_open": 0, "DISPATCH_OPEN": 9`, 1),
		"source case alias":          strings.Replace(full, `"name": "brandbrain_rigs"`, `"Name": "brandbrain_rigs"`, 1),
		"source logical duplicate":   strings.Replace(full, `"name": "brandbrain_rigs"`, `"name": "brandbrain_rigs", "NAME": "brandbrain_rigs"`, 1),
		"receipt case alias":         strings.Replace(full, `"applied_status": "complete"`, `"Applied_Status": "complete"`, 1),
		"wrong complete type":        strings.Replace(full, `"complete": true`, `"complete": "true"`, 1),
		"wrong dry-run type":         strings.Replace(full, `"dry_run": true`, `"dry_run": "true"`, 1),
		"wrong count type":           strings.Replace(full, `"count": 0`, `"count": "0"`, 1),
		"missing generated_at":       strings.Replace(full, "  \"generated_at\": \"2026-12-05T04:03:02Z\",\n", "", 1),
		"null generated_at":          strings.Replace(full, `"generated_at": "2026-12-05T04:03:02Z"`, `"generated_at": null`, 1),
		"invalid generated_at":       strings.Replace(full, `"generated_at": "2026-12-05T04:03:02Z"`, `"generated_at": "RAW_BACKEND_TEXT"`, 1),
		"missing complete":           strings.Replace(full, "  \"complete\": true,\n", "", 1),
		"null complete":              strings.Replace(full, `"complete": true`, `"complete": null`, 1),
		"invalid source name":        strings.Replace(full, `"name": "brandbrain_rigs"`, `"name": "RAW_BACKEND_TEXT"`, 1),
		"invalid source status":      strings.Replace(full, `"status": "available"`, `"status": "healthy"`, 1),
		"invalid rig identity":       strings.Replace(full, `"rig_id": "rig-1"`, `"rig_id": "RAW BACKEND TEXT"`, 1),
		"invalid rig state":          strings.Replace(full, `"liveness": "online"`, `"liveness": "RAW BACKEND TEXT"`, 1),
		"missing source vocabulary":  strings.Replace(full, `"name": "brandbrain_rigs"`, `"name": "brandbrain_queue"`, 1),
		"invalid receipt window":     strings.Replace(full, `"receipts_last_1h"`, `"receipts_last_60m"`, 1),
		"invalid receipt status":     strings.Replace(full, `"applied_status": "complete"`, `"applied_status": "accepted"`, 1),
		"nonfinite coverage number":  strings.Replace(full, `"ttl_hours": 24`, `"ttl_hours": 1e999`, 1),
		"excess-precision count":     strings.Replace(full, `"dispatch_open": 0`, `"dispatch_open": 9007199254740992`, 1),
		"unexpected listing records": strings.Replace(full, `"notes": [`, `"property_listings": [{"display_address":"RAW_BACKEND_TEXT"}], "notes": [`, 1),
	}
	for name, fixture := range cases {
		t.Run(name, func(t *testing.T) {
			s, calls := backend(t, 200, fixture)
			res, err := New().Query(context.Background(), connector.QueryRequest{
				Signal:      connector.SignalRecords,
				Config:      configured(t, s.URL, ""),
				Credentials: []byte(`{"adminToken":"admin-secret"}`),
				Query:       `{"operation":"admin_housing_ingest"}`,
			})
			require.NoError(t, err)
			require.Equal(t, connector.StateError, res.State)
			require.Empty(t, res.Data)
			require.NotContains(t, res.Reason, "RAW_BACKEND_TEXT")
			require.Len(t, calls, 1)
		})
	}
}

func TestAdminHousingValidatesTimestampsBeforeProjectionAndRowCaps(t *testing.T) {
	t.Parallel()
	full := housingFixture(t, "housing_status_full.json")
	for name, tc := range map[string]struct {
		fixture   string
		operation string
		limit     int
	}{
		"invalid second rig beyond row cap": {
			fixture:   strings.Replace(full, `"last_heartbeat_at": "2026-12-05T01:00:00Z"`, `"last_heartbeat_at": "RAW_BACKEND_TEXT"`, 1),
			operation: "admin_housing_rigs",
			limit:     1,
		},
		"invalid rig hidden by sources projection": {
			fixture:   strings.Replace(full, `"last_heartbeat_at": "2026-12-05T04:02:58Z"`, `"last_heartbeat_at": "RAW_BACKEND_TEXT"`, 1),
			operation: "admin_housing_sources",
		},
		"invalid unprojected schedule timestamp": {
			fixture:   strings.Replace(full, `"last_attempt_at": "2026-12-05T04:00:00Z"`, `"last_attempt_at": "RAW_BACKEND_TEXT"`, 1),
			operation: "admin_housing_sources",
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, calls := backend(t, 200, tc.fixture)
			res, err := New().Query(context.Background(), connector.QueryRequest{
				Signal: connector.SignalRecords, Config: configured(t, s.URL, ""), Credentials: []byte(`{"adminToken":"admin-secret"}`),
				Limit: tc.limit, Query: `{"operation":"` + tc.operation + `"}`,
			})
			require.NoError(t, err)
			require.Equal(t, connector.StateError, res.State)
			require.Empty(t, res.Data)
			require.NotContains(t, res.Reason, "RAW_BACKEND_TEXT")
			require.Len(t, calls, 1)
		})
	}
}

func TestAdminHousingOptionalTimestampsAllowNullAndAbsent(t *testing.T) {
	t.Parallel()
	fixture := mutateHousingFixture(t, housingFixture(t, "housing_status_full.json"), func(response map[string]any) {
		rigs, ok := response["rigs"].([]any)
		require.True(t, ok)
		rig, ok := rigs[0].(map[string]any)
		require.True(t, ok)
		delete(rig, "last_heartbeat_at")
		lastDrain, ok := rig["last_drain"].(map[string]any)
		require.True(t, ok)
		lastDrain["finished_at"] = nil
	})
	f, _ := queryHousing(t, fixture, "admin_housing_rigs", 0)
	require.Nil(t, cell(t, f, 0, "last_heartbeat_at"))
	require.Nil(t, cell(t, f, 0, "last_drain_finished_at"))
}

func TestAdminHousingStrictNestedSchema(t *testing.T) {
	t.Parallel()
	full := housingFixture(t, "housing_status_full.json")
	for name, fixture := range map[string]string{
		"unknown rig field": strings.Replace(full, `"rig_id": "rig-1"`, `"rig_id": "rig-1", "runtime_message": "RAW_BACKEND_TEXT"`, 1),
		"wrong rigs scalar": mutateHousingFixture(t, full, func(response map[string]any) { response["rigs"] = "RAW_BACKEND_TEXT" }),
		"null sources":      mutateHousingFixture(t, full, func(response map[string]any) { response["sources"] = nil }),
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := backend(t, 200, fixture)
			res, err := New().Query(context.Background(), connector.QueryRequest{
				Signal: connector.SignalRecords, Config: configured(t, s.URL, ""),
				Credentials: []byte(`{"adminToken":"admin-secret"}`), Query: `{"operation":"admin_housing_sources"}`,
			})
			require.NoError(t, err)
			require.Equal(t, connector.StateError, res.State)
			require.Empty(t, res.Data)
			require.NotContains(t, res.Reason, "RAW_BACKEND_TEXT")
		})
	}
}
