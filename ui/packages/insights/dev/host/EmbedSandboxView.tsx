import { useEffect, useState } from "react"
import type { InsightsHostBridge } from "../../src/core"
import type { MockInsightsEngine } from "../../src/mock"
import type { Dashboard } from "../../src/schema"
import { InsightsMicroFrontend } from "./InsightsMicroFrontend"

// The single-widget embed reads the dashboard from the address when it mounts, so the address is written before the
// state change that remounts it.
function showDashboard(id: string) {
  const params = new URLSearchParams(window.location.search)
  params.set("dashboard", id)
  window.history.replaceState(null, "", `${window.location.pathname}?${params.toString()}`)
}

interface EmbedSandboxViewProps {
  engine: MockInsightsEngine
  remountEpoch: number
  hostBridge: InsightsHostBridge
}

export function EmbedSandboxView({
  engine,
  remountEpoch,
  hostBridge,
}: EmbedSandboxViewProps) {
  const [dashboards, setDashboards] = useState<Dashboard[]>([])
  const [selectedDashboardId, setSelectedDashboardId] = useState<string>("service-overview")
  const [selectedWidgetId, setSelectedWidgetId] = useState<string>("traffic")
  const [embedTheme, setEmbedTheme] = useState<"light" | "dark">("light")

  useEffect(() => {
    const controller = new AbortController()
    void engine.client.list(controller.signal).then((items) => {
      if (controller.signal.aborted) return
      setDashboards(items)
      const current = items.find((d) => d.id === selectedDashboardId) ?? items[0]
      if (current) {
        showDashboard(current.id)
        setSelectedDashboardId(current.id)
        if (!current.widgets.some((w) => w.id === selectedWidgetId)) {
          setSelectedWidgetId(current.widgets[0]?.id ?? "")
        }
      }
    })
    return () => controller.abort()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [engine, remountEpoch])

  const activeDashboard = dashboards.find((d) => d.id === selectedDashboardId) ?? dashboards[0]
  const widgets = activeDashboard?.widgets ?? []

  const handleDashboardChange = (nextId: string) => {
    showDashboard(nextId)
    setSelectedDashboardId(nextId)
    const nextDash = dashboards.find((d) => d.id === nextId)
    if (nextDash && nextDash.widgets.length > 0) {
      setSelectedWidgetId(nextDash.widgets[0].id)
    }
  }

  return (
    <div className="flex h-full flex-col overflow-hidden bg-[#f5f7f7] text-[#223139]">
      {/* Compact control bar */}
      <div className="flex flex-wrap items-center justify-between gap-4 border-b border-[#d4d4d7] bg-white px-6 py-3">
        <div className="flex flex-wrap items-center gap-4">
          <div className="flex items-center gap-2">
            <label htmlFor="embed-dashboard-select" className="text-xs font-medium text-[#52636f]">
              Dashboard
            </label>
            <select
              id="embed-dashboard-select"
              value={selectedDashboardId}
              onChange={(e) => handleDashboardChange(e.target.value)}
              className="rounded border border-[#d4d4d7] bg-white px-2.5 py-1.5 text-xs font-medium text-[#1d2d3d]"
            >
              {dashboards.map((d) => (
                <option key={d.id} value={d.id}>
                  {d.title} ({d.widgets.length})
                </option>
              ))}
            </select>
          </div>

          <div className="flex items-center gap-2">
            <label htmlFor="embed-widget-select" className="text-xs font-medium text-[#52636f]">
              Widget
            </label>
            <select
              id="embed-widget-select"
              value={selectedWidgetId}
              onChange={(e) => setSelectedWidgetId(e.target.value)}
              className="rounded border border-[#d4d4d7] bg-white px-2.5 py-1.5 text-xs font-medium text-[#1d2d3d]"
            >
              {widgets.map((w) => (
                <option key={w.id} value={w.id}>
                  {w.title || w.id} · {w.type}
                </option>
              ))}
            </select>
          </div>

          <div className="flex items-center gap-1 rounded border border-[#d4d4d7] bg-[#f5f5f8] p-0.5">
            {(["light", "dark"] as const).map((mode) => (
              <button
                key={mode}
                type="button"
                aria-pressed={embedTheme === mode}
                onClick={() => setEmbedTheme(mode)}
                className={`rounded px-2.5 py-1 text-xs font-medium capitalize transition-colors ${
                  embedTheme === mode
                    ? "bg-white text-[#1d2d3d] shadow-xs"
                    : "text-[#5d5d60] hover:text-[#1d2d3d]"
                }`}
              >
                {mode}
              </button>
            ))}
          </div>
        </div>

        <div className="font-mono text-xs text-[#5d5d60]">
          embed=&#123; widgetId: &quot;{selectedWidgetId}&quot;, theme: &quot;{embedTheme}&quot; &#125;
        </div>
      </div>

      {/* Live Embedded Micro-Frontend Frame */}
      <div className="flex flex-1 items-center justify-center overflow-auto p-6">
        <div
          className={`h-full max-h-[540px] w-full max-w-[960px] overflow-hidden border border-[#d4d4d7] ${
            embedTheme === "dark" ? "bg-[#11191f]" : "bg-white"
          }`}
        >
          {selectedWidgetId ? (
            <InsightsMicroFrontend
              key={`${selectedDashboardId}:${selectedWidgetId}:${embedTheme}:${remountEpoch}`}
              client={engine.client}
              embed={{ widgetId: selectedWidgetId, theme: embedTheme }}
              cache={{ seriesStore: false, snapshots: false }}
              hostBridge={hostBridge}
            />
          ) : (
            <div className="flex h-full items-center justify-center text-xs text-[#5d5d60]">
              Select a dashboard widget to render in single-widget embed mode.
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
