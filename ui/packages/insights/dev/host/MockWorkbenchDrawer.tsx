import { useState } from "react"
import {
  Copy,
  Check,
  Plus,
  RefreshCw,
  RotateCcw,
  Trash2,
  X,
} from "lucide-react"
import {
  MOCK_SCENARIOS,
  type MockCatalogMode,
  type MockEngineConfig,
  type MockFaultMode,
  type MockQueryOverride,
  type MockScenarioId,
  type MockTraceEntry,
} from "../../src/mock"
import type { Provider } from "../../src/schema"

type DrawerTab = "scenario" | "providers" | "overrides" | "traces"

interface MockWorkbenchDrawerProps {
  open: boolean
  onClose: () => void
  config: MockEngineConfig
  traces: readonly MockTraceEntry[]
  providers: readonly { provider: Provider; enabled: boolean }[]
  onTestProvider: (id: string) => Promise<{ ok: boolean; durationMs: number; message: string }>
  onUpdateConfig: (patch: Partial<MockEngineConfig>, triggerRequery?: boolean) => void
  onTriggerRequery: () => void
  onResetWorkspace: () => void
  onClearTraces: () => void
}

export function MockWorkbenchDrawer({
  open,
  onClose,
  config,
  traces,
  providers,
  onTestProvider,
  onUpdateConfig,
  onTriggerRequery,
  onResetWorkspace,
  onClearTraces,
}: MockWorkbenchDrawerProps) {
  const [tab, setTab] = useState<DrawerTab>("scenario")
  const [expandedTraceId, setExpandedTraceId] = useState<string | null>(null)
  const [copiedConfig, setCopiedConfig] = useState(false)
  const [testResults, setTestResults] = useState<Record<string, { ok: boolean; durationMs: number; message: string }>>({})
  const [testingId, setTestingId] = useState<string | null>(null)

  // Override creation form state
  const [newMatch, setNewMatch] = useState("")
  const [newMode, setNewMode] = useState<MockQueryOverride["mode"]>("scale")
  const [newFactor, setNewFactor] = useState("2.5")
  const [newConstant, setNewConstant] = useState("100")
  const [newError, setNewError] = useState("Simulated upstream provider timeout")
  const [overrideError, setOverrideError] = useState("")

  if (!open) return null

  const activeScenario = MOCK_SCENARIOS.find((s) => s.id === config.scenario)

  const handleAddOverride = (e: React.FormEvent) => {
    e.preventDefault()
    if (!newMatch.trim()) {
      setOverrideError("Enter a query substring or regex pattern to match.")
      return
    }
    setOverrideError("")
    const rule: MockQueryOverride = {
      id: `ovr-${Date.now()}`,
      match: newMatch.trim(),
      enabled: true,
      mode: newMode,
      factor: newMode === "scale" ? Number.parseFloat(newFactor) || 1 : undefined,
      constantValue: newMode === "constant" ? Number.parseFloat(newConstant) || 0 : undefined,
      errorMessage: newMode === "error" ? newError.trim() || "Injected query error" : undefined,
    }
    onUpdateConfig({ overrides: [rule, ...config.overrides] }, true)
    setNewMatch("")
  }

  const handleToggleOverride = (id: string) => {
    const next = config.overrides.map((rule) =>
      rule.id === id ? { ...rule, enabled: !rule.enabled } : rule,
    )
    onUpdateConfig({ overrides: next }, true)
  }

  const handleDeleteOverride = (id: string) => {
    onUpdateConfig(
      { overrides: config.overrides.filter((rule) => rule.id !== id) },
      true,
    )
  }

  const handleCopyConfig = async () => {
    try {
      await navigator.clipboard.writeText(JSON.stringify(config, null, 2))
      setCopiedConfig(true)
      setTimeout(() => setCopiedConfig(false), 1800)
    } catch {
      // Clipboard unavailable in restricted context
    }
  }

  return (
    <aside
      id="mock-workbench-drawer"
      aria-label="Mock Data Engine Workbench"
      className="fixed top-11 right-0 bottom-0 z-50 flex w-full max-w-[430px] flex-col border-l border-[#d4d4d7] bg-white text-[#223139] shadow-[-12px_0_32px_rgba(29,45,61,0.16)]"
    >
      {/* Drawer Header */}
      <div className="flex items-center justify-between border-b border-[#e7e7ea] px-5 py-3.5">
        <div>
          <h2 className="font-[var(--font-cond)] text-base font-semibold tracking-tight text-[#1d2d3d]">
            Mock Data Engine
          </h2>
          <p className="mt-0.5 font-mono text-[11px] text-[#5d5d60] tabular-nums">
            {activeScenario?.label ?? config.scenario} · Seed {config.seed} · {config.latencyMs}ms
          </p>
        </div>
        <div className="flex items-center gap-1.5">
          <button
            type="button"
            onClick={onTriggerRequery}
            aria-label="Re-query mounted dashboard"
            title="Re-query mounted dashboard"
            className="inline-flex h-8 w-8 items-center justify-center rounded border border-[#d4d4d7] text-[#2c455d] hover:bg-[#f5f5f8]"
          >
            <RefreshCw size={14} aria-hidden="true" />
          </button>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close Mock Engine drawer"
            className="inline-flex h-8 w-8 items-center justify-center rounded border border-[#d4d4d7] text-[#5d5d60] hover:bg-[#f5f5f8] hover:text-[#1d2d3d]"
          >
            <X size={15} aria-hidden="true" />
          </button>
        </div>
      </div>

      {/* Segmented Tabs */}
      <div role="tablist" aria-label="Mock workbench sections" className="grid grid-cols-4 border-b border-[#e7e7ea] bg-[#f5f7f7] px-2 pt-2">
        {(
          [
            { id: "scenario", label: "Scenarios" },
            { id: "providers", label: `Providers (${providers.filter((p) => p.enabled).length})` },
            { id: "overrides", label: `Rules (${config.overrides.length})` },
            { id: "traces", label: `Log (${traces.length})` },
          ] as const
        ).map((item) => {
          const active = tab === item.id
          return (
            <button
              key={item.id}
              role="tab"
              type="button"
              aria-selected={active}
              onClick={() => setTab(item.id)}
              className={`whitespace-nowrap border-b-2 px-1.5 py-2 text-xs font-medium transition-colors ${
                active
                  ? "border-[#2c455d] text-[#1d2d3d]"
                  : "border-transparent text-[#5d5d60] hover:text-[#1d2d3d]"
              }`}
            >
              {item.label}
            </button>
          )
        })}
      </div>

      {/* Tab Content */}
      <div className="flex-1 overflow-y-auto px-5 py-4">
        {tab === "scenario" && (
          <div className="space-y-6">
            {/* Telemetry Scenario */}
            <section aria-labelledby="scenario-heading">
              <h3 id="scenario-heading" className="text-xs font-semibold text-[#1d2d3d]">
                Telemetry Scenario
              </h3>
              <p className="mt-0.5 text-xs text-[#5d5d60]">
                Transforms metrics, traces, and availability frames deterministically across all widgets.
              </p>
              <div className="mt-3 divide-y divide-[#e7e7ea] border border-[#d4d4d7]">
                {MOCK_SCENARIOS.map((scenario) => {
                  const selected = config.scenario === scenario.id
                  return (
                    <button
                      key={scenario.id}
                      type="button"
                      aria-pressed={selected}
                      onClick={() =>
                        onUpdateConfig({ scenario: scenario.id as MockScenarioId }, true)
                      }
                      className={`flex w-full flex-col items-start px-3.5 py-2.5 text-left transition-colors ${
                        selected
                          ? "bg-[#eef6ff] text-[#1d2d3d]"
                          : "bg-white text-[#2b2b2d] hover:bg-[#f5f5f8]"
                      }`}
                    >
                      <div className="flex w-full items-center justify-between">
                        <span className="text-[13px] font-semibold">{scenario.label}</span>
                        {selected && (
                          <span className="font-mono text-[11px] font-medium text-[#2c455d]">
                            Active
                          </span>
                        )}
                      </div>
                      <span className="mt-0.5 text-xs text-[#5d5d60]">{scenario.summary}</span>
                    </button>
                  )
                })}
              </div>
            </section>

            {/* Deterministic Seed & Latency */}
            <section aria-labelledby="timing-heading" className="space-y-4 border-t border-[#e7e7ea] pt-5">
              <h3 id="timing-heading" className="text-xs font-semibold text-[#1d2d3d]">
                Determinism & Network Timing
              </h3>

              <div className="flex items-end gap-2">
                <div className="flex-1">
                  <label htmlFor="mock-seed-input" className="block text-xs font-medium text-[#424244]">
                    PRNG Seed
                  </label>
                  <input
                    id="mock-seed-input"
                    type="number"
                    value={config.seed}
                    onChange={(e) => {
                      const next = Number.parseInt(e.target.value, 10)
                      if (Number.isFinite(next)) {
                        onUpdateConfig({ seed: next }, true)
                      }
                    }}
                    className="mt-1 w-full rounded border border-[#d4d4d7] bg-white px-2.5 py-1.5 font-mono text-xs tabular-nums text-[#1d2d3d]"
                  />
                </div>
                <button
                  type="button"
                  onClick={() =>
                    onUpdateConfig({ seed: Math.floor(Math.random() * 9000) + 100 }, true)
                  }
                  className="rounded border border-[#d4d4d7] bg-[#f5f5f8] px-3 py-1.5 text-xs font-medium text-[#2b2b2d] hover:bg-[#e7e7ea]"
                >
                  Randomize
                </button>
                <button
                  type="button"
                  onClick={() => onUpdateConfig({ seed: 42 }, true)}
                  className="rounded border border-[#d4d4d7] bg-white px-3 py-1.5 text-xs font-medium text-[#5d5d60] hover:bg-[#f5f5f8]"
                >
                  Default (42)
                </button>
              </div>

              <div>
                <div className="flex items-center justify-between text-xs">
                  <label htmlFor="mock-latency-slider" className="font-medium text-[#424244]">
                    Base Response Latency
                  </label>
                  <span className="font-mono tabular-nums text-[#2c455d]">{config.latencyMs} ms</span>
                </div>
                <input
                  id="mock-latency-slider"
                  type="range"
                  min={0}
                  max={1500}
                  step={15}
                  value={config.latencyMs}
                  onChange={(e) =>
                    onUpdateConfig({ latencyMs: Number(e.target.value) }, false)
                  }
                  className="mt-1.5 w-full accent-[#2c455d]"
                />
              </div>

              <div>
                <div className="flex items-center justify-between text-xs">
                  <label htmlFor="mock-jitter-slider" className="font-medium text-[#424244]">
                    Latency Jitter
                  </label>
                  <span className="font-mono tabular-nums text-[#2c455d]">±{config.jitterMs} ms</span>
                </div>
                <input
                  id="mock-jitter-slider"
                  type="range"
                  min={0}
                  max={250}
                  step={5}
                  value={config.jitterMs}
                  onChange={(e) =>
                    onUpdateConfig({ jitterMs: Number(e.target.value) }, false)
                  }
                  className="mt-1.5 w-full accent-[#2c455d]"
                />
              </div>
            </section>

            {/* Fault Injection */}
            <section aria-labelledby="fault-heading" className="space-y-3 border-t border-[#e7e7ea] pt-5">
              <h3 id="fault-heading" className="text-xs font-semibold text-[#1d2d3d]">
                Fault Injection & Provider Catalog
              </h3>

              <div>
                <label htmlFor="mock-fault-select" className="block text-xs font-medium text-[#424244]">
                  Query Fault Mode
                </label>
                <select
                  id="mock-fault-select"
                  value={config.faultMode}
                  onChange={(e) =>
                    onUpdateConfig({ faultMode: e.target.value as MockFaultMode }, true)
                  }
                  className="mt-1 w-full rounded border border-[#d4d4d7] bg-white px-2.5 py-1.5 text-xs text-[#1d2d3d]"
                >
                  <option value="none">None — Healthy responses</option>
                  <option value="partial-failure">Partial Failure (502 on 35% of queries)</option>
                  <option value="rate-limit-429">Rate Limited (HTTP 429 + Retry-After)</option>
                  <option value="auth-401">Session Expired (HTTP 401)</option>
                  <option value="timeout">Gateway Timeout (HTTP 504)</option>
                </select>
              </div>

              <div>
                <label htmlFor="mock-catalog-select" className="block text-xs font-medium text-[#424244]">
                  Shared Observe Catalog State
                </label>
                <select
                  id="mock-catalog-select"
                  value={config.catalogMode}
                  onChange={(e) =>
                    onUpdateConfig({ catalogMode: e.target.value as MockCatalogMode }, true)
                  }
                  className="mt-1 w-full rounded border border-[#d4d4d7] bg-white px-2.5 py-1.5 text-xs text-[#1d2d3d]"
                >
                  <option value="healthy">Connected (All shared & local providers)</option>
                  <option value="busy">Busy (429 with Retry-After fallback)</option>
                  <option value="forbidden">Forbidden (403 shared catalog warning)</option>
                  <option value="unavailable">Unavailable (503 local-only fallback)</option>
                </select>
              </div>

              <label className="flex cursor-pointer items-center gap-2 pt-1 text-xs text-[#424244]">
                <input
                  type="checkbox"
                  checked={config.includeDegradedProvider}
                  onChange={(e) =>
                    onUpdateConfig({ includeDegradedProvider: e.target.checked }, true)
                  }
                  className="rounded border-[#d4d4d7] accent-[#2c455d]"
                />
                Include degraded DR provider (returns HTTP 503)
              </label>

              <label className="flex cursor-pointer items-center gap-2 pt-1 text-xs text-[#424244]">
                <input
                  type="checkbox"
                  checked={config.includeUnsupportedProvider}
                  onChange={(e) =>
                    onUpdateConfig({ includeUnsupportedProvider: e.target.checked }, true)
                  }
                  className="rounded border-[#d4d4d7] accent-[#2c455d]"
                />
                Include unsupported shared provider notice
              </label>
            </section>
          </div>
        )}

        {tab === "providers" && (
          <div className="space-y-4">
            <div>
              <h3 className="text-xs font-semibold text-[#1d2d3d]">
                Mock Data Source Catalog ({providers.length})
              </h3>
              <p className="mt-0.5 text-xs text-[#5d5d60]">
                Toggle providers to test missing-source repair, Explore queries, and degraded connectors across all 8 Insights provider types.
              </p>
            </div>

            <ul className="divide-y divide-[#e7e7ea] border border-[#d4d4d7]">
              {providers.map(({ provider, enabled }) => {
                const ping = testResults[provider.id]
                const isDegraded = provider.state && provider.state !== "OK"
                const toggleProvider = () => {
                  const disabled = new Set(config.disabledProviderIds)
                  if (enabled) disabled.add(provider.id)
                  else disabled.delete(provider.id)
                  onUpdateConfig({ disabledProviderIds: [...disabled] }, true)
                }
                const runPing = async () => {
                  setTestingId(provider.id)
                  try {
                    const res = await onTestProvider(provider.id)
                    setTestResults((prev) => ({ ...prev, [provider.id]: res }))
                  } finally {
                    setTestingId(null)
                  }
                }
                return (
                  <li key={provider.id} className="bg-white px-3 py-2.5">
                    <div className="flex items-start justify-between gap-2">
                      <label className="flex min-w-0 flex-1 cursor-pointer items-start gap-2">
                        <input
                          type="checkbox"
                          checked={enabled}
                          onChange={toggleProvider}
                          aria-label={`Enable ${provider.name}`}
                          className="mt-0.5 accent-[#2c455d]"
                        />
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-1.5">
                            <span className="truncate text-xs font-semibold text-[#1d2d3d]">
                              {provider.name}
                            </span>
                            {isDegraded && (
                              <span className="shrink-0 font-mono text-[10px] font-semibold text-[#9c3f39]">
                                {provider.state}
                              </span>
                            )}
                          </div>
                          <div className="mt-0.5 font-mono text-[11px] text-[#5d5d60]">
                            {provider.type} · {provider.capabilities.join(", ")}
                          </div>
                          <div className="mt-0.5 truncate font-mono text-[10px] text-[#7a7a7d]">
                            {provider.id}
                          </div>
                        </div>
                      </label>
                      <button
                        type="button"
                        disabled={!enabled || testingId === provider.id}
                        onClick={() => void runPing()}
                        className="shrink-0 rounded border border-[#d4d4d7] bg-[#f5f5f8] px-2 py-1 text-[11px] font-medium text-[#2c455d] hover:bg-[#e7e7ea] disabled:opacity-45"
                      >
                        {testingId === provider.id ? "Testing…" : "Test"}
                      </button>
                    </div>
                    {ping && (
                      <p
                        className={`mt-1.5 pl-5 font-mono text-[11px] ${
                          ping.ok ? "text-[#3f6b48]" : "text-[#9c3f39]"
                        }`}
                      >
                        {ping.ok ? "OK" : "FAIL"} ({ping.durationMs}ms) · {ping.message}
                      </p>
                    )}
                  </li>
                )
              })}
            </ul>
          </div>
        )}

        {tab === "overrides" && (
          <div className="space-y-5">
            <form onSubmit={handleAddOverride} className="space-y-3 border-b border-[#e7e7ea] pb-5">
              <h3 className="text-xs font-semibold text-[#1d2d3d]">Add Query Override Rule</h3>
              <p className="text-xs text-[#5d5d60]">
                Match any PromQL or TraceQL query substring or regex to scale values, pin a constant, or inject a targeted error.
              </p>

              <div>
                <label htmlFor="override-match" className="block text-xs font-medium text-[#424244]">
                  Query Pattern
                </label>
                <input
                  id="override-match"
                  type="text"
                  placeholder="e.g. histogram_quantile or checkout"
                  value={newMatch}
                  onChange={(e) => {
                    setNewMatch(e.target.value)
                    if (overrideError) setOverrideError("")
                  }}
                  className="mt-1 w-full rounded border border-[#d4d4d7] px-2.5 py-1.5 font-mono text-xs text-[#1d2d3d]"
                />
                {overrideError && (
                  <p role="alert" className="mt-1 text-xs text-[#9c3f39]">
                    {overrideError}
                  </p>
                )}
              </div>

              <div className="grid grid-cols-2 gap-2.5">
                <div>
                  <label htmlFor="override-mode" className="block text-xs font-medium text-[#424244]">
                    Action
                  </label>
                  <select
                    id="override-mode"
                    value={newMode}
                    onChange={(e) => setNewMode(e.target.value as MockQueryOverride["mode"])}
                    className="mt-1 w-full rounded border border-[#d4d4d7] bg-white px-2.5 py-1.5 text-xs text-[#1d2d3d]"
                  >
                    <option value="scale">Multiply Values</option>
                    <option value="constant">Pin Constant</option>
                    <option value="error">Return Query Error</option>
                  </select>
                </div>

                {newMode === "scale" && (
                  <div>
                    <label htmlFor="override-factor" className="block text-xs font-medium text-[#424244]">
                      Multiplier
                    </label>
                    <input
                      id="override-factor"
                      type="number"
                      step="0.1"
                      value={newFactor}
                      onChange={(e) => setNewFactor(e.target.value)}
                      className="mt-1 w-full rounded border border-[#d4d4d7] px-2.5 py-1.5 font-mono text-xs tabular-nums text-[#1d2d3d]"
                    />
                  </div>
                )}

                {newMode === "constant" && (
                  <div>
                    <label htmlFor="override-constant" className="block text-xs font-medium text-[#424244]">
                      Value
                    </label>
                    <input
                      id="override-constant"
                      type="number"
                      step="any"
                      value={newConstant}
                      onChange={(e) => setNewConstant(e.target.value)}
                      className="mt-1 w-full rounded border border-[#d4d4d7] px-2.5 py-1.5 font-mono text-xs tabular-nums text-[#1d2d3d]"
                    />
                  </div>
                )}
              </div>

              {newMode === "error" && (
                <div>
                  <label htmlFor="override-error-msg" className="block text-xs font-medium text-[#424244]">
                    Error Message
                  </label>
                  <input
                    id="override-error-msg"
                    type="text"
                    value={newError}
                    onChange={(e) => setNewError(e.target.value)}
                    className="mt-1 w-full rounded border border-[#d4d4d7] px-2.5 py-1.5 text-xs text-[#1d2d3d]"
                  />
                </div>
              )}

              <button
                type="submit"
                className="inline-flex items-center gap-1.5 rounded bg-[#2c455d] px-3.5 py-1.5 text-xs font-medium text-white hover:bg-[#1d2d3d]"
              >
                <Plus size={13} aria-hidden="true" />
                Add Rule & Re-query
              </button>
            </form>

            {/* Active Rules List */}
            {config.overrides.length === 0 ? (
              <div className="py-6 text-center text-xs text-[#5d5d60]">
                No custom query override rules configured. Add a rule above to intercept specific widget queries.
              </div>
            ) : (
              <ul className="divide-y divide-[#e7e7ea] border border-[#d4d4d7]">
                {config.overrides.map((rule) => (
                  <li key={rule.id} className="flex items-start justify-between gap-2 px-3 py-2.5">
                    <div className="min-w-0 flex-1">
                      <label className="flex cursor-pointer items-center gap-2">
                        <input
                          type="checkbox"
                          checked={rule.enabled}
                          onChange={() => handleToggleOverride(rule.id)}
                          className="accent-[#2c455d]"
                        />
                        <span className="truncate font-mono text-xs font-semibold text-[#1d2d3d]">
                          {rule.match}
                        </span>
                      </label>
                      <p className="mt-0.5 pl-5 text-[11px] text-[#5d5d60]">
                        {rule.mode === "scale" && `Multiply all points by ${rule.factor}x`}
                        {rule.mode === "constant" && `Pin series value to ${rule.constantValue}`}
                        {rule.mode === "error" && `Fail with: ${rule.errorMessage}`}
                      </p>
                    </div>
                    <button
                      type="button"
                      onClick={() => handleDeleteOverride(rule.id)}
                      aria-label={`Delete override rule ${rule.match}`}
                      className="rounded p-1 text-[#5d5d60] hover:bg-[#fbe9e8] hover:text-[#9c3f39]"
                    >
                      <Trash2 size={13} aria-hidden="true" />
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}

        {tab === "traces" && (
          <div className="space-y-3">
            <div className="flex items-center justify-between">
              <p className="text-xs text-[#5d5d60]">
                Intercepted calls to <code className="font-mono text-[#1d2d3d]">InsightsClient</code>
              </p>
              <button
                type="button"
                onClick={onClearTraces}
                disabled={traces.length === 0}
                className="text-xs font-medium text-[#416180] hover:underline disabled:opacity-40"
              >
                Clear log
              </button>
            </div>

            {traces.length === 0 ? (
              <div className="border border-[#e7e7ea] px-4 py-8 text-center text-xs text-[#5d5d60]">
                No intercepted client requests yet. Interact with any dashboard or click Re-query.
              </div>
            ) : (
              <ul className="divide-y divide-[#e7e7ea] border border-[#d4d4d7]">
                {traces.map((entry) => {
                  const expanded = expandedTraceId === entry.id
                  const statusTone =
                    entry.status === "ok"
                      ? "text-[#3f6b48]"
                      : entry.status === "error"
                        ? "text-[#9c3f39]"
                        : "text-[#8a5f22]"
                  return (
                    <li key={entry.id} className="bg-white">
                      <button
                        type="button"
                        aria-expanded={expanded}
                        onClick={() => setExpandedTraceId(expanded ? null : entry.id)}
                        className="w-full px-3 py-2 text-left hover:bg-[#f5f5f8]"
                      >
                        <div className="flex items-center justify-between gap-2 font-mono text-[11px]">
                          <span className="font-semibold text-[#1d2d3d]">
                            {entry.operation}
                            {entry.providerId ? ` · ${entry.providerId}` : ""}
                          </span>
                          <span className="shrink-0 tabular-nums text-[#5d5d60]">
                            <span className={`font-semibold uppercase ${statusTone}`}>
                              {entry.status}
                            </span>{" "}
                            · {entry.durationMs}ms
                          </span>
                        </div>
                        <p className="mt-0.5 truncate text-xs text-[#5d5d60]">
                          {entry.query ?? entry.summary}
                        </p>
                        {entry.query && (
                          <p className="mt-0.5 font-mono text-[11px] text-[#7a7a7d]">
                            {entry.summary}
                          </p>
                        )}
                      </button>

                      {expanded && (
                        <div className="border-t border-[#e7e7ea] bg-[#f5f7f7] px-3 py-2.5 font-mono text-[11px] text-[#223139]">
                          {entry.query && (
                            <div className="mb-2">
                              <div className="text-[10px] font-semibold text-[#5d5d60]">QUERY</div>
                              <pre className="mt-0.5 overflow-x-auto whitespace-pre-wrap break-all">
                                {entry.query}
                              </pre>
                            </div>
                          )}
                          {entry.error && (
                            <div className="mb-2 text-[#9c3f39]">
                              <div className="text-[10px] font-semibold">ERROR</div>
                              <p className="mt-0.5">{entry.error}</p>
                            </div>
                          )}
                          {entry.responsePreview !== undefined && (
                            <div>
                              <div className="text-[10px] font-semibold text-[#5d5d60]">
                                PAYLOAD PREVIEW
                              </div>
                              <pre className="mt-0.5 max-h-40 overflow-auto whitespace-pre-wrap">
                                {JSON.stringify(entry.responsePreview, null, 2)}
                              </pre>
                            </div>
                          )}
                        </div>
                      )}
                    </li>
                  )
                })}
              </ul>
            )}
          </div>
        )}
      </div>

      {/* Drawer Footer Actions */}
      <div className="flex items-center justify-between gap-2 border-t border-[#e7e7ea] bg-[#f5f7f7] px-5 py-3">
        <button
          type="button"
          onClick={handleCopyConfig}
          className="inline-flex items-center gap-1.5 rounded border border-[#d4d4d7] bg-white px-3 py-1.5 text-xs font-medium text-[#2b2b2d] hover:bg-[#e7e7ea]"
        >
          {copiedConfig ? <Check size={13} aria-hidden="true" /> : <Copy size={13} aria-hidden="true" />}
          {copiedConfig ? "Copied JSON" : "Copy Config"}
        </button>

        <button
          type="button"
          onClick={onResetWorkspace}
          className="inline-flex items-center gap-1.5 rounded border border-[#dd9490] bg-[#fbe9e8] px-3 py-1.5 text-xs font-medium text-[#9c3f39] hover:bg-[#f5d5d3]"
        >
          <RotateCcw size={13} aria-hidden="true" />
          Reset Workspace
        </button>
      </div>
    </aside>
  )
}
