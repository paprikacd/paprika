import { SlidersHorizontal } from "lucide-react"

export type HostViewId = "applications" | "workspace" | "charts" | "embed" | "integration"

interface HostTopBarProps {
  activeView: HostViewId
  onSelectView: (view: HostViewId) => void
  mockDrawerOpen: boolean
  onToggleMockDrawer: () => void
}

const NAV_ITEMS: readonly { id: HostViewId; label: string }[] = [
  { id: "applications", label: "Applications" },
  { id: "workspace", label: "Workspace" },
  { id: "charts", label: "Chart Browser" },
  { id: "embed", label: "Embed Widget" },
  { id: "integration", label: "Integration" },
]

export function HostTopBar({
  activeView,
  onSelectView,
  mockDrawerOpen,
  onToggleMockDrawer,
}: HostTopBarProps) {
  return (
    <header className="flex h-11 shrink-0 items-center justify-between gap-8 border-b border-white/15 bg-[#1d2d3d] px-5 text-[#f2f2f3]">
      {/* Zone 1: Single-line Brand wordmark */}
      <button
        type="button"
        onClick={() => onSelectView("applications")}
        className="shrink-0 whitespace-nowrap font-[var(--font-cond)] text-[17px] font-semibold tracking-tight text-[#f2f2f3] hover:text-white focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[#94bce3]"
      >
        Paprika
      </button>

      {/* Zone 2: Clean single-line navigation links */}
      <nav aria-label="Micro-frontend views" className="flex items-center gap-6 overflow-x-auto">
        {NAV_ITEMS.map((item) => {
          const active = activeView === item.id
          return (
            <button
              key={item.id}
              type="button"
              aria-current={active ? "page" : undefined}
              onClick={() => onSelectView(item.id)}
              className={`relative shrink-0 whitespace-nowrap py-2.5 text-[13px] font-medium transition-colors duration-150 ${
                active
                  ? "text-white after:absolute after:right-0 after:bottom-0 after:left-0 after:h-[2px] after:bg-[#94bce3]"
                  : "text-[#f2f2f3]/75 hover:text-white"
              }`}
            >
              {item.label}
            </button>
          )
        })}
      </nav>

      {/* Zone 3: Single primary action button */}
      <div className="flex shrink-0 items-center">
        <button
          type="button"
          aria-expanded={mockDrawerOpen}
          aria-controls="mock-workbench-drawer"
          onClick={onToggleMockDrawer}
          className={`inline-flex shrink-0 items-center gap-2 whitespace-nowrap rounded px-3.5 py-1.5 text-xs font-medium transition-colors duration-150 ${
            mockDrawerOpen
              ? "bg-[#94bce3] text-[#1d2d3d]"
              : "bg-[#2c455d] text-[#f2f2f3] ring-1 ring-white/20 hover:bg-[#385673]"
          }`}
        >
          <SlidersHorizontal size={13} aria-hidden="true" />
          Mock Engine
        </button>
      </div>
    </header>
  )
}
