# Charts and Visualization Reference (36 Chart Types)

Paprika Insights ships **36 in-tree SVG chart renderers** built without heavyweight third-party charting wrappers (no `@visx/*`, Recharts, Chart.js, or ECharts). Every chart type is backed by pure TypeScript data transforms and synced 1:1 with a **pure-Go native renderer** (`internal/insights/render`) so interactive browser dashboards, CLI exports, and MCP `render_dashboard` snapshots draw identical geometry, palettes, and truthfulness cues.

<Focus eyebrow="Explore live interactive charts" badge="36 Chart Types · Sample Workspace" title="Browse all 36 chart types on the live Chart Wall" href="/paprika/#charts" cta="Open live Chart Wall">
Filter by group, switch Gamma style palettes, toggle light and dark themes, and inspect widget source JSON directly in your browser.
</Focus>

## Complete catalog of all 36 chart types

Organized by the eight analytical groups used in the console's chart browser (`landing/line/catalogue.mjs`):

### Over time (`time`)
| Chart type ID | Display name | Best used for |
| --- | --- | --- |
| `timeseries` | Time series | Request rate, error rate, latency quantiles, and multi-series comparisons on a shared time domain |
| `stacked-timeseries` | Stacked areas | Composition of total traffic or resource consumption over time |
| `streamgraph` | Streamgraph | Smooth proportional shifts across service cohorts or traffic classes |
| `directional-traffic` | In and out | Bidirectional ingress/egress network bytes, read/write IOPS, or inbound vs. outbound RPS |
| `small-multiples` | Small multiples | Comparing identical time-series shapes across many pods, nodes, or clusters without overlapping spaghetti lines |
| `records-line` | Line from records | Plotting structured record or SQL/tabular time series alongside Prometheus signals |

### Single values (`value`)
| Chart type ID | Display name | Best used for |
| --- | --- | --- |
| `stat` | Single value | Headline KPI stat with optional real-series sparkline and explicit missing/undefined rendering |
| `threshold-gauge` | Gauge | Bounded saturation, CPU quota utilization, or error-budget burn against warning/critical thresholds |
| `slo-summary` | Goal and budget | Service-level objective target, remaining error budget, and multi-window burn posture |

### Comparison (`compare`)
| Chart type ID | Display name | Best used for |
| --- | --- | --- |
| `bar` | Bars | Ranked top-N services, error codes, or cluster comparisons from Prometheus queries |
| `records-bar` | Bars from records | Categorical bar comparisons from structured record or PostgreSQL/cost queries |
| `pie` | Pie and donut | Compact part-to-whole share splits across a small number of categories |
| `record-treemap` | Treemap | Hierarchical spend, namespace cost, or domain share breakdown (for example OpenCost allocations) |
| `record-matrix` | Matrix | Cross-tabulated intensity comparisons across two categorical dimensions |
| `scatter-quadrant` | Scatter and bubble | Latency vs. throughput, cost vs. utilization, or outlier cluster detection |

### Distribution (`distribution`)
| Chart type ID | Display name | Best used for |
| --- | --- | --- |
| `histogram` | Histogram | Bucketed latency or payload-size distributions |
| `distribution-heatmap` | Density heatmap | Time-evolving latency bucket heatmaps exposing bimodal tails hidden by averages |
| `box-plot` | Box and whisker | Median, IQR, and outlier spread across pods, endpoints, or release revisions |

### Status (`status`)
| Chart type ID | Display name | Best used for |
| --- | --- | --- |
| `status-grid` | Monitor grid | Compact pass/warn/fail tiles across checks, endpoints, or clusters |
| `heatmap` | Status grid | Multi-entity status matrix across namespaces or probe targets |
| `status-history` | Status history | Horizontal state strips showing exact transition windows across time |
| `uptime-calendar` | Uptime calendar | Day-by-day UTC availability calendar marking clean, degraded, mixed, and incomplete days |
| `uptime-timeline` | Uptime timeline | Detailed probe timeline correlating availability drops with release events |
| `incident-calendar` | Incident calendar | 30-day incident frequency and severity coverage overview |

### Tables & Traces (`records`)
| Chart type ID | Display name | Best used for |
| --- | --- | --- |
| `traces` | Trace | Bounded Tempo/OTLP span waterfalls with service/status filtering and `exact_id` Loki log pivots |
| `table` | Metrics table | Sortable Prometheus tabular readouts with explicit units and precision |
| `record-table` | Records table | Structured SQL, cost, alert, or inventory tables |
| `record-list` | Record cards | Compact scannable rows for recent incidents, releases, or health checks |

### Maps and flows (`place`)
| Chart type ID | Display name | Best used for |
| --- | --- | --- |
| `connection-map` | Connection map | Service-to-service or region-to-region dependency and traffic flows |
| `geo-heatmap` | Hexagon map | Regional traffic, latency, or cloud spend density across geographic regions |
| `pipeline-topology` | Topology | End-to-end delivery stage, ring promotion, and dependency graphs |
| `lock-tree` | Lock tree | Database lock contention hierarchies (PostgreSQL wait/blocking trees) |

### Kubernetes (`kubernetes`)
| Chart type ID | Display name | Best used for |
| --- | --- | --- |
| `kubernetes-placement` | Placement | Pod distribution and bin-packing visibility across cluster nodes and zones |
| `kubernetes-resource-bars` | Use against requests | Comparing actual pod CPU/memory usage directly against declared requests and limits |
| `kubernetes-resource-trend` | Namespace trend | Namespace-level CPU and memory headroom trajectories over time |
| `kubernetes-throttle-matrix` | CPU held back | Identifying CFS CPU throttling hotspots across containers before latency degrades |

## Truthfulness and rendering guarantees

- **Synchronized crosshairs and shared time domains:** Hovering one chart aligns cursors across every panel on the board.
- **Gamma palettes & light/dark parity:** Charts support named Gamma palettes (`paprika`, `ocean`, `ember`, `forest`, `vivid`, `mono`) synchronized across browser SVG and Go PNG snapshots.
- **Nine explicit coverage states:** Empty scrapes, stale sources, partial windows, and zero-traffic intervals render with explicit coverage indicators—never misleading flat zero lines.

## Related guides

- [Building and Authoring Dashboards](building-dashboards.md)
- [Linking Dashboards to Applications (`covers`)](linking-dashboards.md)
- [Dashboard Repository Examples](dashboard-repository-examples.md)
- [Trace Waterfalls](insights-trace-waterfall.md)
