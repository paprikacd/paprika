"use client"

import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react"
import "./gamma/action-menu"
import type { InsightsClient } from "./client"
import "./layout-compaction"
import "./schema"
import "./example"
import "./example-storage"
import "./provider-query-template"
import "./repository-examples/catalog-meta.json"
import "./lazy-panel"
import "./widget-editor-skeleton"
import { SavedQueryLibraryProvider } from "./saved-query-context"
import "./query-connections"
import "./saved-query-storage"
import "./bundle-import"
import "./saved-queries"
import "./fingerprint"
import "./use-mobile-navigation"
import "./dashboard-actions"
import "./use-builder-panel-focus"
import "./history"
import "./use-insights-shortcuts"
import "./shortcuts"
import "./use-workspace-refresh"
import "./canvas"
import { EmbedView } from "./embed-view"
import { dashboardsHref, exampleDashboardHref } from "./chart-browser/links"
import type { EmbedRequest } from "./embed-request"
import "./refresh-stagger"

import "./tile-controls"
import "./canvas-density"
import "./responsive-layout"
import "./query"
import "./dashboard-library"
import "./chart-apply"
import "./time-range"
import "./widget-library"
import { registerDefaultWidgetPlugins } from "./plugins/threshold-gauge"
import styles from "./insights.module.css"
import "./client"
import { SourceStatusContext } from "./source-status"
import { ReadingPauseProvider } from "./reading-pause"
import "./gamma/button"
import "./gamma/input"
import "./gamma/select"
import { GammaConfirmation } from "./gamma/confirmation"
import "./gamma/scroll-lock"
import gammaTheme from "./gamma/gamma-theme.module.css"
import "./dashboard-variables"
import "./dashboard-description"
import "./variable-options"
import "./insights-theme"
import "./drilldown"
import "./layout-edit"

import "./dashboard-view"
import { useHostBridge } from "./platform/host-bridge"
import { WorkspaceOperationsProvider } from "./workspace-events-context"
import {
  resolveApplicationsForDashboard,
  type ApplicationRef,
  type PaprikaApplicationSummary,
} from "./application-matching"
import {
  buildFocusedDashboardViewState,
  computeIncidentFocusWindow,
  resolveEventTargets,
  type FocusableEventLike,
} from "./incident-focus"
import type { ObservationWindow } from "./time-window"
import { AlertingView, EventsView, LogExplorerView, ShortcutList, WorkbenchesHub } from "./shell/lazy-panels"
import { NO_VARIABLES } from "./shell/constants"
import { useWorkspace } from "./shell/use-workspace"
import { useWorkspaceBackend, type InsightsCacheOptions } from "./shell/workspace-backend"
import { useSavedQueryLibrary } from "./shell/use-saved-query-library"
import { useDashboardSession } from "./shell/use-dashboard-session"
import { useShellLayout } from "./shell/use-shell-layout"
import { useSourceCatalog } from "./shell/use-source-catalog"
import { useLiveSync } from "./shell/use-live-sync"
import { useTileActions } from "./shell/use-tile-actions"
import { useWorkspaceBoot } from "./shell/use-workspace-boot"
import { useDashboardData } from "./shell/use-dashboard-data"
import { usePanels } from "./shell/use-panels"
import { useDocumentActions } from "./shell/use-document-actions"
import { useViewActions } from "./shell/use-view-actions"
import { renderPanelRouter } from "./shell/panel-router"
import { renderUnavailableScreen } from "./shell/unavailable-screen"
import { renderLoadingScreen } from "./shell/loading-screen"
import { renderCanvasArea } from "./shell/canvas-area"
import { renderWorkspaceNotices } from "./shell/workspace-notices"
import { renderDashboardToolbar } from "./shell/dashboard-toolbar"
import { renderDashboardHeader } from "./shell/dashboard-header"
import { renderDashboardTopbar } from "./shell/dashboard-topbar"
import { renderInsightsSidebar } from "./shell/insights-sidebar"


registerDefaultWidgetPlugins()

export interface InsightsAppProps {
  client: InsightsClient
  initialExample?: boolean
  onBack?: () => void
  /** Changes when the host renews its session; a sign-in banner reloads its sources on a change. */
  sessionRevision?: number
  /** The signed-in principal, stable across token renewals. Variable values are cached per principal. */
  principal?: string
  /** Opens the Paprika application page. Without it, an application link reports that it opens from the console. */
  onOpenApplication?: (ref: { namespace: string; name: string }) => void
  /** Known Paprika applications for resolving dashboard coverage, app-scoped alerts, and timeline events. */
  applications?: readonly ApplicationRef[]
  /** Optional rich Paprika application summaries (releases, lifecycle, resources) for Alert Detail drilldown. */
  applicationSummaries?: readonly PaprikaApplicationSummary[]
  /** Optional full-workspace or builder panel to open as soon as the workspace finishes booting. */
  initialPanel?: "alerts" | "logs" | "workbenches" | "events" | null
  /** Optional application filter to pre-select when opening the Alerts view. */
  initialAlertApp?: ApplicationRef | null
  /** Optional specific alert rule ID to open directly in Alert Detail view. */
  initialAlertId?: string | null
  /** Optional callback invoked when the active workspace panel, dashboard, variables, time window, or selected alert changes. */
  onRouteSync?: (route: {
    panel: "alerts" | "logs" | "workbenches" | "events" | null
    dashboardId: string
    variables: Record<string, string | string[]>
    alertId: string | null
    range?: string
    from?: string
    to?: string
    refresh?: string
  }) => void
  /** Embed mode: one widget of the linked dashboard, read-only, with none of the workspace around it. */
  embed?: EmbedRequest | null
  /** "charts" opens the chart browser in place of the workspace: every chart type, drawn with sample data. */
  view?: "charts"
  /** Client-side caching. Both default to true. The URL parameter insightsCache=off turns both off. */
  cache?: InsightsCacheOptions
}


// The chart browser opens only from its own address, so its code and the example library stay out of the first view.
const ChartBrowser = lazy(() => import("./chart-browser/chart-browser"))

export default function InsightsApp({ embed, view, ...props }: InsightsAppProps) {
  // Embed mode and the chart browser are decided before the workspace mounts, so neither runs the workspace's loads or effects.
  if (embed) return <EmbedView client={props.client} embed={embed} />
  if (view === "charts")
    return (
      <Suspense fallback={<p role="status" className="p-10 text-sm text-muted-foreground">Opening chart types…</p>}>
        <ChartBrowser dashboardsHref={dashboardsHref(props.initialExample === true)} exampleHref={exampleDashboardHref} />
      </Suspense>
    )
  return <InsightsWorkspace {...props} />
}

const NO_APPLICATIONS: readonly ApplicationRef[] = []

function InsightsWorkspace({
  sessionRevision,
  principal,
  client,
  initialExample = false,
  onBack,
  onOpenApplication,
  applications = NO_APPLICATIONS,
  applicationSummaries,
  initialPanel = null,
  initialAlertApp = null,
  initialAlertId = null,
  onRouteSync,
  cache,
}: Omit<InsightsAppProps, "embed" | "view">) {
  const hostBridge = useHostBridge()
  const [
    activeExample,
    canRedo,
    canUndo,
    dashboard,
    editorMounted,
    endGroup,
    exampleGeneration,
    exampleStarting,
    galleryMounted,
    latestDocument,
    markEditorMounted,
    markGalleryMounted,
    markManageMounted,
    markProvidersMounted,
    markSourceMounted,
    mode,
    mounted,
    mountedPanels,
    providers,
    redo,
    reset,
    resolvedTheme,
    setExampleStarting,
    setMode,
    setProviders,
    setTheme,
    setUnsupportedProviders,
    setWorkspace,
    setWorkspaceFailed,
    theme,
    undo,
    unsupportedProviders,
    update,
    workspace,
    workspaceFailed,
  ] = useWorkspace()
  const [
    backend,
    snapshotStore,
  ] = useWorkspaceBackend(
    client,
    activeExample,
    cache,
  )
  const [
    dashboards,
    explorerDirty,
    explorerOpened,
    explorerSource,
    exploring,
    inspectingQueries,
    libraryClient,
    libraryMutation,
    managed,
    queriesError,
    queriesLoaded,
    queriesLoading,
    reloadManaged,
    savedQueries,
    setDashboards,
    setExplorerDirty,
    setExplorerOpened,
    setExplorerSource,
    setExploring,
    setInspectingQueries,
    setLibraryRevision,
    setManaged,
    setQueriesError,
    setQueriesLoaded,
    updateSavedQueries,
  ] = useSavedQueryLibrary(
    backend,
    latestDocument,
    mode,
  )
  // The open dashboard's ownership record, when it is managed elsewhere.
  const managedRecord = managed[dashboard.id]
  const [
    applyView,
    busy,
    currentRoute,
    editing,
    enterCopyEdit,
    enterEdit,
    error,
    exitEdit,
    importingBundle,
    invalidWidgetSaveHintId,
    linkNotice,
    message,
    messageAction,
    panel,
    readingPaused,
    reflectView,
    remoteDashboard,
    returnTo,
    saveFindings,
    saved,
    selected,
    setBusy,
    setError,
    setImportingBundle,
    setLinkNotice,
    setMessage,
    setMessageAction,
    setPanel,
    setReadingPaused,
    setRemoteDashboard,
    setReturnTo,
    setSaveFindings,
    setSaved,
    setSelected,
    setShortcutsOpen,
    setWidgetDraftDirty,
    setWidgetDraftValid,
    setWidgetPreview,
    shortcutsOpen,
    showView,
    widgetDraftDirty,
    widgetDraftValid,
    widgetOpener,
    widgetPreview,
  ] = useDashboardSession(
    backend,
    dashboard,
    managed,
  )
  const [
    canvasMode,
    compactNavigationExpanded,
    compactShell,
    confirmation,
    dense,
    drawerOpen,
    finePointer,
    isMobile,
    layoutRoot,
    mobileSidebar,
    navigation,
    navigationToggle,
    panelHidden,
    panelOpener,
    phoneViewport,
    planRevision,
    search,
    setCanvasMode,
    setCompactNavigationExpanded,
    setDense,
    setMobileSidebar,
    setPanelHidesSidebar,
    setSearch,
    setSidebar,
    setSidebarOverride,
    setWidePanel,
    sidebar,
    sidebarOpenWidth,
    sidebarOverride,
    sidebarShown,
    widePanel,
  ] = useShellLayout(
    editing,
    exploring,
    panel,
  )
  const [
    acceptCatalog,
    advanceEnd,
    autoTick,
    bannerRetry,
    bundleImportActive,
    bundleImporter,
    catalogWaiters,
    end,
    etags,
    focusBannerRetry,
    lastSyncInputs,
    openRequest,
    queryRevision,
    refreshCatalog,
    refreshedAt,
    retry,
    retryFocus,
    retrySources,
    setQueryRevision,
    setRefreshedAt,
    setRetry,
    setSourceRequest,
    setSources,
    sourceContext,
    sourceNoticeRef,
    sourceRequest,
    sources,
    workspaceRegion,
  ] = useSourceCatalog(
    client,
    editing,
    mode,
    sessionRevision,
    setProviders,
    setUnsupportedProviders,
  )
  const [
    dirty,
    focusTitleOnEdit,
    saveButton,
    syncError,
    titleField,
    variableValues,
    viewDashboard,
    viewDiffers,
  ] = useLiveSync(
    applyView,
    busy,
    client,
    currentRoute,
    dashboard,
    dashboards,
    editing,
    etags,
    explorerDirty,
    importingBundle,
    lastSyncInputs,
    libraryMutation,
    mode,
    openRequest,
    panel,
    queriesLoading,
    reset,
    saved,
    savedQueries,
    setDashboards,
    setQueriesError,
    setQueriesLoaded,
    setRemoteDashboard,
    setSaved,
    updateSavedQueries,
  )
  const [
    actionsRegion,
    applePlatform,
    builderPanel,
    chartCommands,
    currentWidget,
    duplicateTile,
    editingWidget,
    focusAfterSave,
    focusedWidget,
    noticeWithUndo,
    phoneShell,
    previewWidget,
    queryFieldSnapshot,
    queryResultSnapshot,
    registerChartCommands,
    removeTile,
    setQueryFieldSnapshot,
    setQueryResultSnapshot,
    setSaveRevision,
  ] = useTileActions(
    busy,
    confirmation,
    dashboard,
    editing,
    editorMounted,
    exploring,
    galleryMounted,
    importingBundle,
    latestDocument,
    layoutRoot,
    mountedPanels,
    panel,
    panelOpener,
    phoneViewport,
    redo,
    saveButton,
    selected,
    setError,
    setMessage,
    setMessageAction,
    setShortcutsOpen,
    setWorkspace,
    setWorkspaceFailed,
    titleField,
    undo,
    update,
    widgetDraftDirty,
    widgetOpener,
    widgetPreview,
    workspace,
    workspaceFailed,
  )

  const [
    enterExample,
  ] = useWorkspaceBoot(
    acceptCatalog,
    advanceEnd,
    applyView,
    bannerRetry,
    catalogWaiters,
    client,
    dirty,
    drawerOpen,
    etags,
    exampleGeneration,
    explorerDirty,
    focusBannerRetry,
    importingBundle,
    initialExample,
    mode,
    mounted,
    navigation,
    navigationToggle,
    readingPaused,
    reset,
    retry,
    retryFocus,
    setDashboards,
    setError,
    setExampleStarting,
    setLinkNotice,
    setManaged,
    setMobileSidebar,
    setMode,
    setProviders,
    setSaved,
    setSourceRequest,
    setSources,
    setUnsupportedProviders,
    setWorkspace,
    setWorkspaceFailed,
    showView,
    snapshotStore,
    sourceNoticeRef,
    sourceRequest,
    sources,
    viewDashboard,
    widgetDraftDirty,
    workspaceRegion,
  )

  const [
    alignedEnd,
    builderClient,
    fetcher,
    range,
    scheduledFetcher,
    variableCatalog,
    variableLoaders,
  ] = useDashboardData(
    backend,
    end,
    principal,
    providers,
    queriesError,
    queriesLoading,
    queryRevision,
    refreshedAt,
    savedQueries,
    sourceContext,
    variableValues,
    viewDashboard,
  )
  const [
    close,
    leaveWidget,
    navigateFromChart,
    openBuilderPanel,
    selectWidget,
    showPanel,
  ] = usePanels(
    bundleImportActive,
    compactShell,
    confirmation,
    editing,
    enterEdit,
    exploring,
    focusedWidget,
    isMobile,
    layoutRoot,
    navigation,
    panel,
    panelOpener,
    planRevision,
    setExploring,
    setMessage,
    setMessageAction,
    setMobileSidebar,
    setPanel,
    setPanelHidesSidebar,
    setSelected,
    setSidebarOverride,
    setWidePanel,
    setWidgetDraftDirty,
    setWidgetPreview,
    sidebar,
    sidebarOpenWidth,
    sidebarOverride,
    widgetDraftDirty,
    widgetOpener,
  )
  const [
    addWidget,
    applyDocument,
    confirmDiscard,
    declareVariable,
    drilldown,
    editManagedCopy,
    layoutUpdate,
    openDashboard,
    save,
    saveDocument,
    saveLatest,
    selectDashboardContext,
    selectDashboardTime,
    syncVariableDefinitions,
    linkSavedQuery,
  ] = useDocumentActions(
    advanceEnd,
    applyView,
    backend,
    busy,
    chartCommands,
    close,
    confirmation,
    currentRoute,
    dashboard,
    dashboards,
    dirty,
    enterCopyEdit,
    enterEdit,
    etags,
    exitEdit,
    focusAfterSave,
    latestDocument,
    managed,
    navigateFromChart,
    onOpenApplication,
    openRequest,
    providers,
    range,
    reflectView,
    reloadManaged,
    reset,
    saved,
    selectWidget,
    setBusy,
    setDashboards,
    setError,
    setExploring,
    setLinkNotice,
    setMessage,
    setMessageAction,
    setMobileSidebar,
    setReturnTo,
    setSaveFindings,
    setSaveRevision,
    setSaved,
    update,
    variableValues,
    widgetDraftDirty,
    widgetDraftValid,
  )

  const [
    applyDashboardVariables,
    applyRestoredDocument,
    changeViewRange,
    changeViewRefresh,
    createDashboard,
    deleteDashboard,
    duplicateDashboard,
    exploreProvider,
    historyAvailable,
    importBundle,
    moveDashboard,
    openQueryExplorer,
    refreshSavedQueries,
    releaseDashboard,
    reloadRemoteDashboard,
    resetViewRange,
    reviewBundle,
    setViewAsDefault,
  ] = useViewActions(
    advanceEnd,
    applyView,
    backend,
    bundleImportActive,
    bundleImporter,
    busy,
    client,
    close,
    confirmDiscard,
    confirmation,
    currentRoute,
    dashboard,
    dashboards,
    dirty,
    editing,
    enterEdit,
    etags,
    exitEdit,
    explorerDirty,
    importingBundle,
    latestDocument,
    libraryClient,
    libraryMutation,
    managed,
    openRequest,
    panel,
    panelOpener,
    providers,
    reloadManaged,
    reset,
    saveButton,
    setBusy,
    setDashboards,
    setError,
    setExplorerDirty,
    setExplorerOpened,
    setExplorerSource,
    setExploring,
    setImportingBundle,
    setLibraryRevision,
    setLinkNotice,
    setMessage,
    setMobileSidebar,
    setQueryRevision,
    setRemoteDashboard,
    setReturnTo,
    setSaved,
    showPanel,
    update,
    updateSavedQueries,
    viewDashboard,
    widgetDraftDirty,
  )

  const [alertAppFilter, setAlertAppFilter] = useState<ApplicationRef | null>(initialAlertApp ?? null)
  const [prevInitialAlertApp, setPrevInitialAlertApp] = useState(initialAlertApp)
  if (initialAlertApp !== prevInitialAlertApp) {
    setPrevInitialAlertApp(initialAlertApp)
    setAlertAppFilter(initialAlertApp ?? null)
  }

  const [selectedAlertId, setSelectedAlertId] = useState<string | null>(initialAlertId ?? null)
  const [prevInitialAlertId, setPrevInitialAlertId] = useState(initialAlertId)
  if (initialAlertId !== prevInitialAlertId) {
    setPrevInitialAlertId(initialAlertId)
    setSelectedAlertId(initialAlertId ?? null)
  }
  const appliedInitialPanel = useRef(false)

  useEffect(() => {
    if (!initialPanel || appliedInitialPanel.current) return
    if (mode === "loading" || mode === "unavailable") return
    appliedInitialPanel.current = true
    openBuilderPanel(initialPanel)
  }, [initialPanel, mode, openBuilderPanel])

  useEffect(() => {
    if (!onRouteSync || mode === "loading" || mode === "unavailable") return
    // Wait until initialPanel has been applied on first boot before syncing route
    if (initialPanel && !appliedInitialPanel.current) return
    const routePanel =
      panel === "alerts" || panel === "logs" || panel === "workbenches" || panel === "events"
        ? panel
        : null
    onRouteSync({
      panel: routePanel,
      dashboardId: dashboard.id,
      variables: variableValues,
      alertId: routePanel === "alerts" ? selectedAlertId : null,
      range: currentRoute?.range,
      from: currentRoute?.customTimeRange?.from,
      to: currentRoute?.customTimeRange?.to,
      refresh: currentRoute?.refresh !== undefined ? String(currentRoute.refresh) : undefined,
    })
  }, [
    onRouteSync,
    mode,
    initialPanel,
    panel,
    dashboard.id,
    variableValues,
    selectedAlertId,
    currentRoute?.range,
    currentRoute?.customTimeRange?.from,
    currentRoute?.customTimeRange?.to,
    currentRoute?.refresh,
  ])

  const coveredApplications = useMemo(
    () => resolveApplicationsForDashboard(dashboard, applications, variableValues),
    [dashboard, applications, variableValues],
  )

  const onOpenAlertsForApp = (ref: ApplicationRef) => {
    setAlertAppFilter(ref)
    openBuilderPanel("alerts")
  }

  const handleOpenAlertById = (alertId: string, appRef?: ApplicationRef) => {
    if (appRef) setAlertAppFilter(appRef)
    setSelectedAlertId(alertId)
    openBuilderPanel("alerts")
  }

  const handleOpenDashboardFromAlert = (
    dashboardId: string,
    appRef?: ApplicationRef,
    options?: {
      window?: ObservationWindow
      extraVariables?: Record<string, string>
      service?: string
    },
  ) => {
    const target = dashboards.find((entry) => entry.id === dashboardId)
    if (!target) return
    const nextState = buildFocusedDashboardViewState(target, {
      application: appRef,
      service: options?.service ?? appRef?.name,
      extraVariables: options?.extraVariables,
      window: options?.window,
    })
    void openDashboard(target, nextState)
  }

  const handleOpenEventDashboard = (event: FocusableEventLike, dashboardId?: string) => {
    const resolved = resolveEventTargets(event, dashboards, [], applications)
    const targetId = dashboardId ?? resolved.primaryDashboard?.dashboard.id
    const target = targetId ? dashboards.find((entry) => entry.id === targetId) : resolved.primaryDashboard?.dashboard
    if (!target) return
    const focusWindow = resolved.focusWindow ?? computeIncidentFocusWindow(event.timestamp, event.endTimestamp)
    const nextState = buildFocusedDashboardViewState(target, {
      application: resolved.application,
      service: resolved.service,
      window: focusWindow,
    })
    void openDashboard(target, nextState)
  }

  if (mode === "loading")
    return (
      renderLoadingScreen(resolvedTheme)
    )
  if (mode === "unavailable")
    return (
      renderUnavailableScreen(enterExample, error, exampleStarting, resolvedTheme, setMode, setRetry, workspaceFailed)
    )

  const fullWorkspaceView = panel === "alerts" || panel === "events" || panel === "logs" || panel === "workbenches"

  return (
    <WorkspaceOperationsProvider
      client={client}
      dashboardId={dashboard.id}
      coveredApplications={coveredApplications}
      dashboards={dashboards}
      applications={applications}
      onFocusTimeWindow={selectDashboardTime}
      onOpenEventDashboard={handleOpenEventDashboard}
      onOpenApplication={onOpenApplication}
      onOpenAlert={handleOpenAlertById}
    >
    <SavedQueryLibraryProvider queries={savedQueries} variables={dashboard.variables ?? NO_VARIABLES} values={variableValues} loading={queriesLoading} error={queriesError} onOpenExplorer={openQueryExplorer} onRefresh={refreshSavedQueries} onDeclareVariable={declareVariable} dashboardId={dashboard.id}>
    <ReadingPauseProvider
      paused={readingPaused}
      setPaused={setReadingPaused}
      onResume={() => {
        advanceEnd(false)
        setRefreshedAt(Date.now())
        setQueryRevision((value) => value + 1)
      }}
    >
    <SourceStatusContext.Provider value={sourceContext}>
    <div ref={layoutRoot} className={`${styles.root} ${gammaTheme.scope}`} data-insights-theme={resolvedTheme} data-density={dense && !editing ? "compact" : "standard"} data-compact-shell={compactShell || undefined} data-phone-shell={phoneShell || undefined} data-widget-focus={focusedWidget || undefined}>
      <GammaConfirmation request={confirmation.request} onResolve={confirmation.resolve} />
      {drawerOpen && (
        <button type="button"
          className={styles.sidebarBackdrop}
          aria-hidden="true"
          tabIndex={-1}
          onClick={() => setMobileSidebar(false)}
        />
      )}
      {renderInsightsSidebar(backend, bundleImportActive, close, compactNavigationExpanded, compactShell, confirmation, createDashboard, dashboard, dashboards, dirty, drawerOpen, explorerDirty, exploring, focusedWidget, importingBundle, isMobile, managed, mobileSidebar, moveDashboard, navigation, onBack, openBuilderPanel, openDashboard, openQueryExplorer, panel, providers, savedQueries, search, setExploring, setMobileSidebar, setReturnTo, setSearch, sidebarShown, widgetDraftDirty)}
      <div className={styles.workspace} data-density={dense && !editing && canvasMode === "wide" ? "compact" : "standard"} inert={drawerOpen || undefined}>
        {renderDashboardTopbar(compactNavigationExpanded, compactShell, dashboard, dashboards, drawerOpen, explorerOpened, explorerSource, exploring, isMobile, libraryClient, mobileSidebar, navigationToggle, openDashboard, panel, panelHidden, providers, queriesError, queriesLoaded, queriesLoading, savedQueries, setCompactNavigationExpanded, setExplorerDirty, setExploring, setLibraryRevision, setMobileSidebar, setPanelHidesSidebar, setSidebar, setSidebarOverride, sidebar, sidebarShown, updateSavedQueries, linkSavedQuery, variableValues)}
        {panel === "alerts" && !exploring && (
          <section className={styles.explorerArea} aria-label="Alerts and SLO rules">
            <Suspense fallback={<p className={styles.loading} role="status">Loading alerting…</p>}>
              <AlertingView
                providers={providers}
                applications={applications}
                applicationSummaries={applicationSummaries}
                dashboards={dashboards}
                initialApplicationFilter={alertAppFilter}
                initialSelectedAlertId={selectedAlertId}
                onSelectedAlertChange={setSelectedAlertId}
                onOpenApplication={onOpenApplication}
                onOpenDashboard={handleOpenDashboardFromAlert}
                onClose={close}
              />
            </Suspense>
          </section>
        )}
        {panel === "events" && !exploring && (
          <section className={styles.explorerArea} aria-label="Events and correlation">
            <Suspense fallback={<p className={styles.loading} role="status">Loading events…</p>}>
              <EventsView
                dashboards={dashboards}
                applications={applications}
                onOpenApplication={onOpenApplication}
                onOpenDashboard={handleOpenDashboardFromAlert}
                onOpenAlert={handleOpenAlertById}
                onClose={close}
              />
            </Suspense>
          </section>
        )}
        {panel === "logs" && !exploring && (
          <section className={styles.explorerArea} aria-label="Log Explorer">
            <Suspense fallback={<p className={styles.loading} role="status">Loading log explorer…</p>}>
              <LogExplorerView client={client} onClose={close} />
            </Suspense>
          </section>
        )}
        {panel === "workbenches" && !exploring && (
          <section className={styles.explorerArea} aria-label="Deep Workbenches">
            <Suspense fallback={<p className={styles.loading} role="status">Loading workbenches…</p>}>
              <WorkbenchesHub client={client} providers={providers} onClose={close} />
            </Suspense>
          </section>
        )}
        <section ref={workspaceRegion} tabIndex={-1} hidden={exploring || fullWorkspaceView} aria-label="Dashboard workspace">
        {renderDashboardHeader(actionsRegion, applePlatform, backend, busy, canvasMode, changeViewRefresh, compactShell, currentRoute, dashboard, dense, editing, endGroup, enterEdit, focusTitleOnEdit, historyAvailable, importingBundle, inspectingQueries, invalidWidgetSaveHintId, isMobile, openBuilderPanel, panel, phoneShell, save, saveButton, setDense, setError, setInspectingQueries, setMessage, setShortcutsOpen, setTheme, theme, titleField, update, variableValues, viewDashboard, widgetDraftValid, managedRecord, editManagedCopy, releaseDashboard, hostBridge, coveredApplications, onOpenApplication, onOpenAlertsForApp)}
        {renderDashboardToolbar(advanceEnd, applePlatform, applyDashboardVariables, canRedo, canUndo, changeViewRange, changeViewRefresh, dashboard, declareVariable, editing, importingBundle, inspectingQueries, invalidWidgetSaveHintId, openBuilderPanel, panel, phoneShell, range, redo, resetViewRange, setInspectingQueries, setLibraryRevision, setQueryRevision, setRefreshedAt, setViewAsDefault, undo, variableLoaders, variableValues, viewDashboard, viewDiffers, widgetDraftValid)}
        {renderWorkspaceNotices(backend, bannerRetry, busy, client, dashboard, dashboards, error, fetcher, importingBundle, inspectingQueries, linkNotice, message, messageAction, openDashboard, reloadRemoteDashboard, remoteDashboard, retrySources, returnTo, saveFindings, scheduledFetcher, selectWidget, setError, setInspectingQueries, setLinkNotice, setMessage, setMessageAction, setReturnTo, sourceNoticeRef, sources, syncError)}
        <div className={styles.workArea}>
          {renderCanvasArea(alignedEnd, autoTick, backend, builderClient, builderPanel, busy, canvasMode, client, close, compactShell, currentWidget, dashboard, dashboards, dense, dirty, drilldown, duplicateTile, editing, editingWidget, enterEdit, exitEdit, exploring, fetcher, finePointer, focusedWidget, importingBundle, latestDocument, layoutUpdate, leaveWidget, markEditorMounted, noticeWithUndo, openBuilderPanel, panel, phoneViewport, previewWidget, providers, queryFieldSnapshot, queryResultSnapshot, range, registerChartCommands, removeTile, save, saveDocument, saveLatest, scheduledFetcher, selectDashboardContext, selectDashboardTime, selectWidget, selected, setCanvasMode, setError, setMessage, setMessageAction, setQueryFieldSnapshot, setQueryResultSnapshot, setShortcutsOpen, setWidgetDraftDirty, setWidgetDraftValid, setWidgetPreview, update, variableValues, viewDashboard, widgetDraftDirty, widgetDraftValid, widgetOpener)}
          {panel && panel !== "widget" && !fullWorkspaceView && (
            renderPanelRouter(acceptCatalog, addWidget, applyDocument, applyRestoredDocument, backend, builderPanel, busy, client, close, dashboard, dashboards, deleteDashboard, dirty, duplicateDashboard, endGroup, enterEdit, exploreProvider, importBundle, importingBundle, managedRecord, markGalleryMounted, markManageMounted, markProvidersMounted, markSourceMounted, openBuilderPanel, panel, providers, refreshCatalog, refreshSavedQueries, reviewBundle, saved, savedQueries, selectDashboardTime, selectWidget, setLibraryRevision, setQueryRevision, setSourceRequest, syncVariableDefinitions, unsupportedProviders, update, variableCatalog, widePanel, widgetDraftDirty, workspace, workspaceFailed, applications, coveredApplications, onOpenApplication)
          )}
        </div>
        </section>
      </div>
    {shortcutsOpen && <Suspense fallback={null}><ShortcutList isMac={applePlatform} onClose={() => setShortcutsOpen(false)} /></Suspense>}
    </div>
    </SourceStatusContext.Provider>
    </ReadingPauseProvider>
    </SavedQueryLibraryProvider>
    </WorkspaceOperationsProvider>
  )
}
