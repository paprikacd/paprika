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

const testManagedQuerySource = "repo/saved-queries/requests.json"

// savedQueryOwnershipService starts a server with the provider the saved query fixtures read.
func savedQueryOwnershipService(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	s, _ := testService(t, ProviderConfig{ID: "metrics", Name: "Metrics", Type: "prometheus", URL: "http://metrics.internal:9090"})
	return s, s.Handler()
}

// putSavedQueryManaged saves a saved query from a manager, creating it when ifMatch is empty.
func putSavedQueryManaged(t *testing.T, h http.Handler, id string, doc map[string]any, ifMatch string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := withHeaders(headers, nil)
	if ifMatch == "" {
		req["If-None-Match"] = "*"
	} else {
		req["If-Match"] = ifMatch
	}
	return request(t, h, "PUT", "/api/saved-queries/"+id, savedQueryJSON(t, doc), req)
}

// storedQueryOwnership returns the saved query record, failing the test when there is none.
func storedQueryOwnership(t *testing.T, s *Server, id string) Ownership {
	t.Helper()
	record, ok := s.ownership.get(ownershipSavedQueries, id)
	require.True(t, ok, "saved query %s should be managed", id)
	return record
}

func TestSavedQueryManagedSaveSetsTheRecordAndHeaders(t *testing.T) {
	s, h := savedQueryOwnershipService(t)
	doc := savedQueryDocument("requests")
	w := putSavedQueryManaged(t, h, "requests", doc, "", managedHeaders("cli", testManagedQuerySource))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "cli", w.Header().Get(headerManagedBy))
	assert.Equal(t, testManagedQuerySource, w.Header().Get(headerManagedSource))
	appliedAt := w.Header().Get(headerManagedAt)
	_, err := time.Parse(time.RFC3339, appliedAt)
	require.NoError(t, err, "appliedAt is RFC 3339: %q", appliedAt)
	assert.Equal(t, Ownership{Manager: "cli", Source: testManagedQuerySource, AppliedAt: appliedAt}, storedQueryOwnership(t, s, "requests"))

	w = request(t, h, "GET", "/api/saved-queries/requests", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "cli", w.Header().Get(headerManagedBy))
	assert.Equal(t, appliedAt, w.Header().Get(headerManagedAt))
}

func TestSavedQueryUnmanagedSaveOntoManagedIsRefused(t *testing.T) {
	s, h := savedQueryOwnershipService(t)
	w := putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), "", managedHeaders("cli", testManagedQuerySource))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	tag := w.Header().Get("ETag")
	record := storedQueryOwnership(t, s, "requests")

	edited := savedQueryDocument("requests")
	edited["name"] = "Console edit"
	w = putSavedQueryManaged(t, h, "requests", edited, tag, nil)
	requireRefusal(t, w, "this saved query is managed by cli from "+testManagedQuerySource+"; change it there, or release it first", &record)
	got := request(t, h, "GET", "/api/saved-queries/requests", nil, nil)
	assert.NotContains(t, got.Body.String(), "Console edit", "the stored saved query is unchanged")
}

func TestSavedQueryManagedSaveOntoUnmanagedNeedsAdopt(t *testing.T) {
	s, h := savedQueryOwnershipService(t)
	w := putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), "", nil)
	require.Equal(t, http.StatusOK, w.Code)
	tag := w.Header().Get("ETag")

	w = putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), tag, managedHeaders("cli", testManagedQuerySource))
	requireRefusal(t, w, "this saved query exists and is not managed; adopt it to take it over", nil)
	_, managed := s.ownership.get(ownershipSavedQueries, "requests")
	assert.False(t, managed, "a refused adopt writes no record")

	w = putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), tag, withHeaders(managedHeaders("cli", testManagedQuerySource), map[string]string{headerManagedAdopt: "true"}))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "cli", storedQueryOwnership(t, s, "requests").Manager)
}

func TestSavedQueryManagedSaveFromAnotherSourceNeedsAdopt(t *testing.T) {
	s, h := savedQueryOwnershipService(t)
	w := putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), "", managedHeaders("cli", testManagedQuerySource))
	require.Equal(t, http.StatusOK, w.Code)
	tag := w.Header().Get("ETag")
	record := storedQueryOwnership(t, s, "requests")

	w = putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), tag, managedHeaders("terraform", "workspace/prod"))
	requireRefusal(t, w, "this saved query is managed by cli from "+testManagedQuerySource+"; adopt it to take it over", &record)

	w = putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), tag, withHeaders(managedHeaders("terraform", "workspace/prod"), map[string]string{headerManagedAdopt: "true"}))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	taken := storedQueryOwnership(t, s, "requests")
	assert.Equal(t, "terraform", taken.Manager)
	assert.Equal(t, "workspace/prod", taken.Source)
}

func TestSavedQueryFailedManagedSaveLeavesTheRecord(t *testing.T) {
	s, h := savedQueryOwnershipService(t)
	w := putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), "", managedHeaders("cli", testManagedQuerySource))
	require.Equal(t, http.StatusOK, w.Code)
	tag := w.Header().Get("ETag")
	before := storedQueryOwnership(t, s, "requests")

	// A document the saved query rules refuse, from the same owner.
	w = request(t, h, "PUT", "/api/saved-queries/requests", []byte(`{"schemaVersion":2,"id":"requests"}`), withHeaders(managedHeaders("cli", testManagedQuerySource), map[string]string{"If-Match": tag}))
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, before, storedQueryOwnership(t, s, "requests"))

	// A stale If-Match from another owner that adopts: the precondition refuses, so the record stays with cli.
	w = putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), `"stale"`, withHeaders(managedHeaders("terraform", "workspace/prod"), map[string]string{headerManagedAdopt: "true"}))
	assert.Equal(t, http.StatusPreconditionFailed, w.Code, w.Body.String())
	assert.Equal(t, before, storedQueryOwnership(t, s, "requests"))
}

func TestSavedQueryManagedDeleteClearsTheRecord(t *testing.T) {
	s, h := savedQueryOwnershipService(t)
	w := putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), "", managedHeaders("cli", testManagedQuerySource))
	require.Equal(t, http.StatusOK, w.Code)
	tag := w.Header().Get("ETag")

	w = request(t, h, "DELETE", "/api/saved-queries/requests", nil, withHeaders(managedHeaders("cli", testManagedQuerySource), map[string]string{"If-Match": tag}))
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	_, managed := s.ownership.get(ownershipSavedQueries, "requests")
	assert.False(t, managed, "a managed delete clears the record")
}

func TestSavedQueryUnmanagedDeleteOfManagedIsRefused(t *testing.T) {
	s, h := savedQueryOwnershipService(t)
	w := putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), "", managedHeaders("cli", testManagedQuerySource))
	require.Equal(t, http.StatusOK, w.Code)
	tag := w.Header().Get("ETag")
	record := storedQueryOwnership(t, s, "requests")

	w = request(t, h, "DELETE", "/api/saved-queries/requests", nil, map[string]string{"If-Match": tag})
	requireRefusal(t, w, "this saved query is managed by cli from "+testManagedQuerySource+"; change it there, or release it first", &record)
	w = request(t, h, "GET", "/api/saved-queries/requests", nil, nil)
	assert.Equal(t, http.StatusOK, w.Code, "the saved query still exists")
}

func TestSavedQueryReleaseMakesItOrdinaryAgain(t *testing.T) {
	s, h := savedQueryOwnershipService(t)
	w := putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), "", managedHeaders("cli", testManagedQuerySource))
	require.Equal(t, http.StatusOK, w.Code)
	tag := w.Header().Get("ETag")

	w = request(t, h, "DELETE", "/api/saved-queries/requests/ownership", nil, nil)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	_, managed := s.ownership.get(ownershipSavedQueries, "requests")
	assert.False(t, managed)
	w = request(t, h, "GET", "/api/saved-queries/requests", nil, nil)
	assert.Empty(t, w.Header().Get(headerManagedBy))

	edited := savedQueryDocument("requests")
	edited["name"] = "Console"
	w = putSavedQueryManaged(t, h, "requests", edited, tag, nil)
	assert.Equal(t, http.StatusOK, w.Code, "an ordinary save after release: %s", w.Body.String())

	w = request(t, h, "DELETE", "/api/saved-queries/missing/ownership", nil, nil)
	assert.Equal(t, http.StatusNotFound, w.Code, "releasing a missing saved query: %s", w.Body.String())
}

func TestSavedQueryListCarriesManagedAndMovesItsTag(t *testing.T) {
	s, h := savedQueryOwnershipService(t)
	require.Equal(t, http.StatusOK, putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), "", nil).Code)
	w := request(t, h, "GET", "/api/saved-queries", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	unmanagedTag := w.Header().Get("ETag")
	assert.NotContains(t, w.Body.String(), `"managed"`)

	require.NoError(t, s.ownership.set(ownershipSavedQueries, "ghost", Ownership{Manager: "cli", Source: "x", AppliedAt: "2026-12-01T00:00:00Z"}))
	w = request(t, h, "GET", "/api/saved-queries", nil, nil)
	assert.NotContains(t, w.Body.String(), `"managed"`, "an orphan record is not listed")
	require.NoError(t, s.ownership.clear(ownershipSavedQueries, "ghost"))

	adopted := withHeaders(managedHeaders("cli", testManagedQuerySource), map[string]string{headerManagedAdopt: "true"})
	current := request(t, h, "GET", "/api/saved-queries/requests", nil, nil).Header().Get("ETag")
	require.Equal(t, http.StatusOK, putSavedQueryManaged(t, h, "requests", savedQueryDocument("requests"), current, adopted).Code)
	w = request(t, h, "GET", "/api/saved-queries", nil, nil)
	managedTag := w.Header().Get("ETag")
	assert.NotEqual(t, unmanagedTag, managedTag)
	var body struct {
		Managed map[string]Ownership `json:"managed"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Contains(t, body.Managed, "requests")
	assert.Len(t, body.Managed, 1)

	w = request(t, h, "DELETE", "/api/saved-queries/requests/ownership", nil, nil)
	require.Equal(t, http.StatusNoContent, w.Code)
	w = request(t, h, "GET", "/api/saved-queries", nil, map[string]string{"If-None-Match": managedTag})
	assert.Equal(t, http.StatusOK, w.Code, "a release moves the saved-query collection tag")
	assert.NotContains(t, w.Body.String(), `"managed"`)
}
