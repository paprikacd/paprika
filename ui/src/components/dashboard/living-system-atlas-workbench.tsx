"use client"

import Link from "next/link"
import { useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type {
  AtlasDependencyEdge,
  AtlasServiceNode,
  TemporalSystemAtlas,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import type { StatusTone } from "@/lib/status-tone"

interface LivingSystemAtlasWorkbenchProps {
  namespace: string
  project: string
}

function telemetryTone(state: string): StatusTone {
  switch (state) {
    case "observed":
      return "healthy"
    case "partial":
      return "degraded"
    case "unknown":
      return "missing"
    default:
      return "pending"
  }
}

export function LivingSystemAtlasWorkbench({ namespace, project }: LivingSystemAtlasWorkbenchProps) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const [mode, setMode] = useState<"observed" | "historical" | "scenario">("observed")
  const [timeLabel, setTimeLabel] = useState<string>("")
  const [selectedServiceId, setSelectedServiceId] = useState<string>("")
  const [selectedEdgeId, setSelectedEdgeId] = useState<string>("")
  const [viewMode, setViewMode] = useState<"map" | "table">(() =>
    typeof window !== "undefined" && window.innerWidth < 768 ? "table" : "map"
  )
  const [atlas, setAtlas] = useState<TemporalSystemAtlas | null>(null)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    let cancelled = false
    async function load() {
      try {
        const res = await client.getTemporalSystemAtlas({
          namespace,
          project,
          incidentCaseId: "",
          mode,
          selectedTimeLabel: timeLabel,
          selectedIdentityId: selectedServiceId,
        })
        if (!cancelled && res.atlas) {
          setAtlas(res.atlas)
          if (!selectedServiceId && res.atlas.selectedIdentityId) {
            setSelectedServiceId(res.atlas.selectedIdentityId)
          }
        }
        if (!cancelled) setErrorBanner(null)
      } catch (err) {
        if (!cancelled) {
          setErrorBanner(err instanceof Error ? err.message : "Failed to load temporal system atlas")
        }
      } finally {
        if (!cancelled) setLoading(false)
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [client, namespace, project, mode, timeLabel, selectedServiceId])

  const selectedNode: AtlasServiceNode | null = useMemo(
    () => atlas?.nodes.find((n) => n.serviceId === selectedServiceId) ?? atlas?.nodes[0] ?? null,
    [atlas, selectedServiceId]
  )

  const selectedEdge: AtlasDependencyEdge | null = useMemo(
    () => atlas?.edges.find((e) => e.edgeId === selectedEdgeId) ?? atlas?.edges[0] ?? null,
    [atlas, selectedEdgeId]
  )

  return (
    <div className="space-y-4">
      <Blueprint>
        <BoardHeader
          title="Living system atlas"
          meta={
            atlas
              ? `${atlas.incidentCaseId || "Live fleet"} · ${atlas.scope?.environment || namespace || "fleet"} / ${atlas.scope?.cluster || "in-cluster"}`
              : `${namespace || "fleet"} / ${project || "all projects"}`
          }
        />
        <div className="space-y-3 p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap gap-1.5" role="tablist" aria-label="Atlas observation mode">
              {(["observed", "historical", "scenario"] as const).map((m) => (
                <button
                  key={m}
                  type="button"
                  role="tab"
                  aria-selected={mode === m}
                  onClick={() => setMode(m)}
                  className={`border px-3 py-1.5 font-mono text-label ${
                    mode === m
                      ? "border-primary bg-primary/10 font-semibold text-foreground"
                      : "border-rule bg-card text-neutral-600 hover:text-foreground"
                  }`}
                >
                  {m}
                </button>
              ))}
            </div>
            <div className="flex flex-wrap gap-1.5" role="group" aria-label="Atlas display mode">
              <button
                type="button"
                aria-pressed={viewMode === "map"}
                onClick={() => setViewMode("map")}
                className={`border px-2.5 py-1.5 font-mono text-label ${
                  viewMode === "map" ? "border-primary bg-primary/10 font-semibold text-foreground" : "border-rule bg-card text-neutral-600"
                }`}
              >
                Spatial atlas
              </button>
              <button
                type="button"
                aria-pressed={viewMode === "table"}
                onClick={() => setViewMode("table")}
                className={`border px-2.5 py-1.5 font-mono text-label ${
                  viewMode === "table" ? "border-primary bg-primary/10 font-semibold text-foreground" : "border-rule bg-card text-neutral-600"
                }`}
              >
                Relationship table
              </button>
            </div>
          </div>

          {atlas?.hypotheticalOverlay ? (
            <div role="status" className="border border-status-missing-line bg-status-missing-fill px-3 py-2 text-note text-status-missing-text">
              <span className="font-semibold">Hypothetical scenario overlay: </span>
              {atlas.scenarioBoundaryNote}
            </div>
          ) : null}

          {errorBanner ? (
            <div role="alert" className="border border-status-failed-line bg-status-failed-fill px-3 py-2 text-note text-status-failed-text">
              {errorBanner}
            </div>
          ) : null}
        </div>
      </Blueprint>

      {loading || !atlas ? (
        <div className="h-48 animate-pulse border border-rule bg-inset" />
      ) : (
        <>
          <Blueprint>
            <BoardHeader
              title={atlas.headline}
              meta={`${atlas.mode === "live" ? "Live" : atlas.mode} · ${atlas.selectedTimeLabel} UTC · ${atlas.nodes.length} services · ${atlas.edges.length} links`}
            />
            <div className="space-y-4 p-4">
              <p className="font-mono text-note text-neutral-600">{atlas.coverageNote}</p>
              {/* Historical Time Lens bar preserving spatial orientation & selected identity */}
              <section aria-label="Historical time lens" className="space-y-2 border border-rule bg-inset/50 p-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <p className="text-label font-semibold text-steel-700">
                    Historical time lens (preserves spatial coordinates &amp; selected service)
                  </p>
                  <span className="font-mono text-meta text-neutral-600">
                    Selected: {selectedNode?.name ?? atlas.selectedIdentityId} · {atlas.selectedTimeLabel} UTC
                  </span>
                </div>
                <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
                  {atlas.timeMarkers.map((tm) => {
                    const isSelected = atlas.selectedTimeLabel === tm.timeLabel
                    return (
                      <button
                        key={tm.markerId}
                        type="button"
                        aria-pressed={isSelected}
                        onClick={() => {
                          setMode("historical")
                          setTimeLabel(tm.timeLabel)
                        }}
                        className={`border p-2.5 text-left transition-colors focus:outline-2 focus:outline-primary ${
                          isSelected ? "border-primary bg-card font-semibold" : "border-rule bg-card/60 hover:bg-card"
                        }`}
                      >
                        <span className="block font-mono text-note text-steel-700">{tm.timeLabel} UTC</span>
                        <span className="block text-note text-foreground">{tm.title}</span>
                        <span className="block text-meta font-normal text-neutral-600">{tm.detail}</span>
                      </button>
                    )
                  })}
                </div>
              </section>

              <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_320px]">
                <div className="min-w-0 space-y-3">
                  {viewMode === "map" ? (
                    atlas.nodes.length > 0 ? (
                      <div className="overflow-x-auto border border-rule bg-card p-2">
                        <AtlasTopologySVG
                          nodes={atlas.nodes}
                          edges={atlas.edges}
                          selectedServiceId={selectedNode?.serviceId ?? ""}
                          selectedEdgeId={selectedEdge?.edgeId ?? ""}
                          onSelectService={setSelectedServiceId}
                          onSelectEdge={setSelectedEdgeId}
                        />
                      </div>
                    ) : (
                      <div className="border border-rule bg-card p-6 text-center text-note text-neutral-600">
                        No live applications or clusters observed in this scope yet.
                      </div>
                    )
                  ) : null}

                  {/* Equivalent accessible ordered relationship table */}
                  <section aria-label="Ordered dependency relationships" className="border border-rule bg-card p-3">
                    <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule pb-2">
                      <h2 className="text-label font-semibold text-steel-700">
                        Ordered service relationships ({atlas.edges.length})
                      </h2>
                      <div className="flex flex-wrap gap-2 font-mono text-meta text-neutral-600">
                        <span>─── Observed call (solid)</span>
                        <span>- - - Declared dependency (dashed)</span>
                        <span>· · · Inferred impact (dotted)</span>
                      </div>
                    </div>
                    <div className="mt-2 overflow-x-auto">
                      <table className="w-full border-collapse text-left text-note">
                        <thead>
                          <tr className="border-b border-rule font-mono text-meta text-neutral-600">
                            <th className="py-1.5 pr-3">Path</th>
                            <th className="py-1.5 pr-3">Kind / Style</th>
                            <th className="py-1.5 pr-3">Telemetry</th>
                            <th className="py-1.5">Coverage / Source</th>
                          </tr>
                        </thead>
                        <tbody>
                          {atlas.edges.map((e) => {
                            const isSelected = selectedEdge?.edgeId === e.edgeId
                            return (
                              <tr
                                key={e.edgeId}
                                className={`border-b border-rule/50 ${isSelected ? "bg-primary/5" : ""}`}
                              >
                                <td className="py-1.5 pr-3">
                                  <button
                                    type="button"
                                    onClick={() => setSelectedEdgeId(e.edgeId)}
                                    className="font-mono text-left font-semibold text-foreground underline-offset-2 hover:underline focus:outline-2 focus:outline-primary"
                                  >
                                    {e.fromServiceId.replace("svc-", "")} → {e.toServiceId.replace("svc-", "")}
                                  </button>
                                </td>
                                <td className="py-1.5 pr-3 font-mono text-meta">
                                  {e.kind.replace("_", " ")} ({e.lineStyle})
                                </td>
                                <td className="py-1.5 pr-3">
                                  <StatusPill tone={telemetryTone(e.telemetryState)} label={e.telemetryState} />
                                </td>
                                <td className="py-1.5 text-meta text-neutral-700">{e.coverageSummary}</td>
                              </tr>
                            )
                          })}
                        </tbody>
                      </table>
                    </div>
                  </section>
                </div>

                {/* Right inspector retaining incident scope */}
                <aside aria-label="Atlas path and service inspector" className="min-w-0 space-y-3">
                  {selectedNode ? (
                    <div className="space-y-2 border border-rule bg-card p-3 text-note">
                      <div className="flex items-center justify-between gap-2">
                        <p className="text-label font-semibold text-steel-700">
                          Service · {selectedNode.domainGroup}
                        </p>
                        <StatusPill tone={telemetryTone(selectedNode.telemetryState)} label={selectedNode.telemetryState} />
                      </div>
                      <h3 className="font-cond text-base font-semibold text-foreground">{selectedNode.name}</h3>
                      <p className="font-mono text-meta text-neutral-600">
                        Owner: {selectedNode.ownerTeam} · Rev: {selectedNode.activeRevision || "—"}
                      </p>
                      <p className="font-mono text-note font-semibold text-steel-800">{selectedNode.primaryReading}</p>
                      {selectedNode.telemetryNote ? (
                        <p className="border border-status-degraded-line bg-status-degraded-fill p-2 text-meta text-status-degraded-text">
                          {selectedNode.telemetryNote}
                        </p>
                      ) : null}
                      {selectedNode.cohorts.length > 0 ? (
                        <div className="space-y-1.5 border-t border-rule pt-2">
                          <p className="text-meta font-semibold text-neutral-600">
                            Revision cohorts ({atlas.selectedTimeLabel} UTC)
                          </p>
                          {selectedNode.cohorts.map((ch) => (
                            <div key={`${ch.cohort}-${ch.revision}`} className="border border-rule bg-inset/40 p-2 font-mono text-meta">
                              <div className="font-semibold text-foreground">
                                {ch.cohort} {ch.revision} · {ch.trafficPct}%
                              </div>
                              <div>
                                p95 {ch.latencyP95} {ch.latencyUnit} · 5xx {ch.errorRate5xx}
                                {ch.errorRateUnit}
                              </div>
                              <div className="text-neutral-600">{ch.waitSummary || ch.poolSummary}</div>
                            </div>
                          ))}
                        </div>
                      ) : null}
                    </div>
                  ) : null}

                  {selectedEdge ? (
                    <div className="space-y-1.5 border border-rule bg-card p-3 text-note">
                      <p className="text-label font-semibold text-steel-700">
                        Selected path evidence
                      </p>
                      <p className="font-semibold text-foreground">{selectedEdge.label}</p>
                      <p className="font-mono text-meta text-neutral-600">
                        Style: {selectedEdge.lineStyle} · Kind: {selectedEdge.kind.replace("_", " ")}
                      </p>
                      <p className="font-mono text-meta text-neutral-600">Source: {selectedEdge.sourceIdentity}</p>
                      <p className="font-mono text-meta text-neutral-600">Window: {selectedEdge.windowSummary}</p>
                      <p className="font-mono text-meta text-neutral-600">Cohort: {selectedEdge.cohortScope}</p>
                      <p className="text-meta text-neutral-700">{selectedEdge.coverageSummary}</p>
                      <div className="flex flex-wrap gap-2 pt-1">
                        <Link
                          href="/dashboard/pipelines/intelligence/"
                          className="border border-rule bg-inset px-2.5 py-1 font-mono text-meta text-foreground hover:bg-card"
                        >
                          Open incident cases →
                        </Link>
                        <Link
                          href="/dashboard/pipelines/intelligence/recovery/"
                          className="border border-rule bg-inset px-2.5 py-1 font-mono text-meta text-foreground hover:bg-card"
                        >
                          Rehearse recovery →
                        </Link>
                      </div>
                    </div>
                  ) : null}

                  <div className="space-y-1 border border-rule bg-inset/50 p-3 text-meta text-neutral-700">
                    <p className="font-semibold text-foreground">Atlas invariants</p>
                    <p>{atlas.workflowBoundaryNote}</p>
                    <p>{atlas.missingTelemetryNotice}</p>
                  </div>
                </aside>
              </div>
            </div>
          </Blueprint>
        </>
      )}
    </div>
  )
}

function AtlasTopologySVG({
  nodes,
  edges,
  selectedServiceId,
  selectedEdgeId,
  onSelectService,
  onSelectEdge,
}: {
  nodes: AtlasServiceNode[]
  edges: AtlasDependencyEdge[]
  selectedServiceId: string
  selectedEdgeId: string
  onSelectService: (id: string) => void
  onSelectEdge: (id: string) => void
}) {
  const nodeMap = useMemo(() => {
    const m = new Map<string, AtlasServiceNode>()
    for (const n of nodes) m.set(n.serviceId, n)
    return m
  }, [nodes])

  const cardW = 132
  const cardH = 54

  return (
    <svg
      viewBox="0 0 860 365"
      role="img"
      aria-label="Living system service dependency atlas"
      className="h-auto w-full min-w-[680px] bg-inset/20"
    >
      {/* Domain boundary lanes */}
      <rect x={8} y={10} width={298} height={240} rx={4} fill="none" stroke="var(--ahead)" strokeDasharray="3 3" />
      <text x={16} y={24} fontSize={9} fontFamily="var(--font-mono)" fill="var(--foreground)">Edge, traffic</text>
      <rect x={314} y={10} width={366} height={240} rx={4} fill="none" stroke="var(--ahead)" strokeDasharray="3 3" />
      <text x={322} y={24} fontSize={9} fontFamily="var(--font-mono)" fill="var(--foreground)">Commerce, business services</text>
      <rect x={688} y={10} width={162} height={340} rx={4} fill="none" stroke="var(--ahead)" strokeDasharray="3 3" />
      <text x={696} y={24} fontSize={9} fontFamily="var(--font-mono)" fill="var(--foreground)">Data, state</text>
      <rect x={314} y={260} width={366} height={90} rx={4} fill="none" stroke="var(--ahead)" strokeDasharray="3 3" />
      <text x={322} y={274} fontSize={9} fontFamily="var(--font-mono)" fill="var(--foreground)">Platform, foundation</text>

      {edges.map((e) => {
        const from = nodeMap.get(e.fromServiceId)
        const to = nodeMap.get(e.toServiceId)
        if (!from || !to) return null
        const x1 = from.x + cardW / 2
        const y1 = from.y + cardH / 2
        const x2 = to.x + cardW / 2
        const y2 = to.y + cardH / 2
        const isSelected = e.edgeId === selectedEdgeId
        const stroke =
          e.kind === "inferred_impact" ? "var(--status-missing-text)" : e.telemetryState === "unknown" ? "var(--status-degraded-text)" : "var(--status-progressing-text)"
        const dash = e.lineStyle === "dashed" ? "6 4" : e.lineStyle === "dotted" ? "2 4" : undefined
        return (
          <line
            key={e.edgeId}
            x1={x1}
            y1={y1}
            x2={x2}
            y2={y2}
            stroke={stroke}
            strokeWidth={isSelected ? 2.6 : 1.4}
            strokeDasharray={dash}
            className="cursor-pointer"
            onClick={() => onSelectEdge(e.edgeId)}
          />
        )
      })}

      {nodes.map((n) => {
        const isSelected = n.serviceId === selectedServiceId
        const isUnknown = n.telemetryState === "unknown"
        const border = isSelected ? "var(--status-progressing-text)" : isUnknown ? "var(--status-degraded-text)" : "var(--ahead)"
        const fill = isSelected ? "var(--status-progressing-fill)" : isUnknown ? "var(--status-degraded-fill)" : "var(--card)"
        return (
          <g
            key={n.serviceId}
            transform={`translate(${n.x}, ${n.y})`}
            role="button"
            tabIndex={0}
            aria-label={`${n.name} (${n.telemetryState}): ${n.primaryReading}`}
            aria-pressed={isSelected}
            className="cursor-pointer focus:outline-none"
            onClick={() => onSelectService(n.serviceId)}
            onKeyDown={(e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault()
                onSelectService(n.serviceId)
              }
            }}
          >
            <rect
              width={cardW}
              height={cardH}
              rx={3}
              fill={fill}
              stroke={border}
              strokeWidth={isSelected ? 2 : 1.2}
              strokeDasharray={isUnknown ? "4 3" : undefined}
            />
            <text x={8} y={18} fontSize={10.5} fontWeight="700" fill="var(--foreground)">
              {n.name}
            </text>
            <text x={8} y={33} fontSize={8.5} fontFamily="var(--font-mono)" fill="var(--foreground)">
              {n.ownerTeam}
            </text>
            <text x={8} y={46} fontSize={8.5} fontFamily="var(--font-mono)" fill={isUnknown ? "var(--status-degraded-text)" : "var(--status-progressing-text)"}>
              {n.primaryReading.slice(0, 22)}
            </text>
          </g>
        )
      })}
    </svg>
  )
}
