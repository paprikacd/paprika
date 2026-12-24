import { Suspense } from "react"
import { MAX_WIDGETS, type Widget } from "../schema"
import { LazyFailure, LazyPanelBoundary, MountSignal } from "../lazy-panel"
import { WidgetLibrary } from "../widget-library"
import styles from "../insights.module.css"
import { GammaButton } from "../gamma/button"
import { LineState } from "../page/page"
import { SloDetailView, DashboardHistory, DocumentEditor, ProviderManager, DashboardManager, AIBuilder, RepositoryGallery, StarterPicker, EventsManagerPanel } from "./lazy-panels"
import type { Shell } from "./types"
import type { ManagedRecord } from "../client"
import type { PreflightSampleFetcher } from "../target-preflight"
import type { ApplicationRef } from "../application-unification"
import { isFullView } from "./navigation"

export function renderPanelRouter(
  acceptCatalog: Shell["acceptCatalog"],
  addWidget: Shell["addWidget"],
  applyDocument: Shell["applyDocument"],
  applyRestoredDocument: Shell["applyRestoredDocument"],
  backend: Shell["backend"],
  builderPanel: Shell["builderPanel"],
  busy: Shell["busy"],
  client: Shell["client"],
  close: Shell["close"],
  leaveView: () => void,
  dashboard: Shell["dashboard"],
  dashboards: Shell["dashboards"],
  deleteDashboard: Shell["deleteDashboard"],
  dirty: Shell["dirty"],
  duplicateDashboard: Shell["duplicateDashboard"],
  endGroup: Shell["endGroup"],
  enterEdit: Shell["enterEdit"],
  exploreProvider: Shell["exploreProvider"],
  fetcher: Shell["fetcher"],
  importBundle: Shell["importBundle"],
  importingBundle: Shell["importingBundle"],
  managedRecord: ManagedRecord | undefined,
  markGalleryMounted: Shell["markGalleryMounted"],
  markManageMounted: Shell["markManageMounted"],
  markProvidersMounted: Shell["markProvidersMounted"],
  markSourceMounted: Shell["markSourceMounted"],
  objective: Widget | undefined,
  openBuilderPanel: Shell["openBuilderPanel"],
  panel: Shell["panel"],
  providers: Shell["providers"],
  range: Shell["range"],
  refreshCatalog: Shell["refreshCatalog"],
  refreshSavedQueries: Shell["refreshSavedQueries"],
  reviewBundle: Shell["reviewBundle"],
  saved: Shell["saved"],
  savedQueries: Shell["savedQueries"],
  selectDashboardTime: Shell["selectDashboardTime"],
  selectWidget: Shell["selectWidget"],
  setLibraryRevision: Shell["setLibraryRevision"],
  setQueryRevision: Shell["setQueryRevision"],
  setSourceRequest: Shell["setSourceRequest"],
  syncVariableDefinitions: Shell["syncVariableDefinitions"],
  sourceContext: Shell["sourceContext"],
  unsupportedProviders: Shell["unsupportedProviders"],
  update: Shell["update"],
  variableCatalog: Shell["variableCatalog"],
  widePanel: Shell["widePanel"],
  widgetDraftDirty: Shell["widgetDraftDirty"],
  workspace: Shell["workspace"],
  workspaceFailed: Shell["workspaceFailed"],
  applications: readonly ApplicationRef[] = [],
  coveredApplications: readonly ApplicationRef[] = [],
  onOpenApplication?: (ref: ApplicationRef) => void,
) {
  const preflightFetcher: PreflightSampleFetcher = (request, signal) => {
    const { maxSeries, ...queryRequest } = request
    return client.query(queryRequest, signal, { replayCapacity: false }).then((result) => ({
      ...result,
      series: result.series ? result.series.slice(0, maxSeries) : result.series,
    }))
  }

  return (
    <aside
      ref={builderPanel}
      tabIndex={-1}
      className={isFullView(panel) ? styles.viewPanel : `${styles.panel} ${(panel === "source" || panel === "examples") && widePanel ? styles.widePanel : ""}`}
      aria-label="Builder panel"
    >
      {panel === "examples" && (workspaceFailed ? (
        <LazyFailure label="Dashboard examples" kind="load" unsaved={dirty || widgetDraftDirty} onClose={close} />
      ) : workspace ? (
        <LazyPanelBoundary label="Dashboard examples" unsaved={dirty || widgetDraftDirty} onClose={close}>
          <Suspense fallback={<p className={styles.loading} role="status">Loading examples…</p>}>
            <RepositoryGallery entries={workspace.repositoryExamples} mode={backend.kind} providers={providers} onImportBundle={importBundle} onReviewBundle={reviewBundle} validateDocument={client.validate} preflightFetcher={preflightFetcher} onRefreshQueries={refreshSavedQueries} onClose={close} />
            <MountSignal onMount={markGalleryMounted} />
          </Suspense>
        </LazyPanelBoundary>
      ) : <p className={styles.loading} role="status">Loading examples…</p>)}
      {panel === "starters" && client.listStarters && client.getStarter && (
        <LazyPanelBoundary label="Templates" unsaved={dirty || widgetDraftDirty} onClose={close}>
          <Suspense fallback={<p className={styles.loading} role="status">Loading templates…</p>}>
            <StarterPicker
              listStarters={client.listStarters}
              getStarter={client.getStarter}
              providers={providers}
              onImportBundle={importBundle}
              onReviewBundle={reviewBundle}
              validateDocument={client.validate}
              preflightFetcher={preflightFetcher}
              onRefreshQueries={refreshSavedQueries}
              onClose={close}
            />
          </Suspense>
        </LazyPanelBoundary>
      )}
      {panel === "source" && (
        <LazyPanelBoundary label="Dashboard source" unsaved={dirty || widgetDraftDirty} onClose={close}>
          <Suspense fallback={<p className={styles.loading} role="status">Loading dashboard source…</p>}>
            <DocumentEditor
              key={dashboard.id}
              dashboard={dashboard}
              providers={providers}
              onImportBundle={importBundle}
              onReviewBundle={reviewBundle}
              onRefreshQueries={refreshSavedQueries}
              checkDocument={client.validate}
              preflightFetcher={preflightFetcher}
              onFocusWidget={selectWidget}
              onApply={applyDocument}
              onClose={close}
              readOnly={!!managedRecord}
            />
            <MountSignal onMount={markSourceMounted} />
          </Suspense>
        </LazyPanelBoundary>
      )}
      {panel === "ai" && (
        <Suspense
          fallback={
            <p className={styles.loading}>Loading AI builder…</p>
          }
        >
          <AIBuilder
            dashboard={dashboard}
            providers={providers}
            onApply={applyDocument}
            onClose={close}
            checkDocument={client.validate}
            onFocusWidget={selectWidget}
            observe={!!client.observeConnection}
            unsaved={dirty}
          />
        </Suspense>
      )}
      {panel === "add" && (
        <WidgetLibrary
          onAdd={addWidget}
          onClose={close}
          onAI={() => openBuilderPanel("ai")}
          disabled={dashboard.widgets.length >= MAX_WIDGETS}
        />
      )}
      {panel === "events-drawer" && (
        <LazyPanelBoundary label="Chart events" unsaved={dirty || widgetDraftDirty} onClose={close}>
          <Suspense fallback={<p className={styles.loading} role="status">Loading events…</p>}>
            <EventsManagerPanel
              dashboardId={dashboard.id}
              dashboardTitle={dashboard.title}
              applications={applications}
              coveredApplications={coveredApplications}
              onOpenApplication={onOpenApplication}
              onFocusTimeWindow={selectDashboardTime}
              onClose={close}
            />
          </Suspense>
        </LazyPanelBoundary>
      )}
      {panel === "providers" && (
        <LazyPanelBoundary label="Data sources" unsaved={dirty || widgetDraftDirty} onClose={leaveView}>
          <Suspense fallback={<p className={styles.loading} role="status">Loading data sources…</p>}>
            <ProviderManager
              client={client}
              providers={providers}
              unsupportedProviders={unsupportedProviders}
              example={backend.example}
              onClose={leaveView}
              onExplore={exploreProvider}
              loadCatalog={refreshCatalog}
              onChange={(catalog) => {
                // The manager's listing is authoritative now: it replaces any failed or pending load.
                acceptCatalog(catalog)
                setSourceRequest(null)
                setQueryRevision((value) => value + 1)
                setLibraryRevision((value) => value + 1)
              }}
            />
            <MountSignal onMount={markProvidersMounted} />
          </Suspense>
        </LazyPanelBoundary>
      )}
      {panel === "history" && (
        <LazyPanelBoundary label="Revision history" unsaved={dirty || widgetDraftDirty} onClose={close}>
          <Suspense fallback={<p className={styles.loading} role="status">Loading history…</p>}>
            <DashboardHistory
              key={dashboard.id}
              dashboard={dashboard}
              client={client}
              canRestore={!dirty && !widgetDraftDirty && !busy && !importingBundle}
              refreshKey={saved}
              onRestored={applyRestoredDocument}
              onRestoreDraft={managedRecord ? undefined : (stored, number) => applyDocument(stored, `Loaded revision ${number} as a draft. Review the canvas, then save to create a new revision.`)}
              onFocusWidget={selectWidget}
              providers={providers}
              onClose={close}
              savedQueries={savedQueries}
            />
          </Suspense>
        </LazyPanelBoundary>
      )}
      {panel === "objective" && !objective && (
        <LineState kind="empty" title="This dashboard does not have that objective" entry actions={<GammaButton onClick={close}>Open the dashboard</GammaButton>} />
      )}
      {panel === "objective" && objective && (
        <LazyPanelBoundary label="Objective" unsaved={dirty || widgetDraftDirty} onClose={close}>
          <Suspense fallback={<p className={styles.loading} role="status">Loading the objective…</p>}>
            <SloDetailView
              key={`${dashboard.id}:${objective.id}`}
              dashboard={dashboard}
              widget={objective}
              provider={providers.find((provider) => provider.id === objective.providerId)}
              fetcher={fetcher}
              range={range}
              ready={sourceContext !== "pending" || providers.some((provider) => provider.id === objective.providerId)}
              onClose={close}
              onEdit={managedRecord ? undefined : () => selectWidget(objective.id)}
              onOpenWindow={(window) => {
                close()
                selectDashboardTime(window)
              }}
            />
          </Suspense>
        </LazyPanelBoundary>
      )}
      {panel === "manage" && (
        <LazyPanelBoundary label="Manage dashboards" unsaved={dirty || widgetDraftDirty} onClose={close}>
          <Suspense fallback={<p className={styles.loading} role="status">Loading dashboard manager…</p>}>
            <DashboardManager
              key={dashboard.id}
              dashboard={dashboard}
              dashboards={dashboards}
              providers={providers}
              variableCatalog={variableCatalog}
              busy={busy}
              onClose={close}
              onApply={(next) => {
                syncVariableDefinitions(next)
                update(next)
                enterEdit()
              }}
              onDetailsChange={(next, group) => {
                update(next, { group })
                enterEdit()
              }}
              onDetailsEnd={endGroup}
              onDuplicate={() => void duplicateDashboard()}
              onDelete={() => deleteDashboard()}
              onImportBundle={importBundle}
              onReviewBundle={reviewBundle}
              validateDocument={client.validate}
              preflightFetcher={preflightFetcher}
              onRefreshQueries={refreshSavedQueries}
            />
            <MountSignal onMount={markManageMounted} />
          </Suspense>
        </LazyPanelBoundary>
      )}

    </aside>
  )
}
