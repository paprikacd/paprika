package insights

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestManagedRequestFromHeaders(t *testing.T) {
	withHeaders := func(pairs ...string) http.Header {
		h := http.Header{}
		for i := 0; i+1 < len(pairs); i += 2 {
			h.Set(pairs[i], pairs[i+1])
		}
		return h
	}
	const by, source, adopt = "Paprika-Managed-By", "Paprika-Managed-Source", "Paprika-Managed-Adopt"

	tests := []struct {
		name    string
		headers http.Header
		want    managedRequest
		wantErr bool
	}{
		{name: "absent", headers: http.Header{}, want: managedRequest{}},
		{name: "terraform", headers: withHeaders(by, "terraform", source, "ws-prod"), want: managedRequest{Manager: "terraform", Source: "ws-prod", Present: true}},
		{name: "cli", headers: withHeaders(by, "cli", source, "git@example.test:team/dash.git"), want: managedRequest{Manager: "cli", Source: "git@example.test:team/dash.git", Present: true}},
		{name: "mcp", headers: withHeaders(by, "mcp", source, "agent"), want: managedRequest{Manager: "mcp", Source: "agent", Present: true}},
		{name: "adopt true", headers: withHeaders(by, "cli", source, "repo", adopt, "true"), want: managedRequest{Manager: "cli", Source: "repo", Adopt: true, Present: true}},
		{name: "unknown manager", headers: withHeaders(by, "bot", source, "repo"), wantErr: true},
		{name: "manager is case sensitive", headers: withHeaders(by, "Terraform", source, "repo"), wantErr: true},
		{name: "source missing", headers: withHeaders(by, "cli"), wantErr: true},
		{name: "source empty", headers: withHeaders(by, "cli", source, ""), wantErr: true},
		{name: "source 201 characters", headers: withHeaders(by, "cli", source, strings.Repeat("a", 201)), wantErr: true},
		{name: "source 200 characters", headers: withHeaders(by, "cli", source, strings.Repeat("a", 200)), want: managedRequest{Manager: "cli", Source: strings.Repeat("a", 200), Present: true}},
		{name: "source with a control character", headers: withHeaders(by, "cli", source, "repo\tx"), wantErr: true},
		{name: "source with a non-ASCII character", headers: withHeaders(by, "cli", source, "répo"), wantErr: true},
		{name: "adopt yes", headers: withHeaders(by, "cli", source, "repo", adopt, "yes"), wantErr: true},
		{name: "source without a manager", headers: withHeaders(source, "repo"), wantErr: true},
		{name: "adopt without a manager", headers: withHeaders(adopt, "true"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := managedRequestFromHeaders(tt.headers)
			if tt.wantErr {
				require.Error(t, err)
				require.Contains(t, err.Error(), "Paprika-Managed-", "the error names the header")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestDecideOwnership(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 30, 0, 0, time.FixedZone("AEST", 10*3600))
	const stamp = "2026-12-01T00:30:00Z"
	recorded := Ownership{Manager: "terraform", Source: "ws-prod", AppliedAt: "2026-11-01T00:00:00Z"}
	fromTerraform := managedRequest{Manager: "terraform", Source: "ws-prod", Present: true}
	fromCLI := managedRequest{Manager: "cli", Source: "repo", Present: true}
	noHeaders := managedRequest{}
	adoptCLI := managedRequest{Manager: "cli", Source: "repo", Adopt: true, Present: true}

	tests := []struct {
		name        string
		current     Ownership
		managed     bool
		exists      bool
		req         managedRequest
		wantRecord  *Ownership
		wantMessage string
	}{
		{
			name:   "no record, no headers",
			exists: true, req: noHeaders,
		},
		{
			name:       "no record, headers, document absent",
			req:        fromCLI,
			wantRecord: &Ownership{Manager: "cli", Source: "repo", AppliedAt: stamp},
		},
		{
			name:        "no record, headers, document exists, no adopt",
			exists:      true,
			req:         fromCLI,
			wantMessage: "this dashboard exists and is not managed; adopt it to take it over",
		},
		{
			name:       "no record, headers, document exists, adopt",
			exists:     true,
			req:        adoptCLI,
			wantRecord: &Ownership{Manager: "cli", Source: "repo", AppliedAt: stamp},
		},
		{
			name:    "record, no headers",
			current: recorded, managed: true, exists: true, req: noHeaders,
			wantMessage: "this dashboard is managed by terraform from ws-prod; change it there, or release it first",
		},
		{
			name:    "record, same manager and source",
			current: recorded, managed: true, exists: true, req: fromTerraform,
			wantRecord: &Ownership{Manager: "terraform", Source: "ws-prod", AppliedAt: stamp},
		},
		{
			name:    "record, different source, no adopt",
			current: recorded, managed: true, exists: true,
			req:         managedRequest{Manager: "terraform", Source: "ws-staging", Present: true},
			wantMessage: "this dashboard is managed by terraform from ws-prod; adopt it to take it over",
		},
		{
			name:    "record, different manager, no adopt",
			current: recorded, managed: true, exists: true, req: fromCLI,
			wantMessage: "this dashboard is managed by terraform from ws-prod; adopt it to take it over",
		},
		{
			name:    "record, different manager, adopt",
			current: recorded, managed: true, exists: true, req: adoptCLI,
			wantRecord: &Ownership{Manager: "cli", Source: "repo", AppliedAt: stamp},
		},
		{
			name:    "record, source differs only by case, no adopt",
			current: recorded, managed: true, exists: true,
			req:         managedRequest{Manager: "terraform", Source: "WS-PROD", Present: true},
			wantMessage: "this dashboard is managed by terraform from ws-prod; adopt it to take it over",
		},
		{
			name:    "record whose document is gone is treated as absent",
			current: recorded, managed: true, exists: false, req: fromCLI,
			wantRecord: &Ownership{Manager: "cli", Source: "repo", AppliedAt: stamp},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			record, message := decideOwnership("dashboard", tt.current, tt.managed, tt.exists, tt.req, now)
			require.Equal(t, tt.wantMessage, message)
			require.Equal(t, tt.wantRecord, record)
		})
	}
}

func TestDecideOwnershipSavedQueryMessages(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	recorded := Ownership{Manager: "mcp", Source: "agent", AppliedAt: "2026-11-01T00:00:00Z"}
	_, message := decideOwnership("saved query", recorded, true, true, managedRequest{}, now)
	require.Equal(t, "this saved query is managed by mcp from agent; change it there, or release it first", message)
	_, message = decideOwnership("saved query", Ownership{}, false, true, managedRequest{Manager: "cli", Source: "repo", Present: true}, now)
	require.Equal(t, "this saved query exists and is not managed; adopt it to take it over", message)
}
