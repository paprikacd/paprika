"use client"

import Link from "next/link"
import { memo, useState } from "react"

import { Roster, RosterCell, RosterHead, RosterName, rosterNameClass, RosterRow } from "@/components/line/roster"
import { Facts, Section } from "@/components/line/section"
import type { FocusTarget, HorizonStats } from "@/gen/paprika/stream/v1/stream_pb"
import { cn } from "@/lib/utils"
import { applicationHealthHref, Nothing, plural, TextButton, textLinkClass } from "./parts"
import { focusTargetLabel, focusTierLabel, formatBytes, formatWindowSeconds, horizonPressurePct } from "./stream-model"

const FEW = 8

/** What Paprika looks at most closely, and what the stream keeps to do it. */
export function WatchingView({
  targets,
  horizon,
  lastSequence,
  activeEntityKey,
  showCluster,
  busyAction,
  onSelectEntity,
  onTogglePin,
}: {
  targets: readonly FocusTarget[]
  horizon: HorizonStats | null
  lastSequence: bigint
  activeEntityKey: string
  showCluster: boolean
  busyAction: string | null
  onSelectEntity: (entityKey: string) => void
  onTogglePin: (target: FocusTarget) => void
}) {
  const [showAll, setShowAll] = useState(false)
  return (
    <div className="grid grid-cols-1 items-start gap-x-10 gap-y-8 xl:grid-cols-[minmax(0,1fr)_340px]">
      <div className="min-w-0">
        {targets.length === 0 ? (
          <div className="pt-4"><Nothing>Nothing stands out. What gets events, logs or odd metrics moves to the top here by itself, and you can pin what you want kept.</Nothing></div>
        ) : (
          <>
            <Roster label="What is watched closely">
              <thead><tr><RosterHead>Name</RosterHead><RosterHead>Attention</RosterHead><RosterHead end wide>Score</RosterHead><RosterHead wide>Read closely</RosterHead><RosterHead end><span className="sr-only">Pin</span></RosterHead></tr></thead>
              <tbody>
                {(showAll ? targets : targets.slice(0, FEW)).map((target) => (
                  <TargetRow key={target.key} target={target} showCluster={showCluster} selected={activeEntityKey !== "" && (activeEntityKey === target.key || activeEntityKey === focusTargetLabel(target))} busy={busyAction === `focus:${target.namespace}/${target.application || target.cluster}`} onSelect={onSelectEntity} onTogglePin={onTogglePin} />
                ))}
              </tbody>
            </Roster>
            {targets.length > FEW ? <TextButton aria-expanded={showAll} onClick={() => setShowAll((value) => !value)} className="pt-2">{showAll ? `Show the first ${FEW}` : `Show all ${targets.length}`}</TextButton> : null}
          </>
        )}
      </div>
      <Kept horizon={horizon} lastSequence={lastSequence} />
    </div>
  )
}

function TargetRow({ target, showCluster, selected, busy, onSelect, onTogglePin }: {
  target: FocusTarget
  showCluster: boolean
  selected: boolean
  busy: boolean
  onSelect: (entityKey: string) => void
  onTogglePin: (target: FocusTarget) => void
}) {
  const label = focusTargetLabel(target)
  const closely = [
    target.activeLogTails > 0 && plural(target.activeLogTails, "log"),
    target.crdFullPromoted && "its resources in full",
  ].filter(Boolean).join(", ")
  return (
    <RosterRow data-state={selected ? "selected" : undefined}>
      <RosterName note={[`Score ${target.score.toFixed(1)}`, closely].filter(Boolean).join(", ")}>
        <button type="button" onClick={() => onSelect(selected ? "" : target.key)} title={`Only signals from ${label}`} className={rosterNameClass}>{label}</button>
        <span className="block text-note text-muted-foreground">
          {[showCluster && target.cluster, target.topReason].filter(Boolean).join(", ")}
        </span>
      </RosterName>
      <RosterCell>
        {focusTierLabel(target.tier)}
        {target.anomalyCount > 0 ? <span className="block text-note font-medium text-status-failed-text">{target.anomalyCount} unusual</span> : null}
      </RosterCell>
      <RosterCell end wide>{target.score.toFixed(1)}</RosterCell>
      <RosterCell wide>{closely || "Not now"}</RosterCell>
      <RosterCell end>
        <span className="inline-flex flex-wrap justify-end gap-x-4">
          {target.namespace && target.application ? <Link href={applicationHealthHref(target.namespace, target.application)} prefetch={false} aria-label={`Open ${label}`} className={textLinkClass}>Open</Link> : null}
          <TextButton disabled={busy} aria-pressed={target.pinned} aria-label={target.pinned ? `Unpin ${label}` : `Pin ${label}`} onClick={() => onTogglePin(target)}>{target.pinned ? "Unpin" : "Pin"}</TextButton>
        </span>
      </RosterCell>
    </RosterRow>
  )
}

const Kept = memo(function Kept({ horizon, lastSequence }: { horizon: HorizonStats | null; lastSequence: bigint }) {
  if (!horizon) return <Section title="What is kept" className="xl:border-t-0"><Nothing>The server has not said yet.</Nothing></Section>
  const used = horizonPressurePct(horizon)
  const full = used >= 85
  const running = horizon.heapInuseBytes > 0 || horizon.cacheBytes > 0 || horizon.goroutines > 0
  return (
    <div className="flex min-w-0 flex-col gap-8">
      <Section title="What is kept" className="xl:border-t-0" meta={<span className={cn("tabular-nums", full && "font-semibold text-status-failed-text")}>{used}% full</span>}>
        <div role="progressbar" aria-label="Room used" aria-valuenow={used} aria-valuemin={0} aria-valuemax={100} className="my-2 h-2 bg-inset">
          <div className={cn("h-full", full ? "bg-status-failed-text" : "bg-chart-2")} style={{ width: `${used}%` }} />
        </div>
        <Facts className="text-note" items={[
          { label: "Signals", value: `${horizon.bufferedRecords.toLocaleString()} of ${horizon.maxRecords.toLocaleString()}` },
          { label: "Room", value: `${formatBytes(horizon.usedBytes)} of ${formatBytes(horizon.maxBytes)}` },
          { label: "All of it for", value: formatWindowSeconds(horizon.hotWindowSeconds) },
          { label: "What matters for", value: formatWindowSeconds(horizon.warmWindowSeconds) },
          { label: "Numbers", value: `${horizon.oldestSequence} to ${horizon.latestSequence}, here up to ${lastSequence}` },
          { label: "Joined as repeats", value: horizon.coalescedCount.toLocaleString() },
          { label: "Let go for room", value: horizon.evictedCount.toLocaleString() },
          { label: "Lost", value: <span className={cn(horizon.droppedCount > 0n && "font-semibold text-status-failed-text")}>{horizon.droppedCount.toLocaleString()}</span> },
          { label: "Routine, left out", value: horizon.filteredIngressCount.toLocaleString() },
        ]} />
      </Section>
      <Section title="What it reads" aria-label="What it reads">
        <Facts className="text-note" items={[
          { label: "Kubernetes' own kinds", value: horizon.protobufWatchers },
          { label: "Custom kinds, names only", value: horizon.crdMetadataWatchers },
          { label: "Custom kinds, in full", value: horizon.crdFullPromotions },
          { label: "Pod logs", value: `${horizon.activeLogTails} of ${horizon.maxLogTails}` },
          { label: "Open streams", value: horizon.activeSubscriptions },
        ]} />
      </Section>
      {running ? (
        <Section title="What it costs" aria-label="What it costs">
          <Facts className="text-note" items={[
            { label: "Memory", value: formatBytes(horizon.heapInuseBytes) },
            { label: "Cache", value: `${formatBytes(horizon.cacheBytes)}, answers ${Math.round(horizon.cacheHitRatio * 100)}% of reads` },
            { label: "Processor", value: `${horizon.cpuUtilizationPct.toFixed(1)}%, ${(horizon.streamCpuSeconds * 1000).toFixed(0)} ms for the stream` },
            ...(horizon.diskBytes > 0n ? [{ label: "Disk", value: formatBytes(horizon.diskBytes) }] : []),
            { label: "Goroutines", value: `${horizon.goroutines}, ${plural(horizon.gcCycles, "collection")}` },
          ]} />
        </Section>
      ) : null}
    </div>
  )
})
