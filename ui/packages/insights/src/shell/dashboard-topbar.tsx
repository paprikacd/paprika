import { ChevronRight, PanelLeftClose } from "lucide-react"
import styles from "../insights.module.css"
import { GammaButton } from "../gamma/button"
import type { Shell } from "./types"

const VIEW_TITLES: Partial<Record<NonNullable<Shell["panel"]>, string>> = {
  dashboards: "Dashboards",
  alerts: "Alerts & SLO Rules",
  events: "Events & Correlation",
  logs: "Log Explorer",
  workbenches: "Deep Workbenches",
  providers: "Data sources",
}

export function renderDashboardTopbar(
  compactNavigationExpanded: Shell["compactNavigationExpanded"],
  compactShell: Shell["compactShell"],
  dashboard: Shell["dashboard"],
  drawerOpen: Shell["drawerOpen"],
  exploring: Shell["exploring"],
  isMobile: Shell["isMobile"],
  mobileSidebar: Shell["mobileSidebar"],
  navigationToggle: Shell["navigationToggle"],
  panel: Shell["panel"],
  panelHidden: Shell["panelHidden"],
  setCompactNavigationExpanded: Shell["setCompactNavigationExpanded"],
  setMobileSidebar: Shell["setMobileSidebar"],
  setPanelHidesSidebar: Shell["setPanelHidesSidebar"],
  setSidebar: Shell["setSidebar"],
  setSidebarOverride: Shell["setSidebarOverride"],
  sidebar: Shell["sidebar"],
  sidebarShown: Shell["sidebarShown"],
) {
  const fullViewTitle = (panel && VIEW_TITLES[panel]) || null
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
      </div>
    </>
  )
}
