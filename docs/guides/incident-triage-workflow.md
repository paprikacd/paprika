# Unified Incident Triage Workflow (Cutting TTD and TTR)

During a degraded Kubernetes rollout or production incident, most lost time comes from the **navigation tax**: hopping between alerts, terminal `kubectl` loops, GitOps UIs, dashboard folders, and log search tools while losing filter context at every step.

Because Paprika shares one Kubernetes entity identity across delivery, live streaming, alerts, and Insights workbenches, both human responders and authorized AI agents follow one continuous triage path from first symptom to verified recovery.

![Signal Line visual contrasting fragmented six-tab triage against Paprika's continuous four-station incident line](../images/incident-triage-one-line.png)

## Step-by-step incident triage loop

<Steps>
<Step title="1. Detect early on Paprika Stream (TTD)">
Open **Stream** (`/dashboard/stream`) or inspect an active anomaly via the CLI/TUI or `/mcp` (`stream_list_capsules`). Activity-scored protobuf streaming highlights crashing pods, stalled Deployments, degraded CRDs, and canary-vs-stable divergences immediately—while the **Black-Box Flight Recorder** freezes the pre-incident window (`T0 - 120s`) before evicted pods vanish.
</Step>
<Step title="2. Jump straight to the owning Application and pinned Release">
Follow the anomaly link directly to the `Application` page. Check three facts immediately:
- **Health vs. Drift:** Is the workload `Degraded` while `Synced`, or did manual drift (`status.outOfSync > 0`) diverge from Git?
- **Active pinned SHA:** Confirm the exact commit SHA stamped on the active `Release` and compare against the prior healthy revision.
- **Health checks & retry state:** Inspect `status.healthChecks` (`consecutiveFailures`, `reason`) and whether `ReleaseRetriesExhausted` is latched.
</Step>
<Step title="3. Open release-bound Insights dashboards and workbenches">
Open the dashboards automatically matched to the `Application` via `covers` selector rules (or call `list_application_dashboards` → `query_dashboard` over `/observe/mcp`):
- Confirm real telemetry coverage across Paprika's **nine explicit coverage states** (`no_data`, `stale`, `partial`, `zero_valued`, etc.) so a broken scrape is never mistaken for `0%` errors.
- Pivot from a latency or 5xx spike into **Tempo trace waterfalls**, **`exact_id` correlated Loki logs** (failing closed when trace IDs are missing), **Pyroscope differential flamegraphs**, and **OpenCost** intervals on one synchronized time window.
</Step>
<Step title="4. Recover safely and verify convergence (TTR)">
If the regression correlates with the active `Release`, execute a deterministic rollback to the prior pinned revision (or pause/abort the active canary wave). Verify post-recovery health checks settle, `status.outOfSync` returns to `0`, and live Insights RED metrics recover before closing the incident.
</Step>
</Steps>

## Running the same triage loop with an AI agent

With Paprika's native OAuth 2.1 + PKCE MCP surfaces (`/mcp` for fleet delivery and `/observe/mcp` for bounded telemetry, or optionally unified via `mcp.includeSignals: true`), an assistant can assemble a verified incident brief under your exact Kubernetes RBAC:

1. **Read evidence:** Call `stream_list_capsules` / `stream_get_capsule` and `fleet_status` to gather live health, drift, and pinned commit identity.
2. **Verify telemetry:** Call `list_application_dashboards`, `query_dashboard`, and `render_dashboard` to check data freshness and inspect rendered charts visually.
3. **Propose gated action:** Present the verified root cause and exact rollback candidate—leaving destructive or production-mutating writes behind explicit human confirmation (`Confirm` bound to exact action arguments).

## Operational metrics to track

Track four metrics across Sev-1 and Sev-2 postmortems to verify that consolidation improves real reliability:

| Metric | Definition | Target direction |
| --- | --- | --- |
| **p50 / p90 TTD** | First anomalous pod/CRD event or SLO burn onset → operator acknowledgment | Down via Stream + CEL triggers |
| **p50 / p90 TTT** | Acknowledgment → confirmed responsible commit SHA, diff, or dependency fault | Down via shared entity graph & `covers` boards |
| **p50 / p90 TTR** | Detection → restored SLO compliance | Down via deterministic pinned-SHA rollback |
| **Navigation hops** | Distinct UIs, kubeconfigs, and logins touched per incident | From 5–6 disconnected tools toward 1 operational line |

## Related guides

- [Paprika Stream and Black-Box Flight Recorder](stream-and-flight-recorder.md)
- [Validating dashboard data coverage](dashboard-data-coverage.md)
- [Connect an agent to Paprika (MCP)](mcp-client-setup.md)
- [Self-healing and recovery](self-healing.md)
