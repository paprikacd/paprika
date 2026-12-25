package mcp

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

// sampleArguments answers a tool's input schema with one plausible value per
// property, so that the tool gets as far as its API call.
func sampleArguments(t *testing.T, tool *Tool) json.RawMessage {
	t.Helper()
	switch tool.Name {
	case "get_logs":
		return json.RawMessage(`{"kind":"step","namespace":"sample","pipeline_name":"sample","step_name":"sample","name":"sample"}`)
	case "get_system_health":
		return json.RawMessage(`{}`)
	}
	var object struct {
		Properties map[string]struct {
			Type any   `json:"type"`
			Enum []any `json:"enum"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(tool.InputSchema, &object))
	arguments := map[string]any{}
	for name, property := range object.Properties {
		switch {
		case name == "kind":
			arguments[name] = "Deployment"
		case name == confirmationTokenField:
		case len(property.Enum) > 0:
			arguments[name] = property.Enum[0]
		case property.Type == "string":
			arguments[name] = "sample"
		case property.Type == "integer" || property.Type == "number":
			arguments[name] = 1
		case property.Type == "boolean":
			arguments[name] = true
		}
	}
	raw, err := json.Marshal(arguments)
	require.NoError(t, err)
	return raw
}

// A fleet tool's permission must be the one its API call needs, or the tool
// would be offered to people the API then refuses.
func TestToolPermissionsMatchTheirAPICalls(t *testing.T) {
	t.Parallel()
	var called []string
	client := &http.Client{Transport: NewInProcessTransport(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = append(called, r.URL.Path)
		w.WriteHeader(http.StatusForbidden)
	}))}
	api := v1connect.NewPaprikaServiceClient(client, "http://test")
	registry := NewRegistry()
	require.NoError(t, RegisterReadTools(registry))
	require.NoError(t, RegisterWriteTools(registry))
	require.NoError(t, RegisterStreamTools(registry, streamv1connect.NewStreamServiceClient(client, "http://test")))

	tools := registry.All()
	for i := range tools {
		tool := &tools[i]
		called = nil
		_, invokeErr := tool.Invoke(t.Context(), api, sampleArguments(t, tool))
		if tool.Name == "get_connection" {
			require.Empty(t, called, "get_connection reads the credential alone")
			continue
		}
		require.NotEmpty(t, called, "%s reached no API method: %v", tool.Name, invokeErr)
		needs, ok := auth.PermissionFor(called[0])
		require.True(t, ok, called[0])
		want := needs.Permission
		if want == auth.PermissionApplicationsPatch {
			// Restart and scale are narrow patches with a permission of their own.
			want = auth.PermissionApplicationsRestart
		}
		assert.Equal(t, want, tool.Permission, "%s calls %s", tool.Name, called[0])
	}
}

func TestRegisterRefusesAToolWithoutAPermission(t *testing.T) {
	t.Parallel()
	tool := validTool()
	tool.Name = "new_tool"
	require.ErrorContains(t, NewRegistry().Register(tool), "toolPermissions")

	tool.Permission = auth.PermissionApplicationsSync
	require.ErrorContains(t, NewRegistry().Register(tool), "scope", "a change must not hide behind a read scope")

	tool.Scope, tool.Permission = ScopeWrite, auth.PermissionApplicationsView
	require.ErrorContains(t, NewRegistry().Register(tool), "scope")
}
