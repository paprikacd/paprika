"use client"

import { useQuery } from "@tanstack/react-query"
import { useMemo, useState } from "react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { Seg } from "@/components/ui/seg"
import { StatusGlyph, StatusPill } from "@/components/ui/status-chip"
import type {
  GetApplicationSyncWindowsResponse,
  SyncWindowForecastInterval,
  SyncWindowRuleExplanation,
  SyncWindowSpan,
} from "@/gen/paprika/v1/api_pb"
import { applicationClient } from "@/lib/use-application-data"
import { cn } from "@/lib/utils"

type ViewMode = "agenda" | "timeline"
type HorizonKey = "6h" | "24h" | "72h" | "7d"

const HORIZON_OPTIONS: ReadonlyArray<{ value: HorizonKey; label: string; seconds: bigint }> = [
  { value: "6h", label: "6h", seconds: BigInt(6 * 3600) },
  { value: "24h", label: "24h", seconds: BigInt(24 * 3600) },
  { value: "72h", label: "72h", seconds: BigInt(72 * 3600) },
  { value: "7d", label: "7d", seconds: BigInt(7 * 24 * 3600) },
]

const VIEW_OPTIONS = [
  { value: "agenda" as const, label: "Agenda", ariaLabel: "Show interval agenda list" },
  { value: "timeline" as const, label: "Timeline", ariaLabel: "Show interval timeline" },
]

function safeTimeZone(tz: string | undefined): string {
  if (!tz) return "UTC"
  try {
    new Intl.DateTimeFormat("en-AU", { timeZone: tz }).format(new Date(0))
    return tz
  } catch {
    return "UTC"
  }
}

function formatTime(unixMs: bigint | number, timeZone: string): string {
  const ms = Number(unixMs)
  if (!Number.isFinite(ms) || ms === 0) return "—"
  const tz = safeTimeZone(timeZone)
  return new Intl.DateTimeFormat("en-GB", {
    timeZone: tz,
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  }).format(new Date(ms))
}

function formatDateTime(unixMs: bigint | number, timeZone: string): string {
  const ms = Number(unixMs)
  if (!Number.isFinite(ms) || ms === 0) return "—"
  const tz = safeTimeZone(timeZone)
  return new Intl.DateTimeFormat("en-GB", {
    timeZone: tz,
    day: "2-digit",
    month: "short",
    year: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    timeZoneName: "short",
    hour12: false,
  }).format(new Date(ms))
}

function formatZoneAbbrev(unixMs: bigint | number, timeZone: string): string {
  const ms = Number(unixMs)
  if (!Number.isFinite(ms) || ms === 0) return timeZone
  const tz = safeTimeZone(timeZone)
  const parts = new Intl.DateTimeFormat("en-GB", {
    timeZone: tz,
    timeZoneName: "short",
  }).formatToParts(new Date(ms))
  return parts.find((p) => p.type === "timeZoneName")?.value ?? tz
}

function formatDayKey(unixMs: bigint | number, timeZone: string): string {
  const ms = Number(unixMs)
  const tz = safeTimeZone(timeZone)
  return new Intl.DateTimeFormat("en-CA", {
    timeZone: tz,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).format(new Date(ms))
}

function formatShortDate(unixMs: bigint | number, timeZone: string): string {
  const ms = Number(unixMs)
  const tz = safeTimeZone(timeZone)
  return new Intl.DateTimeFormat("en-GB", {
    timeZone: tz,
    day: "2-digit",
    month: "short",
  }).format(new Date(ms))
}

export function formatIntervalRange(
  startMs: bigint | number,
  endMs: bigint | number,
  timeZone: string,
  includeDate = false
): string {
  const sameDay = formatDayKey(startMs, timeZone) === formatDayKey(endMs, timeZone)
  const startTime = formatTime(startMs, timeZone)
  const endTime = formatTime(endMs, timeZone)
  const abbrev = formatZoneAbbrev(endMs, timeZone)
  if (sameDay) {
    const prefix = includeDate ? `${formatShortDate(startMs, timeZone)} · ` : ""
    return `${prefix}${startTime}–${endTime} ${abbrev}`
  }
  return `${formatShortDate(startMs, timeZone)} ${startTime} – ${formatShortDate(endMs, timeZone)} ${endTime} ${abbrev}`
}

function describeIntervalType(
  interval: SyncWindowForecastInterval,
  rules: readonly SyncWindowRuleExplanation[]
): string {
  if (interval.blockingRuleIndexes.length > 0) {
    const labels = interval.blockingRuleIndexes.map((idx) => {
      const rule = rules.find((r) => r.index === idx)
      return rule ? `Block #${rule.index + 1}` : `Block #${idx + 1}`
    })
    return labels.join(" + ")
  }
  if (interval.allowingRuleIndexes.length > 0) {
    return interval.allowingRuleIndexes.length === 1
      ? `Allow #${interval.allowingRuleIndexes[0] + 1}`
      : `Allow (${interval.allowingRuleIndexes.map((i) => `#${i + 1}`).join(", ")})`
  }
  switch (interval.code) {
    case "BLOCKED_OUTSIDE_ALLOW":
      return "Outside allow"
    case "ALLOWED_NO_WINDOWS":
      return "No windows"
    case "ALLOWED_NO_STAGE_MATCH":
      return "No stage rules"
    case "ALLOWED_NO_ACTIVE_BLOCK":
      return "No active block"
    default:
      return interval.allowed ? "Allowed" : "Blocked"
  }
}

function defaultSelectedIndex(data: GetApplicationSyncWindowsResponse): number {
  if (data.intervals.length === 0) return -1
  const currentIdx = data.intervals.findIndex((iv) => iv.containsEvaluatedAt)
  return currentIdx >= 0 ? currentIdx : 0
}

export interface ApplicationSyncWindowsProps {
  namespace: string
  name: string
  /** Optional preloaded response for fixtures and tests. */
  initialData?: GetApplicationSyncWindowsResponse
  /** Optional handler to invoke the existing separately authorized manual Sync action. */
  onManualSync?: () => void
  manualSyncBusy?: boolean
}

export function ApplicationSyncWindows({
  namespace,
  name,
  initialData,
  onManualSync,
  manualSyncBusy,
}: ApplicationSyncWindowsProps) {
  const [stageOverride, setStageOverride] = useState<string>("")
  const [horizon, setHorizon] = useState<HorizonKey>("24h")
  const [viewMode, setViewMode] = useState<ViewMode>("agenda")
  const [selectedKey, setSelectedKey] = useState<string | null>(null)
  const [showTransitions, setShowTransitions] = useState(false)

  const horizonSeconds =
    HORIZON_OPTIONS.find((opt) => opt.value === horizon)?.seconds ?? BigInt(24 * 3600)

  const query = useQuery({
    queryKey: ["application-detail", namespace, name, "sync-windows", stageOverride, horizon],
    enabled: Boolean(namespace && name) && !initialData,
    staleTime: 30_000,
    queryFn: ({ signal }) =>
      applicationClient.getApplicationSyncWindows(
        {
          namespace,
          name,
          stage: stageOverride,
          horizonSeconds,
        },
        { signal }
      ),
  })

  const data = initialData ?? query.data

  const intervals = useMemo(() => data?.intervals ?? [], [data])
  const selectedIndex = useMemo(() => {
    if (!data || intervals.length === 0) return -1
    if (selectedKey !== null) {
      const idx = intervals.findIndex(
        (iv) => `${iv.startUnixMs}-${iv.endUnixMs}` === selectedKey
      )
      if (idx >= 0) return idx
    }
    return defaultSelectedIndex(data)
  }, [data, intervals, selectedKey])

  const selectedInterval = selectedIndex >= 0 ? intervals[selectedIndex] : null

  if (!initialData && query.isPending) {
    return (
      <Blueprint id="sync-windows" aria-label="Sync windows">
        <BoardHeader title="Sync windows" />
        <p role="status" className="px-3.5 py-6 text-note text-muted-foreground">
          Loading sync-window schedule and policy evaluation…
        </p>
      </Blueprint>
    )
  }

  if (!initialData && query.isError) {
    return (
      <Blueprint id="sync-windows" aria-label="Sync windows">
        <BoardHeader title="Sync windows" />
        <p role="alert" className="px-3.5 py-6 text-note text-status-failed-text">
          Could not load sync-window evaluation. Refresh or retry after checking access.
        </p>
      </Blueprint>
    )
  }

  if (!data) return null

  const tz = safeTimeZone(data.effectiveTimezone)
  const currentAllowed = data.current?.allowed ?? true
  const currentTone = !data.valid ? "failed" : currentAllowed ? "healthy" : "degraded"
  const currentLabel = !data.valid
    ? "Invalid config"
    : currentAllowed
      ? "Eligible by window rules"
      : "Blocked by window rules"

  return (
    <Blueprint id="sync-windows" aria-label="Sync windows">
      <BoardHeader
        title="Sync windows"
        actions={
          <div className="flex flex-wrap items-center justify-end gap-2">
            {data.availableStages.length > 1 ? (
              <label className="inline-flex items-center gap-1.5 text-micro text-muted-foreground">
                <span className="font-mono uppercase tracking-[0.08em]">Stage</span>
                <select
                  aria-label="Inspect stage sync windows"
                  value={stageOverride || data.stage}
                  onChange={(e) => {
                    setStageOverride(e.target.value)
                    setSelectedKey(null)
                  }}
                  className="h-[22px] border border-rule bg-card px-1.5 font-mono text-micro text-foreground focus-visible:outline-2 focus-visible:outline-ring"
                >
                  {data.availableStages.map((st) => (
                    <option key={st} value={st}>
                      {st}
                    </option>
                  ))}
                </select>
              </label>
            ) : null}
            <Seg
              label="Forecast horizon"
              options={HORIZON_OPTIONS.map((opt) => ({
                value: opt.value,
                label: opt.label,
                ariaLabel: `Forecast horizon ${opt.label}`,
              }))}
              value={horizon}
              onValueChange={(next) => {
                setHorizon(next)
                setSelectedKey(null)
              }}
            />
            {data.valid && intervals.length > 0 ? (
              <Seg
                label="Sync window view"
                options={VIEW_OPTIONS}
                value={viewMode}
                onValueChange={setViewMode}
              />
            ) : null}
          </div>
        }
      />

      {/* Top decision & time context strip */}
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-rule-soft bg-inset px-3.5 py-2.5">
        <div className="flex min-w-0 flex-wrap items-center gap-2.5">
          <StatusPill tone={currentTone} label={currentLabel} />
          <span className="text-note text-foreground">
            {data.current?.reason}
          </span>
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 font-mono text-meta text-muted-foreground tabular-nums">
          <span>{data.stage || "all stages"} · {tz}</span>
          <span>Now {formatDateTime(data.evaluatedAtUnixMs, tz)}</span>
          <span>{formatTime(data.evaluatedAtUnixMs, "UTC")} UTC</span>
        </div>
      </div>

      {/* Invalid configuration fail-closed state: source errors, no fabricated forecast */}
      {!data.valid ? (
        <div className="space-y-3 p-3.5">
          <div
            role="alert"
            className="border border-status-failed-line bg-status-failed-fill px-3.5 py-2.5 text-note text-status-failed-text"
          >
            <p className="font-semibold">
              Forecast unavailable due to invalid sync-window configuration.
            </p>
            <ul className="mt-1.5 list-disc space-y-1 pl-4 font-mono text-meta">
              {data.validationErrors.map((err, idx) => (
                <li key={`${err.ruleIndex}-${idx}`}>
                  {err.ruleIndex >= 0
                    ? `Rule #${err.ruleIndex + 1} (${err.schedule || "empty schedule"}): ${err.message}`
                    : err.message}
                </li>
              ))}
            </ul>
          </div>
          {data.rules.length > 0 ? (
            <RulesLedger rules={data.rules} selectedInterval={null} />
          ) : null}
        </div>
      ) : (
        <div className="grid grid-cols-1 divide-y divide-rule lg:grid-cols-[minmax(0,1.45fr)_minmax(300px,1fr)] lg:divide-x lg:divide-y-0">
          {/* Left column: Interval agenda (non-scaled default) or timeline + agenda */}
          <div className="min-w-0">
            <div className="flex items-center justify-between border-b border-rule-soft px-3.5 py-2">
              <h3 className="font-mono text-kicker uppercase tracking-[0.14em] text-muted-foreground">
                Interval agenda ({formatZoneAbbrev(data.evaluatedAtUnixMs, tz)})
              </h3>
              <span className="font-mono text-meta text-muted-foreground tabular-nums">
                {intervals.length} {intervals.length === 1 ? "interval" : "intervals"}
                {data.truncated ? " · capped" : ""}
              </span>
            </div>

            {viewMode === "timeline" && intervals.length > 0 ? (
              <SyncWindowTimeline
                intervals={intervals}
                horizonStartMs={Number(data.horizonStartUnixMs)}
                horizonEndMs={Number(data.horizonEndUnixMs)}
                evaluatedAtMs={Number(data.evaluatedAtUnixMs)}
                selectedIndex={selectedIndex}
                timeZone={tz}
                onSelect={(iv) => setSelectedKey(`${iv.startUnixMs}-${iv.endUnixMs}`)}
              />
            ) : null}

            {/* Desktop table + narrow-viewport stacked list */}
            <div className="hidden sm:block">
              <table className="w-full border-collapse text-chip">
                <caption className="sr-only">
                  Combined sync-window forecast intervals in {tz}
                </caption>
                <thead>
                  <tr className="border-b border-rule-strong bg-muted text-left">
                    <th scope="col" className="px-3.5 py-1.5 font-mono text-kicker font-normal uppercase tracking-[0.14em] text-muted-foreground">
                      Interval
                    </th>
                    <th scope="col" className="px-3.5 py-1.5 font-mono text-kicker font-normal uppercase tracking-[0.14em] text-muted-foreground">
                      Active policy
                    </th>
                    <th scope="col" className="px-3.5 py-1.5 font-mono text-kicker font-normal uppercase tracking-[0.14em] text-muted-foreground">
                      Status
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {intervals.map((iv, idx) => {
                    const isSelected = idx === selectedIndex
                    const key = `${iv.startUnixMs}-${iv.endUnixMs}`
                    const label = formatIntervalRange(
                      iv.startUnixMs,
                      iv.endUnixMs,
                      tz,
                      intervals.length > 1 &&
                        formatDayKey(iv.startUnixMs, tz) !==
                          formatDayKey(data.horizonStartUnixMs, tz)
                    )
                    return (
                      <tr
                        key={key}
                        aria-selected={isSelected}
                        onClick={() => setSelectedKey(key)}
                        className={cn(
                          "cursor-pointer border-b border-rule-soft transition-colors",
                          isSelected
                            ? "border-l-2 border-l-primary bg-primary/[0.08]"
                            : "hover:bg-inset"
                        )}
                      >
                        <td className="px-3.5 py-2 align-middle font-mono text-note tabular-nums">
                          <button
                            type="button"
                            onClick={() => setSelectedKey(key)}
                            className="w-full cursor-pointer text-left focus-visible:outline-2 focus-visible:outline-ring"
                          >
                            <span className="block font-medium text-foreground">{label}</span>
                            <span className="block text-meta text-muted-foreground">
                              {formatIntervalRange(iv.startUnixMs, iv.endUnixMs, "UTC")}
                              {iv.containsEvaluatedAt ? " · Now" : ""}
                            </span>
                          </button>
                        </td>
                        <td className="px-3.5 py-2 align-middle text-note text-foreground">
                          {describeIntervalType(iv, data.rules)}
                        </td>
                        <td className="px-3.5 py-2 align-middle">
                          <StatusPill
                            tone={iv.allowed ? "healthy" : "degraded"}
                            label={iv.allowed ? "Eligible" : "Blocked"}
                          />
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>

            {/* 390px chronological interval list with local + UTC expansion */}
            <ul className="divide-y divide-rule-soft sm:hidden" aria-label="Chronological sync window intervals">
              {intervals.map((iv, idx) => {
                const isSelected = idx === selectedIndex
                const key = `${iv.startUnixMs}-${iv.endUnixMs}`
                return (
                  <li
                    key={key}
                    className={cn(
                      "px-3.5 py-2.5",
                      isSelected ? "border-l-2 border-l-primary bg-primary/[0.08]" : ""
                    )}
                  >
                    <button
                      type="button"
                      aria-expanded={isSelected}
                      onClick={() => setSelectedKey(key)}
                      className="flex w-full items-start justify-between gap-2 text-left"
                    >
                      <span className="min-w-0">
                        <span className="block font-mono text-note font-medium tabular-nums">
                          {formatIntervalRange(iv.startUnixMs, iv.endUnixMs, tz, true)}
                        </span>
                        <span className="block text-meta text-muted-foreground">
                          {describeIntervalType(iv, data.rules)}
                          {iv.containsEvaluatedAt ? " · Now" : ""}
                        </span>
                      </span>
                      <StatusPill
                        tone={iv.allowed ? "healthy" : "degraded"}
                        label={iv.allowed ? "Eligible" : "Blocked"}
                      />
                    </button>
                    {isSelected ? (
                      <div className="mt-2 space-y-1 border-t border-rule-faint pt-2 text-meta">
                        <p className="font-mono text-muted-foreground tabular-nums">
                          UTC: {formatIntervalRange(iv.startUnixMs, iv.endUnixMs, "UTC")}
                        </p>
                        <p className="text-foreground">{iv.reason}</p>
                      </div>
                    ) : null}
                  </li>
                )
              })}
            </ul>
          </div>

          {/* Right column: Selected interval details, rules ledger, and summary */}
          <aside className="min-w-0 space-y-4 p-3.5" aria-label="Selected sync window interval details">
            {selectedInterval ? (
              <div className="space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <h3 className="font-cond text-board font-semibold">Interval details</h3>
                  <StatusPill
                    tone={selectedInterval.allowed ? "healthy" : "degraded"}
                    label={selectedInterval.allowed ? "Eligible" : "Blocked"}
                  />
                </div>
                <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-note">
                  <dt className="text-muted-foreground">Local</dt>
                  <dd className="font-mono text-right tabular-nums">
                    {formatIntervalRange(selectedInterval.startUnixMs, selectedInterval.endUnixMs, tz, true)}
                  </dd>
                  <dt className="text-muted-foreground">UTC</dt>
                  <dd className="font-mono text-right text-muted-foreground tabular-nums">
                    {formatIntervalRange(selectedInterval.startUnixMs, selectedInterval.endUnixMs, "UTC", true)}
                  </dd>
                  <dt className="text-muted-foreground">Explanation</dt>
                  <dd className="text-right text-foreground">{selectedInterval.reason}</dd>
                </dl>
              </div>
            ) : null}

            <div className="border-t border-rule-soft pt-3">
              <RulesLedger rules={data.rules} selectedInterval={selectedInterval} />
            </div>

            <div className="space-y-2 border-t border-rule-soft pt-3">
              <h4 className="font-mono text-kicker uppercase tracking-[0.14em] text-muted-foreground">
                Window summary
              </h4>
              <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-note">
                {data.combinedBlocks.length > 0 ? (
                  <>
                    <dt className="text-muted-foreground">Combined block</dt>
                    <dd className="space-y-0.5 text-right font-mono tabular-nums">
                      {data.combinedBlocks.map((cb, idx) => (
                        <span key={`${cb.startUnixMs}-${idx}`} className="block">
                          {formatIntervalRange(cb.startUnixMs, cb.endUnixMs, tz)}
                        </span>
                      ))}
                    </dd>
                  </>
                ) : null}

                {data.current && Number(data.current.nextTransitionUnixMs) > 0 ? (
                  <>
                    <dt className="text-muted-foreground">Next rule boundary</dt>
                    <dd className="text-right font-mono text-muted-foreground tabular-nums">
                      {formatDateTime(data.current.nextTransitionUnixMs, tz)}
                      <span className="block font-sans text-micro">
                        Single transition hint (not combined eligibility)
                      </span>
                    </dd>
                  </>
                ) : null}

                {data.currentEligible ? (
                  <SpanSummaryRow label="Current eligible" span={data.currentEligible} timeZone={tz} />
                ) : null}

                {data.nextEligible ? (
                  <SpanSummaryRow label="Next eligible" span={data.nextEligible} timeZone={tz} />
                ) : !currentAllowed ? (
                  <>
                    <dt className="text-muted-foreground">Next eligible</dt>
                    <dd className="text-right text-muted-foreground">
                      None within forecast horizon
                    </dd>
                  </>
                ) : null}
              </dl>

              {data.manualOverrideNotice ? (
                <div className="mt-2 border border-rule-soft bg-inset px-2.5 py-2 text-meta text-muted-foreground">
                  <p>{data.manualOverrideNotice}</p>
                  {onManualSync && !currentAllowed ? (
                    <button
                      type="button"
                      disabled={manualSyncBusy}
                      onClick={onManualSync}
                      className="mt-2 inline-flex h-[26px] items-center border border-rule bg-card px-2.5 font-cond text-label font-semibold text-foreground hover:bg-muted disabled:opacity-50"
                    >
                      {manualSyncBusy ? "Syncing…" : "Run authorized manual sync"}
                    </button>
                  ) : null}
                </div>
              ) : null}
            </div>

            {data.transitions.length > 0 ? (
              <div className="border-t border-rule-soft pt-3">
                <button
                  type="button"
                  aria-expanded={showTransitions}
                  onClick={() => setShowTransitions((prev) => !prev)}
                  className="flex w-full cursor-pointer items-center justify-between text-left font-mono text-kicker uppercase tracking-[0.14em] text-muted-foreground hover:text-foreground"
                >
                  <span>Transitions considered ({data.transitions.length})</span>
                  <span>{showTransitions ? "Hide" : "Show"}</span>
                </button>
                {showTransitions ? (
                  <ul className="mt-2 max-h-48 space-y-1 overflow-y-auto text-meta">
                    {data.transitions.map((tr, idx) => (
                      <li
                        key={`${tr.atUnixMs}-${idx}`}
                        className="flex items-baseline justify-between gap-2 border-b border-rule-faint pb-1"
                      >
                        <span className="shrink-0 font-mono tabular-nums text-muted-foreground">
                          {formatTime(tr.atUnixMs, tz)}
                        </span>
                        <span className="text-right text-foreground">{tr.summary}</span>
                      </li>
                    ))}
                  </ul>
                ) : null}
              </div>
            ) : null}
          </aside>
        </div>
      )}

      {/* Honest scope boundary notice */}
      {data.eligibilityNotice ? (
        <p className="border-t border-rule-soft bg-inset px-3.5 py-2 text-meta text-muted-foreground">
          {data.eligibilityNotice}
        </p>
      ) : null}
    </Blueprint>
  )
}

function SpanSummaryRow({
  label,
  span,
  timeZone,
}: {
  label: string
  span: SyncWindowSpan
  timeZone: string
}) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="text-right font-mono tabular-nums">
        <span className="block font-semibold text-foreground">
          {formatIntervalRange(span.startUnixMs, span.endUnixMs, timeZone, true)}
        </span>
        <span className="block text-meta text-muted-foreground">
          {formatIntervalRange(span.startUnixMs, span.endUnixMs, "UTC")}
          {span.truncatedAtHorizon ? " (continues past horizon)" : ""}
        </span>
      </dd>
    </>
  )
}

function RulesLedger({
  rules,
  selectedInterval,
}: {
  rules: readonly SyncWindowRuleExplanation[]
  selectedInterval: SyncWindowForecastInterval | null
}) {
  return (
    <div className="space-y-2">
      <h4 className="font-mono text-kicker uppercase tracking-[0.14em] text-muted-foreground">
        Window rules ({rules.length})
      </h4>
      {rules.length === 0 ? (
        <p className="text-note text-muted-foreground">
          No sync windows configured on this application.
        </p>
      ) : (
        <ul className="space-y-1.5">
          {rules.map((rule) => {
            const isActiveInSelected =
              selectedInterval?.activeRuleIndexes.includes(rule.index) ?? false
            const tone = !rule.valid
              ? "failed"
              : rule.kind === "Block"
                ? "degraded"
                : "healthy"
            return (
              <li
                key={rule.index}
                className={cn(
                  "flex items-start justify-between gap-2 border border-rule-faint px-2.5 py-1.5 text-meta",
                  !rule.appliesToStage ? "opacity-60" : "",
                  isActiveInSelected ? "bg-inset" : "bg-card"
                )}
              >
                <div className="flex min-w-0 items-start gap-2">
                  <StatusGlyph
                    tone={tone}
                    label={`${rule.kind} rule #${rule.index + 1}`}
                  />
                  <div className="min-w-0">
                    <p className="font-semibold text-foreground">
                      {rule.kind} #{rule.index + 1}
                      {isActiveInSelected ? (
                        <span className="ml-1.5 font-mono text-micro font-normal text-primary">
                          active in selection
                        </span>
                      ) : null}
                      {!rule.appliesToStage ? (
                        <span className="ml-1.5 font-mono text-micro font-normal text-muted-foreground">
                          other stage
                        </span>
                      ) : null}
                    </p>
                    <p className="font-mono text-muted-foreground">
                      {rule.schedule} · {rule.duration} · {rule.effectiveTimezone}
                    </p>
                    {rule.stages.length > 0 ? (
                      <p className="text-micro text-muted-foreground">
                        Stages: {rule.stages.join(", ")}
                      </p>
                    ) : null}
                    {!rule.valid && rule.error ? (
                      <p className="text-micro text-status-failed-text">{rule.error}</p>
                    ) : null}
                  </div>
                </div>
              </li>
            )
          })}
        </ul>
      )}
    </div>
  )
}

function SyncWindowTimeline({
  intervals,
  horizonStartMs,
  horizonEndMs,
  evaluatedAtMs,
  selectedIndex,
  timeZone,
  onSelect,
}: {
  intervals: readonly SyncWindowForecastInterval[]
  horizonStartMs: number
  horizonEndMs: number
  evaluatedAtMs: number
  selectedIndex: number
  timeZone: string
  onSelect: (iv: SyncWindowForecastInterval) => void
}) {
  const totalMs = Math.max(1, horizonEndMs - horizonStartMs)
  const nowPct =
    evaluatedAtMs >= horizonStartMs && evaluatedAtMs <= horizonEndMs
      ? ((evaluatedAtMs - horizonStartMs) / totalMs) * 100
      : null

  return (
    <div className="border-b border-rule-soft px-3.5 py-3">
      <div
        role="group"
        aria-label="Sync window forecast timeline"
        className="relative flex h-8 w-full overflow-hidden border border-rule bg-inset"
      >
        {intervals.map((iv, idx) => {
          const widthPct = Math.max(
            0.5,
            ((Number(iv.endUnixMs) - Number(iv.startUnixMs)) / totalMs) * 100
          )
          const isSelected = idx === selectedIndex
          const rangeLabel = formatIntervalRange(iv.startUnixMs, iv.endUnixMs, timeZone)
          return (
            <button
              key={`${iv.startUnixMs}-${iv.endUnixMs}`}
              type="button"
              style={{ width: `${widthPct}%` }}
              aria-pressed={isSelected}
              aria-label={`${rangeLabel}: ${iv.allowed ? "Eligible" : "Blocked"}. ${iv.reason}`}
              onClick={() => onSelect(iv)}
              className={cn(
                "h-full cursor-pointer border-r border-card/70 transition-opacity last:border-r-0 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
                iv.allowed ? "bg-status-healthy-fill" : "bg-status-degraded-fill",
                isSelected ? "ring-2 ring-inset ring-primary" : "opacity-85 hover:opacity-100"
              )}
            />
          )
        })}
        {nowPct !== null ? (
          <div
            aria-hidden
            style={{ left: `${nowPct}%` }}
            className="pointer-events-none absolute top-0 bottom-0 w-0.5 bg-primary"
          />
        ) : null}
      </div>
      <div className="mt-1.5 flex items-center justify-between font-mono text-micro text-muted-foreground tabular-nums">
        <span>{formatDateTime(horizonStartMs, timeZone)}</span>
        <span>{formatDateTime(horizonEndMs, timeZone)}</span>
      </div>
    </div>
  )
}
