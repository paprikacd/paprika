# Securing AI agents on Kubernetes: why split-audience OAuth MCP beats cluster-admin tokens

Connecting AI coding and operations agents to production Kubernetes clusters via Model Context Protocol (MCP) can collapse incident triage from twenty minutes to two. It can also create the fastest privilege-escalation path your security team has ever seen—if you bolt a static kubeconfig or blanket bearer token onto a generic MCP server and hope prompt instructions enforce least privilege.

Prompts are not security boundaries. If an agent investigating a degraded checkout service reads an untrusted pod log or GitHub issue containing a prompt injection, the *only* thing stopping that session from mutating production Deployments or exfiltrating unrelated namespace secrets is the authorization contract enforced by the server.

Paprika separates AI-agent access into **two distinct OAuth 2.1 + PKCE MCP audiences** on the same control plane, enforcing the signed-in human operator's exact Kubernetes RBAC and Insights permissions on every tool call.

<Focus eyebrow="Connect your client" badge="OAuth 2.1 + PKCE · Zero pasted tokens" title="Connect Codex, Claude Code, or ChatGPT to Paprika MCP" href="../../../docs/guides/mcp-client-setup.md" cta="Read MCP setup guide">
Step-by-step native OAuth onboarding for Fleet delivery (`/mcp`) and Paprika Observe (`/observe/mcp`) without pasting bearer tokens into configs or chat prompts.
</Focus>

## Why blanket Kubernetes MCP servers fail security review

Most early Kubernetes MCP setups share four structural flaws:

- **Single shared service account:** The MCP process runs with a static `ClusterRoleBinding` (often `cluster-admin` or broad edit privileges) so every developer who talks to the assistant inherits the same blast radius regardless of their own RBAC.
- **No separation between reading telemetry and mutating workloads:** The same session token that queries Prometheus metrics or Loki logs can also apply manifests, trigger rollbacks, or delete pods.
- **Static secrets in dotfiles or chats:** Developers paste long-lived tokens into `.mcp.json` or environment variables that survive offboarding and leak across local machines.
- **Unverified writes:** Agents generate dashboard JSON or manifest patches blindly without schema discovery, optimistic concurrency (`ETag`), or live verification.

## Split-audience MCP: `/mcp` vs. `/observe/mcp`

Paprika hosts two independent remote HTTP MCP surfaces backed by separate OAuth audiences and scopes:

| Dimension | Fleet MCP (`/mcp`) | Paprika Observe MCP (`/observe/mcp`) |
| --- | --- | --- |
| **Primary responsibility** | Fleet health, desired-state drift, `Release` diffs, `Paprika Stream` capsules, and gated delivery actions | Provider discovery, bounded Prometheus/Loki/Tempo/Pyroscope/OpenCost queries, and Insights dashboard authoring |
| **OAuth audience** | Dedicated Fleet audience | Dedicated Observe audience (tokens are never interchangeable) |
| **Granular scopes** | Fleet read vs. controlled delivery mutations | `paprika:observe` (read-only telemetry) vs. `paprika:insights:write` (dashboard & saved-query edits) |
| **Effective permission ceiling** | Signed-in human operator's Kubernetes RBAC | Signed-in human operator's Insights & provider RBAC |
| **Blast radius if read session is compromised** | Cannot exceed caller's read permissions | **Zero cluster mutation capability**—the Observe gateway holds no Kubernetes workload apply authority |

Because the audiences are distinct at the OAuth layer, a developer or SRE can grant an AI assistant persistent read-only telemetry access on `/observe/mcp` (`paprika:observe`) for daily incident investigation with cryptographic certainty that the token cannot deploy, sync, scale, or delete a single Kubernetes resource.

For teams that prefer one MCP connection over strict token separation, administrators can optionally opt in to `mcp.includeSignals: true` in the Helm chart (off by default). Even then, Paprika's one-page consent screen asks about **Your fleet** and **Your signals** independently—**Nothing**, **Look**, or **Look and change**, always defaulting to **Look**—while `/observe/mcp` remains available with non-interchangeable tokens.

## Native OAuth 2.1 + PKCE: one press on one page, never pasted tokens

Codex, Claude Code, Cursor (**Add to Cursor**), and VS Code (**Add to VS Code**) all connect through native browser OAuth from **Connected agents → Connect an agent** (`/dashboard/agents/connect/`) without pasting secrets:

```sh
# Fleet delivery surface
codex mcp add paprika --url https://paprika.example.com/mcp
codex mcp login paprika

# Or install the Observe plugin with its bundled authoring skill
npx --yes --package=github:paprikacd/paprika -- paprika-plugins install observe --client codex
```

Installing a CLI plugin or registering a URL does **not** grant cluster access. Every user completes the native OAuth 2.1 / PKCE sign-in flow, explicitly reviews the requested scopes, and authenticates as their own identity. Credentials for upstream Prometheus, Loki, Tempo, Pyroscope, and OpenCost backends stay locked inside server-side Kubernetes Secrets (`observability.paprika.io/credentials=true`)—never exposed to the MCP client or LLM context window.

## How caller-delegated RBAC and closed-loop verification work

Even when a user intentionally grants `paprika:insights:write` on `/observe/mcp` to co-author a service dashboard, Paprika enforces a strict closed verification loop rather than blind JSON generation:

<Steps>
<Step title="Discover live schemas and providers first">
The agent calls `list_observability_providers`, `list_metric_names`, `list_label_values`, and `get_insights_schema` so queries match real active Prometheus/OTel series rather than guessed metric names.
</Step>
<Step title="Write with exact-ETag optimistic concurrency">
Every update to a saved query or Insights dashboard requires the exact current `ETag`, preventing two agents or a human editor and an agent from silently overwriting each other's changes. Every write records a 20-revision audit trail with semantic diffs.
</Step>
<Step title="Verify live data freshness separately from visual layout">
After saving, the agent runs `query_dashboard` to verify live series freshness, error counts, and explicit coverage states (`no_data` vs `zero_valued`), then calls `render_dashboard` (backed by Paprika's 1:1 pure-Go native chart renderer or optional loopback Chromium worker) to inspect the rendered PNG before reporting success.
</Step>
</Steps>

<Important title="Human approval stays in the loop for production writes">
Read-only triage across `/observe/mcp` and read paths on `/mcp` lets agents correlate Flight Recorder capsules, pinned `Release` SHAs, exact-ID logs, and failing PromQL signals in seconds. Any production rollback, promotion, or cluster mutation remains gated behind explicit human RBAC and approval policies.
</Important>

## Where to go next

<CardGrid cols="3">
<Card eyebrow="Blog · Architecture" title="The case for monolith platform orchestration" href="the-case-for-monolith-platform-orchestration.md" cta="Read article">
Why unifying delivery and observability on one control plane simplifies RBAC for both humans and AI agents.
</Card>
<Card eyebrow="Blog · Incident Response" title="Cutting TTD and TTR by removing navigation tax" href="reducing-ttd-and-ttr-in-kubernetes-by-consolidating-navigation.md" cta="Read article">
See the exact MCP triage loop from live Stream anomaly to verified root-cause brief.
</Card>
<Card eyebrow="Blog · Isolation" title="Isolated Kubernetes sandboxes for CI & AI agents" href="isolated-kubernetes-sandboxes-for-ci-and-ai-agents.md" cta="Read article">
How Paprika fences untrusted agent and pipeline code execution outside your cluster nodes.
</Card>
</CardGrid>
