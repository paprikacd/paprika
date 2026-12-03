package mcp

import (
	"context"
	"encoding/json"

	"connectrpc.com/connect"

	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

// Workload request messages use the same snake_case JSON tags as the MCP
// arguments. The transport validates each schema before dispatch. MCP-only
// confirmation tokens are deliberately ignored by the request decoder.
func workloadRPC[Request, Response any](call func(v1connect.PaprikaServiceClient, context.Context, *connect.Request[Request]) (*connect.Response[Response], error)) InvokeFunc {
	return func(ctx context.Context, client v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
		var req Request
		if err := json.Unmarshal(args, &req); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		res, err := call(client, ctx, connect.NewRequest(&req))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
}

const workloadIdentityProperties = `"namespace":{"type":"string","minLength":1},"name":{"type":"string","minLength":1},"uid":{"type":"string","minLength":1,"description":"Workload UID returned by the inventory."}`

func listWorkloadsTool() Tool {
	return Tool{
		Name: "list_workloads", Scope: ScopeRead,
		Description: "List sandbox workloads visible in a namespace, including their UIDs, provider bindings and observed usage.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"namespace":{"type":"string","minLength":1}},"required":["namespace"],"additionalProperties":false}`),
		Invoke:      workloadRPC(v1connect.PaprikaServiceClient.ListWorkloads),
	}
}

func getWorkloadTool() Tool {
	return Tool{
		Name: "get_workload", Scope: ScopeRead,
		Description: "Read a workload's current placement, usage, conditions and recent run results by UID.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` + workloadIdentityProperties + `},"required":["namespace","name","uid"],"additionalProperties":false}`),
		Invoke:      workloadRPC(v1connect.PaprikaServiceClient.GetWorkload),
	}
}

func createWorkloadTool() Tool {
	return Tool{
		Name: "create_workload", Scope: ScopeWrite,
		Description: "Create a time-limited workload for a project. Placement labels select compatible providers.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{
			"namespace":{"type":"string"},"name":{"type":"string"},"project":{"type":"string"},
			"image":{"type":"string"},"cpu":{"type":"string","description":"Kubernetes CPU quantity, e.g. 250m."},
			"memory":{"type":"string","description":"Kubernetes memory quantity, e.g. 128Mi."},
			"max_lifetime_seconds":{"type":"integer","minimum":1,"maximum":86400},
			"provider_labels":{"type":"object","additionalProperties":{"type":"string"}},
			"egress_policy":{"type":"string","enum":["restricted","deny"]}
		},"required":["namespace","name","project","image","cpu","memory","max_lifetime_seconds"],"additionalProperties":false}`),
		Invoke: workloadRPC(v1connect.PaprikaServiceClient.CreateWorkload),
	}
}

func createWorkloadRunTool() Tool {
	return Tool{
		Name: "create_workload_run", Scope: ScopeWrite, Destructive: true,
		Description: "Execute an argument vector inside a ready workload. Confirm the exact command and reuse the same run name when checking a retry.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` + workloadIdentityProperties + `,
			"run_name":{"type":"string","minLength":1},"command":{"type":"array","minItems":1,"items":{"type":"string"}},
			"timeout_seconds":{"type":"integer","minimum":1,"maximum":86400},` + confirmationTokenProperty + `
		},"required":["namespace","name","uid","run_name","command","timeout_seconds"],"additionalProperties":false}`),
		Invoke: workloadRPC(v1connect.PaprikaServiceClient.CreateWorkloadRun),
	}
}

func terminateWorkloadTool() Tool {
	return Tool{
		Name: "terminate_workload", Scope: ScopeWrite, Destructive: true,
		Description: "Terminate the selected workload and release its provider resources. Requires the current UID and confirmation.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` + workloadIdentityProperties + `,` + confirmationTokenProperty + `},"required":["namespace","name","uid"],"additionalProperties":false}`),
		Invoke:      workloadRPC(v1connect.PaprikaServiceClient.TerminateWorkload),
	}
}

// RegisterWorkloadTools registers just the workload lifecycle for a standalone
// workload console using the same tools and scope checks as the fleet surface.
func RegisterWorkloadTools(r *Registry) error {
	tools := []Tool{listWorkloadsTool(), getWorkloadTool(), createWorkloadTool(), createWorkloadRunTool(), terminateWorkloadTool()}
	for i := range tools {
		if err := r.Register(tools[i]); err != nil {
			return err
		}
	}
	return nil
}
