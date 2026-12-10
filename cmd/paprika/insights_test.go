package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	testDashboardA = `{"schemaVersion":1,"id":"a","title":"A","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"requests","title":"Requests","type":"timeseries","providerId":"prometheus","query":"up","unit":"req/s","layout":{"x":0,"y":0,"w":6,"h":4}}]}`
	testDashboardB = `{"schemaVersion":1,"id":"b","title":"B","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"requests","title":"Requests","type":"timeseries","providerId":"prometheus","query":"up","unit":"req/s","layout":{"x":0,"y":0,"w":6,"h":4}}]}`
	testDashboardC = `{"schemaVersion":1,"id":"c","title":"C","timeRange":"1h","refreshInterval":30,"widgets":[{"id":"requests","title":"Requests","type":"timeseries","providerId":"prometheus","query":"up","unit":"req/s","layout":{"x":0,"y":0,"w":6,"h":4}}]}`
	testSavedQuery = `{"schemaVersion":1,"id":"q","name":"Q","providerId":"metrics","kind":"metrics","query":"up"}`
)

// insightsWrite is one request that changes the server.
type insightsWrite struct {
	method string
	path   string
	header http.Header
	body   string
}

// insightsFake is an Insights API in memory. It records every write and answers the
// refusals it was given, keyed by method and path such as "PUT /dashboards/b".
type insightsFake struct {
	mu      sync.Mutex
	docs    map[string]string // "dashboards/a", "saved-queries/q" -> document
	managed map[string]insightsOwnership
	refuse  map[string]int
	writes  []insightsWrite
}

func etagOf(id string) string { return `"v-` + id + `"` }

func (f *insightsFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, insightsAPIPath)
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, insightsWrite{method: r.Method, path: path, header: r.Header.Clone(), body: string(data)})
	}
	if status, ok := f.refuse[r.Method+" "+path]; ok {
		writeFakeJSON(w, status, map[string]string{"error": "refused by test"})
		return
	}
	f.answer(w, r.Method, path)
}

func (f *insightsFake) answer(w http.ResponseWriter, method, path string) {
	switch {
	case method == http.MethodGet && path == "/dashboards":
		f.list(w, "dashboards", "dashboards/")
	case method == http.MethodGet && path == "/saved-queries":
		f.list(w, "queries", "saved-queries/")
	case method == http.MethodGet:
		f.read(w, strings.TrimPrefix(path, "/"))
	case method == http.MethodDelete || method == http.MethodPut:
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

func (f *insightsFake) list(w http.ResponseWriter, key, prefix string) {
	documents := make([]json.RawMessage, 0)
	managed := make(map[string]insightsOwnership)
	for _, k := range sortedIDs(f.docs) {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		documents = append(documents, json.RawMessage(f.docs[k]))
		if record, ok := f.managed[k]; ok {
			managed[strings.TrimPrefix(k, prefix)] = record
		}
	}
	writeFakeJSON(w, http.StatusOK, map[string]any{key: documents, "managed": managed})
}

func (f *insightsFake) read(w http.ResponseWriter, key string) {
	document, ok := f.docs[key]
	if !ok {
		writeFakeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	id := key[strings.LastIndex(key, "/")+1:]
	w.Header().Set("ETag", etagOf(id))
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, document)
}

func writeFakeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// newInsightsFake starts the fake and returns a client for it.
func newInsightsFake(t *testing.T, fake *insightsFake) *insightsREST {
	t.Helper()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	return &insightsREST{base: srv.URL + insightsAPIPath, http: srv.Client()}
}

// runInsights runs the insights command against a client and returns its output.
func runInsights(t *testing.T, rest *insightsREST, args ...string) (string, error) {
	t.Helper()
	cmd := newInsightsCmd(context.Background(), func() (*insightsREST, error) { return rest, nil })
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func writeSource(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

// stubOrigin replaces the git call for the length of a test.
func stubOrigin(t *testing.T, origin string, err error) {
	t.Helper()
	previous := originURL
	originURL = func(context.Context) (string, error) { return origin, err }
	t.Cleanup(func() { originURL = previous })
}

func TestInsightsPlanExitCodes(t *testing.T) {
	fake := &insightsFake{
		docs:    map[string]string{"dashboards/a": testDashboardA, "dashboards/old": `{"id":"old","title":"Old"}`},
		managed: map[string]insightsOwnership{"dashboards/old": {Manager: "cli", Source: "repo-a"}},
	}
	rest := newInsightsFake(t, fake)
	local := writeSource(t, "a.json", testDashboardA)
	extra := writeSource(t, "b.json", testDashboardB)

	out, err := runInsights(t, rest, "plan", local, extra)
	var exit exitCodeError
	require.ErrorAs(t, err, &exit)
	require.Equal(t, 2, exit.code)
	require.Contains(t, out, "create dashboard b\n")
	require.Contains(t, out, "0 to update, 0 to delete, 1 unchanged")

	out, err = runInsights(t, rest, "plan", local)
	require.NoError(t, err)
	require.Equal(t, "0 to create, 0 to update, 0 to delete, 1 unchanged\n", out)

	out, err = runInsights(t, rest, "plan", "--prune", "--source", "repo-a", local)
	require.ErrorAs(t, err, &exit)
	require.Equal(t, 2, exit.code)
	require.Contains(t, out, "delete dashboard old\n")
}

func TestInsightsApplyWritesInOrderWithHeaders(t *testing.T) {
	fake := &insightsFake{docs: map[string]string{"dashboards/a": `{"id":"a","title":"Old"}`}}
	rest := newInsightsFake(t, fake)
	bundle := writeSource(t, "all.json", `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,`+
		`"dashboards":[`+testDashboardA+`,`+testDashboardB+`],"savedQueries":[`+testSavedQuery+`]}`)

	out, err := runInsights(t, rest, "apply", "--source", "repo-a", bundle)
	require.NoError(t, err, out)

	require.Len(t, fake.writes, 3)
	require.Equal(t, "/saved-queries/q", fake.writes[0].path)
	require.Equal(t, "*", fake.writes[0].header.Get("If-None-Match"))
	require.Equal(t, "/dashboards/a", fake.writes[1].path)
	require.Equal(t, etagOf("a"), fake.writes[1].header.Get("If-Match"))
	require.Equal(t, "/dashboards/b", fake.writes[2].path)
	require.Equal(t, "*", fake.writes[2].header.Get("If-None-Match"))
	for _, write := range fake.writes {
		require.Equal(t, http.MethodPut, write.method)
		require.Equal(t, "application/json", write.header.Get("Content-Type"))
		require.Equal(t, "cli", write.header.Get("Paprika-Managed-By"))
		require.Equal(t, "repo-a", write.header.Get("Paprika-Managed-Source"))
		require.Empty(t, write.header.Get("Paprika-Managed-Adopt"))
	}
	require.JSONEq(t, testSavedQuery, fake.writes[0].body)
	require.Contains(t, out, "wrote saved query q\n")
}

func TestInsightsApplyStopsAtTheFirstRefusal(t *testing.T) {
	fake := &insightsFake{refuse: map[string]int{"PUT /dashboards/b": http.StatusConflict}}
	rest := newInsightsFake(t, fake)
	bundle := writeSource(t, "three.json", `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,`+
		`"dashboards":[`+testDashboardA+`,`+testDashboardB+`,`+testDashboardC+`],"savedQueries":[]}`)

	out, err := runInsights(t, rest, "apply", "--source", "repo-a", bundle)

	require.Error(t, err)
	require.Len(t, fake.writes, 2, "the third write is never sent")
	require.Equal(t, "/dashboards/b", fake.writes[1].path)
	require.Contains(t, out, "wrote dashboard a\n")
	require.Contains(t, out, "refused dashboard b: refused by test\n")
	require.Contains(t, out, "not written: dashboard c\n")
	require.Contains(t, out, "1 written, 2 not written")
}

func TestInsightsApplyChecksBeforeWriting(t *testing.T) {
	fake := &insightsFake{}
	rest := newInsightsFake(t, fake)
	overlap := `{"id":"requests","title":"Requests","type":"timeseries","providerId":"prometheus","query":"up","unit":"req/s","layout":{"x":0,"y":0,"w":6,"h":4}}`
	broken := writeSource(t, "overlap.json", `{"schemaVersion":1,"id":"a","title":"A","timeRange":"1h","refreshInterval":30,"widgets":[`+overlap+`,`+strings.Replace(overlap, `"requests"`, `"errors"`, 1)+`]}`)
	valid := writeSource(t, "valid.json", testDashboardB)

	out, err := runInsights(t, rest, "apply", "--source", "repo-a", valid, broken)

	require.EqualError(t, err, "1 errors found; nothing was sent")
	require.Contains(t, out, "overlap")
	require.Empty(t, fake.writes)
	require.Contains(t, out, "error ")
	require.Contains(t, out, broken)
}

func TestInsightsApplyNeedsASource(t *testing.T) {
	stubOrigin(t, "", errors.New("no origin"))
	fake := &insightsFake{}
	rest := newInsightsFake(t, fake)
	valid := writeSource(t, "valid.json", testDashboardB)

	_, err := runInsights(t, rest, "apply", valid)

	require.ErrorContains(t, err, "--source")
	require.Empty(t, fake.writes)
}

func TestInsightsSourceIsChecked(t *testing.T) {
	fake := &insightsFake{}
	rest := newInsightsFake(t, fake)
	valid := writeSource(t, "valid.json", testDashboardB)

	_, err := runInsights(t, rest, "apply", "--source", strings.Repeat("s", maxSourceLength+1), valid)
	require.ErrorContains(t, err, "source must be 1 to 200 characters")
	_, err = runInsights(t, rest, "apply", "--source", "tab\there", valid)
	require.ErrorContains(t, err, "printable ASCII")
	require.Empty(t, fake.writes)
}

func TestInsightsExportWritesFiles(t *testing.T) {
	fake := &insightsFake{docs: map[string]string{
		"dashboards/a":    testDashboardA,
		"saved-queries/q": testSavedQuery,
	}}
	rest := newInsightsFake(t, fake)
	dir := t.TempDir()

	_, err := runInsights(t, rest, "export", "--as", "yaml", "--out", dir)

	require.NoError(t, err)
	dashboard, err := os.ReadFile(filepath.Join(dir, "a.yaml")) //nolint:gosec // the test reads back the file it wrote under its own temporary directory
	require.NoError(t, err)
	require.Contains(t, string(dashboard), "id: a\n")
	query, err := os.ReadFile(filepath.Join(dir, "saved-queries", "q.yaml")) //nolint:gosec // as above
	require.NoError(t, err)
	require.Contains(t, string(query), "providerId: metrics\n")
}

func TestInsightsExportWritesABundleToStandardOutput(t *testing.T) {
	fake := &insightsFake{docs: map[string]string{"dashboards/a": testDashboardA}}
	rest := newInsightsFake(t, fake)

	out, err := runInsights(t, rest, "export", "a")

	require.NoError(t, err)
	require.Contains(t, out, `"kind": "PaprikaDashboardLibrary"`)
	_, err = runInsights(t, rest, "export", "missing")
	require.ErrorContains(t, err, `no dashboard or saved query named "missing"`)
}

func TestInsightsReleaseCallsTheRoute(t *testing.T) {
	fake := &insightsFake{}
	rest := newInsightsFake(t, fake)

	out, err := runInsights(t, rest, "release", "a")
	require.NoError(t, err)
	_, err = runInsights(t, rest, "release", "--saved-query", "q")
	require.NoError(t, err)

	require.Len(t, fake.writes, 2)
	require.Equal(t, http.MethodDelete, fake.writes[0].method)
	require.Equal(t, "/dashboards/a/ownership", fake.writes[0].path)
	require.Equal(t, "/saved-queries/q/ownership", fake.writes[1].path)
	require.Equal(t, "released dashboard a\n", out)
}

func TestInsightsIsRegisteredOnRootCommand(t *testing.T) {
	root := newRootCmdWithEnv(context.Background(), func(string) string { return "" })
	found, _, err := root.Find([]string{"insights"})
	require.NoError(t, err)
	require.Equal(t, "insights", found.Name())
	for _, name := range []string{"export", "plan", "apply", "release"} {
		sub, _, err := found.Find([]string{name})
		require.NoError(t, err)
		require.Equal(t, name, sub.Name())
	}
}
