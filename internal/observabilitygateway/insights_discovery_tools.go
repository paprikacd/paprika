package observabilitygateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"connectrpc.com/connect"

	"github.com/benebsworth/paprika/internal/api/mcp"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type insightsStarterGetArgs struct {
	ID string `json:"id"`
}

type insightsApplicationDashboardsArgs struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// insightsDiscoveryTools expose read-only discovery helpers that bridge apps, starter templates, and dashboards
// without granting any write permissions.
func insightsDiscoveryTools(c *InsightsAuthoringClient) []mcp.Tool {
	return []mcp.Tool{
		{
			Name:        "list_starters",
			Title:       "List Insights starter templates",
			Description: "List first-party Insights starter dashboard templates (such as service-overview, slo-burn-rate, namespace-capacity, paprika-control-plane, and paprika-stream) with their summaries and assumed metrics. Read-only; use get_starter to fetch a starter bundle to adapt with your own providerId and metric names.",
			Scope:       mcp.ScopeObserve,
			InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
			Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, raw json.RawMessage) (any, error) {
				if _, err := decodeInsightsToolArgs[struct{}](raw); err != nil {
					return nil, err
				}
				return c.listStarters(ctx)
			},
		},
		{
			Name:        "get_starter",
			Title:       "Get Insights starter template",
			Description: "Fetch one first-party Insights starter dashboard bundle by ID (read-only; nothing is saved). Inspect its widgets, variables, thresholds and layout, then replace providerId and metric names before creating a dashboard with create_dashboard or plan_dashboards.",
			Scope:       mcp.ScopeObserve,
			InputSchema: json.RawMessage(`{"type":"object","properties":{"id":` + insightsIDSchema + `},"required":["id"],"additionalProperties":false}`),
			Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, raw json.RawMessage) (any, error) {
				args, err := decodeInsightsToolArgs[insightsStarterGetArgs](raw)
				if err != nil {
					return nil, err
				}
				return c.getStarter(ctx, args.ID)
			},
		},
		{
			Name:        "list_application_dashboards",
			Title:       "Find dashboards covering an application",
			Description: "Find saved Insights dashboards whose covers rules match a Kubernetes application (namespace and name), ordered by specificity. Returns each matching dashboard ID, title, folder, resolved variables ready for query_dashboard, and summaryWidgetId. Read-only.",
			Scope:       mcp.ScopeObserve,
			InputSchema: json.RawMessage(`{"type":"object","properties":{"namespace":{"type":"string","minLength":1,"maxLength":63,"description":"Kubernetes namespace of the application."},"name":{"type":"string","minLength":1,"maxLength":253,"description":"Application name."}},"required":["namespace","name"],"additionalProperties":false}`),
			Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, raw json.RawMessage) (any, error) {
				args, err := decodeInsightsToolArgs[insightsApplicationDashboardsArgs](raw)
				if err != nil {
					return nil, err
				}
				return c.listApplicationDashboards(ctx, args.Namespace, args.Name)
			},
		},
	}
}

func (c *InsightsAuthoringClient) listStarters(ctx context.Context) (json.RawMessage, error) {
	body, _, err := c.requestAuthorized(ctx, http.MethodGet, "starters", nil, nil, false, 256<<10)
	if err != nil {
		return nil, err
	}
	return body, nil
}

func (c *InsightsAuthoringClient) getStarter(ctx context.Context, id string) (json.RawMessage, error) {
	if !insightsDocumentID.MatchString(id) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid starter ID"))
	}
	body, _, err := c.requestAuthorized(ctx, http.MethodGet, "starters/"+id, nil, nil, false, 256<<10)
	if err != nil {
		return nil, err
	}
	return body, nil
}

func (c *InsightsAuthoringClient) listApplicationDashboards(ctx context.Context, namespace, name string) (json.RawMessage, error) {
	namespace = strings.TrimSpace(namespace)
	name = strings.TrimSpace(name)
	if namespace == "" || name == "" || len(namespace) > 63 || len(name) > 253 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("namespace and name are required application identifiers"))
	}
	query := url.Values{}
	query.Set("namespace", namespace)
	query.Set("name", name)
	body, _, err := c.requestAuthorized(ctx, http.MethodGet, "application-dashboards?"+query.Encode(), nil, nil, false, 256<<10)
	if err != nil {
		return nil, err
	}
	return body, nil
}
