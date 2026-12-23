"use client"

import { createPromiseClient, type PromiseClient } from "@connectrpc/connect"
import {
  AlertTriangle,
  CheckCircle2,
  ChevronLeft,
  ChevronRight,
  Clock,
  Pause,
  Play,
  XCircle,
} from "lucide-react"
import Link from "next/link"
import { useEffect, useMemo, useState } from "react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { StatusPill } from "@/components/ui/status-chip"
import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import {
  DataState,
  GetIncidentReplayRequest,
  ReplayEventStatus,
  ReplayMode,
  ReplayTrackKind,
  type EvaluatedReplayRecord,
  type GetIncidentReplayResponse,
} from "@/gen/paprika/v1/api_pb"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

export type IncidentReplayClient = Pick<
  PromiseClient<typeof PaprikaService>,
  "getIncidentReplay"
>

export interface IncidentReplayProps {
  namespace: string
  application: string
  project?: string
  initialCaseId?: string
  client?: IncidentReplayClient
}

function formatHHMMSS(ms: bigint | number | undefined): string {
  const n = Number(ms ?? 0)
  if (!Number.isFinite(n) || n <= 0) return "—"
  const d = new Date(n)
  const hh = String(d.getUTCHours()).padStart(2, "0")
  const mm = String(d.getUTCMinutes()).padStart(2, "0")
  const ss = String(d.getUTCSeconds()).padStart(2, "0")
  return `${hh}:${mm}:${ss}`
}

function formatHHMM(ms: bigint | number | undefined): string {
  const n = Number(ms ?? 0)
  if (!Number.isFinite(n) || n <= 0) return "—"
  const d = new Date(n)
  const hh = String(d.getUTCHours()).padStart(2, "0")
  const mm = String(d.getUTCMinutes()).padStart(2, "0")
  return `${hh}:${mm}`
}

function modeLabel(mode: ReplayMode): string {
  return mode === ReplayMode.EVENT_HISTORY ? "Event history" : "Known then"
}

function trackLabel(track: ReplayTrackKind): string {
  switch (track) {
    case ReplayTrackKind.METRIC:
      return "Metric"
    case ReplayTrackKind.SERVICE:
      return "Service"
    case ReplayTrackKind.DEPLOYMENT:
      return "Deployment"
    case ReplayTrackKind.EVIDENCE:
    default:
      return "Evidence"
  }
}

function ReplaySchematic({ nodes }: { nodes: readonly string[] }) {
  const chain = nodes.length >= 2 ? nodes.slice(0, 3) : ["Client", "service", "Downstream"]
  return (
    <div className="border border-rule bg-card">
      <div className="border-b border-rule px-3.5 py-2">
        <span className="text-kicker font-semibold text-neutral-900">
          Schematic
        </span>
      </div>
      <div className="p-3">
        <svg
          viewBox="0 0 320 76"
          role="img"
          aria-label={`Illustrative request flow schematic ${chain.join(" to ")}`}
          className="block h-auto w-full border border-rule-soft bg-inset/40"
        >
          <text
            x="10"
            y="16"
            fontSize="10"
            fill="var(--muted-foreground)"
            fontFamily="ui-sans-serif, system-ui, sans-serif"
          >
            Schematic
          </text>
          {chain.map((label, idx) => {
            const boxW = 86
            const gap = 20
            const x = 10 + idx * (boxW + gap)
            return (
              <g key={`${label}-${idx}`}>
                <rect
                  x={x}
                  y="30"
                  width={boxW}
                  height="28"
                  rx="4"
                  fill={idx === 1 ? "var(--surface-inset)" : "var(--surface-inset)"}
                  stroke="var(--ahead)"
                  strokeWidth="1.2"
                />
                <text
                  x={x + boxW / 2}
                  y="48"
                  textAnchor="middle"
                  fontSize="10"
                  fontWeight={idx === 1 ? "600" : "500"}
                  fill="var(--foreground)"
                  fontFamily="ui-monospace, SFMono-Regular, monospace"
                >
                  {label.slice(0, 12)}
                </text>
                {idx < chain.length - 1 ? (
                  <g>
                    <line
                      x1={x + boxW}
                      y1="44"
                      x2={x + boxW + gap - 4}
                      y2="44"
                      stroke="var(--muted-foreground)"
                      strokeWidth="1.3"
                    />
                    <polygon
                      points={`${x + boxW + gap - 5},40 ${x + boxW + gap},44 ${x + boxW + gap - 5},48`}
                      fill="var(--muted-foreground)"
                    />
                  </g>
                ) : null}
              </g>
            )
          })}
        </svg>
      </div>
    </div>
  )
}

function ReplayTimelineSVG({
  data,
  selectedRecordId,
  onSelectRecord,
}: {
  data: GetIncidentReplayResponse
  selectedRecordId: string
  onSelectRecord: (id: string) => void
}) {
  const winStart = Number(data.windowStartUnixMs)
  const winEnd = Math.max(winStart + 60_000, Number(data.windowEndExclusiveUnixMs))
  const span = winEnd - winStart
  const playhead = Math.max(winStart, Math.min(winEnd, Number(data.playheadUnixMs)))
  const isKnownThen = data.effectiveMode === ReplayMode.KNOWN_THEN

  const svgW = 700
  const svgH = 330
  const labelW = 128
  const padR = 24
  const rulerY = 58
  const plotW = svgW - labelW - padR

  const xForMs = (ms: number) =>
    labelW + (Math.max(0, Math.min(span, ms - winStart)) / span) * plotW

  const playX = xForMs(playhead)

  // Shared UTC minute ticks across [start, end)
  const tickCount = 6
  const ticks = Array.from({ length: tickCount + 1 }, (_, i) =>
    Math.round(winStart + (span * i) / tickCount)
  )

  const tracks: Array<{
    kind: ReplayTrackKind
    title: string
    subtitle: string
    y: number
    h: number
  }> = [
    {
      kind: ReplayTrackKind.METRIC,
      title: "Metric",
      subtitle: `${data.scope?.service || "service"} latency`,
      y: 78,
      h: 56,
    },
    {
      kind: ReplayTrackKind.SERVICE,
      title: "Service",
      subtitle: data.scope?.service || "service",
      y: 140,
      h: 56,
    },
    {
      kind: ReplayTrackKind.DEPLOYMENT,
      title: "Deployment",
      subtitle: data.scope?.environment || "target",
      y: 202,
      h: 56,
    },
    {
      kind: ReplayTrackKind.EVIDENCE,
      title: "Evidence",
      subtitle: "captured clocks",
      y: 264,
      h: 56,
    },
  ]

  const records = data.visibleRecords
  const metricRecords = records.filter(
    (r) => r.record?.track === ReplayTrackKind.METRIC && r.record.hasValue
  )
  const serviceRecords = records.filter(
    (r) => r.record?.track === ReplayTrackKind.SERVICE
  )
  const deployRecords = records.filter(
    (r) => r.record?.track === ReplayTrackKind.DEPLOYMENT
  )
  const evidenceRecords = records.filter(
    (r) => r.record?.track === ReplayTrackKind.EVIDENCE
  )

  const maxMetricVal = Math.max(
    ...metricRecords.map((r) => r.record?.value ?? 0),
    1
  )
  const metricTrack = tracks[0]
  const metricPoints = metricRecords.map((ev) => {
    const x = xForMs(Number(ev.placedAtUnixMs))
    const val = ev.record?.value ?? 0
    const y =
      metricTrack.y +
      metricTrack.h -
      10 -
      (val / maxMetricVal) * (metricTrack.h - 24)
    return { x, y, id: ev.record?.recordId ?? "" }
  })

  const playPillW = 94
  const playPillX = Math.max(
    labelW,
    Math.min(labelW + plotW - playPillW, playX - playPillW / 2)
  )

  return (
    <svg
      viewBox={`0 0 ${svgW} ${svgH}`}
      role="img"
      aria-label={`Incident replay timeline from ${formatHHMM(winStart)} to ${formatHHMM(winEnd)} UTC, playhead at ${formatHHMMSS(playhead)} UTC in ${modeLabel(data.effectiveMode)} mode`}
      className="block h-auto w-full"
    >
      {/* Floating playhead timestamp pill */}
      <rect
        x={playPillX}
        y="6"
        width={playPillW}
        height="22"
        rx="4"
        fill="var(--status-progressing-text)"
      />
      <text
        x={playPillX + playPillW / 2}
        y="21"
        textAnchor="middle"
        fontSize="10.5"
        fontWeight="600"
        fill="var(--muted-foreground)"
        fontFamily="ui-monospace, SFMono-Regular, monospace"
      >
        {formatHHMMSS(playhead)} UTC
      </text>

      {/* Shared time ruler */}
      <line
        x1={labelW}
        y1={rulerY}
        x2={labelW + plotW}
        y2={rulerY}
        stroke="var(--ahead)"
        strokeWidth="1.2"
      />
      {ticks.map((ts) => {
        const x = xForMs(ts)
        return (
          <g key={ts}>
            <line
              x1={x}
              y1={rulerY - 6}
              x2={x}
              y2={rulerY}
              stroke="var(--ahead)"
              strokeWidth="1.1"
            />
            <text
              x={x}
              y={rulerY - 12}
              textAnchor="middle"
              fontSize="10"
              fill="var(--foreground)"
              fontFamily="ui-monospace, SFMono-Regular, monospace"
            >
              {formatHHMM(ts)}
            </text>
          </g>
        )
      })}

      {/* Four aligned tracks */}
      {tracks.map((tr) => {
        const trackGaps = data.gaps.filter((g) => g.track === tr.kind)
        return (
          <g key={tr.title}>
            {/* Row separator */}
            <line
              x1="8"
              y1={tr.y - 3}
              x2={svgW - 8}
              y2={tr.y - 3}
              stroke="var(--rule)"
              strokeWidth="1"
            />
            <text
              x="12"
              y={tr.y + 22}
              fontSize="11.5"
              fontWeight="600"
              fill="var(--foreground)"
              fontFamily="ui-sans-serif, system-ui, sans-serif"
            >
              {tr.title}
            </text>
            <text
              x="12"
              y={tr.y + 37}
              fontSize="10"
              fill="var(--muted-foreground)"
              fontFamily="ui-monospace, SFMono-Regular, monospace"
            >
              {tr.subtitle.slice(0, 17)}
            </text>

            {/* Track background */}
            <rect
              x={labelW}
              y={tr.y + 2}
              width={plotW}
              height={tr.h - 4}
              fill="var(--surface-inset)"
              stroke="var(--rule)"
              strokeWidth="0.8"
            />

            {/* Per-signal gap bands (strictly scoped to THIS track only) */}
            {trackGaps.map((g) => {
              const gx1 = xForMs(Number(g.startUnixMs))
              const gx2 = Math.max(gx1 + 6, xForMs(Number(g.endExclusiveUnixMs)))
              return (
                <g key={g.gapId}>
                  <rect
                    x={gx1}
                    y={tr.y + 3}
                    width={gx2 - gx1}
                    height={tr.h - 6}
                    fill="var(--status-degraded-fill)"
                    fillOpacity="0.85"
                    stroke="var(--status-degraded-text)"
                    strokeDasharray="3 2"
                    strokeWidth="1"
                  />
                  <text
                    x={(gx1 + gx2) / 2}
                    y={tr.y + tr.h / 2 + 3}
                    textAnchor="middle"
                    fontSize="9"
                    fill="var(--status-degraded-text)"
                    fontFamily="ui-monospace, SFMono-Regular, monospace"
                  >
                    gap ({g.signalName.slice(0, 12)})
                  </text>
                </g>
              )
            })}

            {/* Known then post-playhead mask ("After playhead · not yet available") */}
            {isKnownThen && playX < labelW + plotW - 2 ? (
              <g>
                <rect
                  x={playX}
                  y={tr.y + 2}
                  width={labelW + plotW - playX}
                  height={tr.h - 4}
                  fill="var(--surface-inset)"
                  fillOpacity="0.9"
                />
                {labelW + plotW - playX > 155 ? (
                  <text
                    x={playX + 12}
                    y={tr.y + tr.h / 2 + 4}
                    fontSize="10"
                    fill="var(--foreground)"
                    fontFamily="ui-sans-serif, system-ui, sans-serif"
                  >
                    After playhead · not yet available
                  </text>
                ) : null}
              </g>
            ) : null}
          </g>
        )
      })}

      {/* Metric polyline (discrete points only; no fabricated values) */}
      {metricPoints.length > 1 ? (
        <polyline
          fill="none"
          stroke="var(--muted-foreground)"
          strokeWidth="1.6"
          points={metricPoints.map((p) => `${p.x},${p.y}`).join(" ")}
        />
      ) : null}
      {metricPoints.map((p) => (
        <circle
          key={p.id}
          cx={p.x}
          cy={p.y}
          r={p.id === selectedRecordId ? 4.5 : 3}
          fill={p.id === selectedRecordId ? "var(--status-progressing-text)" : "var(--muted-foreground)"}
          className="cursor-pointer"
          onClick={() => onSelectRecord(p.id)}
        />
      ))}

      {/* Service state track */}
      {(() => {
        const tr = tracks[1]
        const baseEnd = isKnownThen ? playX : labelW + plotW
        const midY = tr.y + tr.h / 2
        if (serviceRecords.length === 0) {
          return (
            <line
              x1={labelW}
              y1={midY}
              x2={baseEnd}
              y2={midY}
              stroke="var(--status-healthy-text)"
              strokeWidth="2.2"
            />
          )
        }
        return serviceRecords.map((ev, idx) => {
          const x1 = xForMs(Number(ev.placedAtUnixMs))
          const nextMs =
            idx + 1 < serviceRecords.length
              ? Number(serviceRecords[idx + 1].placedAtUnixMs)
              : isKnownThen
                ? playhead
                : winEnd
          const x2 = Math.max(x1 + 4, Math.min(baseEnd, xForMs(nextMs)))
          const status = ev.record?.status
          const isBad =
            status === ReplayEventStatus.FAILURE ||
            status === ReplayEventStatus.DEGRADED
          const y = isBad ? midY + 9 : midY - 3
          return (
            <line
              key={ev.record?.recordId}
              x1={x1}
              y1={y}
              x2={x2}
              y2={y}
              stroke={isBad ? "var(--status-failed-text)" : "var(--status-healthy-text)"}
              strokeWidth="2.4"
              className="cursor-pointer"
              onClick={() => ev.record && onSelectRecord(ev.record.recordId)}
            />
          )
        })
      })()}

      {/* Deployment step track */}
      {(() => {
        const tr = tracks[2]
        const baseEnd = isKnownThen ? playX : labelW + plotW
        const baseY = tr.y + tr.h / 2 - 4
        if (deployRecords.length === 0) {
          return (
            <line
              x1={labelW}
              y1={baseY}
              x2={baseEnd}
              y2={baseY}
              stroke="var(--status-progressing-text)"
              strokeWidth="2"
            />
          )
        }
        const firstX = xForMs(Number(deployRecords[0].placedAtUnixMs))
        return (
          <g>
            <line
              x1={labelW}
              y1={baseY}
              x2={Math.min(baseEnd, firstX)}
              y2={baseY}
              stroke="var(--status-progressing-text)"
              strokeWidth="2"
            />
            {deployRecords.map((ev) => {
              const x = xForMs(Number(ev.placedAtUnixMs))
              return (
                <g
                  key={ev.record?.recordId}
                  className="cursor-pointer"
                  onClick={() => ev.record && onSelectRecord(ev.record.recordId)}
                >
                  <line
                    x1={x}
                    y1={baseY}
                    x2={x}
                    y2={baseY + 10}
                    stroke="var(--status-progressing-text)"
                    strokeWidth="2"
                  />
                  <line
                    x1={x}
                    y1={baseY + 10}
                    x2={baseEnd}
                    y2={baseY + 10}
                    stroke="var(--status-progressing-text)"
                    strokeWidth="2"
                  />
                  <circle
                    cx={x}
                    cy={baseY + 10}
                    r={ev.record?.recordId === selectedRecordId ? 4.5 : 3.2}
                    fill="var(--status-progressing-text)"
                  />
                </g>
              )
            })}
          </g>
        )
      })()}

      {/* Evidence track: distinct markers for Occurred, Collector Observed, and Paprika Received */}
      {(() => {
        const tr = tracks[3]
        const midY = tr.y + tr.h / 2 + 4
        const lineEnd = isKnownThen ? playX : labelW + plotW
        return (
          <g>
            <line
              x1={labelW}
              y1={midY}
              x2={lineEnd}
              y2={midY}
              stroke="var(--ahead)"
              strokeWidth="1.2"
            />
            {evidenceRecords.map((ev) => {
              const r = ev.record
              if (!r) return null
              const isSelected = r.recordId === selectedRecordId
              const occX = xForMs(Number(r.occurredAtUnixMs))
              const obsMs = Number(r.collectorObservedAtUnixMs)
              const recvMs = Number(r.paprikaReceivedAtUnixMs)
              return (
                <g
                  key={r.recordId}
                  className="cursor-pointer"
                  onClick={() => onSelectRecord(r.recordId)}
                >
                  {/* Source occurrence marker (red failure / steel event) */}
                  <circle
                    cx={occX}
                    cy={midY}
                    r={isSelected ? 7.5 : 6}
                    fill={
                      r.status === ReplayEventStatus.FAILURE
                        ? "var(--status-failed-text)"
                        : "var(--status-progressing-text)"
                    }
                    stroke={isSelected ? "var(--route-line)" : "var(--background)"}
                    strokeWidth="1.5"
                  />
                  <text
                    x={occX}
                    y={midY + 3.5}
                    textAnchor="middle"
                    fontSize="9"
                    fontWeight="700"
                    fill="var(--muted-foreground)"
                  >
                    ×
                  </text>

                  {/* Collector observed marker (green check, offset slightly if adjacent) */}
                  {obsMs > 0 ? (
                    <g>
                      <circle
                        cx={Math.min(lineEnd, Math.max(occX + 18, xForMs(obsMs)))}
                        cy={midY}
                        r="6"
                        fill="var(--status-healthy-text)"
                        stroke="var(--background)"
                        strokeWidth="1.2"
                      />
                      <text
                        x={Math.min(lineEnd, Math.max(occX + 18, xForMs(obsMs)))}
                        y={midY + 3.5}
                        textAnchor="middle"
                        fontSize="8.5"
                        fontWeight="700"
                        fill="var(--card)"
                      >
                        ✓
                      </text>
                    </g>
                  ) : null}

                  {/* Paprika received marker (amber clock at true receipt time) */}
                  {recvMs > 0 && (!isKnownThen || recvMs <= playhead) ? (
                    <g>
                      <circle
                        cx={xForMs(recvMs)}
                        cy={midY}
                        r="6.5"
                        fill="var(--status-degraded-text)"
                        stroke="var(--background)"
                        strokeWidth="1.2"
                      />
                      <text
                        x={xForMs(recvMs)}
                        y={midY + 3.5}
                        textAnchor="middle"
                        fontSize="8.5"
                        fontWeight="700"
                        fill="var(--muted-foreground)"
                      >
                        ◷
                      </text>
                    </g>
                  ) : null}
                </g>
              )
            })}
          </g>
        )
      })()}

      {/* Vertical playhead line & handle */}
      <line
        x1={playX}
        y1={rulerY}
        x2={playX}
        y2={svgH - 6}
        stroke="var(--status-progressing-text)"
        strokeWidth="2"
      />
      <circle
        cx={playX}
        cy={rulerY}
        r="5"
        fill="var(--status-progressing-text)"
        stroke="var(--background)"
        strokeWidth="1.5"
      />
    </svg>
  )
}

export function IncidentReplay({
  namespace,
  application,
  project = "default",
  initialCaseId = "",
  client,
}: IncidentReplayProps) {
  const resolved = useMemo(
    () => client ?? createPromiseClient(PaprikaService, createTransport()),
    [client]
  )

  const [mode, setMode] = useState<ReplayMode>(ReplayMode.KNOWN_THEN)
  const [playheadMs, setPlayheadMs] = useState<bigint>(BigInt(0))
  const [isPlaying, setIsPlaying] = useState<boolean>(false) // ALWAYS paused initially!
  const [data, setData] = useState<GetIncidentReplayResponse | null>(null)
  const [selectedRecordId, setSelectedRecordId] = useState<string>("")
  const [loading, setLoading] = useState<boolean>(true)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false
    async function load() {
      try {
        const res = await resolved.getIncidentReplay(
          new GetIncidentReplayRequest({
            namespace,
            application,
            project,
            caseId: initialCaseId,
            mode,
            playheadUnixMs: playheadMs,
          })
        )
        if (cancelled) return
        setData(res)
        if (playheadMs === BigInt(0) && res.playheadUnixMs > BigInt(0)) {
          setPlayheadMs(res.playheadUnixMs)
        }
        setSelectedRecordId((prev) =>
          prev && res.visibleRecords.some((r) => r.record?.recordId === prev)
            ? prev
            : res.selectedRecordId || res.visibleRecords[0]?.record?.recordId || ""
        )
        setError(null)
      } catch (err) {
        if (!cancelled) {
          setError(
            err instanceof Error ? err.message : "Failed to load incident replay"
          )
        }
      } finally {
        if (!cancelled) setLoading(false)
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [resolved, namespace, application, project, initialCaseId, mode, playheadMs])

  const seekPoints = useMemo(
    () => (data?.seekTimestampsUnixMs ?? []).map((t) => BigInt(t)),
    [data]
  )
  const currentSeekIdx = useMemo(() => {
    if (seekPoints.length === 0) return 0
    const activeMs = playheadMs > BigInt(0) ? playheadMs : data?.playheadUnixMs ?? BigInt(0)
    let best = 0
    for (let i = 0; i < seekPoints.length; i++) {
      if (seekPoints[i] <= activeMs) best = i
    }
    return best
  }, [seekPoints, playheadMs, data])

  // Discrete stepping timer when operator explicitly presses Play (never auto-starts,
  // steps strictly across real seek timestamps without interpolating numeric values).
  useEffect(() => {
    if (!isPlaying || seekPoints.length <= 1) return
    const timer = window.setInterval(() => {
      setPlayheadMs((cur) => {
        const idx = seekPoints.findIndex((t) => t > cur)
        if (idx === -1) {
          setIsPlaying(false)
          return cur
        }
        return seekPoints[idx]
      })
    }, 1200)
    return () => window.clearInterval(timer)
  }, [isPlaying, seekPoints])

  const stepPrev = () => {
    setIsPlaying(false)
    if (currentSeekIdx > 0) {
      setPlayheadMs(seekPoints[currentSeekIdx - 1])
    }
  }

  const stepNext = () => {
    setIsPlaying(false)
    if (currentSeekIdx < seekPoints.length - 1) {
      setPlayheadMs(seekPoints[currentSeekIdx + 1])
    }
  }

  const visibleRecords: EvaluatedReplayRecord[] = data?.visibleRecords ?? []
  const selectedEv =
    visibleRecords.find((r) => r.record?.recordId === selectedRecordId) ??
    visibleRecords[visibleRecords.length - 1]
  const selectedRec = selectedEv?.record

  const activePlayhead =
    playheadMs > BigInt(0) ? playheadMs : data?.playheadUnixMs ?? BigInt(0)

  return (
    <Blueprint>
      <BoardHeader
        title="Incident replay"
        meta={`${namespace}/${application} · paused-first`}
      />

      <div className="px-3.5 py-3">
        {/* Top bar: Mode toggle + Paused-first Transport + Discrete Step Controls */}
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-rule pb-3">
          <div className="min-w-0">
            <p className="font-mono text-meta text-neutral-700">
              Scope:{" "}
              {data?.scopeLabel || `${application} / ${namespace}`}
              {data && data.state === DataState.OK
                ? `, [${formatHHMM(data.windowStartUnixMs)}, ${formatHHMM(data.windowEndExclusiveUnixMs)}) UTC`
                : ""}
            </p>
            <p className="mt-0.5 font-mono text-kicker text-neutral-600">
              Read-only capture replay · occurrence, collector observation, and
              Paprika receipt clocks stay separate
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {/* Mode radio group */}
            <fieldset
              aria-label="Replay mode"
              className="inline-flex items-center gap-3 border border-rule bg-inset/50 px-2.5 py-1 font-mono text-meta"
            >
              <label
                className={cn(
                  "inline-flex items-center gap-1.5",
                  data && !data.knownThenAvailable
                    ? "cursor-not-allowed opacity-50"
                    : "cursor-pointer"
                )}
              >
                <input
                  type="radio"
                  name="incident-replay-mode"
                  value="known_then"
                  checked={mode === ReplayMode.KNOWN_THEN}
                  disabled={Boolean(data && !data.knownThenAvailable)}
                  onChange={() => {
                    setIsPlaying(false)
                    setMode(ReplayMode.KNOWN_THEN)
                  }}
                  className="accent-primary"
                />
                Known then
              </label>
              <label className="inline-flex cursor-pointer items-center gap-1.5">
                <input
                  type="radio"
                  name="incident-replay-mode"
                  value="event_history"
                  checked={mode === ReplayMode.EVENT_HISTORY}
                  onChange={() => {
                    setIsPlaying(false)
                    setMode(ReplayMode.EVENT_HISTORY)
                  }}
                  className="accent-primary"
                />
                Event history
              </label>
            </fieldset>

            {/* Transport controls */}
            {data && data.state === DataState.OK ? (
              <div className="flex flex-wrap items-center gap-1.5">
                <button
                  type="button"
                  onClick={() => setIsPlaying((v) => !v)}
                  aria-label={isPlaying ? "Pause replay" : "Play discrete replay steps"}
                  className="inline-flex items-center gap-1.5 border border-primary bg-primary px-3 py-1.5 font-mono text-meta font-medium text-primary-foreground hover:bg-primary/90"
                >
                  <span>
                    {isPlaying ? "Playing" : "Paused"} ·{" "}
                    {formatHHMMSS(activePlayhead)} UTC
                  </span>
                  {isPlaying ? (
                    <Pause className="size-3.5" />
                  ) : (
                    <Play className="size-3.5" />
                  )}
                </button>
                <button
                  type="button"
                  onClick={stepPrev}
                  disabled={currentSeekIdx <= 0}
                  className="inline-flex items-center gap-1 border border-rule-strong bg-card px-2.5 py-1.5 font-mono text-meta text-neutral-800 hover:bg-inset disabled:opacity-45"
                >
                  <ChevronLeft className="size-3.5" />
                  Previous event
                </button>
                <button
                  type="button"
                  onClick={stepNext}
                  disabled={currentSeekIdx >= seekPoints.length - 1}
                  className="inline-flex items-center gap-1 border border-rule-strong bg-card px-2.5 py-1.5 font-mono text-meta text-neutral-800 hover:bg-inset disabled:opacity-45"
                >
                  Next event
                  <ChevronRight className="size-3.5" />
                </button>
              </div>
            ) : null}
          </div>
        </div>

        {loading ? (
          <p role="status" className="py-6 text-reason text-muted-foreground">
            Loading captured incident timeline…
          </p>
        ) : error ? (
          <p role="alert" className="py-6 text-reason text-status-failed-text">
            {error}
          </p>
        ) : !data || data.state !== DataState.OK ? (
          <div className="mt-3 border border-rule bg-inset/40 px-4 py-5 text-note text-neutral-700">
            <p className="font-semibold text-foreground">
              Immutable capture required for incident replay
            </p>
            <p className="mt-1">
              {data?.unavailableReason ||
                "Save an investigation casebook capture first so replay has explicit capture ownership and Paprika receipt timestamps."}
            </p>
            <p className="mt-2">
              <Link
                href={`/dashboard/application/?namespace=${encodeURIComponent(namespace)}&name=${encodeURIComponent(application)}&tab=casebook`}
                className="font-mono text-meta font-medium text-primary underline"
              >
                Open Saved Investigation Casebook
              </Link>
            </p>
          </div>
        ) : (
          <>
            {!data.knownThenAvailable && data.knownThenDisabledReason ? (
              <div
                role="status"
                className="mt-3 flex items-start gap-2 border border-status-degraded-line/60 bg-status-degraded-fill px-3 py-2 text-note text-neutral-800"
              >
                <AlertTriangle className="mt-0.5 size-4 shrink-0 text-degraded" />
                <span>{data.knownThenDisabledReason}</span>
              </div>
            ) : null}

            {/* Primary 2-column F01 working surface */}
            <div className="mt-3.5 grid grid-cols-1 gap-4 lg:grid-cols-12">
              {/* Left timeline column */}
              <div className="flex flex-col gap-3.5 lg:col-span-8">
                <div className="border border-rule bg-card">
                  <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule px-3.5 py-2">
                    <span className="text-kicker font-semibold text-neutral-900">
                      Replay timeline
                    </span>
                    <span className="font-mono text-kicker text-neutral-600">
                      {modeLabel(data.effectiveMode)} ·{" "}
                      {data.visibleRecords.length} visible
                      {data.hiddenFutureCount > 0
                        ? ` · ${data.hiddenFutureCount} after playhead`
                        : ""}
                    </span>
                  </div>

                  <div className="p-3">
                    <ReplayTimelineSVG
                      data={data}
                      selectedRecordId={selectedRec?.recordId ?? ""}
                      onSelectRecord={setSelectedRecordId}
                    />

                    {/* Keyboard-accessible non-drag playhead scrubber */}
                    {seekPoints.length > 1 ? (
                      <div className="mt-3 flex flex-wrap items-center gap-3 border-t border-rule-soft pt-2.5">
                        <label
                          htmlFor="replay-playhead-slider"
                          className="font-mono text-kicker text-neutral-600"
                        >
                          Seek step ({currentSeekIdx + 1}/{seekPoints.length})
                        </label>
                        <input
                          id="replay-playhead-slider"
                          type="range"
                          min={0}
                          max={seekPoints.length - 1}
                          step={1}
                          value={currentSeekIdx}
                          aria-label="Replay playhead time"
                          aria-valuetext={`${formatHHMMSS(activePlayhead)} UTC`}
                          onChange={(e) => {
                            setIsPlaying(false)
                            const nextIdx = Number(e.target.value)
                            if (seekPoints[nextIdx] !== undefined) {
                              setPlayheadMs(seekPoints[nextIdx])
                            }
                          }}
                          className="min-w-0 flex-1 accent-primary"
                        />
                        <span className="font-mono text-kicker tabular-nums text-neutral-700">
                          {formatHHMMSS(activePlayhead)} UTC
                        </span>
                      </div>
                    ) : null}

                    {/* Legend strip matching f01u.png */}
                    <div className="mt-3 flex flex-wrap items-center gap-4 border-t border-rule-soft pt-2.5 font-mono text-kicker text-neutral-700">
                      <span className="inline-flex items-center gap-1.5">
                        <XCircle className="size-3.5 text-status-failed-text" />
                        Failure (event)
                      </span>
                      <span className="inline-flex items-center gap-1.5">
                        <CheckCircle2 className="size-3.5 text-status-healthy-text" />
                        Observed (collector)
                      </span>
                      <span className="inline-flex items-center gap-1.5">
                        <Clock className="size-3.5 text-degraded" />
                        Received (Paprika)
                      </span>
                      <span className="inline-flex items-center gap-1.5">
                        <span className="inline-block size-3 rounded-full border border-neutral-500" />
                        Unknown / not checked
                      </span>
                    </div>
                  </div>
                </div>

                {/* Keyboard-selectable visible events ledger (desktop + 390px mobile) */}
                <div className="border border-rule bg-card">
                  <div className="border-b border-rule px-3.5 py-2">
                    <span className="text-kicker font-semibold text-neutral-900">
                      Visible captured records ({visibleRecords.length})
                    </span>
                  </div>
                  {visibleRecords.length === 0 ? (
                    <p className="px-3.5 py-3 text-note text-muted-foreground">
                      No captured records were available in Paprika at or before{" "}
                      {formatHHMMSS(activePlayhead)} UTC. Step forward to{" "}
                      <strong>Next event</strong> or switch to{" "}
                      <strong>Event history</strong>.
                    </p>
                  ) : (
                    <ul className="divide-y divide-rule-soft">
                      {visibleRecords.map((ev) => {
                        const r = ev.record
                        if (!r) return null
                        const isSel = r.recordId === selectedRec?.recordId
                        return (
                          <li key={r.recordId}>
                            <button
                              type="button"
                              onClick={() => setSelectedRecordId(r.recordId)}
                              className={cn(
                                "flex w-full flex-wrap items-center justify-between gap-2 px-3.5 py-2 text-left transition-colors",
                                isSel
                                  ? "bg-primary/8 shadow-[inset_3px_0_0_0_var(--color-primary)]"
                                  : "hover:bg-inset/50"
                              )}
                            >
                              <div className="min-w-0">
                                <span className="text-kicker text-neutral-500">
                                  {trackLabel(r.track)}
                                </span>
                                <p className="text-note font-semibold text-foreground">
                                  {r.title}
                                </p>
                              </div>
                              <div className="flex flex-wrap items-center gap-2 font-mono text-kicker tabular-nums text-neutral-700">
                                <span>Occ {formatHHMMSS(r.occurredAtUnixMs)}</span>
                                <span>
                                  Recv {formatHHMMSS(r.paprikaReceivedAtUnixMs)}
                                </span>
                                {ev.lateArrival && ev.lateArrivalLabel ? (
                                  <StatusPill
                                    tone="degraded"
                                    label={ev.lateArrivalLabel}
                                  />
                                ) : null}
                              </div>
                            </button>
                          </li>
                        )
                      })}
                    </ul>
                  )}
                </div>
              </div>

              {/* Right inspector rail */}
              <div className="flex flex-col gap-3.5 lg:col-span-4">
                {/* Selected event three-clock inspector */}
                <div className="border border-rule bg-card">
                  <div className="flex items-start gap-2.5 border-b border-rule px-3.5 py-2.5">
                    <XCircle
                      className={cn(
                        "mt-0.5 size-4 shrink-0",
                        selectedRec?.status === ReplayEventStatus.FAILURE
                          ? "text-status-failed-text"
                          : "text-primary"
                      )}
                    />
                    <div className="min-w-0">
                      <h3 className="text-note font-semibold text-foreground">
                        {selectedRec?.title || "No record visible at playhead"}
                      </h3>
                      <p className="truncate font-mono text-kicker text-neutral-600">
                        {data.scopeLabel.replaceAll(" / ", " · ")}
                      </p>
                    </div>
                  </div>

                  {selectedRec ? (
                    <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1.5 px-3.5 py-3 text-note">
                      <dt className="font-medium text-neutral-600">Event</dt>
                      <dd className="text-right font-medium text-foreground">
                        {selectedRec.title}
                      </dd>

                      <dt className="font-medium text-neutral-600">Occurred</dt>
                      <dd className="text-right font-mono text-meta tabular-nums text-foreground">
                        {formatHHMMSS(selectedRec.occurredAtUnixMs)} UTC
                      </dd>

                      <dt className="font-medium text-neutral-600">
                        Collector observed
                      </dt>
                      <dd className="text-right font-mono text-meta tabular-nums text-foreground">
                        {selectedRec.collectorObservedAtUnixMs > BigInt(0)
                          ? `${formatHHMMSS(selectedRec.collectorObservedAtUnixMs)} UTC`
                          : "Not recorded"}
                      </dd>

                      <dt className="font-medium text-neutral-600">
                        Paprika received
                      </dt>
                      <dd className="text-right font-mono text-meta tabular-nums text-foreground">
                        {selectedRec.paprikaReceivedAtUnixMs > BigInt(0)
                          ? `${formatHHMMSS(selectedRec.paprikaReceivedAtUnixMs)} UTC`
                          : "Not recorded"}
                      </dd>

                      {selectedEv?.lateArrival && selectedEv.lateArrivalLabel ? (
                        <>
                          <dt className="font-medium text-neutral-600">
                            Arrival lag
                          </dt>
                          <dd className="text-right font-mono text-kicker font-medium text-degraded">
                            {selectedEv.lateArrivalLabel}
                          </dd>
                        </>
                      ) : null}
                    </dl>
                  ) : (
                    <p className="px-3.5 py-3 text-note text-muted-foreground">
                      Advance the playhead past an event&apos;s Paprika receipt
                      time to inspect its three timestamps.
                    </p>
                  )}
                </div>

                {/* EVENT CONTEXT */}
                <div className="border border-rule bg-card">
                  <div className="border-b border-rule px-3.5 py-2">
                    <span className="text-kicker font-semibold text-neutral-900">
                      Event context
                    </span>
                  </div>
                  <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1.5 px-3.5 py-3 text-note">
                    <dt className="font-medium text-neutral-600">Scope</dt>
                    <dd className="text-right font-mono text-meta text-foreground">
                      {data.scopeLabel}
                    </dd>

                    <dt className="font-medium text-neutral-600">Window</dt>
                    <dd className="text-right font-mono text-meta tabular-nums text-foreground">
                      [{formatHHMM(data.windowStartUnixMs)},{" "}
                      {formatHHMM(data.windowEndExclusiveUnixMs)}) UTC
                    </dd>

                    <dt className="font-medium text-neutral-600">Replay mode</dt>
                    <dd className="text-right font-mono text-meta text-foreground">
                      {modeLabel(data.effectiveMode)}
                    </dd>
                  </dl>
                </div>

                {/* SCHEMATIC */}
                <ReplaySchematic nodes={data.schematicNodes} />

                {/* NOTE */}
                <div className="border border-rule bg-card">
                  <div className="border-b border-rule px-3.5 py-2">
                    <span className="text-kicker font-semibold text-neutral-900">
                      Note
                    </span>
                  </div>
                  <div className="space-y-1.5 px-3.5 py-3 text-note text-neutral-700">
                    {data.retrospectiveNotes.map((note, idx) => (
                      <p key={idx} className="font-medium text-neutral-900">
                        {note}
                      </p>
                    ))}
                    <p>{data.scopeNotice}</p>
                    <p className="font-mono text-kicker text-neutral-600">
                      {data.noSmoothingNotice}
                    </p>
                  </div>
                </div>
              </div>
            </div>
          </>
        )}
      </div>
    </Blueprint>
  )
}
