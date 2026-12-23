import { useEffect, useMemo, useRef, useState } from "react"
import { X } from "lucide-react"
import { loadProviderCatalog, type InsightsClient, type ProviderCatalog, type ProviderConfig, type UnsupportedProvider } from "./client"
import { GammaButton } from "./gamma/button"
import { ObserveConnectionCard } from "./observe-connection"
import { SearchField } from "./page/controls"
import { CountedTabs, LineState } from "./page/page"
import { ProviderDetails, UnaskableDetails } from "./provider-details"
import {
  buildProviderProbeQuery,
  describeSources,
  filterProvidersList,
  summarizeProbeResult,
  summarizeProviderTests,
  type ProviderConnectionTestReceipt,
  type ProviderFilterCategory,
  type ProviderQueryProbeReceipt,
} from "./provider-diagnostics"
import { ProviderForm, readHeaders, validateProviderConfig } from "./provider-form"
import { ProviderLines, type SourceLine } from "./provider-lines"
import type { Provider } from "./schema"
import { providerTypeLabel } from "./source-identity"
import "./lazy-style-boundary.css?provider-manager"
import styles from "./provider-manager.module.css"

export { validateProviderConfig }

const errorMessage = (error: unknown) =>
  error instanceof Error ? error.message : "Provider request failed."

const FILTER_OPTIONS: { value: ProviderFilterCategory; label: string }[] = [
  { value: "all", label: "All" },
  { value: "metrics", label: "Metrics" },
  { value: "records", label: "Records" },
  { value: "traces", label: "Traces" },
  { value: "degraded", label: "Issues" },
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
  /** The chosen line's key; the first one that can be asked until someone picks. */
  const [picked, setPicked] = useState<string | null>(null)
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
        setPicked(candidate.id)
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
  const needle = search.trim().toLowerCase()
  const unaskable =
    category === "all"
      ? unsupportedProviders.filter((item) => `${item.name} ${item.type} ${item.typeLabel ?? ""}`.toLowerCase().includes(needle))
      : []
  const lines: SourceLine[] = [
    ...visibleProviders.map((provider): SourceLine => {
      const receipt = testReceipts[provider.id]
      const trouble = receipt ? !receipt.ok : Boolean(provider.state && provider.state !== "OK")
      return {
        key: provider.id,
        name: provider.name,
        carries: provider.capabilities.join(", "),
        type: provider.type,
        word: trouble ? (receipt ? "Did not answer" : "Had trouble") : providerTypeLabel(provider.type),
        trouble,
        askable: true,
      }
    }),
    ...unaskable.map((item): SourceLine => ({
      key: `cannot:${item.name}`,
      name: item.name,
      carries: item.typeLabel ?? providerTypeLabel(item.type),
      type: item.type,
      word: "Cannot be asked",
      trouble: false,
      askable: false,
    })),
  ]
  const chosen = lines.find((line) => line.key === picked) ?? lines[0]
  const provider = chosen?.askable ? visibleProviders.find((item) => item.id === chosen.key) : undefined
  const cannot = chosen && !chosen.askable ? unaskable.find((item) => `cannot:${item.name}` === chosen.key) : undefined
  const types = new Set([...providers, ...unsupportedProviders].map((item) => item.type))
  const total = providers.length + unsupportedProviders.length
  const canAdd = !example && !!configs && !draft
  const add = () => edit({ id: "", name: "", type: "prometheus", url: "" })
  const addLabel = hasSharedProviders ? "Add standalone data source" : "Add data source"

  return (
    <section className={styles.sources} aria-label="Data sources">
      <div className={styles.inner}>
        <header className={styles.head}>
          <div>
            <h2>Sources</h2>
            <p>{describeSources(providers, unsupportedProviders.length, types.size, healthSummary)}</p>
          </div>
          <div className={styles.headActs}>
            {!example && providers.length > 1 ? (
              <GammaButton loading={busy === "test-all"} disabled={!!busy} onClick={() => void testAllProviders()}>Test all</GammaButton>
            ) : null}
            {canAdd && total ? <GammaButton variant="primary" disabled={!!busy} onClick={add}>{addLabel}</GammaButton> : null}
          </div>
          {onClose ? (
            <GammaButton variant="quiet" size="sm" iconOnly className={styles.close} onClick={onClose} aria-label="Close data sources">
              <X size={18} aria-hidden="true" />
            </GammaButton>
          ) : null}
        </header>
        {total > 1 ? (
          <div className={styles.filters}>
            <CountedTabs
              label="Filter data sources by capability"
              value={category}
              options={FILTER_OPTIONS.map((option) => ({
                ...option,
                count: option.value === "all" ? total : filterProvidersList(providers, "", option.value, testReceipts).length,
              })).filter((option) => option.count || option.value === category)}
              onChange={setCategory}
            />
            <SearchField label="Filter data sources" className={styles.search} placeholder="Name, kind or ID" value={search} onChange={(event) => setSearch(event.target.value)} />
          </div>
        ) : null}
        {error ? <p className={styles.error} role="alert">{error}</p> : null}
        {message ? <p className={styles.message} role="status">{message}</p> : null}
        {!example && !configs && !error ? <p className={styles.message} role="status">Loading provider configuration…</p> : null}

        {draft ? (
          <ProviderForm
            draft={draft}
            headers={headers}
            busy={!!busy}
            saving={busy === "save"}
            onDraft={setDraft}
            onHeaders={setHeaders}
            onSave={() => void save()}
            onCancel={() => setDraft(null)}
          />
        ) : null}

        {lines.length ? (
          <ProviderLines lines={lines} chosenKey={chosen?.key} onChoose={setPicked}>
            {provider ? (
              <ProviderDetails
                key={provider.id}
                provider={provider}
                config={provider.source === "observability" ? undefined : configs?.find((item) => item.id === provider.id)}
                example={example}
                busy={busy}
                connection={testReceipts[provider.id]}
                probe={probeReceipts[provider.id]}
                removing={remove === provider.id}
                onExplore={onExplore}
                onTest={() => void test(provider.id)}
                onProbe={() => void runProbeQuery(provider)}
                onEdit={edit}
                onRemove={(ask) => setRemove(ask ? provider.id : null)}
                onConfirmRemove={(config) => void deleteProvider(config)}
              />
            ) : cannot ? (
              <UnaskableDetails item={cannot} />
            ) : null}
          </ProviderLines>
        ) : (
          <LineState
            kind={total ? "empty" : "unknown"}
            title={total ? "No data source fits" : "Nothing feeds Insights yet"}
            className={styles.empty}
            actions={
              total ? (
                <GammaButton onClick={() => { setSearch(""); setCategory("all") }}>Show every source</GammaButton>
              ) : canAdd ? (
                <GammaButton variant="primary" disabled={!!busy} onClick={add}>{addLabel}</GammaButton>
              ) : undefined
            }
          >
            {total ? "Try another name, kind or ID." : "No data sources connected yet. Connect one, and its metrics, records or traces can be asked here."}
          </LineState>
        )}
        {example ? (
          <p className={styles.quiet}>Example data is local. Switch to connected mode to manage real providers.</p>
        ) : (
          <ObserveConnectionCard client={client} onProvidersChange={onChange} loadCatalog={loadCatalog} />
        )}
      </div>
    </section>
  )
}
