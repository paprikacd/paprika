"use client"

import { useMemo, useSyncExternalStore } from "react"
import type { AttentionStore, WidgetAttentionEntry } from "./attention-store"
import { summarizeAttention, type AttentionSummary } from "./attention-strip"
import type { AttentionReason } from "./widget-attention"

const charts = (count: number) => `${count} ${count === 1 ? "chart" : "charts"}`

/** What each reason means for one chart, named. */
const ONE: Record<AttentionReason, string> = {
  critical: "is at a critical level",
  warning: "is past its warning level",
  failed: "could not be read",
  stale: "has stopped getting new samples",
}

/**
 * How the dashboard stands, in one sentence: the worst chart by name and how many more need a look. It says only what
 * the charts reported, so an unread chart is never called fine.
 */
export function dashboardSentence(summary: AttentionSummary, titleOf: (widgetId: string) => string): string {
  if (!summary.widgets) return "Nothing on it yet."
  const flagged = (["critical", "warning", "failed", "stale"] as const).filter((reason) => summary.counts[reason] > 0)
  if (flagged.length) {
    const worst = flagged[0]
    const more = flagged.reduce((sum, reason) => sum + summary.counts[reason], 0) - 1
    return `${titleOf(summary.listed[worst][0])} ${ONE[worst]}${more ? `, and ${more} more ${more === 1 ? "chart needs" : "charts need"} a look` : ""}.`
  }
  if (summary.notLoaded === summary.widgets) return `Reading ${charts(summary.widgets)}.`
  if (summary.notLoaded) return `Nothing flagged so far. ${charts(summary.notLoaded)} of ${summary.widgets} still to read.`
  return `Nothing is flagged on its ${charts(summary.widgets)}.`
}

/** The sentence, kept current with the charts below it. */
export function DashboardState({ store, widgets }: { store: AttentionStore; widgets: readonly { id: string; title: string }[] }) {
  const entries: readonly WidgetAttentionEntry[] = useSyncExternalStore(store.subscribe, store.getSnapshot, store.getSnapshot)
  const summary = useMemo(() => summarizeAttention(widgets.map((widget) => widget.id), entries), [widgets, entries])
  return <span data-dashboard-state="">{dashboardSentence(summary, (id) => widgets.find((widget) => widget.id === id)?.title ?? id)}</span>
}
