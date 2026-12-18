import type { AlertRule } from "./alerting"
import type { StoredEvent } from "./workspace-events-core"

export function alertRulesToChartEvents(rules: readonly AlertRule[]): StoredEvent[] {
  const events: StoredEvent[] = []
  for (const rule of rules) {
    if (!rule.enabled || !rule.emitChartEvents || rule.state !== "firing") continue
    const stamp = rule.firingSince ?? rule.lastEvaluatedAt ?? new Date().toISOString()
    const mergedTags = Array.from(
      new Set([
        "alert-rule",
        rule.severity,
        ...(rule.service ? [rule.service] : []),
        ...(rule.tags ?? []),
      ]),
    )
    events.push({
      id: `evt-alert-rule-${rule.id}`,
      title: `Alert: ${rule.name}`,
      description: `${rule.lastSeries ?? rule.service ?? rule.providerId} crossed ${rule.operator} ${rule.threshold}${rule.unit ? ` ${rule.unit}` : ""} (last: ${rule.lastValue ?? "—"}).`,
      category: "alert",
      severity: rule.severity,
      timestamp: stamp,
      tags: mergedTags,
      ...(rule.application ? { application: rule.application } : {}),
      ...(rule.dashboardId ? { dashboardId: rule.dashboardId } : {}),
      service: rule.service ?? rule.application?.name,
      author: "paprika-alerts",
      source: "alert",
      createdAt: stamp,
    })
  }
  return events
}
