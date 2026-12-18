import { Network } from "lucide-react"
import type { DataKind, Provider } from "./schema"
import "./lazy-style-boundary.css?observe-connection"
import styles from "./observe-connection.module.css"

export function ObserveQueryBinding({ provider, kind }: { provider?: Provider; kind: DataKind }) {
  if (provider?.transport !== "mcp") return null
  return <div className={styles.binding} aria-label="Paprika Observe query binding">
    <Network size={14} aria-hidden="true" />
    <div>
      <div className={styles.bindingTitle}><strong>Paprika Observe</strong><code>POST /observe/api/query</code></div>
      <p>{provider.type === "postgresql" || provider.type === "mysql" || provider.type === "clickhouse" || provider.type === "bigquery" || provider.type === "snowflake"
        ? "Write read-only SQL with separately bound parameters. Filter time in SQL; a metric projection selects numeric and timestamp columns."
        : provider.type === "elasticsearch"
        ? "Provide a read-only Elasticsearch DSL JSON query (index, query, aggs). Results are normalized into typed records."
        : provider.type === "mongodb"
        ? "Provide a read-only MongoDB aggregation pipeline or find filter in JSON. Document fields project into typed table columns."
        : provider.type === "uptime"
        ? "Choose a JSON read operation. Source period arguments control history; the dashboard time picker does not rewrite them."
        : provider.type === "pyroscope"
        ? "Write a Pyroscope profile selector (such as process_cpu:cpu:nanoseconds:cpu:nanoseconds{service_name=\"checkout\"}). Time range bounds are attached automatically."
        : provider.type === "opencost"
        ? "Provide a JSON allocation filter (such as {\"window\":\"24h\",\"controlKey\":\"v1.4.2\",\"canaryKey\":\"v1.4.3\"}). Unallocated spend stays separated from cohort totals."
        : kind === "metrics"
        ? "The selected provider, time range and query step are bound automatically. Write PromQL as usual."
        : "The selected provider and time range are bound automatically. Write TraceQL as usual."}</p>
    </div>
  </div>
}
