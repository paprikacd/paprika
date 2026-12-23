"use client"

import { useQuery, useQueryClient } from "@tanstack/react-query"
import { applicationQueryKey } from "@/lib/use-application-data"
import { createPromiseClient } from "@connectrpc/connect"
import { useDeferredValue, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react"

import {
  CodeBlock,
  DiffLines,
  Fold,
  SMALL_BUTTON,
  Sheet,
  SheetTitle,
  counted,
} from "@/components/dashboard/application-parts"
import { InvestigationPanel } from "@/components/dashboard/investigation-panel"
import { ResourceActionsMenu } from "@/components/dashboard/resource-actions-menu"
import { ruleMatchesResource } from "@/components/dashboard/sync-diff-workbench"
import {
  resourceHealthTone,
  resourceSyncLabel,
  resourceSyncTone,
} from "@/components/dashboard/resource-list-table"
import { parseUnifiedDiff, summarizeUnifiedDiff } from "@/components/dashboard/sync-diff-view"
import { Facts } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusGlyph, StatusPill } from "@/components/ui/status-chip"
import { MorphTabList, MorphTabPanel, type MorphTabDirection } from "@/components/ui/morph-tabs"
import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import type {
  IgnoredFieldRule,
  KubernetesEvent,
  LogChunk,
  ResourceDriftDetail,
} from "@/gen/paprika/v1/api_pb"
import * as browserSession from "@/lib/browser-session"
import { STATUS_TONES } from "@/lib/status-tone"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

const transport = createTransport()
const client = createPromiseClient(PaprikaService, transport)

type Tab = "diff" | "live" | "desired" | "events" | "logs"

const TABS: { id: Tab; label: string }[] = [
  { id: "diff", label: "Diff" },
  { id: "live", label: "Live" },
  { id: "desired", label: "Desired" },
  { id: "events", label: "Events" },
  { id: "logs", label: "Logs" },
]

const LOG_BUFFER_LIMIT = 5000
const RECONNECT_BASE_MS = 1000
const RECONNECT_MAX_MS = 30_000
// The server re-checks a follow every five minutes by default, so a NotFound or 16
// that arrives this soon after open comes from the open itself, not from a re-check.
const OPEN_FAILURE_WINDOW_MS = 60_000
// connect-es reports Code values as numbers. These end the follow at once, since a
// retry cannot succeed: PermissionDenied (7), Unimplemented (12) and
// ResourceExhausted (8), the per-caller stream limit.
// InvalidArgument (3) is final until a stream of this follow has sent a chunk. The
// server sends it at open, for the request itself: a kind with no logs, or an
// invalid name or namespace. The request does not change during a follow, so after
// a chunk the 3 comes from the client, when a response ends partway through a
// message, and the follow reconnects.
// NotFound (5) is final when it arrives within OPEN_FAILURE_WINDOW_MS of the
// stream's open. Later, it comes from the server's periodic re-check, so the stream
// reconnects. Each reconnect opens anew, so a NotFound that arrives near that open
// is final.
// Unauthenticated (16) is final there only after its one retry. It gets one
// immediate retry, after recovering the session, and a 16 that follows that retry
// and arrives near the open is final.
const PERMISSION_DENIED_LOG_CODE = 7
const NOT_FOUND_LOG_CODE = 5
const RESOURCE_EXHAUSTED_LOG_CODE = 8
const UNIMPLEMENTED_LOG_CODE = 12
const UNAUTHENTICATED_LOG_CODE = 16
const INVALID_ARGUMENT_LOG_CODE = 3
const NON_RETRYABLE_LOG_CODES: ReadonlySet<unknown> = new Set<unknown>([
  PERMISSION_DENIED_LOG_CODE,
  RESOURCE_EXHAUSTED_LOG_CODE,
  UNIMPLEMENTED_LOG_CODE,
  UNAUTHENTICATED_LOG_CODE,
])

export interface InspectedResource {
  kind: string
  name: string
  namespace: string
  syncStatus: string
  health: string
  healthMessage: string
}

/**
 * One object on a sheet over the application page. It opens on Diff because drift is the question the reader almost
 * always arrived with; Live and Desired are the manifests behind that answer.
 */
export function ResourceDetailPanel({
  applicationNamespace,
  applicationName,
  resource,
  onClose,
}: {
  applicationNamespace: string
  applicationName: string
  resource: InspectedResource
  onClose: () => void
}) {
  const queryClient = useQueryClient()
  const [tab, setTab] = useState<Tab>("diff")
  const resourceQueryKey = useMemo(
    () => [
      ...applicationQueryKey(applicationNamespace, applicationName),
      "resource",
      resource.namespace,
      resource.kind,
      resource.name,
    ],
    [applicationNamespace, applicationName, resource.namespace, resource.kind, resource.name],
  )
  const query = useQuery({
    queryKey: resourceQueryKey,
    staleTime: 15_000,
    gcTime: 60_000,
    queryFn: ({ signal }) => client.getResource({ applicationNamespace, applicationName,
      resourceKind: resource.kind, resourceName: resource.name, resourceNamespace: resource.namespace }, { signal }),
  })
  const driftQueryKey = useMemo(
    () => [...applicationQueryKey(applicationNamespace, applicationName), "drift-details"],
    [applicationNamespace, applicationName],
  )
  const driftQuery = useQuery({
    queryKey: driftQueryKey,
    staleTime: 15_000,
    retry: false,
    enabled: tab === "diff" && typeof client.listDriftDetails === "function",
    queryFn: async () => {
      try {
        return await client.listDriftDetails({
          namespace: applicationNamespace,
          application: applicationName,
          includeFields: true,
          pageSize: 100,
        })
      } catch {
        return null
      }
    },
  })
  const data = query.data
  const loading = query.isPending
  const error = query.error?.message ?? null
  const [investigationOpen, setInvestigationOpen] = useState(false)
  const titleId = useId()
  const drawerRef = useRef<HTMLElement | null>(null)
  const [tabDirection, setTabDirection] = useState<MorphTabDirection>("right")

  useEffect(() => {
    drawerRef.current?.focus()
  }, [])

  const healthTone = resourceHealthTone(resource.health)
  const syncTone = resourceSyncTone(resource.syncStatus)

  const labels = Object.entries(data?.labels ?? {})

  const changeTab = (next: Tab) => {
    const currentIndex = TABS.findIndex((item) => item.id === tab)
    const nextIndex = TABS.findIndex((item) => item.id === next)
    setTabDirection(nextIndex >= currentIndex ? "right" : "left")
    setTab(next)
  }

  return (
    <>
      <Sheet
        ref={drawerRef}
        aria-labelledby={titleId}
        onClose={onClose}
        closeLabel="Close resource inspector"
        station={healthTone === "failed" ? "fail" : healthTone === "degraded" ? "warn" : "done"}
      >
        <SheetTitle id={titleId}>{resource.name}</SheetTitle>
        <p className="flex flex-wrap items-center gap-x-3.5 gap-y-0.5 pt-1.5 text-(--text-secondary)">
          <span>{resource.kind}</span>
          <StatusPill tone={healthTone} label={STATUS_TONES[healthTone].label} />
          <StatusPill tone={syncTone} label={resourceSyncLabel(resource.syncStatus)} />
        </p>
        {resource.healthMessage ? (
          <p className="pt-3 text-name leading-6 break-words">{resource.healthMessage}</p>
        ) : null}
        <div className="flex flex-wrap items-center gap-2 pt-3">
          <ResourceActionsMenu
            applicationNamespace={applicationNamespace}
            applicationName={applicationName}
            resourceKind={resource.kind}
            resourceName={resource.name}
            resourceNamespace={resource.namespace}
            liveManifest={data?.liveManifest}
            client={client}
            onApplied={() => {
              void queryClient.invalidateQueries({ queryKey: resourceQueryKey })
            }}
          />
          <ConsoleButton
            className={SMALL_BUTTON}
            onClick={() => setInvestigationOpen(true)}
            data-testid="open-investigation"
          >
            Look into it
          </ConsoleButton>
        </div>
        <div className="mt-3">
          <Fold title="What it is">
            <Facts
              items={[
                ...(resource.namespace ? [{ label: "Lives in", value: resource.namespace }] : []),
                ...(data?.apiVersion ? [{ label: "API", value: <Mono>{data.apiVersion}</Mono> }] : []),
                ...(data?.resource ? [{ label: "Type", value: <Mono>{data.resource}</Mono> }] : []),
                ...(data?.uid ? [{ label: "Id", value: <Mono>{data.uid}</Mono> }] : []),
                ...(labels.length
                  ? [
                      {
                        label: "Labels",
                        value: labels.map(([key, value]) => (
                          <span key={key} className="block">
                            <Mono>{`${key}=${value}`}</Mono>
                          </span>
                        )),
                      },
                    ]
                  : []),
              ]}
            />
          </Fold>
        </div>

        <MorphTabList
          tabs={TABS}
          value={tab}
          onValueChange={changeTab}
          label="Resource inspector views"
          idPrefix="inspector-tab"
          panelId="inspector-panel"
          className="mt-4 flex-none gap-5 border-t-2 border-line pt-1"
        />

        <MorphTabPanel
          key={tab}
          id="inspector-panel"
          labelledBy={`inspector-tab-${tab}`}
          direction={tabDirection}
          className="min-w-0 pt-3"
        >
          {tab === "logs" ? (
            <LogsTab
              applicationNamespace={applicationNamespace}
              applicationName={applicationName}
              resource={resource}
              isActive
            />
          ) : loading ? (
            <p role="status" className="py-3 text-(--text-secondary)">
              Loading resource…
            </p>
          ) : error ? (
            <p
              role="alert"
              className="py-3 text-status-failed-text"
            >
              {error}
            </p>
          ) : !data ? (
            <p className="py-3 text-(--text-secondary)">
              No data available.
            </p>
          ) : tab === "live" ? (
            <ManifestView manifest={data.liveManifest} label="Live manifest" />
          ) : tab === "desired" ? (
            <ManifestView manifest={data.desiredManifest} label="Desired manifest" />
          ) : tab === "diff" ? (
            <div>
              <DiffView diff={data.diff} />
              <ResourceDriftIgnoreSection
                applicationNamespace={applicationNamespace}
                applicationName={applicationName}
                resource={resource}
                detail={driftQuery.data?.resources?.find(
                  (entry) =>
                    entry.kind === resource.kind &&
                    entry.name === resource.name &&
                    (entry.namespace === resource.namespace || entry.namespace === ""),
                )}
                ignoreRules={(driftQuery.data?.ignoreRules ?? []).filter((rule) =>
                  ruleMatchesResource(rule, {
                    kind: resource.kind,
                    name: resource.name,
                    namespace: resource.namespace,
                  }),
                )}
                onUpdated={() => {
                  void queryClient.invalidateQueries({ queryKey: driftQueryKey })
                  void queryClient.invalidateQueries({ queryKey: resourceQueryKey })
                }}
              />
            </div>
          ) : (
            <EventsView events={data.events} />
          )}
        </MorphTabPanel>
      </Sheet>
      {investigationOpen ? (
        <InvestigationPanel
          applicationNamespace={applicationNamespace}
          applicationName={applicationName}
          resource={resource}
          onClose={() => setInvestigationOpen(false)}
        />
      ) : null}
    </>
  )
}

function Mono(props: React.ComponentProps<"span">) {
  return <span className="font-mono text-note break-all" {...props} />
}

function ManifestView({ manifest, label }: { manifest: string; label: string }) {
  if (!manifest) {
    return (
      <p className="py-3 text-(--text-secondary)">
        {label} not available.
      </p>
    )
  }
  return (
    <CodeBlock aria-label={label}>{manifest}</CodeBlock>
  )
}

function DiffView({ diff }: { diff?: string }) {
  const lines = useMemo(() => parseUnifiedDiff(diff), [diff])
  const summary = useMemo(() => summarizeUnifiedDiff(diff), [diff])
  const changed = summary.additions + summary.deletions

  if (lines.length === 0) {
    return <p className="py-3 text-(--text-secondary)">No differences. What runs is what Git asks for.</p>
  }

  return (
    <div data-testid="inspector-diff">
      <p className="flex flex-wrap gap-x-4 pb-2 text-note text-muted-foreground tabular-nums">
        <span className="mr-auto">What Git asks for against what runs</span>
        <span>
          {counted(changed, "changed line")}, {summary.additions} added, {summary.deletions} gone
        </span>
      </p>
      <DiffLines lines={lines} />
    </div>
  )
}

function ResourceDriftIgnoreSection({
  applicationNamespace,
  applicationName,
  resource,
  detail,
  ignoreRules,
  onUpdated,
}: {
  applicationNamespace: string
  applicationName: string
  resource: InspectedResource
  detail?: ResourceDriftDetail
  ignoreRules: readonly IgnoredFieldRule[]
  onUpdated: () => void
}) {
  const [reason, setReason] = useState("")
  const [statusMessage, setStatusMessage] = useState<string | null>(null)
  const [busyPointer, setBusyPointer] = useState<string | null>(null)

  const fields = detail?.fields ?? []
  if (fields.length === 0 && ignoreRules.length === 0) return null

  const handleIgnore = async (pointer: string) => {
    if (typeof client.ignoreDriftedField !== "function") return
    setBusyPointer(pointer)
    setStatusMessage(null)
    try {
      await client.ignoreDriftedField({
        namespace: applicationNamespace,
        name: applicationName,
        group: detail?.group ?? "",
        kind: resource.kind,
        resourceName: resource.name,
        resourceNamespace: resource.namespace,
        jsonPointers: [pointer],
        reason: reason.trim() || "Ignored from resource inspector",
      })
      setStatusMessage(`Ignored ${pointer}.`)
      setReason("")
      onUpdated()
    } catch {
      setStatusMessage(`Could not record ignore rule for ${pointer}.`)
    } finally {
      setBusyPointer(null)
    }
  }

  const handleRemove = async (rule: IgnoredFieldRule) => {
    if (typeof client.ignoreDriftedField !== "function") return
    const key = rule.jsonPointers.join(", ")
    setBusyPointer(key)
    setStatusMessage(null)
    try {
      await client.ignoreDriftedField({
        namespace: applicationNamespace,
        name: applicationName,
        group: rule.group,
        kind: rule.kind,
        resourceName: rule.name,
        resourceNamespace: rule.namespace,
        jsonPointers: [...rule.jsonPointers],
        reason: "Removed from resource inspector",
        remove: true,
      })
      setStatusMessage(`Removed ignore rule for ${key}.`)
      onUpdated()
    } catch {
      setStatusMessage(`Could not remove ignore rule for ${key}.`)
    } finally {
      setBusyPointer(null)
    }
  }

  return (
    <section aria-label="Drift ignore rules" data-testid="resource-drift-ignore-section" className="pt-5">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h3 className="font-cond text-count leading-6 font-semibold">Fields we ignore</h3>
        {detail?.lastAppliedBy ? (
          <span className="text-note text-muted-foreground">last written by {detail.lastAppliedBy}</span>
        ) : null}
      </div>

      {statusMessage ? (
        <p role="status" className="pt-1 text-note">
          {statusMessage}
        </p>
      ) : null}

      {fields.some((f) => !f.ignored) ? (
        <input
          type="text"
          aria-label="Resource ignore rule reason"
          value={reason}
          onChange={(e) => setReason(e.target.value)}
          placeholder="Why, if you like"
          className="mt-2 h-9 w-full rounded-[4px] border border-input bg-card px-[11px] pointer-coarse:h-11"
        />
      ) : null}

      {fields.length > 0 ? (
        <ul className="list-none pt-1">
          {fields.map((field) => (
            <li key={field.path} className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-rule py-2 last:border-b-0">
              <span className="min-w-0 flex-1">
                <span className="block font-mono text-note break-all">{field.path}</span>
                <span className="block text-note break-all text-(--text-secondary)">
                  runs <span className="font-mono">{field.live || "nothing"}</span>, Git asks for{" "}
                  <span className="font-mono">{field.desired || "nothing"}</span>
                </span>
              </span>
              {field.ignored ? (
                <span className="text-note text-muted-foreground">ignored</span>
              ) : (
                <ConsoleButton
                  className={SMALL_BUTTON}
                  disabled={busyPointer !== null}
                  onClick={() => void handleIgnore(field.path)}
                  aria-label={`Ignore ${field.path}`}
                >
                  Ignore
                </ConsoleButton>
              )}
            </li>
          ))}
        </ul>
      ) : null}

      {ignoreRules.length > 0 ? (
        <>
          <h4 className="pt-3 text-note font-medium text-muted-foreground">
            {counted(ignoreRules.length, "rule")} in use
          </h4>
          <ul className="list-none">
            {ignoreRules.map((rule, idx) => {
              const pointers = rule.jsonPointers.join(", ")
              return (
                <li
                  key={`${rule.kind}-${rule.name}-${pointers}-${idx}`}
                  className="flex items-center gap-3 border-b border-rule py-2 last:border-b-0"
                >
                  <div className="min-w-0 flex-1">
                    <p className="font-mono text-note break-all">{pointers}</p>
                    <p className="text-note text-muted-foreground">{rule.reason || "No reason was written down."}</p>
                  </div>
                  <ConsoleButton
                    tone="quiet"
                    className={SMALL_BUTTON}
                    disabled={busyPointer !== null}
                    onClick={() => void handleRemove(rule)}
                    aria-label={`Remove ignore rule for ${pointers}`}
                  >
                    Remove
                  </ConsoleButton>
                </li>
              )
            })}
          </ul>
        </>
      ) : null}
    </section>
  )
}

function EventsView({ events }: { events: KubernetesEvent[] }) {
  if (!events || events.length === 0) {
    return (
      <p className="py-3 text-(--text-secondary)">
        No recent events.
      </p>
    )
  }
  return (
    <ul className="list-none">
      {events.map((e, i) => (
        <li key={`${e.reason}-${i}`} className="flex gap-2.5 border-b border-rule py-2.5 last:border-b-0">
          <StatusGlyph tone={e.type === "Warning" ? "degraded" : "healthy"} label={e.type || "Normal"} className="mt-0.5" />
          <span className="min-w-0 flex-1">
            <span className="block font-medium">{e.reason}</span>
            <span className="block text-note break-words text-(--text-secondary)">{e.message}</span>
            <span className="block text-note text-muted-foreground tabular-nums">
              {e.count > 1 ? `${e.count} times, last ` : ""}
              {e.lastTimestamp}
            </span>
          </span>
        </li>
      ))}
    </ul>
  )
}

function LogsTab({
  applicationNamespace,
  applicationName,
  resource,
  isActive,
}: {
  applicationNamespace: string
  applicationName: string
  resource: { kind: string; name: string; namespace: string }
  isActive: boolean
}) {
  const [lines, setLines] = useState<LogChunk[]>([])
  const [podName, setPodName] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [connected, setConnected] = useState(false)
  const [reconnecting, setReconnecting] = useState(false)
  // Following drives auto-scroll. Scrolling away from the bottom turns it off, and
  // scrolling back to the bottom or pressing Follow turns it on.
  const [following, setFollowing] = useState(true)
  // Mirrors `following` for the stream loop, which reads it outside render. Only
  // applyFollowing writes it.
  const followingRef = useRef(true)
  // The scroll position at the last scroll event or programmatic scroll. A move up
  // away from the bottom turns following off, so a scroll that only clamps or
  // grows the content does not.
  const lastScrollTopRef = useRef(0)
  // Lines appended since following last turned off. Lines replayed by a reconnect
  // are not counted.
  const [unseenCount, setUnseenCount] = useState(0)
  const [filter, setFilter] = useState("")
  const [previous, setPrevious] = useState(false)
  const [lineCount, setLineCount] = useState(0)
  const [firstChunkAt, setFirstChunkAt] = useState<number | null>(null)
  const abortRef = useRef<AbortController | null>(null)
  const preRef = useRef<HTMLPreElement | null>(null)
  const followToggleRef = useRef<HTMLButtonElement | null>(null)
  const filterId = useId()

  const applyFollowing = (next: boolean) => {
    followingRef.current = next
    setFollowing(next)
    if (next) setUnseenCount(0)
  }

  const scrollToBottom = () => {
    const pre = preRef.current
    if (pre) {
      pre.scrollTop = pre.scrollHeight
      lastScrollTopRef.current = pre.scrollTop
    }
  }

  // Reset state when (re)entering the tab or changing resource.
  useEffect(() => {
    if (!isActive) {
      abortRef.current?.abort()
      abortRef.current = null
      return
    }
    queueMicrotask(() => {
      setLines([])
      setPodName(null)
      setError(null)
      setLineCount(0)
      followingRef.current = true
      setFollowing(true)
      setUnseenCount(0)
      setFirstChunkAt(null)
      setReconnecting(false)
    })
  }, [
    isActive,
    applicationNamespace,
    applicationName,
    resource.kind,
    resource.name,
    resource.namespace,
    previous,
  ])

  // Open the streaming RPC and pump chunks into the line buffer with
  // cursor-resumable reconnects (sinceTimeRfc3339), heartbeat watchdogs,
  // proactive token-rotation rollover, and full-jitter exponential backoff.
  useEffect(() => {
    if (!isActive) return
    let cancelled = false
    let attempt = 0
    // True after one immediate retry of an Unauthenticated stream, until a chunk arrives.
    let authRetried = false
    // True once any stream of this follow has sent a chunk. When chunks lack
    // timestampRfc3339 (legacy server), a reconnect replays from the start and
    // replaces the buffer; when timestampRfc3339 is present, reconnect resumes via
    // sinceTimeRfc3339 and appends seamlessly without wiping the buffer.
    let sawChunk = false
    let lastTimestampRfc3339 = ""
    let lastTimestampLine = ""
    // Lines in the buffer since its last replacement, and how many lines the last
    // replacement replays. A line that a replay sends again is not new, so it does not
    // count toward the Jump to latest count.
    let shownTotal = 0
    let replayBaseline = 0
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null
    let openToken: string | null = null
    let openIdentityKey: string | null = null
    let openIdentityEpoch = 0

    const open = async (options: { silent?: boolean } = {}) => {
      if (cancelled) return
      if (reconnectTimer) {
        clearTimeout(reconnectTimer)
        reconnectTimer = null
      }
      const controller = new AbortController()
      abortRef.current = controller
      if (!options.silent) setReconnecting(true)
      // The session token this stream opens with. An Unauthenticated answer is
      // recovered against it, so a token the app has already replaced is not refreshed.
      const snap = browserSession.getSessionSnapshot()
      const tokenAtOpen = snap.idToken
      openToken = snap.idToken
      openIdentityKey = snap.identityKey
      openIdentityEpoch = snap.identityEpoch
      const openedAt = Date.now()
      const resumingWithCursor = lastTimestampRfc3339 !== ""
      const resumeCursor = lastTimestampRfc3339
      const resumeLastLine = lastTimestampLine
      let skippedBoundary = false
      // Whether this stream has sent a non-heartbeat chunk yet.
      let streamHasChunk = false
      // Position of this stream's next chunk, counted from the stream's first chunk.
      let streamIndex = 0
      try {
        const iter = client.streamResourceLogs({
          applicationNamespace,
          applicationName,
          resourceKind: resource.kind,
          resourceName: resource.name,
          resourceNamespace: resource.namespace,
          follow: true,
          timestamps: true,
          previous,
          heartbeatIntervalSeconds: 20,
          ...(resumingWithCursor
            ? { sinceTimeRfc3339: resumeCursor }
            : { tailLines: BigInt(500) }),
        }, { signal: controller.signal })
        const reader = iter[Symbol.asyncIterator]()
        while (!cancelled) {
          const { value, done } = await reader.next()
          if (done) break
          const chunk = value as LogChunk
          // Bail out if the caller (tab switch / unmount / explicit cancel)
          // aborted the stream while we were waiting.
          if (controller.signal.aborted) break
          authRetried = false
          if (chunk.heartbeat) {
            setError(null)
            setConnected(true)
            setReconnecting(false)
            attempt = 0
            continue
          }
          // Deduplicate the exact inclusive boundary line returned by kubelet SinceTime.
          if (
            resumingWithCursor &&
            !skippedBoundary &&
            chunk.timestampRfc3339 &&
            chunk.timestampRfc3339 === resumeCursor &&
            chunk.line === resumeLastLine
          ) {
            skippedBoundary = true
            setError(null)
            setConnected(true)
            setReconnecting(false)
            attempt = 0
            continue
          }
          skippedBoundary = true
          if (!streamHasChunk) {
            streamHasChunk = true
            setError(null)
            if (sawChunk && !resumingWithCursor) {
              // Legacy server without RFC3339 cursor replays the whole log, so drop lines already shown.
              replayBaseline = Math.max(replayBaseline, shownTotal)
              shownTotal = 0
              setLines([])
              setLineCount(0)
              setFirstChunkAt(Date.now())
            }
          }
          if (chunk.timestampRfc3339) {
            lastTimestampRfc3339 = chunk.timestampRfc3339
            lastTimestampLine = chunk.line
          }
          const replayed = !resumingWithCursor && streamIndex < replayBaseline
          streamIndex++
          shownTotal++
          sawChunk = true
          if (!connected) {
            setConnected(true)
            setReconnecting(false)
            attempt = 0
          }
          if (!podName && chunk.podName) setPodName(chunk.podName)
          setLines((prev) => {
            const next =
              prev.length >= LOG_BUFFER_LIMIT
                ? prev.slice(prev.length - LOG_BUFFER_LIMIT + 1)
                : [...prev]
            next.push(chunk)
            return next
          })
          setLineCount((c) => c + 1)
          if (!replayed && !followingRef.current) setUnseenCount((c) => c + 1)
          if (firstChunkAt == null) setFirstChunkAt(Date.now())
        }
        // Normal completion (EOF or end of follow=false): close cleanly.
        if (!cancelled && !controller.signal.aborted) setConnected(false)
      } catch (err) {
        if (cancelled || controller.signal.aborted) return
        const msg = err instanceof Error ? err.message : String(err)
        console.warn("StreamResourceLogs error:", msg)
        const code = err && typeof err === "object" && "code" in err ? (err as { code: unknown }).code : undefined
        // Unimplemented on agent/repo-server: don't keep trying.
        if (code === UNIMPLEMENTED_LOG_CODE) {
          setError("Streaming logs are not available on this server.")
          setConnected(false)
          setReconnecting(false)
          return
        }
        if (code === RESOURCE_EXHAUSTED_LOG_CODE) {
          setError("Too many log streams are open. Close another log view, then reopen this one.")
          setConnected(false)
          setReconnecting(false)
          return
        }
        const failedNearOpen = Date.now() - openedAt < OPEN_FAILURE_WINDOW_MS
        if (code === NOT_FOUND_LOG_CODE) {
          if (failedNearOpen) {
            setError("This resource or its application no longer exists.")
            setConnected(false)
            setReconnecting(false)
            return
          }
        }
        if (code === UNAUTHENTICATED_LOG_CODE && (!authRetried || !failedNearOpen)) {
          authRetried = true
          setConnected(false)
          setReconnecting(true)
          reconnectTimer = setTimeout(() => {
            reconnectTimer = null
            void refreshThenOpen(msg, tokenAtOpen)
          }, 0)
          return
        }
        if (code === INVALID_ARGUMENT_LOG_CODE && !sawChunk) {
          setError(msg)
          setConnected(false)
          setReconnecting(false)
          return
        }
        if (NON_RETRYABLE_LOG_CODES.has(code)) {
          setError(msg)
          setConnected(false)
          setReconnecting(false)
          return
        }
        setError(msg)
        setConnected(false)
        scheduleReconnect()
      }
    }

    // Retries open() with exponential backoff.
    const scheduleReconnect = () => {
      const delay = Math.min(RECONNECT_BASE_MS * Math.pow(2, attempt), RECONNECT_MAX_MS)
      attempt++
      setReconnecting(true)
      reconnectTimer = setTimeout(() => {
        reconnectTimer = null
        void open()
      }, delay)
    }

    const refreshThenOpen = async (msg: string, rejectedToken: string | null) => {
      let token: string | null
      try {
        token = await browserSession.recoverUnauthorized(rejectedToken)
      } catch {
        if (cancelled) return
        setError(msg)
        setConnected(false)
        scheduleReconnect()
        return
      }
      if (cancelled) return
      if (token === null) {
        setError("Your session could not be renewed. Sign in again to keep following the logs.")
        setConnected(false)
        setReconnecting(false)
        return
      }
      void open()
    }

    // Seamlessly roll over on proactive token rotation; immediately clear & abort on logout/account switch.
    const unsubSession = typeof browserSession.subscribeSession === "function"
      ? browserSession.subscribeSession(() => {
          if (cancelled) return
          const next = browserSession.getSessionSnapshot()
          if (
            next.logoutPending ||
            next.identityKey !== openIdentityKey ||
            next.identityEpoch !== openIdentityEpoch
          ) {
            abortRef.current?.abort()
            setLines([])
            setLineCount(0)
            setConnected(false)
            setReconnecting(false)
            return
          }
          if (next.idToken && next.idToken !== openToken && lastTimestampRfc3339 !== "") {
            abortRef.current?.abort()
            void open({ silent: true })
          }
        })
      : undefined

    void open()
    return () => {
      cancelled = true
      unsubSession?.()
      abortRef.current?.abort()
      if (reconnectTimer) clearTimeout(reconnectTimer)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    isActive,
    applicationNamespace,
    applicationName,
    resource.kind,
    resource.name,
    resource.namespace,
    previous,
  ])

  // Filter is deferred so the input stays responsive on a large buffer.
  const deferredFilter = useDeferredValue(filter)
  const visible = useMemo(() => {
    const f = deferredFilter.trim().toLowerCase()
    if (!f) return lines
    return lines.filter((c) => c.line.toLowerCase().includes(f))
  }, [lines, deferredFilter])

  // A layout effect scrolls after each commit, before the browser can dispatch a
  // scroll event for the previous position against the taller log. It also runs when
  // the filter changes what is shown, so a followed view stays at the bottom.
  useLayoutEffect(() => {
    if (!following) return
    scrollToBottom()
  }, [lineCount, following, visible])

  if (error && lines.length === 0) {
    return (
      <div data-testid="logs-tab-error" className="py-3">
        <p role="alert" className="text-(--text-secondary)">
          {error}
        </p>
        {reconnecting ? (
          <p className="pt-1 text-note text-muted-foreground">reconnecting…</p>
        ) : null}
      </div>
    )
  }

  return (
    <div className="flex h-full flex-col gap-2" data-testid="logs-tab">
      <label htmlFor={filterId} className="sr-only">
        Filter log lines
      </label>
      <input
        id={filterId}
        type="text"
        value={filter}
        onChange={(e) => setFilter(e.target.value)}
        placeholder="Find in the log"
        data-testid="logs-filter"
        className="h-9 w-full rounded-[4px] border border-input bg-card px-[11px] pointer-coarse:h-11"
      />

      {error && lines.length > 0 ? (
        <p
          role="status"
          className="text-note text-status-degraded-text"
        >
          {error}
          {reconnecting ? ", reconnecting…" : ""}
        </p>
      ) : null}

      <div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 pb-2">
          <StatusPill
            tone={connected ? "live" : reconnecting ? "progressing" : "pending"}
            label={connected ? "Live" : reconnecting ? "Reconnecting" : "Not following"}
          />
          <span className="mr-auto text-note text-muted-foreground tabular-nums">
            {podName ? `${podName}, ` : ""}
            {counted(lineCount, "line")}
          </span>
          <ConsoleButton
            className={SMALL_BUTTON}
            aria-pressed={previous}
            onClick={() => setPrevious((p) => !p)}
            data-testid="previous-logs-toggle"
          >
            Before the restart
          </ConsoleButton>
          <ConsoleButton
            ref={followToggleRef}
            className={SMALL_BUTTON}
            aria-pressed={following}
            onClick={() => applyFollowing(!following)}
            data-testid="follow-toggle"
          >
            Follow
          </ConsoleButton>
        </div>
        <div className="relative">
          <pre
            ref={preRef}
            data-testid="logs-output"
            aria-label="Resource logs"
            aria-live="off"
            onScroll={(e) => {
              const el = e.currentTarget
              const top = el.scrollTop
              const movedUp = top < lastScrollTopRef.current
              const movedDown = top > lastScrollTopRef.current
              lastScrollTopRef.current = top
              const atBottom = el.scrollHeight - top - el.clientHeight < 16
              // Only a move is a user's scroll. A scroll event for a clamp, or for
              // content that grew, keeps the follow state.
              if (movedUp && !atBottom && followingRef.current) applyFollowing(false)
              else if (movedDown && atBottom && !followingRef.current) applyFollowing(true)
            }}
            className="max-h-[60vh] min-h-[200px] overflow-auto bg-inset px-3.5 py-2.5 font-mono text-[12px] leading-[21px] whitespace-pre-wrap"
          >
            {visible.length === 0
              ? firstChunkAt == null
                ? "Waiting for first log line…"
                : "No matches."
              : visible.map((chunk, i) => (
                  <div key={`${chunk.timestampMs}-${i}`} className="flex gap-2">
                    <span className="flex-none text-muted-foreground tabular-nums select-none">
                      {formatTimestamp(chunk.timestampMs)}
                    </span>
                    <span className="min-w-0 flex-1 break-words">{chunk.line}</span>
                  </div>
                ))}
          </pre>
          {!following && lines.length > 0 ? (
            <ConsoleButton
              data-testid="jump-to-latest"
              className={cn(SMALL_BUTTON, "absolute right-2 bottom-2")}
              onClick={() => {
                // The button unmounts once following is on, so focus moves to Follow first.
                followToggleRef.current?.focus()
                applyFollowing(true)
              }}
            >
              Jump to latest{unseenCount > 0 ? `, ${unseenCount} new` : ""}
            </ConsoleButton>
          ) : null}
        </div>
      </div>
    </div>
  )
}

function formatTimestamp(ms: bigint): string {
  if (!ms) return ""
  const d = new Date(Number(ms))
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}.${pad3(d.getMilliseconds())}`
}

function pad2(n: number): string {
  return n < 10 ? `0${n}` : `${n}`
}

function pad3(n: number): string {
  if (n < 10) return `00${n}`
  if (n < 100) return `0${n}`
  return `${n}`
}
