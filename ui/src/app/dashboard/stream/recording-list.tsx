"use client"

import { Roster, RosterCell, RosterHead, RosterName, rosterNameClass, RosterRow } from "@/components/line/roster"
import { StatusPill } from "@/components/ui/status-chip"
import {
  CapsuleStatus,
  CaptureTriggerKind,
  type FlightRecorderStats,
  type IncidentCapsuleSummary,
} from "@/gen/paprika/stream/v1/stream_pb"
import { cn } from "@/lib/utils"
import { EntityName, plural, TextButton } from "./parts"
import { RelativeAge } from "./relative-age"
import { formatBytes, severityLabel, severityTone } from "./stream-model"

function startedBy(kind: CaptureTriggerKind): string {
  switch (kind) {
    case CaptureTriggerKind.ANOMALY: return "Something unusual"
    case CaptureTriggerKind.APP_FAILURE: return "An application failed"
    case CaptureTriggerKind.CONTAGION: return "Trouble spreading"
    case CaptureTriggerKind.MANUAL: return "By hand"
    case CaptureTriggerKind.CEL_RULE: return "A rule"
    default: return "By itself"
  }
}

/** Every recording that is kept, the newest first. */
export function RecordingList({ recordings, openId, loadingId, busyAction, onOpen, onClose, onTogglePin }: {
  recordings: readonly IncidentCapsuleSummary[]
  openId?: string
  loadingId: string | null
  busyAction: string | null
  onOpen: (id: string) => void
  onClose: () => void
  onTogglePin: (id: string, pinned: boolean) => void
}) {
  return (
    <Roster label="Recordings">
      <thead><tr><RosterHead>Recording</RosterHead><RosterHead>State</RosterHead><RosterHead wide>Started by</RosterHead><RosterHead end wide>Signals</RosterHead><RosterHead end>When</RosterHead></tr></thead>
      <tbody>
        {recordings.map((recording) => {
          const { id, title, entity, pinned, suspectChanges: [suspect] } = recording
          const recordingNow = recording.status === CapsuleStatus.CAPTURING
          const open = openId === id
          return (
            <RosterRow key={id} data-state={open ? "selected" : undefined}>
              <RosterName note={`${startedBy(recording.triggerKind)}, ${plural(recording.recordCount, "signal")}`}>
                <button type="button" aria-expanded={open} disabled={loadingId === id} onClick={() => (open ? onClose() : onOpen(id))} className={rosterNameClass}>{title}</button>
                <span className="block text-note text-muted-foreground">
                  <EntityName entity={entity} className="inline pointer-coarse:min-h-0" />
                  {suspect ? <>. Likely cause: {suspect.kind} {suspect.revision}, {Math.round(suspect.confidence * 100)}% sure</> : null}
                </span>
              </RosterName>
              <RosterCell>{loadingId === id ? "Opening" : <StatusPill tone={recordingNow ? "live" : severityTone(recording.severity)} label={recordingNow ? "Recording" : severityLabel(recording.severity)} />}</RosterCell>
              <RosterCell wide>{startedBy(recording.triggerKind)}</RosterCell>
              <RosterCell end wide className="whitespace-nowrap">
                {recording.recordCount.toLocaleString()}
                <span className="block text-note text-muted-foreground">{recording.preTriggerCount} before, {recording.postTriggerCount} after</span>
              </RosterCell>
              <RosterCell end className="whitespace-nowrap">
                <RelativeAge ms={recording.triggeredAtMs} />
                <span className="block"><TextButton disabled={busyAction === `capsule-pin:${id}`} aria-pressed={pinned} aria-label={`Keep ${title}`} title={pinned ? "It is kept. Press to let it go when room is needed" : "Keep it when room is needed"} onClick={() => onTogglePin(id, !pinned)}>{pinned ? "Kept" : "Keep"}</TextButton></span>
              </RosterCell>
            </RosterRow>
          )
        })}
      </tbody>
    </Roster>
  )
}

/** How much room the recordings take, from the server's own count. */
export function RecordingRoom({ stats }: { stats: FlightRecorderStats | null }) {
  const store = stats?.store
  if (!store) return <p className="text-note text-muted-foreground">The server has not said how much room there is.</p>
  const used = store.maxDiskBytes > 0n ? Math.min(100, Math.round((Number(store.usedDiskBytes) / Number(store.maxDiskBytes)) * 100)) : undefined
  return (
    <div className="flex flex-col gap-1.5 text-note text-(--text-secondary) tabular-nums">
      {used === undefined ? null : <div aria-hidden="true" className="h-2 max-w-[360px] bg-inset"><div className={cn("h-full", used >= 90 ? "bg-status-failed-text" : "bg-chart-2")} style={{ width: `${used}%` }} /></div>}
      <p>
        {store.storedCapsules} of {store.maxCapsules} recordings, {formatBytes(store.usedDiskBytes)} of {formatBytes(store.maxDiskBytes)}
        {store.persistent ? " on disk" : " in memory, lost when the server restarts"}
        {store.compressionRatio > 1 ? `, packed ${store.compressionRatio.toFixed(1)} times smaller` : ""}.
        {" "}{store.pinnedCapsules} kept on purpose, {store.evictedCount.toLocaleString()} let go for room, {stats.activeCaptures} recording now.
      </p>
    </div>
  )
}
