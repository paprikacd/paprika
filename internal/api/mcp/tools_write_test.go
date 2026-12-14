package mcp

import (
	"context"
	"encoding/json"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func TestRegisterWriteToolsMatchesSpecTable(t *testing.T) {
	r := NewRegistry()
	require.NoError(t, RegisterWriteTools(r))

	wantDestructive := map[string]bool{
		"rollback_release": true, "promote_rollout": true, "abort_rollout": true,
		"cancel_pipeline": true, "skip_step": true, "restart_workload": true,
		"scale_workload":   true,
		"sync_application": false, "approve_gate": false, "reject_gate": false,
		"create_workload": false, "create_workload_run": true, "terminate_workload": true,
		"hold_rollout": false, "resume_rollout": false, "retry_step": false,
	}
	assert.Len(t, r.All(), len(wantDestructive))
	for name, destructive := range wantDestructive {
		tool, ok := r.Lookup(name)
		require.True(t, ok, "missing %q", name)
		assert.Equal(t, ScopeWrite, tool.Scope, "%q must be write-scoped", name)
		assert.Equal(t, destructive, tool.Destructive, "%q destructiveness", name)
	}
}

func TestDestructiveToolSchemasAcceptConfirmationToken(t *testing.T) {
	r := NewRegistry()
	require.NoError(t, RegisterWriteTools(r))
	for _, tool := range r.All() {
		if !tool.Destructive {
			continue
		}
		var schema struct {
			Properties map[string]any `json:"properties"`
		}
		require.NoError(t, json.Unmarshal(tool.InputSchema, &schema))
		assert.Contains(t, schema.Properties, "confirmation_token", tool.Name)
	}
}

type capturePatchClient struct {
	v1connect.PaprikaServiceClient
	lastReq *v1.ApplyResourcePatchRequest
}

func (c *capturePatchClient) ApplyResourcePatch(
	_ context.Context,
	req *connect.Request[v1.ApplyResourcePatchRequest],
) (*connect.Response[v1.ApplyResourcePatchResponse], error) {
	c.lastReq = req.Msg
	return connect.NewResponse(&v1.ApplyResourcePatchResponse{Applied: true}), nil
}

func TestScaleWorkloadToolValidationAndPatch(t *testing.T) {
	tool := writeScaleWorkloadTool()

	t.Run("valid deployment scale emits merge patch", func(t *testing.T) {
		client := &capturePatchClient{}
		_, err := tool.Invoke(context.Background(), client, json.RawMessage(`{
			"namespace":"prod","name":"web","kind":"Deployment","resource_name":"web-api","replicas":4
		}`))
		require.NoError(t, err)
		require.NotNil(t, client.lastReq)
		assert.Equal(t, "apps", client.lastReq.Group)
		assert.Equal(t, "v1", client.lastReq.Version)
		assert.Equal(t, "Deployment", client.lastReq.Kind)
		assert.Equal(t, "web-api", client.lastReq.ResourceName)
		assert.Equal(t, v1.PatchType_PATCH_TYPE_MERGE_PATCH, client.lastReq.PatchType)
		assert.Equal(t, `{"spec":{"replicas":4}}`, client.lastReq.Patch)
		assert.True(t, client.lastReq.Confirm)
	})

	t.Run("allows scaling StatefulSet to zero", func(t *testing.T) {
		client := &capturePatchClient{}
		_, err := tool.Invoke(context.Background(), client, json.RawMessage(`{
			"namespace":"prod","name":"db","kind":"StatefulSet","resource_name":"db-0","replicas":0
		}`))
		require.NoError(t, err)
		require.NotNil(t, client.lastReq)
		assert.Equal(t, `{"spec":{"replicas":0}}`, client.lastReq.Patch)
	})

	t.Run("rejects non-scalable kinds", func(t *testing.T) {
		client := &capturePatchClient{}
		_, err := tool.Invoke(context.Background(), client, json.RawMessage(`{
			"namespace":"prod","name":"web","kind":"DaemonSet","resource_name":"agent","replicas":2
		}`))
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Nil(t, client.lastReq)
	})

	t.Run("rejects out-of-range or fractional replicas", func(t *testing.T) {
		for _, raw := range []string{
			`{"namespace":"prod","name":"web","kind":"Deployment","resource_name":"web","replicas":-1}`,
			`{"namespace":"prod","name":"web","kind":"Deployment","resource_name":"web","replicas":501}`,
			`{"namespace":"prod","name":"web","kind":"Deployment","resource_name":"web","replicas":2.5}`,
		} {
			client := &capturePatchClient{}
			_, err := tool.Invoke(context.Background(), client, json.RawMessage(raw))
			require.Error(t, err, raw)
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			assert.Nil(t, client.lastReq)
		}
	})
}
