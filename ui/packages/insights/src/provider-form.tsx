import type { ProviderConfig } from "./client"
import { GammaButton } from "./gamma/button"
import { GammaInput, GammaTextarea } from "./gamma/input"
import { GammaSelect } from "./gamma/select"
import { FormField } from "./page/controls"
import { Section } from "./page/page"
import { ProviderIcon } from "./source-identity"
import "./lazy-style-boundary.css?provider-manager"
import styles from "./provider-manager.module.css"

const TYPES: { value: ProviderConfig["type"]; label: string; description: string; address: string }[] = [
  { value: "prometheus", label: "Prometheus", description: "PromQL time-series metrics", address: "http://prometheus.monitoring.svc:9090" },
  { value: "postgresql", label: "PostgreSQL", description: "SQL analytics, locks & product tables", address: "https://postgres-gateway.data.svc:8080" },
  { value: "mysql", label: "MySQL", description: "Relational SQL, InnoDB & order analytics", address: "https://mysql-gateway.data.svc:8080" },
  { value: "elasticsearch", label: "Elasticsearch", description: "Full-text search, aggregations & log indices", address: "https://elasticsearch.logging.svc:9200" },
  { value: "mongodb", label: "MongoDB", description: "Document collections & aggregation pipelines", address: "https://mongo-gateway.data.svc:8080" },
  { value: "clickhouse", label: "ClickHouse", description: "High-cardinality OLAP & event analytics", address: "https://clickhouse.analytics.svc:8443" },
  { value: "loki", label: "Loki", description: "LogQL streams & structured logs", address: "http://loki.monitoring.svc:3100" },
  { value: "tempo", label: "Tempo", description: "Distributed traces & spans", address: "http://tempo.monitoring.svc:3200" },
  { value: "jaeger", label: "Jaeger", description: "OpenTelemetry distributed tracing", address: "http://jaeger-query.monitoring.svc:16686" },
  { value: "pyroscope", label: "Pyroscope", description: "Continuous CPU & heap profiling", address: "http://pyroscope.monitoring.svc:4040" },
  { value: "opencost", label: "OpenCost", description: "Kubernetes & cloud FinOps cost allocation", address: "http://opencost.monitoring.svc:9003" },
  { value: "redis", label: "Redis", description: "In-memory cache telemetry & keyspace stats", address: "https://redis-exporter.cache.svc:9121" },
  { value: "kafka", label: "Kafka", description: "Broker throughput, partitions & consumer lag", address: "https://kafka-gateway.streaming.svc:8080" },
  { value: "influxdb", label: "InfluxDB", description: "High-ingest time-series & IoT telemetry", address: "https://influxdb.monitoring.svc:8086" },
  { value: "datadog", label: "Datadog", description: "External APM, infrastructure metrics & monitors", address: "https://api.datadoghq.com" },
  { value: "bigquery", label: "BigQuery", description: "Cloud data warehouse SQL", address: "https://bigquery.googleapis.com/bigquery/v2" },
  { value: "snowflake", label: "Snowflake", description: "Enterprise analytical warehouse", address: "https://account.snowflakecomputing.com" },
  { value: "cloudwatch", label: "CloudWatch", description: "AWS infrastructure metrics & logs", address: "https://monitoring.us-east-1.amazonaws.com" },
  { value: "uptime", label: "Uptime Probes", description: "Multi-region synthetic journeys & SLO checks", address: "https://probes.observability.svc:8080" },
]

const envName = /^PAPRIKA_PROVIDER_[A-Z0-9_]+$/
export function validateProviderConfig(
  config: ProviderConfig,
): string | undefined {
  if (!/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$/.test(config.id))
    return "Use a provider ID of up to 80 letters, digits, hyphens or underscores."
  if (!config.name.trim() || config.name.trim().length > 120)
    return "Enter a provider name of up to 120 characters."
  let url: URL
  try {
    url = new URL(config.url)
  } catch {
    return "Enter the provider’s complete HTTP or HTTPS URL."
  }
  if (
    !["http:", "https:"].includes(url.protocol) ||
    !url.hostname ||
    url.username ||
    url.password ||
    url.hash ||
    url.search
  )
    return "Use an HTTP or HTTPS URL without credentials, query parameters or fragments."
  if (config.bearerTokenEnv && !envName.test(config.bearerTokenEnv))
    return "Credential environment variables must start with PAPRIKA_PROVIDER_ and use uppercase letters, digits or underscores."
  for (const [header, env] of Object.entries(config.headersEnv ?? {})) {
    if (!/^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(header))
      return "Enter valid HTTP header names."
    if (!envName.test(env))
      return "Header environment variables must start with PAPRIKA_PROVIDER_."
  }
}
/** One "Header-Name: PAPRIKA_PROVIDER_VARIABLE" a line. */
export function readHeaders(source: string): Record<string, string> {
  const headers: Record<string, string> = Object.create(null)
  for (const line of source.split("\n").filter((line) => line.trim())) {
    const separator = line.indexOf(":")
    if (separator < 1)
      throw new Error(
        "Use one Header-Name: PAPRIKA_PROVIDER_VARIABLE per line.",
      )
    const name = line.slice(0, separator).trim(),
      env = line.slice(separator + 1).trim()
    if (
      Object.keys(headers).some(
        (key) => key.toLowerCase() === name.toLowerCase(),
      )
    )
      throw new Error("Each HTTP header can be configured once.")
    headers[name] = env
  }
  return headers
}

/** Adds a source, or changes one Insights manages. It takes the names of variables, never what they hold. */
export function ProviderForm({
  draft,
  headers,
  busy,
  saving,
  onDraft,
  onHeaders,
  onSave,
  onCancel,
}: {
  draft: ProviderConfig
  headers: string
  busy: boolean
  saving: boolean
  onDraft: (draft: ProviderConfig) => void
  onHeaders: (headers: string) => void
  onSave: () => void
  onCancel: () => void
}) {
  return (
    <Section title={draft.etag ? `Change ${draft.name || draft.id}` : "Add a data source"} className={styles.formSection}>
      <form
        noValidate
        className={styles.form}
        onSubmit={(event) => {
          event.preventDefault()
          onSave()
        }}
      >
        <FormField label="Name">
          <GammaInput aria-label="Name" disabled={busy} value={draft.name} maxLength={120} placeholder="Production Prometheus" onChange={(event) => onDraft({ ...draft, name: event.target.value })} />
        </FormField>
        <FormField label="Provider ID">
          <GammaInput aria-label="Provider ID" className={styles.code} value={draft.id} disabled={!!draft.etag || busy} maxLength={80} placeholder="production-metrics" onChange={(event) => onDraft({ ...draft, id: event.target.value })} />
          <small>{draft.etag ? "It stays the same." : "Letters, digits, hyphens and underscores. It cannot change later."}</small>
        </FormField>
        <FormField label="Kind">
          <GammaSelect
            aria-label="Provider type"
            disabled={busy}
            value={draft.type}
            onValueChange={(value) => onDraft({ ...draft, type: value as ProviderConfig["type"] })}
            options={TYPES.map((type) => ({ value: type.value, label: type.label, description: type.description, icon: <ProviderIcon type={type.value} /> }))}
          />
        </FormField>
        <FormField label="Address">
          <GammaInput
            aria-label="Endpoint URL"
            className={styles.code}
            disabled={busy}
            type="url"
            value={draft.url}
            placeholder={TYPES.find((type) => type.value === draft.type)?.address}
            onChange={(event) => onDraft({ ...draft, url: event.target.value })}
          />
          <small>HTTP or HTTPS, without passwords, queries or fragments.</small>
        </FormField>
        <FormField label="Variable that holds the token">
          <GammaInput
            aria-label="Bearer token environment variable"
            className={styles.code}
            disabled={busy}
            value={draft.bearerTokenEnv ?? ""}
            autoComplete="off"
            placeholder={`PAPRIKA_PROVIDER_${draft.type.toUpperCase()}_TOKEN`}
            onChange={(event) => onDraft({ ...draft, bearerTokenEnv: event.target.value })}
          />
        </FormField>
        <FormField label="Headers, each with the variable that holds it">
          <GammaTextarea
            aria-label="Header environment variables"
            className={styles.code}
            disabled={busy}
            rows={3}
            spellCheck={false}
            value={headers}
            placeholder="X-Scope-OrgID: PAPRIKA_PROVIDER_TENANT"
            onChange={(event) => onHeaders(event.target.value)}
          />
        </FormField>
        <p className={styles.quiet}>
          Enter variable names, never secret values. Your operator must define PAPRIKA_PROVIDER_* variables on the Insights service.
        </p>
        <div className={styles.acts}>
          <GammaButton variant="primary" disabled={busy} loading={saving} type="submit">Save data source</GammaButton>
          <GammaButton variant="quiet" disabled={busy} onClick={onCancel}>Cancel</GammaButton>
        </div>
      </form>
    </Section>
  )
}
