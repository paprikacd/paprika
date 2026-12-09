# Investigating Shorted platform and cache health

Start with the symptom a visitor or operator reported. Open the matching production dashboard in Paprika Insights.

| Question | Dashboard | First evidence to read |
|---|---|---|
| Can a visitor see stock data? Are paid features working? | [Platform health](https://paprika.benebsworth.com/dashboard/insights/?dashboard=shorted-platform-health) | Public stock checks, Web uptime · 1h, Telesis paid checks and Oldest paid run |
| Which scheduled job failed or stopped advancing? | [Platform health](https://paprika.benebsworth.com/dashboard/insights/?dashboard=shorted-platform-health) | Jobs needing attention, Endpoint checks, Work queues and Latest production syncs |
| Are more requests reaching the origin? | [Web traffic and caching](https://paprika.benebsworth.com/dashboard/insights/?dashboard=shorted-web-tier) | Window age, requests and bytes by cache status, map and stock-chart origin fetches |
| Did higher origin traffic increase consumption or cost? | [Cloud cost and consumption](https://paprika.benebsworth.com/dashboard/insights/?dashboard=shorted-cloud-usage) | Provider read failures, hourly Cloud Run requests and allocations, daily GCP net cost |
| Is the database under pressure? | [PostgreSQL](https://paprika.benebsworth.com/dashboard/insights/?dashboard=shorted-postgresql) | Connections, buffer misses, temp writes, host CPU, memory and disk throughput |
| Did account or subscription counts move? | [Users and paying customers](https://paprika.benebsworth.com/dashboard/insights/?dashboard=shorted-customers) | Customer data collection, then registered accounts and distinct paying customers |

## Check whether the app works

Run this call through the authenticated [Paprika Observe MCP](https://paprika.benebsworth.com/observe/mcp). Use the saved range for current triage. For an incident, pass RFC3339 UTC `start` and `end` to reproduce the same window. The examples need Insights and provider read access with `paprika:observe`.

```json
{"tool":"query_dashboard","arguments":{"id":"shorted-platform-health","widget_ids":["stock-reads-passing","paid-checks-passing","web-availability-hour","oldest-paid-check","needs-attention"],"max_series":3}}
```

1. **Public stocks.** Open *Public stock serving* to identify the failing row. Every minute Omega requests one month of BHP and CBA history and checks the ticker, dated positions and positive issued capital. Every five minutes it checks that the BHP page renders its heading and a numeric short-interest percentage. Reproduce the affected path with an anonymous GET to `https://api.shorted.com.au/edge/v1/stock/BHP/data?period=1m` (or CBA) or `https://shorted.com.au/shorts/BHP`. If the chart passes but the data looks old, compare the latest observation date with *Latest production syncs* and the expected market publication date.
2. **Web uptime.** The hourly percentage uses observed 30-second probes from Omega to the Vercel web origin. If the origin passes while a public check fails, inspect the public response and the edge error classes for that interval. The BHP page check verifies server-rendered content. Client-side interaction and other regions require their own evidence.
3. **Paid features.** Open *Telesis paid checks* and check the feed row first. Five production monitors cover the metered BHP API, stock chat, entitlement, access gates and the full paid journey. They normally run every two hours. A failed or overdue execution shows as failed. A missing, paused or running monitor leaves a gap. For detail, use the existing Shorted read-role connection to the Telesis cron API (`ListCronMonitors`, then `ListCronRuns` for the affected monitor). Record the run time and outcome. The separate organization-wide browser inventory requires its own access. The Uptime examples provider belongs to QA.
4. **Async jobs.** Read the job name, latest outcome and timestamp in *Jobs needing attention*. The dashboard attention count counts widgets and can count several panels affected by one job. Check the reporter in *Endpoint checks*. For a Kubernetes job, select its schedule and inspect retained pod outcomes, working set and CPU alongside the latest Job status. Short jobs can finish between scrapes. For a Cloud Run job, inspect the named execution in the production project `rosy-clover-477102-t5`. Check queue age and last successful sync to establish user impact.

## Trace a cache drop to the origin

```json
{"tool":"query_dashboard","arguments":{"id":"shorted-web-tier","widget_ids":["age","traffic","hits","hit-bytes","static-hit-rate","map-eligible-hits","map-cache-coverage","origin-charts"],"max_series":3}}
```

1. **Align the windows.** Each point covers one completed UTC quarter hour. Allow five minutes for Cloudflare ingestion and up to two minutes for polling. Check *Window age* and compare equivalent traffic periods. The collectors repeat the last completed quarter between reads. For a longer period, sum counts once per distinct quarter and divide the totals. Averaging percentages gives a quiet quarter the same weight as a busy one.
2. **Identify which traffic lost hits.** *CDN request hit rate* counts Cloudflare HITs across all frontend requests on the apex and `www` hosts. *CDN byte hit rate* uses response bytes. Both exclude the API host. If byte hits fall faster, inspect *Response bytes by cache status*. If successful `/_next/static/` assets lose hits too, check *Static asset misses* and compare the affected URLs with a recent release. Check response classes alongside cache status so a rise in redirects or errors is visible.
3. **Check eligibility.** For the eight state maps and ownership connections, local document-cache and shared KV hits both count. *Eligible map hit rate* excludes bypasses and has a 95% target. *All-map cache coverage* includes bypasses. If eligible hits hold but coverage falls, inspect bypass volume in *How map documents were served*. If both fall, inspect cold misses, unpublished documents and cache failures. Authenticated or metered requests can require an origin trip. The paid API check expects a shared-cache bypass.
4. **Verify origin impact.** For the affected route group, compare visitor GETs with origin fetches in the same quarter. The two origin charts cover apex map routes and apex stock-chart data paths. Origin counts include upstream Worker fetches and one visitor can trigger several. Cloudflare can sample these counts. Compare fetches per visitor when both windows have traffic. Then check Cloud Run request volume, billable instance time and allocation in the matching completed UTC hour. Use subsequent daily billing data to quantify GCP cost. For Vercel cost, use the project's usage or billing records.

## When charts are empty or disagree

Read `structuredContent.signals` for provider errors, truncation, sample timestamps and missing values. A zero denominator leaves a hit rate undefined. A successful provider probe establishes connectivity. Check the latest actual observation before reporting recovery. Query the affected widgets serially and honour a rate-limit retry interval.

For a suspected collector outage, these read-only commands show provider state and pod readiness on the current HA cluster. Shorted workload collectors run in `shorted-jobs`; database collectors run in `observability`.

```sh
kubeconfig="$HOME/projects/paprika/terraform/omega-ha.kubeconfig"
kubectl --kubeconfig "$kubeconfig" config current-context
for ns in shorted-jobs observability; do
  kubectl --kubeconfig "$kubeconfig" -n "$ns" get observabilityproviders,pods | grep -E 'shorted-(observe|cloud-usage|supabase)'
done
```

The application-health collector keeps up to seven days of pod-local history. A replacement starts a new history. The web and cache collectors seed the previous day on startup. A gap after replacement can therefore have different lengths across charts. For PostgreSQL, compare the interval buffer-hit rate with disk I/O and temp writes. The database-wide buffer-hit statistic covers time since the statistics reset. For spending, the GCP billing view excludes the current UTC day and includes credits. [Cloud usage sources and periods](../../deploy/shorted-cloud-usage/README.md) · [Web collector](../../deploy/shorted-web-traffic/README.md) · [Supabase host metrics](../../deploy/shorted-supabase-host/README.md)

Record the UTC interval, dashboard link, affected route or job, latest source observation and one confirming probe or execution. For cache changes, include HIT requests / total requests, HIT bytes / total bytes and origin fetches / visitor GETs for the same route scope wherever available. State which measurements are still missing. Keep credentials in their existing stores and redact private request and job payloads.
