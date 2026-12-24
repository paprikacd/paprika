# MCP Server and AI Agent Guide

Paprika exposes production-grade **Model Context Protocol (MCP)** over remote HTTP with **OAuth 2.1 + PKCE** and **caller-delegated Kubernetes RBAC**. Instead of handing AI coding assistants static `cluster-admin` kubeconfigs or pasted bearer tokens, every engineer connects their client via native browser sign-in, grants explicit read or write scopes on one consent page, and retains full visibility and revocation control in **Connected agents**.

![Four steps: add Paprika to your agent, say what it may do, land back in the agent, ask it something](../images/agent-sign-in.png)

## Two MCP surfaces (and optional unified mode)

By default, Paprika separates cluster delivery from telemetry into **two distinct OAuth audiences** on the same hostname:

| Surface | Endpoint | Default OAuth Scopes | What it does |
| --- | --- | --- | --- |
| **Fleet MCP** | `https://paprika.example.com/mcp` | `paprika:read`, `paprika:write` | Fleet health, desired-state drift, `Release` diffs, `Paprika Stream` Flight Recorder capsules, and gated delivery mutations |
| **Observe MCP** | `https://paprika.example.com/observe/mcp` | `paprika:observe`, `paprika:insights:write` | Provider discovery, bounded Prometheus/Loki/Tempo/Pyroscope/OpenCost queries, exact-ETag dashboard authoring, `query_dashboard`, and `render_dashboard` |

- **Non-interchangeable tokens:** A token minted for `/observe/mcp` cannot call `/mcp` (and cannot mutate Kubernetes workloads). Likewise, in-process MCP tool calls re-enter Connect on an internal `aud=paprika-api` credential so MCP tokens can never be replayed directly against console endpoints.
- **Optional single address (`mcp.includeSignals: true`):** Administrators who prefer one client connection can enable `mcp.includeSignals: true` (off by default, requires `observabilityGateway.enabled: true`). `/mcp` then offers both Fleet and Observe tools while the consent screen asks about **Your fleet** and **Your signals** independently (**Nothing**, **Look**, or **Look and change**, always starting on **Look**).

## Part 1: Server-side Helm configuration

MCP is disabled by default and requires **`deploymentMode: split`** plus configured authentication ([Authentication Setup Guide](authentication-setup.md)). The Helm chart validates every required precondition at `helm template` time so misconfigurations fail before deploy:

```yaml
deploymentMode: split

auth:
  enabled: true
  # ... configure OIDC + auth.rbac + PAPRIKA_AUTH_TOKEN_SECRET

observabilityGateway:
  enabled: true
  persistSessions: true  # retain Observe MCP refresh grants across pod restarts

mcp:
  enabled: true
  publicURL: "https://paprika.example.com"
  accessTokenTTL: "24h"
  refreshTokenTTL: "720h"
  signInMaxAge: "168h"
  includeSignals: false  # set true only if you want /mcp to serve Observe tools too
  oauth:
    persistClients: true   # keep dynamic client registrations in ConfigMaps
    persistSessions: true  # store rotating refresh grants in a retained Secret
    clientId: "paprika-first-party-mcp"
    redirectUris:
      - "https://paprika.example.com/oauth/callback"
```

Verify the rendered chart before upgrading:

```sh
helm lint charts/chart/ -f prod-values.yaml
helm template paprika charts/chart/ -f prod-values.yaml >/dev/null
```

## Part 2: Connecting your AI client

Open **Connected agents → Connect an agent** (`/dashboard/agents/connect/`) in the Paprika console for copy-ready commands pre-filled with your server URL, or configure your client directly:

### Codex
```sh
# Fleet surface (/mcp)
codex mcp add paprika --url https://paprika.example.com/mcp
codex mcp login paprika

# Observe surface + bundled authoring skill via npx plugin installer
npx --yes --package=github:paprikacd/paprika -- paprika-plugins install observe --client codex
```

### Claude Code
```sh
# Fleet surface (/mcp)
claude mcp add --scope user --transport http paprika https://paprika.example.com/mcp
claude mcp login paprika

# Observe surface + bundled authoring skill
npx --yes --package=github:paprikacd/paprika -- paprika-plugins install observe --client claude
```

### Cursor & VS Code
- **Cursor:** Click **Add to Cursor** on `/dashboard/agents/connect/` or add `"paprika": { "url": "https://paprika.example.com/mcp" }` to `~/.cursor/mcp.json`. (Paprika filters out private `cursor://` return schemes automatically and uses standard HTTP/loopback callbacks.)
- **VS Code:** Click **Add to VS Code** on `/dashboard/agents/connect/` or run:
  ```sh
  code --add-mcp '{"name":"paprika","type":"http","url":"https://paprika.example.com/mcp"}'
  ```

### ChatGPT
Register your HTTPS `/observe/mcp` (or `/mcp`) URL directly as a custom MCP app inside ChatGPT and complete the native browser OAuth flow there. Note that CLI installers do not register ChatGPT apps on your behalf.

## Part 3: One-page consent and write confirmations

When your client opens `/mcp/consent/?rid=...`:
1. **Starts read-only by default:** Consent always defaults to **Look** (`paprika:read` / `paprika:observe`) even when a client requests write access, and never offers more than the client requested.
2. **Human RBAC ceiling:** Granting `paprika:write` or `paprika:insights:write` only permits what the signed-in human's Kubernetes RBAC and Insights permissions already allow.
3. **Second confirmation for destructive actions:** High-impact fleet actions—**rollback**, **rollout promotion skipping wait/analysis**, **abort**, **pipeline skip/cancel**, and **workload restart**—require an explicit second confirmation bound cryptographically to the exact tool arguments.

## Part 4: Proven agent workflows

### Workflow A: Read-only incident triage
1. Call `fleet_status` to inspect unhealthy or drifted applications.
2. Inspect live anomalies and evicted-pod forensics via `stream_list_capsules` and `stream_get_capsule`.
3. Pivot to Observe (`/observe/mcp`): call `list_application_dashboards` → `query_dashboard` → `render_dashboard` to verify live metrics and visually inspect charts before proposing a rollback candidate.

### Workflow B: Closed-loop Insights dashboard authoring (`paprika:insights:write`)
1. Discover real providers and schemas: `list_observability_providers`, `list_metric_names`, `list_label_values`, `get_insights_schema`.
2. Create saved queries and save/patch the dashboard using its **exact `ETag`** (preserving 20-revision audit history).
3. Verify fresh live series via `query_dashboard` and inspect the rendered PNG via `render_dashboard` separately before reporting done.

## Part 5: Auditing and revoking connected agents

Open **Connected agents** (`/dashboard/agents/`) to view every active MCP client across both `/mcp` and `/observe/mcp`, inspect granted scopes and last renewal time, and revoke any agent immediately. Every user manages their own agents; administrators with `admin` on `agents` across `namespaces: ["*"]` and all projects can audit and revoke agents across the organization.

## Related guides

- [Authentication and RBAC Setup Guide](authentication-setup.md)
- [Connect an Agent (Quick Client Commands)](mcp-client-setup.md)
- [Connected Agents Reference](connected-agents.md)
- [Securing AI Agents with Split-Audience OAuth MCP (Blog)](/paprika/blog/kubernetes-mcp-security-split-audience-oauth-rbac/)
