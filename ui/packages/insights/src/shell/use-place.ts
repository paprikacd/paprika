import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { serialiseDashboardView } from "../dashboard-view"
import type { InsightsPanel } from "../places"
import { bridgeBasePath, useHostBridge, type InsightsHostBridge } from "../platform/host-bridge"
import { isFullView, placeOf } from "./navigation"
import type { AfterViewActions } from "./types"

/** The address of a place: its name, what is picked in it, and the switches every Insights address keeps. */
export function placeAddress(panel: InsightsPanel, options: { alertId?: string | null; example?: boolean; bridge?: InsightsHostBridge } = {}): string {
  const params = new URLSearchParams({ panel })
  if (options.alertId) params.set("alert", options.alertId)
  if (options.example) params.set("example", "1")
  if (options.bridge?.routing !== "memory" && new URLSearchParams(location.search).get("insightsCache") === "off") params.set("insightsCache", "off")
  return `${bridgeBasePath(options.bridge)}?${params}`
}

/**
 * Keeps the workspace and the host's address in step. The host passes the place its address names (`initialPanel`) and
 * the workspace opens it whenever that changes; the workspace reports each place it opens itself (`onRouteSync`) and
 * the host writes it. A place that is already open changes nothing, so the two never answer each other.
 */
export function usePlace(
  backend: AfterViewActions["backend"],
  close: AfterViewActions["close"],
  confirmation: AfterViewActions["confirmation"],
  currentRoute: AfterViewActions["currentRoute"],
  dashboard: AfterViewActions["dashboard"],
  dirty: AfterViewActions["dirty"],
  explorerDirty: AfterViewActions["explorerDirty"],
  exploring: AfterViewActions["exploring"],
  focusedWidget: AfterViewActions["focusedWidget"],
  importingBundle: AfterViewActions["importingBundle"],
  initialPanel: AfterViewActions["initialPanel"],
  mode: AfterViewActions["mode"],
  navigateFromChart: AfterViewActions["navigateFromChart"],
  objectiveTitle: string | undefined,
  onPlaceChange: AfterViewActions["onPlaceChange"],
  onRouteSync: AfterViewActions["onRouteSync"],
  openQueryExplorer: AfterViewActions["openQueryExplorer"],
  panel: AfterViewActions["panel"],
  panelOpener: AfterViewActions["panelOpener"],
  selectedAlertId: string | null,
  setExploring: AfterViewActions["setExploring"],
  setMessage: AfterViewActions["setMessage"],
  showPanel: AfterViewActions["showPanel"],
  variableValues: AfterViewActions["variableValues"],
  widgetDraftDirty: AfterViewActions["widgetDraftDirty"],
) {
  const bridge = useHostBridge()
  const ready = mode !== "loading" && mode !== "unavailable"
  const place = placeOf(panel, exploring)
  const requested = initialPanel ?? null

  function goTo(next: InsightsPanel | null, refused?: () => void) {
    if (next === place && !(next === null && isFullView(panel))) return
    // Explore opens over what is there: a chart being edited waits under it, and is back when Explore closes.
    if (next === "explore") return openQueryExplorer()
    if (next === null && exploring) {
      setExploring(false)
      if (isFullView(panel)) close()
      return
    }
    navigateFromChart(() => {
      panelOpener.current = undefined
      close()
      setExploring(false)
      if (next) showPanel(next)
    }, refused)
  }

  // Counts the times the workspace stayed where it was although the address had moved on, so the address is put back.
  const [stays, setStays] = useState(0)
  // The place the address named last. Undefined until the workspace is ready to open one.
  const followed = useRef<InsightsPanel | null | undefined>(undefined)
  useEffect(() => {
    if (!onRouteSync || !ready) return
    // The address has moved on and is about to be followed, so where the workspace still stands is no news.
    if ((followed.current ?? null) !== requested) return
    const alertId = place === "alerts" ? selectedAlertId : null
    let address: string
    try {
      address = place
        ? placeAddress(place, { alertId, example: backend.example, bridge })
        : serialiseDashboardView(currentRoute ?? { dashboardId: dashboard.id }, { example: backend.example, bridge })
    } catch {
      // A view that cannot be linked keeps the address it has.
      return
    }
    onRouteSync({
      panel: place,
      address,
      dashboardId: dashboard.id,
      variables: variableValues,
      alertId,
      range: currentRoute?.range,
      from: currentRoute?.customTimeRange?.from,
      to: currentRoute?.customTimeRange?.to,
      refresh: currentRoute?.refresh !== undefined ? String(currentRoute.refresh) : undefined,
    })
    // `requested` is left out on purpose: a new address is followed below, and reported once its place is open.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [onRouteSync, ready, place, backend.example, bridge, dashboard.id, variableValues, selectedAlertId, currentRoute, stays])

  useEffect(() => {
    if (!ready || followed.current === requested) return
    const first = followed.current === undefined
    followed.current = requested
    if (first && requested === null) return
    goTo(requested, () => setStays((value) => value + 1))
  })

  // The host's bar names the place, so it needs the words that stand under the menu's own stop.
  const trail = useMemo(() => {
    if (!ready || place !== null) return []
    return [
      ...(dashboard.folder?.split("/").filter(Boolean) ?? []),
      dashboard.title,
      ...(panel === "history" ? ["History"] : panel === "objective" && objectiveTitle ? [objectiveTitle] : focusedWidget ? ["Edit chart"] : []),
    ]
  }, [ready, place, dashboard.folder, dashboard.title, panel, focusedWidget, objectiveTitle])
  useEffect(() => {
    if (ready) onPlaceChange?.({ panel: place, trail })
  }, [ready, onPlaceChange, place, trail])

  const { registerLeaveGuard } = bridge
  const unsaved = dirty || widgetDraftDirty || explorerDirty
  const ask = confirmation.ask
  const mayLeave = useCallback(async () => {
    if (importingBundle) {
      setMessage("Wait for the import to finish, then leave.")
      return false
    }
    return ask({ title: "Discard unsaved changes?", description: "Your unsaved dashboard and explorer query changes will be lost when you leave Insights.", action: "Discard changes" })
  }, [ask, importingBundle, setMessage])
  useEffect(() => {
    if (!registerLeaveGuard || !ready || (!unsaved && !importingBundle)) return
    return registerLeaveGuard(mayLeave)
  }, [registerLeaveGuard, ready, unsaved, importingBundle, mayLeave])
}
