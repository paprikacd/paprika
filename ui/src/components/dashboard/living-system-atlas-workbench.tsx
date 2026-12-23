"use client"

import Link from "next/link"
import { useCallback, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type { AtlasDependencyEdge, AtlasServiceNode } from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { LineRule } from "@/components/line/line-link"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Facts, Section } from "@/components/line/section"
import { consoleButtonClass } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

import { atlasPart, atlasStops, heardWords, kindWords } from "./atlas-model"
import { FlowTrack } from "./flow-track"
import { Id, Notice, plainFacts, TABLE_CELL, TABLE_HEAD } from "./page-bits"
import { ReadState, useRead } from "./use-read"

type Mode = "observed" | "historical" | "scenario"

/** What talks to what, how that is known, and what each part last said. */
export function LivingSystemAtlasWorkbench({
  namespace,
  project,
}: {
  namespace: string
  project: string
}) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const [mode, setMode] = useState<Mode>("observed")
  const [timeLabel, setTimeLabel] = useState("")
  const [chosenId, setChosenId] = useState("")
  const [edgeId, setEdgeId] = useState("")
  const [view, setView] = useState<"map" | "table">("map")

  const read = useCallback(
    async () =>
      (
        await client.getTemporalSystemAtlas({
          namespace,
          project,
          incidentCaseId: "",
          mode,
          selectedTimeLabel: timeLabel,
          selectedIdentityId: chosenId,
        })
      ).atlas,
    [client, namespace, project, mode, timeLabel, chosenId]
  )
  const { value: atlas, loading, error, reload } = useRead(read, "Failed to load temporal system atlas")

  if (!atlas) {
    return (
      <>
        <PageHead title="What talks to what" line={false} />
        <ReadState what="the map" loading={loading} error={error} onRetry={() => void reload()} />
      </>
    )
  }

  const modes = (
    <Seg
      label="What the map shows"
      options={[
        { value: "observed", label: "As it is" },
        ...(atlas.timeMarkers.length > 1 ? [{ value: "historical", label: "Earlier" }] : []),
        { value: "scenario", label: "What if" },
      ]}
      value={mode}
      onValueChange={(value) => {
        setMode(value as Mode)
        if (value !== "historical") setTimeLabel("")
      }}
    />
  )

  if (atlas.nodes.length === 0) {
    return (
      <>
        <PageHead title="What talks to what" say="Nothing to draw yet." line={false} />
        <LineState kind="empty" title="The map is empty" className="mt-6">
          Every application and cluster Paprika knows gets a stop here, with what it talks to and
          what it last said. Add an application or a cluster and it shows up by itself.
        </LineState>
      </>
    )
  }

  const node = atlas.nodes.find((item) => item.serviceId === (chosenId || atlas.selectedIdentityId)) ?? atlas.nodes[0]
  const part = atlasPart(atlas.nodes, atlas.edges, node.serviceId)
  const map = atlasStops(part, atlas.edges)
  const names = new Map(atlas.nodes.map((item) => [item.serviceId, item.name]))
  const name = (id: string) => names.get(id) ?? id
  const silent = atlas.nodes.filter((item) => item.telemetryState === "unknown").length
  const at = atlas.timeMarkers.findIndex((item) => item.timeLabel === atlas.selectedTimeLabel)

  return (
    <div>
      <PageHead
        title="What talks to what"
        say={`${plainFacts(atlas.headline)} ${silent === 0 ? "All of them were heard from." : `${silent} ${silent === 1 ? "was" : "were"} not heard from.`}`}
        line={false}
        actions={
          <>
            <Link href="/dashboard/pipelines/intelligence/" className={consoleButtonClass()}>
              Open incidents
            </Link>
            <Link href="/dashboard/pipelines/intelligence/recovery/" className={consoleButtonClass()}>
              Ways out
            </Link>
          </>
        }
      />
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 pt-5">
        {modes}
        <span className="mr-auto text-note text-(--text-secondary)">{plainFacts(atlas.coverageNote)}</span>
        <Seg
          label="Shown as"
          options={[
            { value: "map", label: "Map" },
            { value: "table", label: "Table" },
          ]}
          value={view}
          onValueChange={(value) => setView(value as "map" | "table")}
        />
      </div>
      {atlas.hypotheticalOverlay ? (
        <Notice tone="warn" className="pt-3">
          <b className="font-semibold">This is a what-if.</b> It is not how things are.{" "}
          {atlas.scenarioBoundaryNote}
        </Notice>
      ) : null}
      {error ? (
        <Notice tone="fail" className="pt-3">
          {error}
        </Notice>
      ) : null}

      <div className="mt-3 grid items-start gap-x-10 gap-y-8 xl:grid-cols-[minmax(0,1fr)_300px]">
        <div className="min-w-0">
          {view === "map" ? (
            <>
              <FlowTrack
                stops={map.stops}
                tieOf={map.tieOf}
                selected={node.serviceId}
                onSelect={setChosenId}
                label="What talks to what"
              />
              <p className="pt-3 text-note text-muted-foreground">
                {part.length < atlas.nodes.length
                  ? `${part.length} of ${atlas.nodes.length} are drawn: the chosen one, what it talks to, and what was not heard from. The table has them all. `
                  : ""}
                Between two names, solid was seen, dashed is only written down, dotted is a guess.
              </p>
            </>
          ) : (
            <>
              <LineRule className="mt-2" />
              <TieTable
                edges={atlas.edges}
                name={name}
                selected={edgeId}
                onSelect={(edge) => {
                  setEdgeId(edge.edgeId)
                  setChosenId(edge.fromServiceId)
                }}
              />
            </>
          )}

          {atlas.timeMarkers.length > 1 ? (
            <section aria-label="Go back in time" className="pt-7">
              <h2 className="pb-3 font-cond text-board leading-7 font-semibold">Go back in time</h2>
              <FlowTrack
                stops={atlas.timeMarkers.map((marker, index) => ({
                  id: marker.markerId,
                  label: `${marker.timeLabel} UTC`,
                  after: index === 0 ? [] : [atlas.timeMarkers[index - 1].markerId],
                  state: index === at ? "live" : index < at ? "done" : "next",
                  stateLabel: index === at ? "shown now" : "",
                  note: marker.title,
                }))}
                entry={false}
                selected={atlas.timeMarkers[at]?.markerId ?? null}
                onSelect={(id) => {
                  const marker = atlas.timeMarkers.find((item) => item.markerId === id)
                  if (!marker) return
                  setMode(marker.isSnapshot ? "observed" : "historical")
                  setTimeLabel(marker.isSnapshot ? "" : marker.timeLabel)
                }}
                label="Moments to look at"
              />
              {atlas.timeMarkers[at]?.detail ? (
                <p className="text-note text-(--text-secondary)">{plainFacts(atlas.timeMarkers[at].detail)}</p>
              ) : null}
            </section>
          ) : null}
        </div>

        <Part
          node={node}
          edges={atlas.edges}
          name={name}
          edgeId={edgeId}
          onEdge={setEdgeId}
          notice={atlas.missingTelemetryNotice}
        />
      </div>
    </div>
  )
}

/** One part of the system, and each of its ties with how that tie is known. */
function Part({
  node,
  edges,
  name,
  edgeId,
  onEdge,
  notice,
}: {
  node: AtlasServiceNode
  edges: readonly AtlasDependencyEdge[]
  name: (id: string) => string
  edgeId: string
  onEdge: (id: string) => void
  notice: string
}) {
  const words = heardWords(node.telemetryState)
  const ties = edges.filter(
    (edge) => edge.fromServiceId === node.serviceId || edge.toServiceId === node.serviceId,
  )
  return (
    <Section title={node.name} actions={<StatusPill tone={words.mark} label={words.label} />}>
      <p className="font-cond text-count leading-6 font-semibold">{plainFacts(node.primaryReading)}</p>
      {node.telemetryNote ? (
        <p className="pt-1 text-note text-(--text-secondary)">{node.telemetryNote}</p>
      ) : null}
      <Facts
        className="pt-3"
        items={[
          { label: "Run by", value: node.ownerTeam },
          { label: "Version", value: node.activeRevision ? <Id>{node.activeRevision}</Id> : "Not reported" },
          { label: "Part of", value: node.domainGroup },
          { label: "On", value: node.cluster },
        ].filter((item) => item.value)}
      />
      {node.cohorts.length > 0 ? (
        <ul className="pt-3">
          {node.cohorts.map((cohort) => (
            <li key={`${cohort.cohort}-${cohort.revision}`} className="border-b border-rule py-2 last:border-b-0">
              <span className="flex items-baseline gap-4">
                <b className="mr-auto font-medium">
                  {cohort.cohort}, {cohort.trafficPct}%
                </b>
                {/* The server sends zero when nobody measured it. */}
                <span className="tabular-nums">
                  {cohort.latencyP95 > 0 ? `${cohort.latencyP95} ${cohort.latencyUnit}` : "speed not measured"}
                </span>
              </span>
              <span className="block text-note text-muted-foreground">
                {[
                  cohort.revision,
                  cohort.latencyP95 > 0 ? `${cohort.errorRate5xx}${cohort.errorRateUnit} fail` : "",
                  cohort.waitSummary,
                  cohort.poolSummary,
                ]
                  .filter(Boolean)
                  .join(", ")}
              </span>
            </li>
          ))}
        </ul>
      ) : null}
      <h3 className="pt-5 pb-1 font-cond text-count leading-6 font-semibold">Talks to</h3>
      {ties.length === 0 ? (
        <p className="text-(--text-secondary)">No tie to anything is known.</p>
      ) : (
        <ul>
          {ties.slice(0, 12).map((edge) => {
            const open = edge.edgeId === edgeId
            const other = edge.fromServiceId === node.serviceId ? edge.toServiceId : edge.fromServiceId
            return (
              <li key={edge.edgeId} className="border-b border-rule last:border-b-0">
                <button
                  type="button"
                  aria-expanded={open}
                  onClick={() => onEdge(open ? "" : edge.edgeId)}
                  className="group flex min-h-10 w-full cursor-pointer items-baseline gap-4 py-2 text-left pointer-coarse:min-h-11"
                >
                  <span className="mr-auto min-w-0">
                    <b className="font-medium group-hover:underline">{name(other)}</b>
                    <span className="block text-note text-muted-foreground">{edge.label}</span>
                  </span>
                  <span className="flex-none text-note text-(--text-secondary)">{kindWords(edge.kind)}</span>
                </button>
                {open ? (
                  <Facts
                    className="mb-3 border-l-2 border-line pl-3.5 text-note"
                    items={[
                      { label: "Read from", value: <Id>{edge.sourceIdentity}</Id> },
                      { label: "Between", value: edge.windowSummary },
                      { label: "Covers", value: [edge.cohortScope, plainFacts(edge.coverageSummary)].filter(Boolean).join(", ") },
                    ].filter((item) => item.value)}
                  />
                ) : null}
              </li>
            )
          })}
        </ul>
      )}
      {ties.length > 12 ? (
        <p className="pt-2 text-note text-muted-foreground">And {ties.length - 12} more in the table.</p>
      ) : null}
      <p className="pt-4 text-note text-muted-foreground">{notice}</p>
    </Section>
  )
}

function TieTable({
  edges,
  name,
  selected,
  onSelect,
}: {
  edges: readonly AtlasDependencyEdge[]
  name: (id: string) => string
  selected: string
  onSelect: (edge: AtlasDependencyEdge) => void
}) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full">
        <thead>
          <tr className="border-b border-rule-strong">
            <th scope="col" className={TABLE_HEAD}>From</th>
            <th scope="col" className={TABLE_HEAD}>To</th>
            <th scope="col" className={TABLE_HEAD}>How we know</th>
            <th scope="col" className={cn(TABLE_HEAD, "max-md:hidden")}>Heard from</th>
            <th scope="col" className={cn(TABLE_HEAD, "max-md:hidden")}>What it says</th>
          </tr>
        </thead>
        <tbody>
          {edges.map((edge) => {
            const words = heardWords(edge.telemetryState)
            return (
              <tr
                key={edge.edgeId}
                className={cn("border-b border-rule last:border-b-0", edge.edgeId === selected && "bg-selected")}
              >
                <th scope="row" className={cn(TABLE_CELL, "text-left font-normal")}>
                  <button
                    type="button"
                    aria-pressed={edge.edgeId === selected}
                    onClick={() => onSelect(edge)}
                    className="cursor-pointer text-left font-cond text-[18px] leading-6 font-semibold break-words text-foreground hover:underline pointer-coarse:min-h-11"
                  >
                    {name(edge.fromServiceId)}
                  </button>
                </th>
                <td className={TABLE_CELL}>{name(edge.toServiceId)}</td>
                <td className={TABLE_CELL}>{kindWords(edge.kind)}</td>
                <td className={cn(TABLE_CELL, "max-md:hidden")}>
                  <StatusPill tone={words.mark} label={words.label} />
                </td>
                <td className={cn(TABLE_CELL, "max-md:hidden")}>{plainFacts(edge.coverageSummary)}</td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}
