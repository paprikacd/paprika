import { Suspense } from "react"
import { ArrowUpRight, ChevronRight, PanelLeftClose } from "lucide-react"
import styles from "../insights.module.css"
import { GammaButton } from "../gamma/button"
import type { Dashboard } from "../schema"
import { Explorer } from "./lazy-panels"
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

export function renderDashboardTopbar(
  compactNavigationExpanded: Shell["compactNavigationExpanded"],
  compactShell: Shell["compactShell"],
  dashboard: Shell["dashboard"],
  dashboards: Shell["dashboards"],
  drawerOpen: Shell["drawerOpen"],
  explorerOpened: Shell["explorerOpened"],
  explorerSource: Shell["explorerSource"],
  exploring: Shell["exploring"],
  isMobile: Shell["isMobile"],
  libraryClient: Shell["libraryClient"],
  mobileSidebar: Shell["mobileSidebar"],
  navigationToggle: Shell["navigationToggle"],
  openDashboard: Shell["openDashboard"],
  panel: Shell["panel"],
  panelHidden: Shell["panelHidden"],
  providers: Shell["providers"],
  queriesError: Shell["queriesError"],
  queriesLoaded: Shell["queriesLoaded"],
  queriesLoading: Shell["queriesLoading"],
  savedQueries: Shell["savedQueries"],
  setCompactNavigationExpanded: Shell["setCompactNavigationExpanded"],
  setExplorerDirty: Shell["setExplorerDirty"],
  setExploring: Shell["setExploring"],
  setLibraryRevision: Shell["setLibraryRevision"],
  setMobileSidebar: Shell["setMobileSidebar"],
  setPanelHidesSidebar: Shell["setPanelHidesSidebar"],
  setSidebar: Shell["setSidebar"],
  setSidebarOverride: Shell["setSidebarOverride"],
  sidebar: Shell["sidebar"],
  sidebarShown: Shell["sidebarShown"],
  updateSavedQueries: Shell["updateSavedQueries"],
  linkSavedQuery: Shell["linkSavedQuery"],
  variableValues: Shell["variableValues"],
) {
  const fullViewTitle =
    panel === "alerts"
      ? "Alerts & SLO Rules"
      : panel === "events"
        ? "Events & Correlation"
        : panel === "logs"
          ? "Log Explorer"
          : panel === "workbenches"
            ? "Deep Workbenches"
            : null
  const related = exploring || fullViewTitle ? [] : resolveRelatedDashboards(dashboard, dashboards)
  const folderParts = dashboard.folder ? dashboard.folder.split("/").filter(Boolean) : []

  return (
    <>
      <div className={styles.topbar} data-tooltip-obstacle>
        <div className={styles.breadcrumb}>
          <GammaButton
            iconOnly
            size="sm"
            variant="quiet"
            ref={navigationToggle}
            className={styles.iconButton}
            aria-label="Toggle sidebar"
            aria-expanded={isMobile ? drawerOpen : compactShell ? compactNavigationExpanded && sidebarShown : sidebarShown}
            aria-controls="insights-navigation"
            onClick={() => {
              if (isMobile) setMobileSidebar(!mobileSidebar)
              else if (panelHidden) {
                setPanelHidesSidebar(false)
                setSidebarOverride(true)
              } else if (compactShell) setCompactNavigationExpanded(!compactNavigationExpanded)
              else setSidebar(!sidebar)
            }}
          >
            <PanelLeftClose size={16} />
          </GammaButton>
          <span>Insights</span>
          {exploring ? (
            <>
              <ChevronRight size={12} />
              <strong>Explore</strong>
            </>
          ) : fullViewTitle ? (
            <>
              <ChevronRight size={12} />
              <strong>{fullViewTitle}</strong>
            </>
          ) : (
            <>
              {folderParts.map((part) => (
                <span key={part} className={styles.breadcrumbSegment}>
                  <ChevronRight size={12} />
                  <span>{part}</span>
                </span>
              ))}
              <ChevronRight size={12} />
              <strong>{dashboard.title}</strong>
            </>
          )}
        </div>
        {related.length > 0 && !isMobile && (
          <nav className={styles.relatedLinks} aria-label="Linked dashboards">
            <span className={styles.relatedLabel}>Links</span>
            {related.map((item) => (
              <button
                key={item.dashboard.id}
                type="button"
                className={styles.relatedLink}
                data-drilldown-link={item.fromDrilldown ? "true" : undefined}
                title={`Open ${item.dashboard.title} with current time range and matching variables`}
                onClick={() => void openDashboard(item.dashboard, { dashboardId: item.dashboard.id, variables: variableValues })}
              >
                <span>{item.dashboard.title}</span>
                <ArrowUpRight size={12} aria-hidden="true" />
              </button>
            ))}
          </nav>
        )}
      </div>
      {explorerOpened && (
        <section hidden={!exploring} className={styles.explorerArea} aria-label="Data source explorer">
          {queriesLoading && <p className={styles.loading} role="status">Loading saved queries…</p>}
          {queriesError && (
            <div role="alert">
              <p>{queriesError}</p>
              <GammaButton variant="secondary" onClick={() => setLibraryRevision((value) => value + 1)}>
                Reload saved queries
              </GammaButton>
            </div>
          )}
          {queriesLoaded && (
            <Suspense fallback={<p className={styles.loading}>Loading explorer…</p>}>
              <Explorer
                key={explorerSource.revision}
                initialProviderId={explorerSource.providerId}
                initialSeed={explorerSource.seed}
                client={libraryClient}
                providers={providers}
                queries={savedQueries}
                onQueriesChange={updateSavedQueries}
                onDirtyChange={setExplorerDirty}
                onUse={linkSavedQuery}
                onClose={() => setExploring(false)}
                active={exploring && !queriesLoading && !queriesError}
              />
            </Suspense>
          )}
        </section>
      )}
    </>
  )
}
