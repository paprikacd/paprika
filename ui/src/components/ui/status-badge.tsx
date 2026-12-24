import { StatusPill, type MarkTone } from "@/components/ui/status-chip"

const TONES: Record<string, MarkTone> = {
  Running: "live",
  Progressing: "live",
  Promoting: "live",
  Verifying: "progressing",
  Succeeded: "healthy",
  Complete: "healthy",
  Healthy: "healthy",
  Pending: "pending",
  Paused: "pending",
  AwaitingApproval: "degraded",
  RolledBack: "degraded",
  Degraded: "degraded",
  Failed: "failed",
}

/** A controller phase as the API spells it, shown in plain words. */
export function StatusBadge({ status }: { status?: string }) {
  if (!status) return null
  return <StatusPill tone={TONES[status] ?? "unknown"} label={inWords(status)} />
}

function inWords(phase: string) {
  const words = phase.replace(/([a-z])([A-Z])/g, "$1 $2")
  return words.charAt(0) + words.slice(1).toLowerCase()
}
