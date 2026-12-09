import { Loader2, Pencil, Save, Settings, Unlock } from "lucide-react"
import { GammaActionMenu } from "../gamma/action-menu"
import { dashboardActionItems } from "../dashboard-actions"
import { ariaKeyshortcutsFor, hintFor } from "../shortcuts"
import styles from "../insights.module.css"
import { GammaButton } from "../gamma/button"
import { GammaInput } from "../gamma/input"
import { ClampedDescription } from "../dashboard-description"
import { serialiseDashboardView } from "../dashboard-view"
import type { InsightsHostBridge } from "../platform/host-bridge"
import { managerName, type ManagedRecord } from "../client"
import type { Shell } from "./types"

export function renderDashboardHeader(
  actionsRegion: Shell["actionsRegion"],
  applePlatform: Shell["applePlatform"],
  backend: Shell["backend"],
  busy: Shell["busy"],
  canvasMode: Shell["canvasMode"],
  changeViewRefresh: Shell["changeViewRefresh"],
  compactShell: Shell["compactShell"],
  currentRoute: Shell["currentRoute"],
  dashboard: Shell["dashboard"],
  dense: Shell["dense"],
  editing: Shell["editing"],
  endGroup: Shell["endGroup"],
  enterEdit: Shell["enterEdit"],
  focusTitleOnEdit: Shell["focusTitleOnEdit"],
  historyAvailable: Shell["historyAvailable"],
  importingBundle: Shell["importingBundle"],
  inspectingQueries: Shell["inspectingQueries"],
  invalidWidgetSaveHintId: Shell["invalidWidgetSaveHintId"],
  isMobile: Shell["isMobile"],
  openBuilderPanel: Shell["openBuilderPanel"],
  panel: Shell["panel"],
  phoneShell: Shell["phoneShell"],
  save: Shell["save"],
  saveButton: Shell["saveButton"],
  setDense: Shell["setDense"],
  setError: Shell["setError"],
  setInspectingQueries: Shell["setInspectingQueries"],
  setMessage: Shell["setMessage"],
  setShortcutsOpen: Shell["setShortcutsOpen"],
  setTheme: Shell["setTheme"],
  theme: Shell["theme"],
  titleField: Shell["titleField"],
  update: Shell["update"],
  variableValues: Shell["variableValues"],
  viewDashboard: Shell["viewDashboard"],
  widgetDraftValid: Shell["widgetDraftValid"],
  managedRecord: ManagedRecord | undefined,
  editManagedCopy: () => void,
  releaseDashboard: () => void,
  hostBridge: InsightsHostBridge,
) {
  const copyLink = async () => {
    try {
      const state = { ...currentRoute, dashboardId: dashboard.id, variables: variableValues }
      const url = new URL(serialiseDashboardView(state, { example: backend.example, bridge: hostBridge }), location.origin)
      await navigator.clipboard.writeText(url.href)
      setError("")
      setMessage("Dashboard link copied with the current variables and time settings.")
    } catch {
      setError("Could not copy the link. Copy the current address from your browser.")
    }
  }

  return (
    <div className={styles.pageHeader} data-tooltip-obstacle>
      <div className={styles.heading}>
        <div className={styles.headingRow}>
          {editing ? (
            <GammaInput
              ref={titleField}
              className={styles.titleInput}
              aria-label="Dashboard title"
              maxLength={120}
              value={dashboard.title}
              onBlur={() => endGroup()}
              onChange={(e) =>
                update({ ...dashboard, title: e.target.value }, { group: "dashboard:title" })
              }
            />
          ) : (
            <h1>{dashboard.title}</h1>
          )}
          {!editing && dashboard.description && !compactShell && !isMobile && (
            <p className={styles.inlineDescription}>{dashboard.description}</p>
          )}
        </div>
        {managedRecord && !editing && (
          <p className={styles.managedNotice}>{`Managed by ${managerName(managedRecord.manager)} from ${managedRecord.source}`}</p>
        )}
        {dashboard.description && (compactShell ? (
          <details className={styles.compactDescription}>
            <summary>Dashboard context</summary>
            <p>{dashboard.description}</p>
          </details>
        ) : isMobile ? (
          <ClampedDescription text={dashboard.description} />
        ) : null)}
      </div>
      <div className={styles.actions} ref={actionsRegion}>
        {!phoneShell && managedRecord && !editing && (
          <>
            <GammaButton size="sm" variant="primary" className={styles.primary} onClick={editManagedCopy}>
              <Pencil size={13} /> Edit a copy
            </GammaButton>
            <GammaButton size="sm" variant="secondary" className={styles.secondary} onClick={releaseDashboard}>
              <Unlock size={13} /> Release
            </GammaButton>
          </>
        )}
        {!phoneShell && !managedRecord && (
          editing ? (
            <GammaButton
              ref={saveButton}
              size="sm"
              variant="primary"
              className={styles.primary}
              aria-keyshortcuts={ariaKeyshortcutsFor("save")}
              title={hintFor("save", applePlatform)}
              disabled={busy || !widgetDraftValid}
              aria-describedby={!widgetDraftValid ? invalidWidgetSaveHintId : undefined}
              onClick={save}
            >
              {busy ? <Loader2 size={14} className={styles.spin} /> : <Save size={14} />} Save
            </GammaButton>
          ) : (
            <GammaButton
              size="sm"
              variant="secondary"
              iconOnly={compactShell}
              aria-label={compactShell ? "Edit dashboard" : undefined}
              title={compactShell ? "Edit dashboard" : undefined}
              className={styles.secondary}
              onClick={() => enterEdit()}
            >
              <Pencil size={13} />
              {!compactShell && " Edit"}
            </GammaButton>
          )
        )}
        <GammaActionMenu
          label="Dashboard settings"
          openerName="dashboard-settings"
          trigger={<Settings size={15} aria-hidden="true" />}
          triggerProps={{ "data-dashboard-settings": "true", title: "Dashboard settings" }}
          className={styles.settingsCogButton}
          disabled={importingBundle}
          items={dashboardActionItems(
            {
              phoneShell,
              refreshInterval: viewDashboard.refreshInterval,
              customRange: !!viewDashboard.customTimeRange,
              history: historyAvailable,
              managed: !!managedRecord,
              theme,
              dense,
              canToggleDense: !editing && canvasMode === "wide",
              sourceOpen: panel === "source",
              inspectingQueries,
            },
            {
              edit: () => {
                focusTitleOnEdit.current = true
                enterEdit()
              },
              editCopy: editManagedCopy,
              release: releaseDashboard,
              togglePanel: (name) => openBuilderPanel(panel === name ? null : name),
              inspectQueries: () => setInspectingQueries((value) => !value),
              refresh: changeViewRefresh,
              shortcuts: () => setShortcutsOpen(true),
              setTheme,
              toggleDense: () => setDense(!dense),
              copyLink,
            },
          )}
        />
      </div>
    </div>
  )
}
