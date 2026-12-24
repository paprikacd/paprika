# Monitoring an Application

Monitoring a service in Paprika brings together live Kubernetes workload health, desired-state drift, real-time event and log streaming, and release-bound **Paprika Insights** dashboards on one operational line—without asking you to migrate data away from Prometheus, Loki, Tempo, Pyroscope, or OpenCost.

## The four monitoring layers for every Application

| Layer | Where to open it | Questions it answers |
| --- | --- | --- |
| **1. Fleet & Application Health** | Console **Applications** → `<app>` or `paprika apps get` | Is the workload `Healthy`, `Progressing`, `Degraded`, or `Failed`? Which pinned commit SHA is running? Is live config drifted (`status.outOfSync`)? |
| **2. Live Stream & Flight Recorder** | Console **Stream** (`/dashboard/stream`) or CLI TUI | Are pods crashing, restarting, or emitting warning events right now? What happened in the 120 seconds before an evicted pod died? |
| **3. Release-Bound Dashboards** | Application → **Dashboards** (`covers` matches) or **Insights** | What are live RED metrics (request rate, error percentage, p95/p99 latency), SLO error budgets, and saturation trends across releases? |
| **4. Deep Signal Workbenches** | Insights **Explore**, **Traces**, **Logs**, **Profiles**, **Costs** | Which downstream span slowed down in Tempo? What do `exact_id` correlated Loki logs show? Which function allocated memory in Pyroscope? What did the namespace cost in OpenCost? |

## Step 1: Distinguish fleet scope from filtered views

In the Paprika console:
- **Whole-fleet status (`GetSystemStatus`)** always reports totals across the entire fleet regardless of active URL filters.
- **Application tables (`QueryApplications`)** respect your namespace, cluster, health, and sync filters.

Always check the scope label so you never mistake a filtered staging namespace for whole-production health.

## Step 2: Watch real-time workload behavior on Paprika Stream

Open **Stream** (`/dashboard/stream`) to monitor live Kubernetes resources across attached clusters:
- Core types (`Pod`, `Event`, `Deployment`, `ReplicaSet`, `Node`, `Service`, `Ingress`) stream over native protobuf.
- Workload activity is scored `0–100`; noisy restarts or `CrashLoopBackOff` states promote the workload to `HOT` and attach targeted pod log tailing automatically.
- Save reusable stream filters for your team's namespaces and share them across the UI, CLI TUI, and `/mcp`.

## Step 3: Read Insights dashboards truthfully (9 coverage states)

Open the service's covering dashboards directly from the `Application` view. Paprika Insights never hides broken monitoring behind flat zeros—every panel reports explicit evidence coverage across nine states:

- **`complete` / `zero_valued`:** Active series received (genuine `0` errors strictly against observed request traffic `> 0`).
- **`no_data` / `missing_expected` / `uninstrumented`:** Exporter absent, scrape pool missing, or metric family not emitted.
- **`stale` / `partial` / `sampled` / `failed`:** Delayed scrapes, incomplete time range, sampled traces, or upstream query error.

## Step 4: Pivot across traces, exact-ID logs, profiles, and costs

When a RED chart spikes on your dashboard:
1. Click into **Tempo trace waterfalls** on the synchronized time domain to isolate slow or failing spans.
2. Pivot to **Loki logs** using `exact_id` correlation—Paprika matches the exact trace/span ID and fails closed rather than silently widening into an unrelated namespace query when IDs are absent.
3. Compare **Pyroscope differential flamegraphs** (`<= 24h` window) to spot CPU or heap regressions introduced by the active `Release`.
4. Inspect **OpenCost** (`1h–168h` window) to correlate replica or node scaling changes with spend.

## Monitoring via CLI and MCP

- **CLI:** `paprika status`, `paprika apps get <app> -n <ns>`, and the interactive Stream TUI.
- **Observe MCP (`/observe/mcp`):** Authenticated agents with `paprika:observe` can run `list_application_dashboards`, `query_dashboard`, and `render_dashboard` under your exact RBAC permissions.

## Related guides

- [Linking Dashboards to Applications (`covers`)](linking-dashboards.md)
- [Building and Authoring Dashboards](building-dashboards.md)
- [Charts and Visualization Reference (36 Chart Types)](charts-reference.md)
- [Unified Incident Triage Workflow (TTD & TTR)](incident-triage-workflow.md)
- [Validating Dashboard Data Coverage](dashboard-data-coverage.md)
