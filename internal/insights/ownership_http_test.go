package insights

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testManagedSource = "repo/dashboards/demo.json"

// managedHeaders is the pair of request headers that name a manager and its source.
func managedHeaders(manager, source string) map[string]string {
	return map[string]string{headerManagedBy: manager, headerManagedSource: source}
}

// withHeaders returns a copy of base with extra's entries added.
func withHeaders(base map[string]string, extra map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// requireRefusal checks a 409 from the ownership guard: its message, and its managed object when a record exists.
func requireRefusal(t *testing.T, w *httptest.ResponseRecorder, message string, want *Ownership) {
	t.Helper()
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	var body struct {
		Error   string     `json:"error"`
		Managed *Ownership `json:"managed"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, message, body.Error)
	assert.Equal(t, want, body.Managed)
}

// storedOwnership returns the dashboard record, failing the test when there is none.
func storedOwnership(t *testing.T, s *Server, id string) Ownership {
	t.Helper()
	record, ok := s.ownership.get(ownershipDashboards, id)
	require.True(t, ok, "dashboard %s should be managed", id)
	return record
}

// putManaged saves a dashboard from a manager, creating it when tag is empty.
func putManaged(t *testing.T, h http.Handler, id string, doc Dashboard, ifMatch string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := withHeaders(headers, nil)
	if ifMatch == "" {
		req["If-None-Match"] = "*"
	} else {
		req["If-Match"] = ifMatch
	}
	return request(t, h, "PUT", "/api/dashboards/"+id, doc, req)
}

func TestManagedSaveSetsTheRecordAndHeaders(t *testing.T) {
	s, store := testService(t)
	h := s.Handler()
	doc := dashboard("demo", "Managed")
	w := putManaged(t, h, "demo", doc, "", managedHeaders("cli", testManagedSource))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "cli", w.Header().Get(headerManagedBy))
	assert.Equal(t, testManagedSource, w.Header().Get(headerManagedSource))
	appliedAt := w.Header().Get("Paprika-Managed-At")
	_, err := time.Parse(time.RFC3339, appliedAt)
	require.NoError(t, err, "appliedAt is RFC 3339: %q", appliedAt)

	record := storedOwnership(t, s, "demo")
	assert.Equal(t, Ownership{Manager: "cli", Source: testManagedSource, AppliedAt: appliedAt}, record)
	stored, _, err := store.Get("demo")
	require.NoError(t, err)
	assert.Equal(t, string(doc), string(stored), "the record is never written into the document")

	w = request(t, h, "GET", "/api/dashboards/demo", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "cli", w.Header().Get(headerManagedBy))
	assert.Equal(t, testManagedSource, w.Header().Get(headerManagedSource))
	assert.Equal(t, appliedAt, w.Header().Get("Paprika-Managed-At"))
}

func TestUnmanagedSaveHasNoManagedHeaders(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()
	w := putManaged(t, h, "demo", dashboard("demo", "Ordinary"), "", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Empty(t, w.Header().Get(headerManagedBy))
	assert.Empty(t, w.Header().Get("Paprika-Managed-At"))
	_, managed := s.ownership.get(ownershipDashboards, "demo")
	assert.False(t, managed)
}

func TestManagedHeaderErrorsAreBadRequests(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()
	require.Equal(t, http.StatusOK, putManaged(t, h, "demo", dashboard("demo", "One"), "", nil).Code)
	for _, headers := range []map[string]string{
		managedHeaders("bogus", testManagedSource),
		{headerManagedSource: testManagedSource},
		managedHeaders("cli", ""),
	} {
		w := putManaged(t, h, "demo", dashboard("demo", "Two"), "*", headers)
		assert.Equal(t, http.StatusBadRequest, w.Code, "%v: %s", headers, w.Body.String())
		w = request(t, h, "DELETE", "/api/dashboards/demo", nil, headers)
		assert.Equal(t, http.StatusBadRequest, w.Code, "delete with %v: %s", headers, w.Body.String())
	}
}

func TestUnmanagedSaveOntoManagedIsRefused(t *testing.T) {
	s, store := testService(t)
	h := s.Handler()
	doc := dashboard("demo", "Managed")
	w := putManaged(t, h, "demo", doc, "", managedHeaders("cli", testManagedSource))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	tag := w.Header().Get("ETag")
	record := storedOwnership(t, s, "demo")

	w = request(t, h, "PUT", "/api/dashboards/demo", dashboard("demo", "Console edit"), map[string]string{"If-Match": tag})
	requireRefusal(t, w, "this dashboard is managed by cli from "+testManagedSource+"; change it there, or release it first", &record)
	stored, _, err := store.Get("demo")
	require.NoError(t, err)
	assert.Equal(t, string(doc), string(stored), "the stored document is unchanged")
}

func TestManagedSaveOntoUnmanagedNeedsAdopt(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()
	w := putManaged(t, h, "demo", dashboard("demo", "Console"), "", nil)
	require.Equal(t, http.StatusOK, w.Code)
	tag := w.Header().Get("ETag")

	w = putManaged(t, h, "demo", dashboard("demo", "Applied"), tag, managedHeaders("cli", testManagedSource))
	requireRefusal(t, w, "this dashboard exists and is not managed; adopt it to take it over", nil)
	_, managed := s.ownership.get(ownershipDashboards, "demo")
	assert.False(t, managed, "a refused adopt writes no record")

	w = putManaged(t, h, "demo", dashboard("demo", "Applied"), tag, withHeaders(managedHeaders("cli", testManagedSource), map[string]string{headerManagedAdopt: "true"}))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "cli", storedOwnership(t, s, "demo").Manager)
}

func TestManagedSaveFromAnotherSourceNeedsAdopt(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()
	w := putManaged(t, h, "demo", dashboard("demo", "One"), "", managedHeaders("cli", testManagedSource))
	require.Equal(t, http.StatusOK, w.Code)
	tag := w.Header().Get("ETag")
	record := storedOwnership(t, s, "demo")

	w = putManaged(t, h, "demo", dashboard("demo", "Two"), tag, managedHeaders("terraform", "workspace/prod"))
	requireRefusal(t, w, "this dashboard is managed by cli from "+testManagedSource+"; adopt it to take it over", &record)

	w = putManaged(t, h, "demo", dashboard("demo", "Two"), tag, withHeaders(managedHeaders("terraform", "workspace/prod"), map[string]string{headerManagedAdopt: "true"}))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	taken := storedOwnership(t, s, "demo")
	assert.Equal(t, "terraform", taken.Manager)
	assert.Equal(t, "workspace/prod", taken.Source)
}

func TestFailedManagedSaveLeavesTheRecord(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()
	w := putManaged(t, h, "demo", dashboard("demo", "One"), "", managedHeaders("cli", testManagedSource))
	require.Equal(t, http.StatusOK, w.Code)
	tag := w.Header().Get("ETag")
	before := storedOwnership(t, s, "demo")

	// A schema error from the same owner: the save is refused by validation, not by ownership.
	w = putManaged(t, h, "demo", []byte(`{"schemaVersion":2,"id":"demo"}`), tag, managedHeaders("cli", testManagedSource))
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, before, storedOwnership(t, s, "demo"))

	// A stale If-Match from a different owner that adopts: the precondition refuses, so the record stays with cli.
	w = putManaged(t, h, "demo", dashboard("demo", "Two"), `"stale"`, withHeaders(managedHeaders("terraform", "workspace/prod"), map[string]string{headerManagedAdopt: "true"}))
	assert.Equal(t, http.StatusPreconditionFailed, w.Code, w.Body.String())
	assert.Equal(t, before, storedOwnership(t, s, "demo"))
}

func TestManagedDeleteClearsTheRecord(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()
	w := putManaged(t, h, "demo", dashboard("demo", "One"), "", managedHeaders("cli", testManagedSource))
	require.Equal(t, http.StatusOK, w.Code)
	tag := w.Header().Get("ETag")

	w = request(t, h, "DELETE", "/api/dashboards/demo", nil, withHeaders(managedHeaders("cli", testManagedSource), map[string]string{"If-Match": tag}))
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	_, managed := s.ownership.get(ownershipDashboards, "demo")
	assert.False(t, managed, "a managed delete clears the record")
}

func TestUnmanagedDeleteOfManagedIsRefused(t *testing.T) {
	s, store := testService(t)
	h := s.Handler()
	w := putManaged(t, h, "demo", dashboard("demo", "One"), "", managedHeaders("cli", testManagedSource))
	require.Equal(t, http.StatusOK, w.Code)
	record := storedOwnership(t, s, "demo")

	w = request(t, h, "DELETE", "/api/dashboards/demo", nil, nil)
	requireRefusal(t, w, "this dashboard is managed by cli from "+testManagedSource+"; change it there, or release it first", &record)
	_, _, err := store.Get("demo")
	require.NoError(t, err, "the dashboard still exists")
}

func TestReleaseMakesItOrdinaryAgain(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()
	w := putManaged(t, h, "demo", dashboard("demo", "One"), "", managedHeaders("cli", testManagedSource))
	require.Equal(t, http.StatusOK, w.Code)
	tag := w.Header().Get("ETag")

	w = request(t, h, "DELETE", "/api/dashboards/demo/ownership", nil, nil)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	_, managed := s.ownership.get(ownershipDashboards, "demo")
	assert.False(t, managed)
	w = request(t, h, "GET", "/api/dashboards/demo", nil, nil)
	assert.Empty(t, w.Header().Get(headerManagedBy))

	w = request(t, h, "PUT", "/api/dashboards/demo", dashboard("demo", "Console"), map[string]string{"If-Match": tag})
	assert.Equal(t, http.StatusOK, w.Code, "an ordinary save after release: %s", w.Body.String())

	w = request(t, h, "DELETE", "/api/dashboards/missing/ownership", nil, nil)
	assert.Equal(t, http.StatusNotFound, w.Code, "releasing a missing dashboard: %s", w.Body.String())
}

func TestRestoreOnManagedIsRefused(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()
	w := request(t, h, "PUT", "/api/dashboards/demo", dashboard("demo", "One"), map[string]string{"If-None-Match": "*"})
	require.Equal(t, http.StatusOK, w.Code)
	oneTag := w.Header().Get("ETag")
	w = request(t, h, "PUT", "/api/dashboards/demo", dashboard("demo", "Two"), map[string]string{"If-Match": oneTag})
	require.Equal(t, http.StatusOK, w.Code)
	twoTag := w.Header().Get("ETag")
	// Adopt the current bytes: the same document, so no revision is added, but the record is written.
	w = putManaged(t, h, "demo", dashboard("demo", "Two"), twoTag, withHeaders(managedHeaders("cli", testManagedSource), map[string]string{headerManagedAdopt: "true"}))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	record := storedOwnership(t, s, "demo")

	w = request(t, h, "POST", "/api/dashboards/demo/revisions/1/restore", nil, map[string]string{"If-Match": twoTag})
	requireRefusal(t, w, "this dashboard is managed by cli from "+testManagedSource+"; change it there, or release it first", &record)
}

func TestListCarriesManagedAndMovesItsTag(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()
	require.Equal(t, http.StatusOK, putManaged(t, h, "other", dashboard("other", "Other"), "", nil).Code)
	w := putManaged(t, h, "demo", dashboard("demo", "One"), "", nil)
	require.Equal(t, http.StatusOK, w.Code)

	w = request(t, h, "GET", "/api/dashboards", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	unmanagedTag := w.Header().Get("ETag")
	assert.NotContains(t, w.Body.String(), `"managed"`, "an unmanaged list has no managed member")

	// An orphan record, whose document is absent, is not listed.
	require.NoError(t, s.ownership.set(ownershipDashboards, "ghost", Ownership{Manager: "cli", Source: "x", AppliedAt: "2026-12-01T00:00:00Z"}))
	w = request(t, h, "GET", "/api/dashboards", nil, nil)
	assert.NotContains(t, w.Body.String(), `"managed"`)
	require.NoError(t, s.ownership.clear(ownershipDashboards, "ghost"))

	adopted := withHeaders(managedHeaders("cli", testManagedSource), map[string]string{headerManagedAdopt: "true"})
	demoTag := request(t, h, "GET", "/api/dashboards/demo", nil, nil).Header().Get("ETag")
	require.Equal(t, http.StatusOK, putManaged(t, h, "demo", dashboard("demo", "Managed"), demoTag, adopted).Code)
	w = request(t, h, "GET", "/api/dashboards", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	managedTag := w.Header().Get("ETag")
	assert.NotEqual(t, unmanagedTag, managedTag)
	var body struct {
		Managed map[string]Ownership `json:"managed"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Contains(t, body.Managed, "demo")
	assert.Len(t, body.Managed, 1, "only the listed dashboards with a record")
	assert.Equal(t, "cli", body.Managed["demo"].Manager)

	w = request(t, h, "GET", "/api/dashboards?summary=true", nil, nil)
	assert.Contains(t, w.Body.String(), `"managed"`, "the summary carries the record too")

	w = request(t, h, "GET", "/api/dashboards", nil, map[string]string{"If-None-Match": managedTag})
	require.Equal(t, http.StatusNotModified, w.Code)

	w = request(t, h, "DELETE", "/api/dashboards/demo/ownership", nil, nil)
	require.Equal(t, http.StatusNoContent, w.Code)
	w = request(t, h, "GET", "/api/dashboards", nil, map[string]string{"If-None-Match": managedTag})
	assert.Equal(t, http.StatusOK, w.Code, "a release moves the collection tag")
	assert.NotContains(t, w.Body.String(), `"managed"`)
}

func TestOrphanRecordDoesNotBlockACreate(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()
	orphan := Ownership{Manager: "cli", Source: testManagedSource, AppliedAt: "2026-12-01T00:00:00Z"}
	require.NoError(t, s.ownership.set(ownershipDashboards, "demo", orphan))

	w := putManaged(t, h, "demo", dashboard("demo", "Console"), "", nil)
	require.Equal(t, http.StatusOK, w.Code, "an orphan record does not refuse an ordinary create: %s", w.Body.String())
	_, managed := s.ownership.get(ownershipDashboards, "demo")
	assert.False(t, managed, "the orphan is cleared by the save")

	require.NoError(t, s.ownership.set(ownershipDashboards, "tf", orphan))
	w = putManaged(t, h, "tf", dashboard("tf", "Managed"), "", managedHeaders("terraform", "workspace/prod"))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "terraform", storedOwnership(t, s, "tf").Manager)
}

func TestManagedSaveRecordsTheRevisionSource(t *testing.T) {
	s, _ := testService(t)
	h := s.Handler()
	w := putManaged(t, h, "demo", dashboard("demo", "CLI"), "", managedHeaders("cli", testManagedSource))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	list := listRevisions(t, h, "demo")
	require.Len(t, list.Revisions, 1)
	assert.Equal(t, "REVISION_SOURCE_CLI", list.Revisions[0].Source)

	w = putManaged(t, h, "tf", dashboard("tf", "Terraform"), "", managedHeaders("terraform", "workspace/prod"))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	list = listRevisions(t, h, "tf")
	require.Len(t, list.Revisions, 1)
	assert.Equal(t, "REVISION_SOURCE_TERRAFORM", list.Revisions[0].Source)
}
