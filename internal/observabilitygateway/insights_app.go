package observabilitygateway

import (
	"context"
	_ "embed"
	"fmt"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/benebsworth/paprika/internal/api/mcp"
)

const (
	dashboardAppResourceURI = "ui://paprika/dashboard"
	dashboardAppMIMEType    = "text/html;profile=mcp-app"
)

//go:embed ui/dashboard.html
var dashboardAppHTML string

func dashboardAppResourceMeta() sdkmcp.Meta {
	return sdkmcp.Meta{
		"ui": map[string]any{
			"prefersBorder": true,
			"csp":           map[string]any{"connectDomains": []string{}, "resourceDomains": []string{}},
		},
		"openai/ui": map[string]any{
			"preferredDisplayMode":  "inline",
			"availableDisplayModes": []string{"inline", "fullscreen"},
		},
	}
}

func dashboardQueryAppMeta() sdkmcp.Meta {
	return sdkmcp.Meta{
		"ui":        map[string]any{"resourceUri": dashboardAppResourceURI, "visibility": []string{"model", "app"}},
		"openai/ui": map[string]any{"entrypoints": []map[string]string{{"type": "thread"}}},
	}
}

// RegisterInsightsAppResources registers the Observe MCP App resource
// (ui://paprika/dashboard) so MCP App hosts render query_dashboard snapshots
// inline with interactive range/variable controls and sparklines.
func RegisterInsightsAppResources(server *sdkmcp.Server) {
	server.AddResource(&sdkmcp.Resource{
		URI:         dashboardAppResourceURI,
		Name:        "paprika-insights-dashboard",
		Title:       "Paprika Insights dashboard viewer",
		Description: "Interactive all-signals dashboard viewer for query_dashboard results.",
		MIMEType:    dashboardAppMIMEType,
		Meta:        dashboardAppResourceMeta(),
	}, func(ctx context.Context, _ *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
		if err := mcp.RequireResourceScope(ctx, mcp.ScopeObserve, "Paprika dashboard viewer requires scope paprika:observe"); err != nil {
			return nil, fmt.Errorf("authorize dashboard viewer resource: %w", err)
		}
		return &sdkmcp.ReadResourceResult{
			Contents: []*sdkmcp.ResourceContents{{
				URI:      dashboardAppResourceURI,
				MIMEType: dashboardAppMIMEType,
				Text:     dashboardAppHTML,
				Meta:     dashboardAppResourceMeta(),
			}},
		}, nil
	})
}
