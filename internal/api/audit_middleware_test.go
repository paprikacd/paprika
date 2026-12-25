package apiserver

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
)

func TestClassifyAudit(t *testing.T) {
	cases := []struct {
		procedure    string
		wantAction   string
		wantResource string
		wantMutating bool
	}{
		{"/paprika.v1.PaprikaService/SyncApplication", "update", "Application", true},
		{"/paprika.v1.PaprikaService/ApplyBundle", "apply", "Bundle", true},
		{"/paprika.v1.PaprikaService/ApproveGate", "approve", "Gate", true},
		{"/paprika.v1.PaprikaService/RejectGate", "reject", "Gate", true},
		{"/paprika.v1.PaprikaService/RollbackRelease", "update", "Release", true},
		{"/paprika.v1.PaprikaService/PromoteRollout", "promote", "Rollout", true},
		{"/paprika.v1.PaprikaService/AbortRollout", "update", "Rollout", true},
		{"/paprika.v1.PaprikaService/ListApplications", "", "", false},
		{"/paprika.v1.PaprikaService/GetApplication", "", "", false},
		{"/paprika.v1.PaprikaService/ListGateStatus", "", "", false},
		{"/paprika.v1.PaprikaService/ResolveSource", "", "", false},
		{"/paprika.v1.PaprikaService/Render", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.procedure, func(t *testing.T) {
			action, resource, mutating := classifyAudit(tc.procedure)
			if action != tc.wantAction || resource != tc.wantResource || mutating != tc.wantMutating {
				t.Errorf("classifyAudit(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tc.procedure, action, resource, mutating, tc.wantAction, tc.wantResource, tc.wantMutating)
			}
		})
	}
}

func TestClassifyAuditHandlesBareProcedure(t *testing.T) {
	action, resource, mutating := classifyAudit("SyncApplication")
	if !mutating || action != "update" || resource != "Application" {
		t.Errorf("classifyAudit(\"SyncApplication\") = (%q, %q, %v), want (update, Application, true)",
			action, resource, mutating)
	}
}

func TestClassifyAuditCoversAllMutatingVerbs(t *testing.T) {
	cases := map[string]string{
		"/paprika.v1.PaprikaService/CancelPipeline":     "cancel",
		"/paprika.v1.PaprikaService/HoldRollout":        "hold",
		"/paprika.v1.PaprikaService/IgnoreDriftedField": "ignore",
		"/paprika.v1.PaprikaService/ResumeRollout":      "resume",
		"/paprika.v1.PaprikaService/RetryStep":          "retry",
		"/paprika.v1.PaprikaService/SkipStep":           "skip",

		"/paprika.stream.v1.StreamService/OverrideWaveBreaker":          "override",
		"/paprika.stream.v1.StreamService/UpsertSavedQuery":             "upsert",
		"/paprika.workflows.v1.WorkflowPlatformService/ForkWorkflowRun": "fork",
	}
	for procedure, wantAction := range cases {
		t.Run(procedure, func(t *testing.T) {
			action, resource, mutating := classifyAudit(procedure)
			require.True(t, mutating, "must be classified as mutating")
			assert.Equal(t, wantAction, action)
			assert.NotEmpty(t, resource)
		})
	}
}

// Every method whose permission changes something is audited.
func TestEveryChangeIsAudited(t *testing.T) {
	list, err := os.ReadFile("auth/testdata/procedure_actions.tsv")
	require.NoError(t, err)
	for _, line := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		procedure, _, _ := strings.Cut(line, "\t")
		required, declared := auth.PermissionFor(procedure)
		require.True(t, declared, procedure)
		if _, _, mutating := classifyAudit(procedure); !required.Permission.ReadOnly() {
			assert.True(t, mutating, procedure)
		}
	}
}

func TestClassifyAuditLeavesReadsAlone(t *testing.T) {
	for _, procedure := range []string{
		"/paprika.v1.PaprikaService/ListClusters",
		"/paprika.v1.PaprikaService/GetSystemStatus",
		"/paprika.v1.PaprikaService/QueryFleetMap",
	} {
		_, _, mutating := classifyAudit(procedure)
		assert.False(t, mutating, procedure)
	}
}

func TestPrincipalString(t *testing.T) {
	cases := []struct {
		name string
		p    *auth.Principal
		want string
	}{
		{"nil", nil, ""},
		{"subject wins", &auth.Principal{Subject: "sub-123", Email: "a@b.c", Name: "Alice"}, "sub-123"},
		{"email fallback", &auth.Principal{Email: "a@b.c", Name: "Alice"}, "a@b.c"},
		{"name fallback", &auth.Principal{Name: "Alice"}, "Alice"},
		{"empty", &auth.Principal{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := principalString(tc.p); got != tc.want {
				t.Errorf("principalString() = %q, want %q", got, tc.want)
			}
		})
	}
}
