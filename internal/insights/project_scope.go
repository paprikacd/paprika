package insights

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/benebsworth/paprika/internal/insights/checkwire"
)

// InsightsProjectsHeader carries the proxy-authenticated caller's permitted
// Paprika projects as "*" (unrestricted) or a comma-separated allowlist.
// The API proxy strips any browser-supplied copy before setting it.
const InsightsProjectsHeader = "X-Paprika-Insights-Projects"

type insightsProjectScope struct {
	all     bool
	allowed map[string]bool
	key     string
}

func parseInsightsProjectScope(r *http.Request) insightsProjectScope {
	raw := strings.TrimSpace(r.Header.Get(InsightsProjectsHeader))
	if raw == "" || raw == "*" {
		return insightsProjectScope{all: true, key: "*"}
	}
	parts := strings.Split(raw, ",")
	allowed := make(map[string]bool, len(parts))
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		if name == "*" {
			return insightsProjectScope{all: true, key: "*"}
		}
		if !allowed[name] {
			allowed[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return insightsProjectScope{all: false, allowed: allowed, key: strings.Join(names, ",")}
}

func (s insightsProjectScope) allowsProject(project string) bool {
	if s.all {
		return true
	}
	return project != "" && s.allowed[project]
}

func (s insightsProjectScope) allowsDocument(doc json.RawMessage) bool {
	if s.all {
		return true
	}
	return s.allowsProject(dashboardProjectOf(doc))
}

func (s insightsProjectScope) allowsSave(incoming, current json.RawMessage) bool {
	if !s.allowsDocument(incoming) {
		return false
	}
	return current == nil || s.allowsDocument(current)
}

func checkSaveScopeAndSchema(
	out *bufferedResponse,
	scope insightsProjectScope,
	id string,
	doc, current json.RawMessage,
	providerTypes map[string]string,
) (findings *findingSet, ok bool) {
	if !scope.allowsSave(doc, current) {
		writeError(out, http.StatusForbidden, "dashboard belongs to a project outside your Insights permissions")
		return nil, false
	}
	report := saveReport(id, doc, current, checkwire.MaxIssues, func() map[string]string { return providerTypes })
	if report.hasErrors() {
		writeSchemaFindings(out, report)
		return nil, false
	}
	return report, true
}

func dashboardProjectOf(doc json.RawMessage) string {
	if len(doc) == 0 {
		return ""
	}
	var head struct {
		Project string `json:"project"`
	}
	if json.Unmarshal(doc, &head) != nil {
		return ""
	}
	return strings.TrimSpace(head.Project)
}

func filterDashboardsByProject(docs []Dashboard, scope insightsProjectScope, projectFilter string) []Dashboard {
	if scope.all && projectFilter == "" {
		return docs
	}
	filtered := make([]Dashboard, 0, len(docs))
	for _, doc := range docs {
		proj := dashboardProjectOf(doc)
		if !scope.allowsProject(proj) {
			continue
		}
		if projectFilter != "" && proj != projectFilter {
			continue
		}
		filtered = append(filtered, doc)
	}
	return filtered
}
