import { useEffect, useMemo, useRef, useState } from "react"
import { HostLink as Link } from "./platform/host-bridge"
import { Activity, AlertCircle, CheckCircle2, Compass, Play, Plus, Search, Trash2, X } from "lucide-react"
import { ProviderIcon, ProviderStateMarker, providerTypeLabel } from "./source-identity"
import { ObserveConnectionCard } from "./observe-connection"
import { loadProviderCatalog, type InsightsClient, type ProviderCatalog, type ProviderConfig, type UnsupportedProvider } from "./client"
import type { Provider } from "./schema"
import {
  buildProviderProbeQuery,
  filterProvidersList,
  summarizeProbeResult,
  summarizeProviderTests,
  type ProviderConnectionTestReceipt,
  type ProviderFilterCategory,
  type ProviderQueryProbeReceipt,
} from "./provider-diagnostics"
import { GammaButton } from "./gamma/button"
import { GammaInput, GammaTextarea } from "./gamma/input"
import { GammaSelect } from "./gamma/select"
import "./lazy-style-boundary.css?editor"
import styles from "./editor.module.css"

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
function readHeaders(source: string): Record<string, string> {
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
const errorMessage = (error: unknown) =>
  error instanceof Error ? error.message : "Provider request failed."

const FILTER_OPTIONS: { id: ProviderFilterCategory; label: string }[] = [
  { id: "all", label: "All" },
  { id: "metrics", label: "Metrics" },
  { id: "records", label: "Records" },
  { id: "traces", label: "Traces" },
  { id: "degraded", label: "Issues" },
]

export function ProviderManager({
  client,
  providers,
  unsupportedProviders = [],
  onChange,
  loadCatalog = (signal) => loadProviderCatalog(client, signal),
  example = false,
  onClose,
  onExplore,
}: {
  client: InsightsClient
  providers: Provider[]
  /** Shared providers the gateway lists but Insights cannot query. */
  unsupportedProviders?: UnsupportedProvider[]
  onChange: (catalog: ProviderCatalog) => void
  /** Loads the listing for a refresh. The workspace supplies its own, so a refresh marks its sources pending. */
  loadCatalog?: (signal?: AbortSignal) => Promise<ProviderCatalog>
  example?: boolean
  onClose?: () => void
  onExplore?: (provider: Provider) => void
}) {
  const hasSharedProviders = providers.some((provider) => provider.source === "observability")
  const [configs, setConfigs] = useState<ProviderConfig[]>()
  const [draft, setDraft] = useState<ProviderConfig | null>(null)
  const [headers, setHeaders] = useState("")
  const [busy, setBusy] = useState("")
  const [error, setError] = useState("")
  const [message, setMessage] = useState("")
  const [remove, setRemove] = useState<string | null>(null)
  const [search, setSearch] = useState("")
  const [category, setCategory] = useState<ProviderFilterCategory>("all")
  const [testReceipts, setTestReceipts] = useState<Record<string, ProviderConnectionTestReceipt>>({})
  const [probeReceipts, setProbeReceipts] = useState<Record<string, ProviderQueryProbeReceipt>>({})
  const alive = useRef(true)

  const visibleProviders = useMemo(
    () => filterProvidersList(providers, search, category, testReceipts),
    [providers, search, category, testReceipts],
  )

  const healthSummary = useMemo(
    () => summarizeProviderTests(providers, testReceipts),
    [providers, testReceipts],
  )

  useEffect(() => {
    alive.current = true
    const controller = new AbortController()
    if (!example)
      client
        .providerConfigs(controller.signal)
        .then((items) => {
          if (!controller.signal.aborted) setConfigs(items)
        })
        .catch((cause: unknown) => {
          if (!controller.signal.aborted) setError(errorMessage(cause))
        })
    return () => {
      alive.current = false
      controller.abort()
    }
  }, [client, example])
  function edit(config: ProviderConfig) {
    setDraft({ ...config })
    setHeaders(
      Object.entries(config.headersEnv ?? {})
        .map(([header, env]) => `${header}: ${env}`)
        .join("\n"),
    )
    setError("")
    setMessage("")
    setRemove(null)
  }
  async function refresh() {
    const [next, catalog] = await Promise.all([
      client.providerConfigs(),
      loadCatalog(),
    ])
    if (alive.current) {
      setConfigs(next)
      onChange(catalog)
    }
  }
  async function save() {
    if (!draft || busy) return
    let candidate: ProviderConfig
    try {
      candidate = {
        ...draft,
        name: draft.name.trim(),
        url: draft.url.trim(),
        bearerTokenEnv: draft.bearerTokenEnv?.trim() || undefined,
        headersEnv: readHeaders(headers),
      }
    } catch (cause) {
      setError(errorMessage(cause))
      return
    }
    const invalid = validateProviderConfig(candidate)
    if (invalid) {
      setError(invalid)
      return
    }
    setBusy("save")
    setError("")
    setMessage("")
    try {
      await client.saveProvider(candidate)
      if (alive.current) {
        setDraft(null)
        setMessage(
          "Provider saved. Test its connection before running queries.",
        )
      }
      await refresh()
    } catch (cause) {
      if (alive.current) setError(errorMessage(cause))
    } finally {
      if (alive.current) setBusy("")
    }
  }
  async function test(id: string) {
    setBusy(`test:${id}`)
    setError("")
    setMessage("")
    try {
      const result = await client.testProvider(id)
      const receipt: ProviderConnectionTestReceipt = {
        ok: result.ok,
        durationMs: result.durationMs,
        message: result.message || (result.ok ? "Connected" : "Connection failed."),
        checkedAt: new Date().toISOString(),
      }
      if (alive.current) {
        setTestReceipts((prev) => ({ ...prev, [id]: receipt }))
        if (result.ok)
          setMessage(
            `${providers.find((item) => item.id === id)?.name ?? id}: ${result.message} (${result.durationMs} ms)`,
          )
        else setError(result.message || "Connection failed.")
      }
    } catch (cause) {
      const msg = errorMessage(cause)
      if (alive.current) {
        setTestReceipts((prev) => ({
          ...prev,
          [id]: { ok: false, durationMs: 0, message: msg, checkedAt: new Date().toISOString() },
        }))
        setError(msg)
      }
    } finally {
      if (alive.current) setBusy("")
    }
  }

  async function testAllProviders() {
    const targets = visibleProviders.length > 0 ? visibleProviders : providers
    if (targets.length === 0 || busy) return
    setBusy("test-all")
    setError("")
    setMessage("")
    try {
      const results = await Promise.all(
        targets.map(async (provider): Promise<[string, ProviderConnectionTestReceipt]> => {
          try {
            const res = await client.testProvider(provider.id)
            return [
              provider.id,
              {
                ok: res.ok,
                durationMs: res.durationMs,
                message: res.message || (res.ok ? "Connected" : "Connection failed."),
                checkedAt: new Date().toISOString(),
              },
            ]
          } catch (cause) {
            return [
              provider.id,
              {
                ok: false,
                durationMs: 0,
                message: errorMessage(cause),
                checkedAt: new Date().toISOString(),
              },
            ]
          }
        }),
      )
      if (alive.current) {
        const nextMap = Object.fromEntries(results)
        setTestReceipts((prev) => ({ ...prev, ...nextMap }))
      }
    } finally {
      if (alive.current) setBusy("")
    }
  }

  async function runProbeQuery(provider: Provider) {
    if (busy) return
    setBusy(`probe:${provider.id}`)
    setError("")
    const spec = buildProviderProbeQuery(provider)
    const endSec = Math.floor(Date.now() / 1000)
    const startSec = endSec - 1800
    const started = typeof performance !== "undefined" ? performance.now() : 0
    try {
      const controller = new AbortController()
      const res = await client.query(
        {
          providerId: provider.id,
          kind: spec.kind,
          query: spec.query,
          start: startSec,
          end: endSec,
          step: 60,
        },
        controller.signal,
      )
      const durationMs = typeof performance !== "undefined" ? performance.now() - started : 25
      const receipt = summarizeProbeResult(res, spec, durationMs)
      if (alive.current) {
        setProbeReceipts((prev) => ({ ...prev, [provider.id]: receipt }))
      }
    } catch (cause) {
      const durationMs = typeof performance !== "undefined" ? performance.now() - started : 25
      if (alive.current) {
        setProbeReceipts((prev) => ({
          ...prev,
          [provider.id]: {
            ok: false,
            durationMs: Math.max(1, Math.round(durationMs)),
            kind: spec.kind,
            query: spec.query,
            summary: "Probe query failed",
            previewLines: [],
            checkedAt: new Date().toISOString(),
            error: errorMessage(cause),
          },
        }))
      }
    } finally {
      if (alive.current) setBusy("")
    }
  }

  async function deleteProvider(config: ProviderConfig) {
    setBusy(`delete:${config.id}`)
    setError("")
    setMessage("")
    try {
      await client.removeProvider(config.id, config.etag)
      if (alive.current) {
        setRemove(null)
        setMessage(
          "Provider removed. Existing widgets and tooltip queries retain their provider ID until you choose another source.",
        )
      }
      await refresh()
    } catch (cause) {
      if (alive.current) setError(errorMessage(cause))
    } finally {
      if (alive.current) setBusy("")
    }
  }
  return (
    <section className={styles.editor} aria-label="Data sources">
      <div className={styles.heading}>
        <div>
          <h2>Data sources</h2>
        </div>
        {onClose && (
          <GammaButton
            variant="quiet" size="sm"
            iconOnly
            onClick={onClose}
            aria-label="Close data sources"
          >
            <X size={18} />
          </GammaButton>
        )}
      </div>
      <p className={styles.hint}>
        Explore shared Observe providers, verify live connectivity and probe queries, or connect a standalone backend.
      </p>
      {!example && <ObserveConnectionCard client={client} onProvidersChange={onChange} loadCatalog={loadCatalog} />}
      {example && (
        <p className={styles.notice}>
          Example data is local. Switch to connected mode to manage real
          providers.
        </p>
      )}
      {providers.length > 1 && (
        <div className={styles.providerToolbar} aria-label="Filter and test data sources">
          <div className={styles.providerSearchRow}>
            <div className={styles.providerSearchWrap}>
              <Search size={13} aria-hidden="true" className={styles.providerSearchIcon} />
              <input
                type="search"
                className={styles.providerSearchInput}
                aria-label="Filter data sources"
                placeholder="Filter by name, type, or ID…"
                value={search}
                onChange={(event) => setSearch(event.target.value)}
              />
            </div>
            {!example && (
              <GammaButton
                size="sm"
                variant="secondary"
                loading={busy === "test-all"}
                disabled={!!busy}
                onClick={() => void testAllProviders()}
              >
                <Activity size={13} aria-hidden="true" />
                {busy === "test-all" ? "Testing all…" : "Test all"}
              </GammaButton>
            )}
          </div>
          <div className={styles.providerFilterRow} role="group" aria-label="Filter data sources by capability">
            {FILTER_OPTIONS.map((opt) => (
              <button
                key={opt.id}
                type="button"
                className={styles.providerFilterTab}
                data-active={category === opt.id}
                aria-pressed={category === opt.id}
                onClick={() => setCategory(opt.id)}
              >
                {opt.label}
              </button>
            ))}
          </div>
          {healthSummary.checked > 0 && (
            <div className={styles.providerHealthLedger}>
              <span>
                {healthSummary.checked}/{healthSummary.total} checked
              </span>
              <span aria-hidden="true">·</span>
              <span className={styles.ledgerHealthy}>{healthSummary.healthy} connected</span>
              {healthSummary.failed > 0 && (
                <>
                  <span aria-hidden="true">·</span>
                  <span className={styles.ledgerFailed}>{healthSummary.failed} failed</span>
                </>
              )}
              {healthSummary.avgLatencyMs !== null && (
                <>
                  <span aria-hidden="true">·</span>
                  <span>avg {healthSummary.avgLatencyMs} ms</span>
                </>
              )}
            </div>
          )}
        </div>
      )}
      {error && (
        <p className={styles.error} role="alert">
          {error}
        </p>
      )}
      {message && (
        <p className={styles.success} role="status">
          <CheckCircle2 size={15} />
          {message}
        </p>
      )}
      {!example && !configs && !error && (
        <p className={styles.hint} role="status">
          Loading provider configuration…
        </p>
      )}
      <div className={styles.providerList}>
        {visibleProviders.map((provider) => {
          const shared = provider.source === "observability"
          const config = shared ? undefined : configs?.find((item) => item.id === provider.id)
          const connReceipt = testReceipts[provider.id]
          const probeReceipt = probeReceipts[provider.id]
          return (
            <article className={styles.provider} key={provider.id}>
              <div className={styles.providerTitle}>
                <ProviderIcon type={provider.type} />
                <div>
                  <strong>{provider.name}</strong>
                  <small>
                    {providerTypeLabel(provider.type)} · {provider.capabilities.join(", ")}{" "}
                    · {provider.transport === "mcp" ? "Paprika Observe MCP" : shared ? "Shared with Observability MCP" : config?.managed ? "Managed" : "Provisioned"}
                  </small>
                  {shared && provider.state && <ProviderStateMarker state={provider.state} />}
                </div>
              </div>
              <code>{shared ? provider.providerRef ?? provider.name : provider.id}</code>
              {config && <p className={styles.providerURL}>{config.url}</p>}
              {!example && (
                <div className={styles.row}>
                  {onExplore && <GammaButton
                    variant="primary"
                    disabled={!!busy}
                    aria-label={`Explore ${provider.name}`}
                    onClick={() => onExplore(provider)}
                  ><Compass size={14} aria-hidden="true" />Explore provider</GammaButton>}
                  <GammaButton
                    variant="secondary"
                    loading={busy === `test:${provider.id}`}
                    disabled={!!busy}
                    onClick={() => test(provider.id)}
                  >
                    {busy === `test:${provider.id}`
                      ? "Testing…"
                      : "Test connection"}
                  </GammaButton>
                  <GammaButton
                    variant="secondary"
                    loading={busy === `probe:${provider.id}`}
                    disabled={!!busy}
                    aria-label={`Run smoke query on ${provider.name}`}
                    onClick={() => void runProbeQuery(provider)}
                  >
                    <Play size={13} aria-hidden="true" />
                    {busy === `probe:${provider.id}` ? "Probing…" : "Test query"}
                  </GammaButton>
                  {config?.managed && (
                    <>
                      <GammaButton
                        variant="secondary"
                        disabled={!!busy}
                        onClick={() => edit(config)}
                      >
                        Edit
                      </GammaButton>
                      <GammaButton
                        variant="quiet" size="sm"
                        iconOnly
                        disabled={!!busy}
                        aria-label={`Remove ${provider.name}`}
                        onClick={() => setRemove(provider.id)}
                      >
                        <Trash2 size={14} />
                      </GammaButton>
                    </>
                  )}
                </div>
              )}
              {connReceipt && (
                <div
                  className={styles.providerDiagnostic}
                  data-status={connReceipt.ok ? "ok" : "error"}
                >
                  <div className={styles.providerDiagHead}>
                    <span className={styles.providerDiagStatus}>
                      {connReceipt.ok ? (
                        <CheckCircle2 size={13} aria-hidden="true" />
                      ) : (
                        <AlertCircle size={13} aria-hidden="true" />
                      )}
                      {connReceipt.ok ? "Connected" : "Connection failed"}
                    </span>
                    <span className={styles.providerDiagMeta}>
                      {connReceipt.durationMs} ms
                    </span>
                  </div>
                  <p className={styles.providerDiagMsg}>{connReceipt.message}</p>
                </div>
              )}
              {probeReceipt && (
                <div
                  className={styles.providerDiagnostic}
                  data-status={probeReceipt.ok ? "ok" : "error"}
                >
                  <div className={styles.providerDiagHead}>
                    <span className={styles.providerDiagStatus}>
                      {probeReceipt.ok ? (
                        <CheckCircle2 size={13} aria-hidden="true" />
                      ) : (
                        <AlertCircle size={13} aria-hidden="true" />
                      )}
                      {probeReceipt.summary}
                    </span>
                    <span className={styles.providerDiagMeta}>
                      {probeReceipt.kind} · {probeReceipt.durationMs} ms
                    </span>
                  </div>
                  <code className={styles.providerProbeQuery}>{probeReceipt.query}</code>
                  {probeReceipt.error && (
                    <p className={styles.providerDiagMsg}>{probeReceipt.error}</p>
                  )}
                  {probeReceipt.previewLines.length > 0 && (
                    <ul className={styles.providerProbePreview}>
                      {probeReceipt.previewLines.map((line, idx) => (
                        <li key={idx}>{line}</li>
                      ))}
                    </ul>
                  )}
                </div>
              )}
              {shared && (
                <p className={styles.hint}>
                  Uses your Observability access and credentials. <Link className={styles.providerManageLink} href="/dashboard/observability/">Manage in Observability</Link>
                </p>
              )}
              {config && !config.managed && (
                <p className={styles.hint}>
                  Provisioned by your operator. Update the service configuration
                  to change this source.
                </p>
              )}
              {remove === provider.id && config?.managed && (
                <div className={styles.notice}>
                  Widgets and tooltip queries using this source will need a new provider.
                  <div className={styles.row}>
                    <GammaButton
                      variant="danger"
                      disabled={!!busy}
                      onClick={() => deleteProvider(config)}
                    >
                      Remove provider
                    </GammaButton>
                    <GammaButton
                      variant="secondary"
                      disabled={!!busy}
                      onClick={() => setRemove(null)}
                    >
                      Cancel removal
                    </GammaButton>
                  </div>
                </div>
              )}
            </article>
          )
        })}
        {!providers.length && (
          <p className={styles.notice}>No data sources connected yet.</p>
        )}
        {providers.length > 0 && visibleProviders.length === 0 && (
          <p className={styles.notice}>No data sources match your current filter.</p>
        )}
      </div>
      {unsupportedProviders.length > 0 && (
        <section aria-label="Not queryable from Insights">
          <h3 className={styles.hint}>Not queryable from Insights</h3>
          <div className={styles.providerList}>
            {unsupportedProviders.map((item) => (
              <article className={styles.provider} key={item.name}>
                <div className={styles.providerTitle}>
                  <ProviderIcon type={item.type} />
                  <div>
                    <strong>{item.name}</strong>
                    <small>{item.typeLabel ?? providerTypeLabel(item.type)}</small>
                  </div>
                </div>
                <p className={styles.providerURL}>{item.message}</p>
              </article>
            ))}
          </div>
        </section>
      )}
      {!example && configs && !draft && (
        <GammaButton
          variant="primary"
          disabled={!!busy}
          onClick={() =>
            edit({ id: "", name: "", type: "prometheus", url: "" })
          }
        >
          <Plus size={14} /> {hasSharedProviders ? "Add standalone data source" : "Add data source"}
        </GammaButton>
      )}
      {draft && (
        <form
          noValidate
          className={styles.providerForm}
          onSubmit={(event) => {
            event.preventDefault()
            void save()
          }}
        >
          <h3>{draft.etag ? "Edit data source" : "New data source"}</h3>
          <label className={styles.field}>
            Provider ID
            <GammaInput
              value={draft.id}
              disabled={!!draft.etag || !!busy}
              maxLength={80}
              placeholder="production-metrics"
              onChange={(event) =>
                setDraft({ ...draft, id: event.target.value })
              }
            />
          </label>
          <label className={styles.field}>
            Name
            <GammaInput
              disabled={!!busy}
              value={draft.name}
              maxLength={120}
              placeholder="Production Prometheus"
              onChange={(event) =>
                setDraft({ ...draft, name: event.target.value })
              }
            />
          </label>
          <label className={styles.field}>
            Provider type
            <GammaSelect
              aria-label="Provider type"
              disabled={!!busy}
              value={draft.type}
              onValueChange={(value) =>
                setDraft({
                  ...draft,
                  type: value as ProviderConfig["type"],
                })
              }
              options={[
                {
                  value: "prometheus",
                  label: "Prometheus",
                  icon: <ProviderIcon type="prometheus" />,
                  description: "PromQL time-series metrics",
                },
                {
                  value: "postgresql",
                  label: "PostgreSQL",
                  icon: <ProviderIcon type="postgresql" />,
                  description: "SQL analytics, locks & product tables",
                },
                {
                  value: "mysql",
                  label: "MySQL",
                  icon: <ProviderIcon type="mysql" />,
                  description: "Relational SQL, InnoDB & order analytics",
                },
                {
                  value: "elasticsearch",
                  label: "Elasticsearch",
                  icon: <ProviderIcon type="elasticsearch" />,
                  description: "Full-text search, aggregations & log indices",
                },
                {
                  value: "mongodb",
                  label: "MongoDB",
                  icon: <ProviderIcon type="mongodb" />,
                  description: "Document collections & aggregation pipelines",
                },
                {
                  value: "clickhouse",
                  label: "ClickHouse",
                  icon: <ProviderIcon type="clickhouse" />,
                  description: "High-cardinality OLAP & event analytics",
                },
                {
                  value: "loki",
                  label: "Loki",
                  icon: <ProviderIcon type="loki" />,
                  description: "LogQL streams & structured logs",
                },
                {
                  value: "tempo",
                  label: "Tempo",
                  icon: <ProviderIcon type="tempo" />,
                  description: "Distributed traces & spans",
                },
                {
                  value: "jaeger",
                  label: "Jaeger",
                  icon: <ProviderIcon type="jaeger" />,
                  description: "OpenTelemetry distributed tracing",
                },
                {
                  value: "pyroscope",
                  label: "Pyroscope",
                  icon: <ProviderIcon type="pyroscope" />,
                  description: "Continuous CPU & heap profiling",
                },
                {
                  value: "opencost",
                  label: "OpenCost",
                  icon: <ProviderIcon type="opencost" />,
                  description: "Kubernetes & cloud FinOps cost allocation",
                },
                {
                  value: "redis",
                  label: "Redis",
                  icon: <ProviderIcon type="redis" />,
                  description: "In-memory cache telemetry & keyspace stats",
                },
                {
                  value: "kafka",
                  label: "Kafka",
                  icon: <ProviderIcon type="kafka" />,
                  description: "Broker throughput, partitions & consumer lag",
                },
                {
                  value: "influxdb",
                  label: "InfluxDB",
                  icon: <ProviderIcon type="influxdb" />,
                  description: "High-ingest time-series & IoT telemetry",
                },
                {
                  value: "datadog",
                  label: "Datadog",
                  icon: <ProviderIcon type="datadog" />,
                  description: "External APM, infrastructure metrics & monitors",
                },
                {
                  value: "bigquery",
                  label: "BigQuery",
                  icon: <ProviderIcon type="bigquery" />,
                  description: "Cloud data warehouse SQL",
                },
                {
                  value: "snowflake",
                  label: "Snowflake",
                  icon: <ProviderIcon type="snowflake" />,
                  description: "Enterprise analytical warehouse",
                },
                {
                  value: "cloudwatch",
                  label: "CloudWatch",
                  icon: <ProviderIcon type="cloudwatch" />,
                  description: "AWS infrastructure metrics & logs",
                },
                {
                  value: "uptime",
                  label: "Uptime Probes",
                  icon: <ProviderIcon type="uptime" />,
                  description: "Multi-region synthetic journeys & SLO checks",
                },
              ]}
            />
          </label>
          <label className={styles.field}>
            Endpoint URL
            <GammaInput
              disabled={!!busy}
              type="url"
              value={draft.url}
              placeholder={
                draft.type === "tempo"
                  ? "http://tempo.monitoring.svc:3200"
                  : draft.type === "jaeger"
                    ? "http://jaeger-query.monitoring.svc:16686"
                    : draft.type === "loki"
                      ? "http://loki.monitoring.svc:3100"
                      : draft.type === "postgresql"
                        ? "https://postgres-gateway.data.svc:8080"
                        : draft.type === "mysql"
                          ? "https://mysql-gateway.data.svc:8080"
                          : draft.type === "mongodb"
                            ? "https://mongo-gateway.data.svc:8080"
                            : draft.type === "clickhouse"
                              ? "https://clickhouse.analytics.svc:8443"
                              : draft.type === "pyroscope"
                                ? "http://pyroscope.monitoring.svc:4040"
                                : draft.type === "opencost"
                                  ? "http://opencost.monitoring.svc:9003"
                                  : draft.type === "redis"
                                    ? "https://redis-exporter.cache.svc:9121"
                                    : draft.type === "kafka"
                                      ? "https://kafka-gateway.streaming.svc:8080"
                                      : draft.type === "influxdb"
                                        ? "https://influxdb.monitoring.svc:8086"
                                        : draft.type === "datadog"
                                          ? "https://api.datadoghq.com"
                                          : draft.type === "uptime"
                                            ? "https://probes.observability.svc:8080"
                                            : draft.type === "bigquery"
                                              ? "https://bigquery.googleapis.com/bigquery/v2"
                                              : draft.type === "snowflake"
                                                ? "https://account.snowflakecomputing.com"
                                                : draft.type === "elasticsearch"
                                                  ? "https://elasticsearch.logging.svc:9200"
                                                  : draft.type === "cloudwatch"
                                                    ? "https://monitoring.us-east-1.amazonaws.com"
                                                    : "http://prometheus.monitoring.svc:9090"
              }
              onChange={(event) =>
                setDraft({ ...draft, url: event.target.value })
              }
            />
          </label>
          <label className={styles.field}>
            Bearer token environment variable
            <GammaInput
              disabled={!!busy}
              value={draft.bearerTokenEnv ?? ""}
              autoComplete="off"
              placeholder={`PAPRIKA_PROVIDER_${draft.type.toUpperCase()}_TOKEN`}
              onChange={(event) =>
                setDraft({ ...draft, bearerTokenEnv: event.target.value })
              }
            />
          </label>
          <label className={styles.field}>
            Header environment variables
            <GammaTextarea
              aria-label="Header environment variables"
              disabled={!!busy}
              rows={3}
              spellCheck={false}
              value={headers}
              placeholder="X-Scope-OrgID: PAPRIKA_PROVIDER_TENANT"
              onChange={(event) => setHeaders(event.target.value)}
            />
          </label>
          <p className={styles.hint}>
            Enter variable names, never secret values. Your operator must define
            PAPRIKA_PROVIDER_* variables on the Insights service.
          </p>
          <div className={styles.row}>
            <GammaButton
              variant="primary"
              disabled={!!busy}
              loading={busy === "save"}
              type="submit"
            >
              {busy === "save" ? "Saving…" : "Save data source"}
            </GammaButton>
            <GammaButton
              variant="secondary"
              disabled={!!busy}
              type="button"
              onClick={() => setDraft(null)}
            >
              Cancel
            </GammaButton>
          </div>
        </form>
      )}
    </section>
  )
}
