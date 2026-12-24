# Linking Dashboards to Applications (`covers` Rules)

In fragmented Kubernetes stacks, teams glue GitOps and dashboards together with brittle annotation URLs (`link.argocd.argoproj.io/...`) containing hardcoded dashboard UIDs and template query parameters. Rename a dashboard or switch namespaces, and on-call engineers land on empty panels during an outage.

**Paprika Insights** replaces fragile deep-link glue with declarative **`covers` selector rules** stored directly on each dashboard.

![Signal Line illustration showing open telemetry stores feeding a four-chart precision drafting board linked cleanly to an isometric Kubernetes workload cube](../images/dashboards-charts-covers.png)

## How `covers` bindings work

A dashboard declares which Kubernetes `Application` resources it covers—using exact names, namespace filters, or glob patterns—and maps those workload attributes into the dashboard's template variables (`$namespace`, `$service`, `$cluster`):

```json
{
  "covers": [
    {
      "namespace": "prod-*",
      "application": "checkout-*",
      "variables": {
        "namespace": "{{application.namespace}}",
        "service": "{{application.name}}"
      }
    }
  ]
}
```

When an engineer opens `prod-checkout/checkout-api` in the console—or an AI assistant calls `list_application_dashboards` over `/observe/mcp`—Paprika evaluates all `covers` rules automatically and presents every matching dashboard pre-bound with the exact `$namespace` and `$service` variables.

## Why declarative `covers` beats hand-maintained annotations

| Concern | Hardcoded CD annotation links | Paprika `covers` selector rules |
| --- | --- | --- |
| **Adding a new service** | Must copy-paste Grafana UIDs & query params into every Helm chart | New services matching the namespace/app glob get linked dashboards automatically |
| **Variable consistency** | Broken `$var` names fail silently on load | Variable bindings are validated alongside saved queries and tested via `query_dashboard` |
| **AI agent discovery** | Agents have no standard way to find which dashboard belongs to a failing app | `list_application_dashboards` resolves every covering board deterministically |
| **Multi-board coverage** | One noisy link list per manifest | One Application can cleanly link RED service health, SLO burn rate, database, and cost boards |

## Linking dashboards via UI, code, or MCP

<Steps>
<Step title="Start from a verified starter or existing dashboard">
Bootstrap a golden-signal board (`service-overview`, `slo-burn-rate`, `namespace-capacity`, or `paprika-control-plane`) or author a custom dashboard in **Insights**.
</Step>
<Step title="Add covers rules and variable mappings">
Configure `covers` selectors in the dashboard settings (or via `dashboards-as-code` / exact-ETag `/observe/mcp` authoring) to match your target namespace and application names.
</Step>
<Step title="Verify live resolution and data coverage">
Open the `Application` page (or run `list_application_dashboards` followed by `query_dashboard`) across at least two matched services to confirm both variable substitution and real non-empty telemetry coverage.
</Step>
</Steps>

## Related guides

- [Building and Authoring Dashboards](building-dashboards.md)
- [Validating Dashboard Data Coverage](dashboard-data-coverage.md)
- [Dashboards as Code](dashboards-as-code.md)
- [Replacing Argo CD + Grafana Glue (Blog)](/paprika/blog/replacing-argocd-grafana-glue-with-release-bound-dashboards/)
