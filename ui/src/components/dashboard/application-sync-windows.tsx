"use client"

import { useQuery } from "@tanstack/react-query"
import { useMemo, useState, type ReactNode } from "react"

import {
  LineEntry,
  Nothing,
  Row,
  SMALL_BUTTON,
  TextTabs,
  Track,
  useApplicationSay,
} from "@/components/dashboard/application-parts"
import { LineRule } from "@/components/line/line-link"
import { Facts, Section } from "@/components/line/section"
import { Station } from "@/components/line/station"
import { GuardedButton } from "@/components/ui/guarded-button"
import { Seg } from "@/components/ui/seg"
import { StatusPill } from "@/components/ui/status-chip"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import type {
  GetApplicationSyncWindowsResponse,
  SyncWindowForecastInterval,
  SyncWindowRuleExplanation,
  SyncWindowSpan,
} from "@/gen/paprika/v1/api_pb"
import { applicationClient } from "@/lib/use-application-data"
import { cn } from "@/lib/utils"

type ViewMode = "road" | "list"
type HorizonKey = "6h" | "24h" | "72h" | "7d"

const HORIZON_OPTIONS: ReadonlyArray<{ value: HorizonKey; label: string; seconds: bigint }> = [
  { value: "6h", label: "6 hours", seconds: BigInt(6 * 3600) },
  { value: "24h", label: "24 hours", seconds: BigInt(24 * 3600) },
  { value: "72h", label: "3 days", seconds: BigInt(72 * 3600) },
  { value: "7d", label: "7 days", seconds: BigInt(7 * 24 * 3600) },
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
  if (!Number.isFinite(ms) || ms === 0) return "not set"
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
  if (!Number.isFinite(ms) || ms === 0) return "not set"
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
    const prefix = includeDate ? `${formatShortDate(startMs, timeZone)}, ` : ""
    return `${prefix}${startTime} to ${endTime} ${abbrev}`
  }
  return `${formatShortDate(startMs, timeZone)} ${startTime} to ${formatShortDate(endMs, timeZone)} ${endTime} ${abbrev}`
}

/** Which rule opens or closes a stretch. */
function describeIntervalType(interval: SyncWindowForecastInterval): string {
  const rules = (indexes: readonly number[]) => indexes.map((index) => `rule ${index + 1}`).join(" and ")
  if (interval.blockingRuleIndexes.length > 0) return `${rules(interval.blockingRuleIndexes)} closes it`
  if (interval.allowingRuleIndexes.length > 0) return `${rules(interval.allowingRuleIndexes)} opens it`
  switch (interval.code) {
    case "BLOCKED_OUTSIDE_ALLOW":
      return "outside the open hours"
    case "ALLOWED_NO_WINDOWS":
      return "no hours are set"
    case "ALLOWED_NO_STAGE_MATCH":
      return "no rule is about this stage"
    case "ALLOWED_NO_ACTIVE_BLOCK":
      return "nothing closes it"
    default:
      return interval.allowed ? "open" : "closed"
  }
}

const intervalKey = (interval: SyncWindowForecastInterval) => `${interval.startUnixMs}-${interval.endUnixMs}`

/** "8 min", "3h 20m". */
function until(fromMs: number, toMs: number): string {
  const minutes = Math.max(1, Math.round((toMs - fromMs) / 60_000))
  if (minutes < 60) return `${minutes} min`
  const hours = Math.floor(minutes / 60)
  if (hours < 48) return minutes % 60 ? `${hours}h ${minutes % 60}m` : `${hours}h`
  return `${Math.floor(hours / 24)} days`
}

/** Whether deploys may go now, and what changes next. */
export function deployHoursSay(data: GetApplicationSyncWindowsResponse): string {
  const where = data.stage || "This application"
  if (!data.valid) return `The deploy hours of ${where} are not valid, so nothing deploys by itself.`
  const now = Number(data.evaluatedAtUnixMs)
  const allowed = data.current?.allowed ?? true
  if (!allowed) {
    return data.nextEligible
      ? `${where} is closed for deploys. It opens in ${until(now, Number(data.nextEligible.startUnixMs))}.`
      : `${where} is closed for deploys, and does not open in the time shown.`
  }
  if (!data.rules.length) return `${where} takes deploys at any hour. No hours are set.`
  return data.currentEligible && !data.currentEligible.truncatedAtHorizon
    ? `${where} is open for deploys. It closes in ${until(now, Number(data.currentEligible.endUnixMs))}.`
    : `${where} is open for deploys for all of the time shown.`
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
  /** The third column: what else decides about a deploy. */
  children?: ReactNode
}

/**
 * When this application takes deploys, as a road: wide where it is open, a bare
 * track where it is closed. The dot is now.
 */
export function ApplicationSyncWindows({
  namespace,
  name,
  initialData,
  onManualSync,
  manualSyncBusy,
  children,
}: ApplicationSyncWindowsProps) {
  const [stageOverride, setStageOverride] = useState<string>("")
  const [horizon, setHorizon] = useState<HorizonKey>("24h")
  const [viewMode, setViewMode] = useState<ViewMode>("road")
  const [selectedKey, setSelectedKey] = useState<string | null>(null)
  const [side, setSide] = useState<"rules" | "changes">("rules")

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
        (iv) => intervalKey(iv) === selectedKey
      )
      if (idx >= 0) return idx
    }
    return defaultSelectedIndex(data)
  }, [data, intervals, selectedKey])

  const selectedInterval = selectedIndex >= 0 ? intervals[selectedIndex] : null
  useApplicationSay(data ? deployHoursSay(data) : null)

  if (!initialData && (query.isPending || query.isError)) {
    return (
      <section id="sync-windows" aria-label="Deploy hours">
        <LineRule className="mt-1" />
        <div className="grid gap-x-10 gap-y-8 pt-6 lg:grid-cols-2">
          {query.isPending ? (
            <p role="status" className="text-(--text-secondary)">
              Reading the deploy hours.
            </p>
          ) : (
            <p role="alert" className="text-status-failed-text">
              The deploy hours could not be read. Check your access, then try again.
            </p>
          )}
          {children}
        </div>
      </section>
    )
  }

  if (!data) return <>{children}</>

  const tz = safeTimeZone(data.effectiveTimezone)
  const currentAllowed = data.current?.allowed ?? true
  const nowMs = Number(data.evaluatedAtUnixMs)

  return (
    <section id="sync-windows" aria-label="Deploy hours">
      <div className="flex flex-wrap items-center gap-2.5">
        {data.availableStages.length > 1 ? (
          <Seg
            label="Stage"
            value={stageOverride || data.stage}
            onValueChange={(next) => {
              setStageOverride(next)
              setSelectedKey(null)
            }}
            options={data.availableStages.map((stage) => ({ value: stage, label: stage }))}
          />
        ) : null}
        <Seg
          label="How far ahead"
          options={HORIZON_OPTIONS.map(({ value, label }) => ({ value, label }))}
          value={horizon}
          onValueChange={(next) => {
            setHorizon(next)
            setSelectedKey(null)
          }}
        />
        {data.valid && intervals.length > 0 ? (
          <Seg
            label="How to show the hours"
            className="sm:ml-auto"
            options={[
              { value: "road", label: "Road" },
              { value: "list", label: "List" },
            ]}
            value={viewMode}
            onValueChange={setViewMode}
          />
        ) : null}
      </div>

      {!data.valid || intervals.length === 0 ? (
        <LineRule className="mt-5" />
      ) : viewMode === "road" ? (
        <Road
          intervals={intervals}
          nowMs={nowMs}
          selectedIndex={selectedIndex}
          timeZone={tz}
          onSelect={(interval) => setSelectedKey(intervalKey(interval))}
        />
      ) : (
        <IntervalList
          data={data}
          timeZone={tz}
          selectedIndex={selectedIndex}
          onSelect={(interval) => setSelectedKey(intervalKey(interval))}
        />
      )}

      <div className="mt-8 grid gap-x-10 gap-y-8 lg:grid-cols-2 xl:grid-cols-[minmax(0,3.6fr)_minmax(0,4fr)_minmax(0,4.6fr)]">
        {data.valid ? (
          <Section
            title={selectedInterval ? (selectedInterval.allowed ? "Open" : "Closed") : "Right now"}
            meta={selectedInterval?.containsEvaluatedAt ? "right now" : undefined}
            aria-label="Selected stretch of deploy hours"
          >
            {selectedInterval ? <p className="py-1 text-name leading-6">{selectedInterval.reason}</p> : null}
            <Facts
              className="pt-2 tabular-nums"
              items={[
                ...(selectedInterval
                  ? [
                      { label: "From", value: formatIntervalRange(selectedInterval.startUnixMs, selectedInterval.endUnixMs, tz, true) },
                      { label: "In UTC", value: formatIntervalRange(selectedInterval.startUnixMs, selectedInterval.endUnixMs, "UTC", true) },
                    ]
                  : []),
                {
                  label: "Right now",
                  value: (
                    <>
                      <StatusPill tone={currentAllowed ? "healthy" : "degraded"} label={currentAllowed ? "Open" : "Closed"} /> at{" "}
                      {formatDateTime(data.evaluatedAtUnixMs, tz)}
                    </>
                  ),
                },
                ...(data.currentEligible ? [{ label: "Open", value: <Span span={data.currentEligible} timeZone={tz} /> }] : []),
                ...(data.nextEligible
                  ? [{ label: "Next opens", value: <Span span={data.nextEligible} timeZone={tz} /> }]
                  : currentAllowed
                    ? []
                    : [{ label: "Next opens", value: "Not in the time shown" }]),
                ...(data.current && Number(data.current.nextTransitionUnixMs) > 0
                  ? [
                      {
                        label: "Next change",
                        value: `${formatDateTime(data.current.nextTransitionUnixMs, tz)}, when one rule starts or ends. It may still stay ${currentAllowed ? "open" : "closed"}.`,
                      },
                    ]
                  : []),
                ...(data.combinedBlocks.length
                  ? [
                      {
                        label: "Closed for",
                        value: data.combinedBlocks.map((block, index) => (
                          <span key={`${block.startUnixMs}-${index}`} className="block">
                            {formatIntervalRange(block.startUnixMs, block.endUnixMs, tz)}
                          </span>
                        )),
                      },
                    ]
                  : []),
              ]}
            />
            <p className="pt-3 text-note text-muted-foreground">
              {data.eligibilityNotice} {data.manualOverrideNotice}
            </p>
            {onManualSync && !currentAllowed ? (
              <div className="pt-3">
                <GuardedButton needs="applications.sync" className={SMALL_BUTTON} disabled={manualSyncBusy} onClick={onManualSync}>
                  {manualSyncBusy ? "Syncing" : `Sync ${data.stage || "it"} now anyway`}
                </GuardedButton>
              </div>
            ) : null}
          </Section>
        ) : (
          <Section title="The hours are not valid">
            <div role="alert">
              <p className="py-1">What comes next cannot be worked out until these are fixed.</p>
              <ul className="list-none">
                {data.validationErrors.map((error, index) => (
                  <li key={`${error.ruleIndex}-${index}`} className="border-b border-rule py-2 break-words last:border-b-0">
                    {error.ruleIndex >= 0 ? (
                      <>
                        Rule {error.ruleIndex + 1}, <span className="font-mono text-note">{error.schedule || "without a schedule"}</span>:{" "}
                      </>
                    ) : null}
                    {error.message}
                  </li>
                ))}
              </ul>
            </div>
          </Section>
        )}

        <Section>
          <TextTabs
            label="What sets the hours"
            value={side}
            onValueChange={setSide}
            className="-mt-1"
            options={[
              { value: "rules", label: "Rules", count: data.rules.length },
              { value: "changes", label: "Changes ahead", count: data.transitions.length },
            ]}
          />
          {side === "rules" ? (
            <Rules rules={data.rules} selectedInterval={selectedInterval} />
          ) : data.transitions.length ? (
            <ul className="list-none tabular-nums">
              {data.transitions.map((transition, index) => (
                <li key={`${transition.atUnixMs}-${index}`} className="flex gap-3 border-b border-rule py-2 last:border-b-0">
                  <span className="w-24 flex-none text-note text-muted-foreground">
                    {formatShortDate(transition.atUnixMs, tz)}, {formatTime(transition.atUnixMs, tz)}
                  </span>
                  <span className="min-w-0 break-words">{transition.summary}</span>
                </li>
              ))}
            </ul>
          ) : (
            <Nothing>No rule starts or ends in the time shown.</Nothing>
          )}
        </Section>
        {children}
      </div>
    </section>
  )
}

function Span({ span, timeZone }: { span: SyncWindowSpan; timeZone: string }) {
  return (
    <>
      {formatIntervalRange(span.startUnixMs, span.endUnixMs, timeZone, true)}
      {span.truncatedAtHorizon ? ", and on past the time shown" : ""}
    </>
  )
}

function Road({
  intervals,
  nowMs,
  selectedIndex,
  timeZone,
  onSelect,
}: {
  intervals: readonly SyncWindowForecastInterval[]
  nowMs: number
  selectedIndex: number
  timeZone: string
  onSelect: (interval: SyncWindowForecastInterval) => void
}) {
  const manyDays = formatDayKey(intervals[0].startUnixMs, timeZone) !== formatDayKey(intervals[intervals.length - 1].endUnixMs, timeZone)
  const when = (ms: bigint) => (manyDays ? `${formatShortDate(ms, timeZone)}, ${formatTime(ms, timeZone)}` : formatTime(ms, timeZone))
  const current = intervals.find((interval) => interval.containsEvaluatedAt)

  return (
    <div className="mt-3">
      <p className="font-cond text-board leading-7 font-semibold text-live-text">
        Now, {formatTime(nowMs, timeZone)}
        {current ? `. ${current.allowed ? "Open" : "Closed"}` : ""}
      </p>
      <div className="relative flex items-center overflow-x-auto pt-2 lg:-ml-2">
        <LineEntry className="flex h-[116px] flex-none items-center">
          <Track className="w-9" />
          <Station state="live" className="size-6" />
        </LineEntry>
        <div role="group" aria-label="Deploy hours ahead" className="flex min-w-0 flex-1">
          {intervals.map((interval, index) => (
            <button
              key={intervalKey(interval)}
              type="button"
              aria-pressed={index === selectedIndex}
              aria-label={`${interval.allowed ? "Open" : "Closed"} ${formatIntervalRange(interval.startUnixMs, interval.endUnixMs, timeZone, true)}`}
              onClick={() => onSelect(interval)}
              style={{ flexGrow: Math.max(1, Number(interval.endUnixMs - interval.startUnixMs) / 60_000) }}
              className="group min-w-[104px] basis-0 cursor-pointer text-left focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
            >
              <span
                className={cn(
                  "relative flex h-[116px] flex-col justify-between px-5 py-3",
                  interval.allowed ? "rounded-[8px] bg-line text-background" : "text-(--text-secondary)",
                )}
              >
                {interval.allowed ? (
                  <i
                    aria-hidden="true"
                    className="absolute inset-x-5 top-1/2 h-0.5 -translate-y-1/2 bg-[repeating-linear-gradient(90deg,var(--background)_0_16px,transparent_16px_32px)]"
                  />
                ) : (
                  <Track kind="ahead" className="absolute inset-x-0 top-1/2 -translate-y-1/2" />
                )}
                <span
                  className={cn(
                    "truncate font-cond font-semibold",
                    interval.allowed ? "text-[32px] leading-9" : "pt-1 text-board leading-7",
                    index === selectedIndex && "underline decoration-[3px] underline-offset-4",
                  )}
                >
                  {interval.allowed ? "Open" : "Closed"}
                </span>
                <span className="truncate text-note">{describeIntervalType(interval)}</span>
              </span>
              <span className="block border-l border-ahead pt-1 pl-1.5 text-note text-muted-foreground tabular-nums">
                {when(interval.startUnixMs)}
              </span>
            </button>
          ))}
        </div>
      </div>
    </div>
  )
}

function IntervalList({
  data,
  timeZone,
  selectedIndex,
  onSelect,
}: {
  data: GetApplicationSyncWindowsResponse
  timeZone: string
  selectedIndex: number
  onSelect: (interval: SyncWindowForecastInterval) => void
}) {
  return (
    <div>
      <LineRule className="mt-5" />
      <Table className="text-console tabular-nums">
        <caption className="sr-only">Deploy hours ahead, in {timeZone}</caption>
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            {[`Hours, ${formatZoneAbbrev(data.evaluatedAtUnixMs, timeZone)}`, "In UTC", "Why", "Is"].map((label) => (
              <TableHead key={label} scope="col" className="pr-4 pl-0">
                {label}
              </TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {data.intervals.map((interval, index) => (
            <TableRow
              key={intervalKey(interval)}
              data-state={index === selectedIndex ? "selected" : undefined}
              onClick={() => onSelect(interval)}
              className="cursor-pointer"
            >
              <TableCell className="pr-4 pl-0">
                <button
                  type="button"
                  aria-pressed={index === selectedIndex}
                  onClick={() => onSelect(interval)}
                  className="cursor-pointer text-left font-medium pointer-coarse:min-h-11"
                >
                  {formatIntervalRange(interval.startUnixMs, interval.endUnixMs, timeZone, true)}
                  {interval.containsEvaluatedAt ? ", now" : ""}
                </button>
              </TableCell>
              <TableCell className="pr-4 pl-0 text-(--text-secondary)">
                {formatIntervalRange(interval.startUnixMs, interval.endUnixMs, "UTC")}
              </TableCell>
              <TableCell className="pr-4 pl-0 text-(--text-secondary) first-letter:uppercase">{describeIntervalType(interval)}</TableCell>
              <TableCell className="px-0">
                <StatusPill tone={interval.allowed ? "healthy" : "degraded"} label={interval.allowed ? "Open" : "Closed"} />
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      {data.truncated ? <p className="pt-2 text-note text-muted-foreground">The list stops here. There is more ahead.</p> : null}
    </div>
  )
}

function Rules({
  rules,
  selectedInterval,
}: {
  rules: readonly SyncWindowRuleExplanation[]
  selectedInterval: SyncWindowForecastInterval | null
}) {
  if (rules.length === 0) return <Nothing>No deploy hours are set for this application.</Nothing>
  return (
    <ul className="list-none">
      {rules.map((rule) => {
        const decides = selectedInterval?.activeRuleIndexes.includes(rule.index) ?? false
        return (
          <li key={rule.index} className="border-b border-rule last:border-b-0">
            <Row
              className={cn(!rule.appliesToStage && "text-muted-foreground")}
              title={
                <span className="flex items-center gap-2.5">
                  <i
                    aria-hidden="true"
                    className={cn("size-[9px] flex-none rounded-full", decides ? "bg-line" : "border-2 border-ahead")}
                  />
                  Rule {rule.index + 1} {rule.kind === "Block" ? "closes it" : "opens it"}
                </span>
              }
              detail={
                <>
                  <span className="font-mono">{rule.schedule}</span>, for {rule.duration}, {rule.effectiveTimezone}
                  {rule.stages.length > 0 ? <span className="block">For {rule.stages.join(", ")}</span> : null}
                  {!rule.valid && rule.error ? <span className="block text-status-failed-text">{rule.error}</span> : null}
                </>
              }
              end={
                <span className="text-note text-muted-foreground">
                  {decides ? "decides here" : !rule.appliesToStage ? "other stage" : ""}
                </span>
              }
            />
          </li>
        )
      })}
    </ul>
  )
}
