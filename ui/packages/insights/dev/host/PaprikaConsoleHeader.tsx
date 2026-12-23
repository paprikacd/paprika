import { SlidersHorizontal } from "lucide-react"
import type { HostViewId } from "./HostTopBar"
import type { WorkspacePanelSlug } from "./host-routes"
import { cn } from "./PaprikaPrimitives"

export interface PaprikaConsoleHeaderProps {
  activeView: HostViewId
  activeWorkspacePanel: WorkspacePanelSlug | null
  selectedAppLabel: string | null
  mockDrawerOpen: boolean
  onToggleMockDrawer: () => void
  onSelectApplications: () => void
}

export function PaprikaConsoleHeader({
  activeView,
  activeWorkspacePanel,
  selectedAppLabel,
  mockDrawerOpen,
  onToggleMockDrawer,
  onSelectApplications,
}: PaprikaConsoleHeaderProps) {
  const sectionLabel =
    activeView === "applications"
      ? selectedAppLabel
        ? `Applications / ${selectedAppLabel}`
        : "Applications"
      : activeView === "workspace"
        ? activeWorkspacePanel === "alerts"
          ? "Insights / Alerts"
          : activeWorkspacePanel === "events"
            ? "Insights / Events"
            : "Insights"
        : activeView === "charts"
          ? "Chart browser"
          : activeView === "embed"
            ? "Embed widget"
            : "Integration"

  return (
    <header className="flex h-header shrink-0 items-center justify-between gap-3 border-b border-rule bg-card px-5">
      <div className="flex min-w-0 items-center gap-2.5">
        <button
          type="button"
          onClick={onSelectApplications}
          className="cursor-pointer font-mono text-kicker tracking-[0.14em] text-muted-foreground uppercase hover:text-foreground"
        >
          paprika
        </button>
        <span aria-hidden className="font-mono text-meta text-neutral-400">
          /
        </span>
        <span className="truncate font-mono text-note text-foreground">
          {sectionLabel}
        </span>
      </div>

      <div className="flex shrink-0 items-center gap-2">
        <button
          type="button"
          onClick={onToggleMockDrawer}
          aria-pressed={mockDrawerOpen}
          className={cn(
            "inline-flex h-[26px] cursor-pointer items-center gap-1.5 border px-2.5 font-mono text-meta transition-colors",
            mockDrawerOpen
              ? "border-primary bg-primary text-primary-foreground"
              : "border-rule bg-card text-muted-foreground hover:bg-inset hover:text-foreground",
          )}
        >
          <SlidersHorizontal className="size-3" strokeWidth={1.6} aria-hidden="true" />
          <span>Mock engine</span>
        </button>
      </div>
    </header>
  )
}
