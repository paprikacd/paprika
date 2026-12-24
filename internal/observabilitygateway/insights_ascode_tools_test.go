package observabilitygateway_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/mcp"
	"github.com/benebsworth/paprika/internal/insights/ascode"
)

// asCodeRowsYAML is a YAML dashboard that places its widgets in rows.
const asCodeRowsYAML = `schemaVersion: 1
id: rows-demo
title: Rows demo
timeRange: 1h
refreshInterval: 0
rows:
  - h: 2
    widgets:
      - {id: requests, title: Request rate, type: stat, providerId: prometheus, query: up, unit: req/s}
      - {id: errors, title: Error ratio, type: stat, providerId: prometheus, query: up, unit: "%"}
  - widgets:
      - {id: latency, title: Latency, type: timeseries, providerId: prometheus, query: up, unit: ms, span: 8}
      - {id: slow, title: Slowest endpoints, type: table, providerId: prometheus, query: up, unit: ms, span: 4}
`

// decodeCall decodes the structured content of a tool call, as h.call returns it, into out.
func decodeCall(t *testing.T, object map[string]json.RawMessage, out any) {
	t.Helper()
	raw, err := json.Marshal(object)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, out))
}

func documentText(t *testing.T, document map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(document)
	require.NoError(t, err)
	return string(raw)
}

func asCodeSource(name, format, text string) map[string]any {
	return map[string]any{"name": name, "format": format, "text": text}
}

type asCodeListing struct {
	Dashboards []struct {
		ID string `json:"id"`
	} `json:"dashboards"`
	Queries []struct {
		ID string `json:"id"`
	} `json:"queries"`
	Managed map[string]struct {
		Manager string `json:"manager"`
		Source  string `json:"source"`
	} `json:"managed"`
}

// serverListing reads a collection through the same proxy the tools use, so the records are the server's own.
func serverListing(t *testing.T, h *authoringHarness, collection string) asCodeListing {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/insights/"+collection+"?summary=true", nil)
	req.Header.Set("Authorization", "Bearer "+h.token)
	response := httptest.NewRecorder()
	h.proxy.ServeHTTP(response, req)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var listing asCodeListing
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &listing))
	return listing
}

func listedDashboardIDs(listing asCodeListing) []string {
	ids := make([]string, 0, len(listing.Dashboards))
	for _, d := range listing.Dashboards {
		ids = append(ids, d.ID)
	}
	return ids
}

func asCodeETag(t *testing.T, h *authoringHarness, p *auth.Principal, kind, id string) string {
	t.Helper()
	fetched, err := h.call(t, p, "get_"+kind, map[string]any{"id": id})
	require.NoError(t, err)
	var etag string
	require.NoError(t, json.Unmarshal(fetched["etag"], &etag))
	return etag
}

type asCodePlanResult struct {
	Changes []ascode.Change `json:"changes"`
	Summary map[string]int  `json:"summary"`
}

func asCodeChange(t *testing.T, changes []ascode.Change, id string) ascode.Change {
	t.Helper()
	for _, change := range changes {
		if change.ID == id {
			return change
		}
	}
	require.Failf(t, "no change", "plan has no change for %s", id)
	return ascode.Change{}
}

type asCodeApplyResult struct {
	Summary map[string]int `json:"summary"`
	Written []struct {
		Kind   string `json:"kind"`
		ID     string `json:"id"`
		Action string `json:"action"`
	} `json:"written"`
	Refused *struct {
		Kind    string `json:"kind"`
		ID      string `json:"id"`
		Message string `json:"message"`
	} `json:"refused"`
	NotWritten []struct {
		ID string `json:"id"`
	} `json:"notWritten"`
}

func TestConvertDashboardTool(t *testing.T) {
	h := newAuthoringHarness(t)
	p := authoringPrincipal([]string{"editors"}, false)
	out, err := h.call(t, p, "convert_dashboard", map[string]any{"source": asCodeRowsYAML, "from": "yaml", "to": "json"})
	require.NoError(t, err)
	var converted struct {
		Output       string `json:"output"`
		Dashboards   int    `json:"dashboards"`
		SavedQueries int    `json:"savedQueries"`
	}
	decodeCall(t, out, &converted)
	require.Equal(t, 1, converted.Dashboards)
	require.Equal(t, 0, converted.SavedQueries)
	require.NotContains(t, converted.Output, `"rows"`)
	var document struct {
		ID      string `json:"id"`
		Widgets []struct {
			Layout map[string]int `json:"layout"`
		} `json:"widgets"`
	}
	require.NoError(t, json.Unmarshal([]byte(converted.Output), &document))
	require.Equal(t, "rows-demo", document.ID)
	require.Len(t, document.Widgets, 4)
	require.Equal(t, 0, document.Widgets[0].Layout["y"])
	require.Equal(t, 0, document.Widgets[0].Layout["x"])

	writer := authoringPrincipal([]string{"editors"}, true)
	_, err = h.call(t, writer, "create_dashboard", map[string]any{"document": authoringDocument(t, "dashboard", "Stored convert")})
	require.NoError(t, err)
	out, err = h.call(t, p, "convert_dashboard", map[string]any{"id": "mcp-demo", "to": "yaml"})
	require.NoError(t, err)
	decodeCall(t, out, &converted)
	require.Contains(t, converted.Output, "id: mcp-demo")
	require.Equal(t, 1, converted.Dashboards)
	out, err = h.call(t, p, "convert_dashboard", map[string]any{"id": "mcp-demo", "to": "terraform"})
	require.NoError(t, err)
	decodeCall(t, out, &converted)
	require.Contains(t, converted.Output, `resource "paprika_insights_dashboard" "mcp_demo" {`)
	_, err = h.call(t, p, "convert_dashboard", map[string]any{"source": converted.Output, "from": "terraform", "to": "json"})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "a Terraform source is never read")

	_, err = h.call(t, p, "convert_dashboard", map[string]any{"source": asCodeRowsYAML, "from": "yaml", "id": "mcp-demo", "to": "json"})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = h.call(t, p, "convert_dashboard", map[string]any{"source": asCodeRowsYAML, "to": "json"})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "a source needs from")
	_, err = h.call(t, p, "convert_dashboard", map[string]any{"source": asCodeRowsYAML, "from": "yaml", "to": "json", "extra": true})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "unknown arguments are refused")
}

func TestPlanDashboardsTool(t *testing.T) {
	h := newAuthoringHarness(t)
	writer := authoringPrincipal([]string{"editors"}, true)
	reader := authoringPrincipal([]string{"editors"}, false)
	stored := authoringDocument(t, "dashboard", "Original")
	_, err := h.call(t, writer, "create_dashboard", map[string]any{"document": stored})
	require.NoError(t, err)
	created := authoringDocument(t, "dashboard", "New")
	created["id"] = "plan-new"
	edited := authoringDocument(t, "dashboard", "Edited")

	out, err := h.call(t, reader, "plan_dashboards", map[string]any{"sources": []any{
		asCodeSource("a.json", "json", documentText(t, edited)),
		asCodeSource("b.json", "json", documentText(t, created)),
	}})
	require.NoError(t, err)
	var plan asCodePlanResult
	decodeCall(t, out, &plan)
	require.Len(t, plan.Changes, 2)
	require.Equal(t, 1, plan.Summary["create"])
	require.Equal(t, 1, plan.Summary["update"])
	update := asCodeChange(t, plan.Changes, "mcp-demo")
	require.Equal(t, ascode.ActionUpdate, update.Action)
	require.NotEmpty(t, update.ETag)
	require.Contains(t, update.Differences, "title changed")
	create := asCodeChange(t, plan.Changes, "plan-new")
	require.Equal(t, ascode.ActionCreate, create.Action)
	require.Empty(t, create.ETag)

	out, err = h.call(t, reader, "plan_dashboards", map[string]any{"sources": []any{asCodeSource("same.json", "json", documentText(t, stored))}})
	require.NoError(t, err)
	decodeCall(t, out, &plan)
	require.Equal(t, ascode.ActionUnchanged, asCodeChange(t, plan.Changes, "mcp-demo").Action)
	require.NotEmpty(t, asCodeChange(t, plan.Changes, "mcp-demo").ETag)
	require.Equal(t, 1, plan.Summary["unchanged"])

	_, err = h.call(t, reader, "plan_dashboards", map[string]any{"sources": []any{
		asCodeSource("first.json", "json", documentText(t, created)),
		asCodeSource("second.json", "json", documentText(t, created)),
	}})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Contains(t, err.Error(), "first.json")
	require.Contains(t, err.Error(), "second.json")
}

func TestApplyDashboardsTool(t *testing.T) {
	t.Parallel()
	h := newAuthoringHarness(t)
	writer := authoringPrincipal([]string{"editors"}, true)
	_, err := h.call(t, writer, "create_dashboard", map[string]any{"document": authoringDocument(t, "dashboard", "Before")})
	require.NoError(t, err)
	etag := asCodeETag(t, h, writer, "dashboard", "mcp-demo")
	created := authoringDocument(t, "dashboard", "Created")
	created["id"] = "apply-created"

	// Without a source the saves are ordinary: nothing is marked managed.
	out, err := h.call(t, writer, "apply_dashboards", map[string]any{
		"sources": []any{asCodeSource("apply.json", "json", documentText(t, created)), asCodeSource("update.json", "json", documentText(t, authoringDocument(t, "dashboard", "After")))},
		"etags":   map[string]string{"dashboard/mcp-demo": etag},
	})
	require.NoError(t, err)
	var applied asCodeApplyResult
	decodeCall(t, out, &applied)
	require.Nil(t, applied.Refused)
	require.Len(t, applied.Written, 2)
	require.Empty(t, serverListing(t, h, "dashboards").Managed)

	// With a source the new document is marked managed by mcp from that source.
	second := authoringDocument(t, "dashboard", "Managed")
	second["id"] = "apply-managed"
	out, err = h.call(t, writer, "apply_dashboards", map[string]any{
		"sources": []any{asCodeSource("managed.json", "json", documentText(t, second))},
		"source":  "repo/dashboards",
	})
	require.NoError(t, err)
	decodeCall(t, out, &applied)
	require.Len(t, applied.Written, 1)
	listing := serverListing(t, h, "dashboards")
	require.Equal(t, "mcp", listing.Managed["apply-managed"].Manager)
	require.Equal(t, "repo/dashboards", listing.Managed["apply-managed"].Source)
	require.NotContains(t, listing.Managed, "apply-created")
	require.Contains(t, listedDashboardIDs(listing), "apply-created")
}

func TestApplyDashboardsRefusesAMovedETag(t *testing.T) {
	h := newAuthoringHarness(t)
	writer := authoringPrincipal([]string{"editors"}, true)
	_, err := h.call(t, writer, "create_dashboard", map[string]any{"document": authoringDocument(t, "dashboard", "Planned")})
	require.NoError(t, err)
	planned := asCodeETag(t, h, writer, "dashboard", "mcp-demo")
	_, err = h.call(t, writer, "update_dashboard", map[string]any{"document": authoringDocument(t, "dashboard", "Changed in the console"), "etag": planned})
	require.NoError(t, err)

	fresh := authoringDocument(t, "dashboard", "Applied")
	newcomer := authoringDocument(t, "dashboard", "Newcomer")
	newcomer["id"] = "moved-newcomer"
	_, err = h.call(t, writer, "apply_dashboards", map[string]any{
		"sources": []any{asCodeSource("moved.json", "json", documentText(t, fresh)), asCodeSource("new.json", "json", documentText(t, newcomer))},
		"etags":   map[string]string{"dashboard/mcp-demo": planned},
	})
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	require.Contains(t, err.Error(), "dashboard/mcp-demo")
	require.NotContains(t, listedDashboardIDs(serverListing(t, h, "dashboards")), "moved-newcomer", "nothing is written")
	fetched, err := h.call(t, writer, "get_dashboard", map[string]any{"id": "mcp-demo"})
	require.NoError(t, err)
	require.Contains(t, string(fetched["document"]), "Changed in the console")
}

func TestApplyDashboardsRefusesErrorFindings(t *testing.T) {
	h := newAuthoringHarness(t)
	writer := authoringPrincipal([]string{"editors"}, true)
	first := statWidget("left", 0)
	second := statWidget("right", 0)
	first["options"] = map[string]any{}
	second["options"] = map[string]any{}
	first["layout"] = map[string]any{"x": 0, "y": 0, "w": 8, "h": 4}
	second["layout"] = map[string]any{"x": 4, "y": 0, "w": 8, "h": 4}
	overlap := documentWithWidgets(t, "Overlap", first, second)
	overlap["id"] = "overlap-demo"
	_, err := h.call(t, writer, "apply_dashboards", map[string]any{"sources": []any{asCodeSource("overlap.json", "json", documentText(t, overlap))}})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.NotContains(t, listedDashboardIDs(serverListing(t, h, "dashboards")), "overlap-demo")
}

func TestApplyDashboardsRefusesABadSourceBeforeReading(t *testing.T) {
	h := newAuthoringHarness(t)
	writer := authoringPrincipal([]string{"editors"}, true)
	document := authoringDocument(t, "dashboard", "Tagged")
	document["id"] = "tagged-demo"
	for _, source := range []string{"", "bad\x01source", strings.Repeat("s", 201), "café"} {
		_, err := h.call(t, writer, "apply_dashboards", map[string]any{"sources": []any{asCodeSource("t.json", "json", documentText(t, document))}, "source": source})
		require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), source)
	}
	_, err := h.call(t, writer, "apply_dashboards", map[string]any{"sources": []any{asCodeSource("t.json", "json", documentText(t, document))}, "adopt": true})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "adopt needs a source")
	require.NotContains(t, listedDashboardIDs(serverListing(t, h, "dashboards")), "tagged-demo")
}

func TestReleaseDashboardTool(t *testing.T) {
	h := newAuthoringHarness(t)
	writer := authoringPrincipal([]string{"editors"}, true)
	document := authoringDocument(t, "dashboard", "Released")
	document["id"] = "release-demo"
	_, err := h.call(t, writer, "apply_dashboards", map[string]any{"sources": []any{asCodeSource("r.json", "json", documentText(t, document))}, "source": "repo/release"})
	require.NoError(t, err)
	require.Equal(t, "mcp", serverListing(t, h, "dashboards").Managed["release-demo"].Manager)

	_, err = h.call(t, writer, "release_dashboard", map[string]any{"id": "release-demo"})
	require.NoError(t, err)
	require.NotContains(t, serverListing(t, h, "dashboards").Managed, "release-demo")
	etag := asCodeETag(t, h, writer, "dashboard", "release-demo")
	document["title"] = "Ordinary again"
	_, err = h.call(t, writer, "update_dashboard", map[string]any{"document": document, "etag": etag})
	require.NoError(t, err, "without a record an ordinary save is allowed")

	_, err = h.call(t, writer, "release_dashboard", map[string]any{"id": "missing-demo"})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = h.call(t, writer, "release_dashboard", map[string]any{"id": "release-demo", "kind": "folder"})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestManagedDashboardRefusesOrdinaryMCPWrites(t *testing.T) {
	h := newAuthoringHarness(t)
	writer := authoringPrincipal([]string{"editors"}, true)
	document := authoringDocument(t, "dashboard", "Managed")
	document["id"] = "guarded-demo"
	_, err := h.call(t, writer, "apply_dashboards", map[string]any{"sources": []any{asCodeSource("g.json", "json", documentText(t, document))}, "source": "repo/guarded"})
	require.NoError(t, err)
	etag := asCodeETag(t, h, writer, "dashboard", "guarded-demo")

	document["title"] = "Ordinary edit"
	_, err = h.call(t, writer, "update_dashboard", map[string]any{"document": document, "etag": etag})
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	require.Contains(t, err.Error(), "this dashboard is managed by mcp from repo/guarded; change it there, or release it first")

	_, err = h.call(t, writer, "patch_dashboard", map[string]any{"id": "guarded-demo", "etag": etag, "patch": map[string]any{"title": "Patched"}})
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	require.Contains(t, err.Error(), "change it there, or release it first")
}

func TestAsCodeToolScopes(t *testing.T) {
	h := newAuthoringHarness(t)
	for name, scope := range map[string]mcp.Scope{
		"convert_dashboard": mcp.ScopeObserve,
		"plan_dashboards":   mcp.ScopeObserve,
		"apply_dashboards":  mcp.ScopeInsightsWrite,
		"release_dashboard": mcp.ScopeInsightsWrite,
	} {
		tool, found := h.registry.Lookup(name)
		require.True(t, found, name)
		require.Equal(t, scope, tool.Scope, name)
		require.False(t, tool.Destructive, name)
		require.Less(t, len(tool.Description), 600, name)
	}
	reader := authoringPrincipal([]string{"editors"}, false)
	_, err := h.call(t, reader, "apply_dashboards", map[string]any{"sources": []any{asCodeSource("s.json", "json", documentText(t, authoringDocument(t, "dashboard", "No write")))}})
	require.ErrorIs(t, err, mcp.ErrScopeDenied, "apply needs the write scope")
	_, err = h.call(t, reader, "release_dashboard", map[string]any{"id": "mcp-demo"})
	require.ErrorIs(t, err, mcp.ErrScopeDenied, "release needs the write scope")
}
