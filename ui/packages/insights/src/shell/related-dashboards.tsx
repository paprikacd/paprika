import { ArrowUpRight } from "lucide-react"
import styles from "../insights.module.css"
import type { Dashboard } from "../schema"
import type { Shell } from "./types"

interface RelatedDashboardLink {
  dashboard: Dashboard
  fromDrilldown: boolean
}

function resolveRelatedDashboards(dashboard: Dashboard, dashboards: Shell["dashboards"]): RelatedDashboardLink[] {
  const byId = new Map(dashboards.map((entry) => [entry.id, entry]))
  const results: RelatedDashboardLink[] = []
  const seen = new Set<string>([dashboard.id])

  // 1. Prioritize dashboards explicitly linked via widget drilldowns.
  for (const widget of dashboard.widgets) {
    for (const link of widget.drilldowns ?? []) {
      if (!("dashboardId" in link) || seen.has(link.dashboardId)) continue
      const target = byId.get(link.dashboardId)
      if (!target) continue
      seen.add(link.dashboardId)
      results.push({ dashboard: target, fromDrilldown: true })
    }
  }

  // 2. Include sibling dashboards in the same folder for effortless cross-navigation.
  if (dashboard.folder) {
    for (const entry of dashboards) {
      if (results.length >= 4) break
      if (seen.has(entry.id) || entry.folder !== dashboard.folder) continue
      seen.add(entry.id)
      results.push({ dashboard: entry, fromDrilldown: false })
    }
  }

  // 3. Fall back to top workspace dashboards so quick links are always helpful.
  for (const entry of dashboards) {
    if (results.length >= 3) break
    if (seen.has(entry.id)) continue
    seen.add(entry.id)
    results.push({ dashboard: entry, fromDrilldown: false })
  }

  return results.slice(0, 4)
}

/** The dashboards this one links to, and its neighbours, opened with the same variables. */
export function RelatedDashboards({ dashboard, dashboards, openDashboard, variableValues }: {
  dashboard: Dashboard
  dashboards: Shell["dashboards"]
  openDashboard: Shell["openDashboard"]
  variableValues: Shell["variableValues"]
}) {
  const related = resolveRelatedDashboards(dashboard, dashboards)
  if (!related.length) return null
  return (
    <nav className={styles.relatedLinks} aria-label="Linked dashboards">
      <span>Next to this one</span>
      {related.map((item) => (
        <button
          key={item.dashboard.id}
          type="button"
          data-drilldown-link={item.fromDrilldown ? "true" : undefined}
          title={`Open ${item.dashboard.title} with current time range and matching variables`}
          onClick={() => void openDashboard(item.dashboard, { dashboardId: item.dashboard.id, variables: variableValues })}
        >
          <span>{item.dashboard.title}</span>
          <ArrowUpRight size={13} aria-hidden="true" />
        </button>
      ))}
    </nav>
  )
}
