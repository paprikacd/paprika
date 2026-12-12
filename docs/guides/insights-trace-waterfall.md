# Trace waterfall

The trace explorer expands a Tempo search result into an on-demand span waterfall. Choose **View waterfall** on a trace row to load that trace through the same authenticated Insights and delegated Observe provider path. Closing the row cancels any in-flight read. Saved-query bindings and dashboard filters continue to govern the original search; the selected trace ID is sent only for the detail read.

<Figure title="Signal Interactions · Metrics, Status & Trace Waterfall" badge="Demo Explorer · Trace waterfall" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-signal-features" cta="Open in Demo Explorer" caption="Request rate, error ratio, latency, and service status synchronized alongside an expandable multi-service span waterfall with span filtering and Errors-only toggle.">

![Paprika Insights Signal Interactions dashboard showing request rate, error ratio, latency, service status history, and a 10-span color-coded Trace waterfall](../images/insights-trace-waterfall.png)

</Figure>

Bars use the returned span start and end times, positioned against the earliest start and latest end in the returned trace. Parent/child rows use recorded span IDs; missing parents are retained as roots. Hover a bar for its exact timestamp and duration, or focus it for its accessible description. Error spans are distinguished from other statuses. The search list reports `unknown` where Tempo search does not provide a trace-wide status. The span detail shows its start in the viewer's local timezone, matching the trace list; its machine-readable timestamp and title retain the exact UTC value.

Use **Filter spans** to search the returned service, operation, span ID, status or allowed attribute values. **Errors only** restricts matches to spans with recorded error status. Recorded parent spans remain visible as context, including their timing; missing parents are never invented. Filtering operates only on the already-loaded trace and does not issue another provider query.

<Important title="Bounded spans and safe semantic attribute allowlist">
Detail reads are supported for Tempo providers with 32-character hex trace IDs and are bounded to **500 spans** (marked partial when truncated). Each span's **Details** drawer shows timing, IDs, status, and at most **eight allowlisted semantic dimensions** (HTTP method/status/version, DB/RPC system & operation, messaging system/operation, network transport/protocol, and gRPC codes `0–16`). Arbitrary headers, SQL text, and unknown attributes are withheld and counted—never leaked into the UI.
</Important>

There is no critical-path calculation or inferred missing span. The local gallery generates synthetic distributed traces, not production telemetry.

## Find a run

On a dashboard with recordings, search by run name, trace ID, service, or span. **Filter recorded traces** accepts codes such as `503` and classes such as `5xx`. Span status and HTTP code must match the same span. Minimum and maximum duration apply to the entire recording. Start-time bounds use your local time, inclusive at the start and exclusive at the end. Clear filters to restore every recording. Open a match to inspect all of its spans.

<Tip title="Deep-link a specific waterfall recording">
Set `openOnLoad: true` on a recording in `traceCapture` to open that waterfall directly when the dashboard URL loads. Closing the waterfall returns to the searchable list.
</Tip>

For a live Tempo source, open **Build a trace search** in Explore. Set the service, span name, HTTP code, span status, or total duration, choose **Use generated TraceQL**, then run the query for the selected time range. This search runs at the provider before its result limit applies.

## Correlated logs

From a selected trace or span, Insights queries an authorized Observability Gateway Loki provider via `POST /api/insights/related-logs` without silently broadening the lookup:

<Columns cols="2">
<Column title="Exact ID correlation (exact_id)">
Requires a verified 32-hex `traceId` (plus optional 16-hex `spanId`). Fails closed with `absent_correlation_ids` when IDs are missing instead of guessing or broadening to unrelated service logs.
</Column>
<Column title="Approximate service window (approximate_service_time)">
Explicit opt-in search bounded to a validated `service` label and at most a **15-minute** window (default **50** rows, hard cap **200** rows). Always visibly labelled as approximate.
</Column>
</Columns>

Loki streams and structured JSON log lines are decoded and returned as a validated `dataframe.Frame`. See [Correlated trace-to-log inspection](insights-workbenches.md#correlated-trace-to-log-inspection) for the full request/response schema and RBAC details.

## View a sandbox provisioning run

The **Sandbox provisioning trace** acceptance workflow starts a disposable
Kind cluster and creates a workload through the console. Download its
`sandbox-provisioning-trace` artifact and import `sandbox-provisioning.json`
as a dashboard in Insights. The waterfall includes the CreateWorkload HTTP
response, Sandbox and Pod creation, PodScheduled, the container start, Pod
readiness and a checked echo from that container. Kubernetes milestones have
one-second timestamp precision. The client spans measure elapsed time.

## Configure span logos

Open **Span logos** in trace detail to preview built-in marks, a favicon or
uploaded image, emoji, or no icons. The preview stays with the open trace.
Use **Reset preview** to return to the dashboard's settings. For saved
settings, edit a trace widget and configure **Span visuals**. Rules apply in
order and can match a service, operation, host, or recorded attribute.

The built-in Paprika, Agent37, Boat, Sail, Micropod and Kubernetes marks load
with the console. Automatic mode uses recorded service and provider
identities. For example, a provider operation with the Agent37 provider
attribute shows Agent37, while a Micropod guest span shows Micropod.
