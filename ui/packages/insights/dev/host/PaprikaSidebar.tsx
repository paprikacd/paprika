import {
  BellRing,
  Boxes,
  CalendarClock,
  ChartNoAxesCombined,
  Code2,
  Compass,
  Menu,
  SlidersHorizontal,
  X,
  type LucideIcon,
} from "lucide-react"
import { useState } from "react"
import paprikaMarkUrl from "./paprika-mark.png"
import type { HostViewId } from "./HostTopBar"
import type { WorkspacePanelSlug } from "./host-routes"
import { cn } from "./PaprikaPrimitives"

interface NavItem {
  id: string
  label: string
  icon: LucideIcon
  badge?: string
  active: boolean
  onSelect: () => void
}

interface NavSection {
  label: string
  items: NavItem[]
}

export interface PaprikaSidebarProps {
  activeView: HostViewId
  activeWorkspacePanel: WorkspacePanelSlug | null
  applicationCount: number
  firingAlertCount: number
  eventCount: number
  dashboardCount: number
  onSelectView: (view: HostViewId) => void
  onOpenAlerts: () => void
  onOpenEvents: () => void
}

export function PaprikaSidebar({
  activeView,
  activeWorkspacePanel,
  applicationCount,
  firingAlertCount,
  eventCount,
  dashboardCount,
  onSelectView,
  onOpenAlerts,
  onOpenEvents,
}: PaprikaSidebarProps) {
  const [drawerOpen, setDrawerOpen] = useState(false)

  const sections: NavSection[] = [
    {
      label: "Fleet",
      items: [
        {
          id: "applications",
          label: "Applications",
          icon: Boxes,
          badge: String(applicationCount),
          active: activeView === "applications",
          onSelect: () => onSelectView("applications"),
        },
        {
          id: "insights",
          label: "Insights",
          icon: ChartNoAxesCombined,
          badge: String(dashboardCount),
          active: activeView === "workspace" && activeWorkspacePanel === null,
          onSelect: () => onSelectView("workspace"),
        },
      ],
    },
    {
      label: "Observability",
      items: [
        {
          id: "alerts",
          label: "Alerts",
          icon: BellRing,
          badge: firingAlertCount > 0 ? `${firingAlertCount} firing` : undefined,
          active: activeView === "workspace" && activeWorkspacePanel === "alerts",
          onSelect: onOpenAlerts,
        },
        {
          id: "events",
          label: "Events",
          icon: CalendarClock,
          badge: String(eventCount),
          active: activeView === "workspace" && activeWorkspacePanel === "events",
          onSelect: onOpenEvents,
        },
      ],
    },
    {
      label: "Tools",
      items: [
        {
          id: "charts",
          label: "Chart browser",
          icon: Compass,
          active: activeView === "charts",
          onSelect: () => onSelectView("charts"),
        },
        {
          id: "embed",
          label: "Embed widget",
          icon: SlidersHorizontal,
          active: activeView === "embed",
          onSelect: () => onSelectView("embed"),
        },
        {
          id: "integration",
          label: "Integration",
          icon: Code2,
          active: activeView === "integration",
          onSelect: () => onSelectView("integration"),
        },
      ],
    },
  ]

  return (
    <>
      <header className="sticky top-0 z-50 flex h-12 shrink-0 items-center justify-between border-b border-ink-rule bg-ink-surface px-3 lg:hidden">
        <button
          type="button"
          onClick={() => onSelectView("applications")}
          className="flex items-center gap-2 text-left"
          aria-label="Paprika applications"
        >
          <img src={paprikaMarkUrl} alt="" className="size-7 shrink-0 rounded-sm" />
          <span className="font-cond text-count leading-none font-bold tracking-[0.14em] text-ink-on">
            PAPRIKA
          </span>
        </button>
        <button
          type="button"
          className="inline-flex size-9 items-center justify-center text-ink-on transition-colors hover:bg-steel-800"
          aria-label="Open navigation"
          aria-expanded={drawerOpen}
          onClick={() => setDrawerOpen(true)}
        >
          <Menu className="size-5" strokeWidth={1.5} aria-hidden="true" />
        </button>
      </header>

      <aside
        data-dashboard-desktop-sidebar
        className="hidden h-full w-nav shrink-0 flex-col bg-ink-surface text-ink-on lg:flex"
      >
        <SidebarBrand onHome={() => onSelectView("applications")} />
        <SidebarNavigation sections={sections} />
        <SidebarFootnote />
      </aside>

      {drawerOpen ? (
        <div className="fixed inset-0 z-[60] lg:hidden">
          <button
            type="button"
            tabIndex={-1}
            aria-hidden="true"
            className="absolute inset-0 cursor-default bg-foreground/50"
            onClick={() => setDrawerOpen(false)}
          />
          <aside
            role="dialog"
            aria-modal="true"
            aria-label="Fleet navigation"
            className="relative flex h-dvh w-[min(20rem,calc(100vw-3rem))] flex-col bg-ink-surface text-ink-on"
          >
            <div className="flex h-12 items-center justify-between border-b border-ink-rule px-3">
              <span className="font-cond text-count leading-none font-bold tracking-[0.14em] text-ink-on">
                PAPRIKA
              </span>
              <button
                type="button"
                className="inline-flex size-9 items-center justify-center text-ink-on hover:bg-steel-800"
                aria-label="Close navigation"
                onClick={() => setDrawerOpen(false)}
              >
                <X className="size-5" strokeWidth={1.5} aria-hidden="true" />
              </button>
            </div>
            <SidebarNavigation
              sections={sections}
              roomy
              onAfterSelect={() => setDrawerOpen(false)}
            />
            <SidebarFootnote />
          </aside>
        </div>
      ) : null}
    </>
  )
}

function SidebarBrand({ onHome }: { onHome: () => void }) {
  return (
    <div className="border-b border-ink-rule px-4 pt-3.5 pb-[13px]">
      <button
        type="button"
        onClick={onHome}
        className="flex w-full cursor-pointer items-center gap-3 text-left"
        aria-label="Paprika control plane"
      >
        <img src={paprikaMarkUrl} alt="" className="size-9 shrink-0 rounded-sm" />
        <span>
          <span className="block font-cond text-count leading-none font-bold tracking-[0.14em] text-ink-on">
            PAPRIKA
          </span>
          <span className="mt-[5px] block font-mono text-kicker tracking-[0.12em] text-ink-accent">
            CONTROL PLANE
          </span>
        </span>
      </button>
    </div>
  )
}

function SidebarNavigation({
  sections,
  roomy,
  onAfterSelect,
}: {
  sections: NavSection[]
  roomy?: boolean
  onAfterSelect?: () => void
}) {
  return (
    <nav aria-label="Fleet sections" className="flex-1 overflow-y-auto py-3">
      {sections.map((section) => (
        <section
          key={section.label}
          aria-labelledby={`nav-${section.label.toLowerCase()}`}
          className="mb-3.5"
        >
          <h2
            id={`nav-${section.label.toLowerCase()}`}
            className="px-4 pb-1.5 font-mono text-kicker tracking-[0.18em] text-ink-kicker uppercase"
          >
            {section.label}
          </h2>
          {section.items.map((item) => {
            const Icon = item.icon
            return (
              <button
                key={item.id}
                type="button"
                aria-current={item.active ? "page" : undefined}
                onClick={() => {
                  item.onSelect()
                  onAfterSelect?.()
                }}
                className={cn(
                  "flex w-full cursor-pointer items-center gap-[9px] px-4 text-left font-cond text-label font-medium tracking-[0.05em] uppercase transition-colors duration-150",
                  roomy ? "min-h-11" : "h-[29px]",
                  item.active
                    ? "bg-primary text-primary-foreground"
                    : "text-ink-muted hover:bg-steel-800 hover:text-ink-on",
                )}
              >
                <Icon
                  className="size-3.5 shrink-0 opacity-85"
                  strokeWidth={1.5}
                  aria-hidden="true"
                />
                <span className="flex-1 truncate">{item.label}</span>
                {item.badge ? (
                  <span
                    className={cn(
                      "font-mono text-kicker tabular-nums",
                      item.badge.includes("firing")
                        ? "rounded-[2px] border border-[#dd9490]/50 bg-[#9c3f39]/35 px-1 text-[#fbe9e8]"
                        : "opacity-55",
                    )}
                  >
                    {item.badge}
                  </span>
                ) : null}
              </button>
            )
          })}
        </section>
      ))}
    </nav>
  )
}

function SidebarFootnote() {
  return (
    <div className="border-t border-ink-rule px-4 py-2.5">
      <p className="truncate font-cond text-console tracking-[0.04em] text-ink-on">
        ops@paprika.local
      </p>
      <p className="font-mono text-kicker tracking-[0.1em] text-ink-faint uppercase">
        Platform · On-call
      </p>
    </div>
  )
}
