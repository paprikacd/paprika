import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from "react"
import { createMockInsightsEngine, type MockEngineConfig } from "../src/mock"
import type { InsightsHostBridge } from "../src/core"
import { EmbedSandboxView } from "./host/EmbedSandboxView"
import { HostTopBar, type HostViewId } from "./host/HostTopBar"
import { InsightsMicroFrontend } from "./host/InsightsMicroFrontend"
import { IntegrationGuideView } from "./host/IntegrationGuideView"
import { MockWorkbenchDrawer } from "./host/MockWorkbenchDrawer"

export default function App() {
  const [engine] = useState(() => createMockInsightsEngine())
  const [activeView, setActiveView] = useState<HostViewId>(() => {
    if (typeof window === "undefined") return "workspace"
    const params = new URLSearchParams(window.location.search)
    if (params.get("view") === "charts") return "charts"
    if (params.get("hostView") === "embed") return "embed"
    if (params.get("hostView") === "integration") return "integration"
    return "workspace"
  })
  const [mockDrawerOpen, setMockDrawerOpen] = useState(false)
  const [remountEpoch, setRemountEpoch] = useState(0)
  const [hostNotice, setHostNotice] = useState<string | null>(null)

  const subscribe = useCallback((listener: () => void) => engine.subscribe(listener), [engine])
  const config = useSyncExternalStore(
    subscribe,
    () => engine.getConfig(),
    () => engine.getConfig(),
  )
  const traces = useSyncExternalStore(
    subscribe,
    () => engine.getTraceLog(),
    () => engine.getTraceLog(),
  )

  const handleUpdateConfig = useCallback(
    (patch: Partial<MockEngineConfig>, triggerRequery = false) => {
      engine.updateConfig(patch)
      if (triggerRequery) {
        setRemountEpoch((n) => n + 1)
      }
    },
    [engine],
  )

  const handleTriggerRequery = useCallback(() => {
    setRemountEpoch((n) => n + 1)
  }, [])

  const handleResetWorkspace = useCallback(() => {
    engine.resetWorkspace()
    setRemountEpoch((n) => n + 1)
    setHostNotice("Mock workspace restored to clean seeded fixtures.")
  }, [engine])

  useEffect(() => {
    if (!hostNotice) return
    const timer = setTimeout(() => setHostNotice(null), 4000)
    return () => clearTimeout(timer)
  }, [hostNotice])

  const hostBridge = useMemo<InsightsHostBridge>(
    () => ({
      basePath: typeof window !== "undefined" ? window.location.pathname : "/",
      observabilityPath: "/dashboard/observability/",
      onNavigate: (href) => {
        setHostNotice(`Host bridge intercepted route navigation to ${href}`)
      },
    }),
    [],
  )

  const handleSelectView = useCallback((nextView: HostViewId) => {
    setActiveView(nextView)
    if (typeof window !== "undefined") {
      const params = new URLSearchParams(window.location.search)
      if (nextView === "charts") {
        params.set("view", "charts")
        params.delete("hostView")
      } else {
        params.delete("view")
        if (nextView === "workspace") {
          params.delete("hostView")
        } else {
          params.set("hostView", nextView)
        }
      }
      const query = params.toString()
      window.history.replaceState(null, "", `${window.location.pathname}${query ? `?${query}` : ""}`)
    }
  }, [])

  return (
    <div className="flex h-screen w-screen flex-col overflow-hidden bg-white text-[#2b2b2d]">
      <HostTopBar
        activeView={activeView}
        onSelectView={handleSelectView}
        mockDrawerOpen={mockDrawerOpen}
        onToggleMockDrawer={() => setMockDrawerOpen((open) => !open)}
      />

      {hostNotice && (
        <div
          role="status"
          className="flex shrink-0 items-center justify-between border-b border-[#b5d9fd] bg-[#eef6ff] px-5 py-1.5 text-xs text-[#1d2d3d]"
        >
          <span>{hostNotice}</span>
          <button
            type="button"
            onClick={() => setHostNotice(null)}
            className="font-medium text-[#2c455d] hover:underline"
          >
            Dismiss
          </button>
        </div>
      )}

      <main className="relative min-h-0 flex-1 overflow-hidden">
        {activeView === "workspace" && (
          <InsightsMicroFrontend
            key={`workspace-${remountEpoch}`}
            client={engine.client}
            initialExample={false}
            cache={{ seriesStore: false, snapshots: false }}
            principal="mfe-sandbox-operator"
            sessionRevision={remountEpoch}
            hostBridge={hostBridge}
            style={{ ["--insights-viewport-height" as string]: "calc(100dvh - 2.75rem)" }}
            onOpenApplication={(ref) =>
              setHostNotice(`Host bridge opened application ${ref.namespace}/${ref.name}`)
            }
            onBack={() => handleSelectView("integration")}
          />
        )}

        {activeView === "charts" && (
          <InsightsMicroFrontend
            key={`charts-${remountEpoch}`}
            client={engine.client}
            view="charts"
            initialExample={false}
            cache={{ seriesStore: false, snapshots: false }}
            hostBridge={hostBridge}
            style={{ ["--insights-viewport-height" as string]: "calc(100dvh - 2.75rem)" }}
          />
        )}

        {activeView === "embed" && (
          <EmbedSandboxView
            engine={engine}
            remountEpoch={remountEpoch}
            hostBridge={hostBridge}
          />
        )}
        {activeView === "integration" && (
          <IntegrationGuideView engine={engine} remountEpoch={remountEpoch} />
        )}
      </main>

      <MockWorkbenchDrawer
        open={mockDrawerOpen}
        onClose={() => setMockDrawerOpen(false)}
        config={config}
        traces={traces}
        onUpdateConfig={handleUpdateConfig}
        onTriggerRequery={handleTriggerRequery}
        onResetWorkspace={handleResetWorkspace}
        onClearTraces={() => engine.clearTraceLog()}
      />
    </div>
  )
}
