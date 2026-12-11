# Trace waterfall

The trace explorer can expand a Tempo search result into an on-demand span
waterfall. Choose **View waterfall** on a trace row to load that trace through
the same authenticated Insights and delegated Observe provider path. Closing
the row cancels any in-flight read. Saved-query bindings and dashboard filters
continue to govern the original search; the selected trace ID is sent only for
the detail read.

Bars use the returned span start and end times, positioned against the earliest
start and latest end in the returned trace. Parent/child rows use recorded span
IDs; missing parents are retained as roots. Hover a bar for its exact timestamp
and duration, or focus it for its accessible description. Error spans are
distinguished from other statuses. The search list reports `unknown` where
Tempo search does not provide a trace-wide status.
The span detail shows its start in the viewer's local timezone, matching the
trace list; its machine-readable timestamp and title retain the exact UTC value.

Use **Filter spans** to search the returned service, operation, span ID,
status or allowed attribute values. **Errors only** restricts matches to spans
with recorded error status. Recorded parent spans remain visible as context,
including their timing; missing parents are never invented. Filtering operates
only on the already-loaded trace and does not issue another provider query.

Detail is currently supported for Tempo providers with 32-character hex trace
IDs. Other providers return a clear unavailable message. Responses are bounded
to 500 spans and marked partial when truncated. Each span's **Details** control
shows the recorded timing, IDs and status, plus at most eight safe semantic
dimensions. Only allowlisted HTTP methods/statuses and protocol versions, database and RPC systems,
database operations, messaging systems/operations, and network transport or
protocol values are returned. gRPC status codes are restricted to 0–16. Unknown values, duplicate attributes and other
attributes are withheld and counted; headers, query text, arbitrary strings and
resource attributes other than the existing service name are not returned. There is no
critical-path calculation or inferred missing span. The local gallery generates
synthetic four-span distributed traces, not production telemetry.


## Find a run

On a dashboard with recordings, search by run name, trace ID, service or span.
**Filter recorded traces** accepts codes such as `503` and classes such as
`5xx`. Span status and HTTP code must match the same span. Minimum and
maximum duration apply to the entire recording. Start-time bounds use your
local time, inclusive at the start and exclusive at the end. Clear filters
to restore every recording. Open a match to inspect all of its spans.

To open a particular waterfall from the dashboard URL, set `openOnLoad: true`
on that recording in `traceCapture`. Closing the waterfall returns to the
searchable list. Opening the dashboard link again opens the chosen recording.

For a live Tempo source, open **Build a trace search** in Explore. Set the
service, span name, HTTP code, span status or total duration, choose **Use
generated TraceQL**, then run the query for the selected time range. This
search runs at the provider before its result limit applies.

## Correlated logs

From a selected trace or span, Insights can query an authorized Observability
Gateway Loki provider via `POST /api/insights/related-logs` without silently
broadening the lookup:

- **`exact_id`** requires a verified 32-hex `traceId` (plus optional 16-hex
  `spanId`) and fails closed with `absent_correlation_ids` when IDs are absent.
- **`approximate_service_time`** is an explicit opt-in search bounded to a safe
  `service` label and at most a 15-minute window (default 50 rows, hard cap 200
  rows).

Loki streams and structured JSON log lines are decoded and returned as a
validated `dataframe.Frame`. See
[Correlated trace-to-log inspection](insights-workbenches.md#correlated-trace-to-log-inspection)
for the request/response schema and RBAC details.

## View a sandbox provisioning run

The **Sandbox provisioning trace** acceptance workflow starts a disposable
Kind cluster and creates a workload through the console. Download its
`sandbox-provisioning-trace` artifact and import `sandbox-provisioning.json`
as a dashboard in Insights. The waterfall includes the CreateWorkload HTTP
response, Sandbox and Pod creation, PodScheduled, the container start, Pod
readiness and a checked echo from that container. Kubernetes milestones have
one-second timestamp precision. The client spans measure elapsed time.
