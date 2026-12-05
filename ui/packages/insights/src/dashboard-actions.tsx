import {
  Braces,
  Clock3,
  Database,
  History,
  Keyboard,
  Link2,
  Monitor,
  Moon,
  PanelTop,
  Pencil,
  Settings2,
  Sparkles,
  Sun,
  Unlock,
} from "lucide-react"
import type { GammaActionMenuItem } from "./gamma/action-menu"
import type { Dashboard } from "./schema"
import type { InsightsTheme } from "./insights-theme"

export type DashboardPanelName = "manage" | "ai" | "source" | "history" | "providers"

export interface DashboardActionState {
  /** Phone shell: the header holds one menu with every dashboard action. */
  phoneShell: boolean
  refreshInterval: Dashboard["refreshInterval"]
  /** A fixed custom range has no auto refresh; the radios are shown disabled. */
  customRange: boolean
  /** Revision history exists for this dashboard: saved dashboards on a host that serves it. */
  history?: boolean
  /** A managed dashboard is read only: the menu offers a copy to edit and a release in place of Edit. */
  managed?: boolean
  /** Current workspace theme preference. */
  theme?: InsightsTheme
  /** Current compact density toggle state. */
  dense?: boolean
  /** Whether compact view is available (wide canvas, not editing). */
  canToggleDense?: boolean
  /** Whether Dashboard as code panel is currently open. */
  sourceOpen?: boolean
  /** Whether Query inspector is currently open. */
  inspectingQueries?: boolean
}

export interface DashboardActionHandlers {
  edit: () => void
  /** Saves a managed dashboard under a new id and opens the copy for editing. */
  editCopy?: () => void
  /** Removes a managed dashboard's record. */
  release?: () => void
  /** Opens the panel, or closes it when it is already open. */
  togglePanel: (panel: DashboardPanelName) => void
  inspectQueries: () => void
  refresh: (refresh: Dashboard["refreshInterval"]) => void
  /** Opens the keyboard shortcut list. */
  shortcuts: () => void
  /** Updates the workspace color theme. */
  setTheme?: (theme: InsightsTheme) => void
  /** Toggles compact view density. */
  toggleDense?: () => void
  /** Copies a shareable link with active variables and time range. */
  copyLink?: () => void
}

const refreshOptions: readonly { value: Dashboard["refreshInterval"]; label: string }[] = [
  { value: 0, label: "Auto refresh off" },
  { value: 15, label: "Every 15 s" },
  { value: 30, label: "Every 30 s" },
  { value: 60, label: "Every 1 min" },
]

/**
 * The items of the Dashboard settings cog menu. Groups secondary workspace tools,
 * inspection panels, view density, theme, and sharing cleanly behind one settings trigger
 * so the primary dashboard canvas stays focused on variables, links, and charts.
 */
export function dashboardActionItems(
  state: DashboardActionState,
  handlers: DashboardActionHandlers,
): GammaActionMenuItem[] {
  const viewItems: GammaActionMenuItem[] = [
    ...(handlers.toggleDense
      ? [
          {
            id: "compact-view",
            group: "View",
            label: "Compact density",
            description: state.canToggleDense === false ? "Available while viewing wide canvas" : "Tighter grid & single-row cards",
            icon: <PanelTop size={15} />,
            selected: !!state.dense,
            disabled: state.canToggleDense === false,
            onSelect: handlers.toggleDense,
          },
        ]
      : []),
    ...(handlers.setTheme
      ? [
          {
            id: "theme-light",
            group: "Theme",
            label: "Light theme",
            icon: <Sun size={15} />,
            selected: state.theme === "light",
            onSelect: () => handlers.setTheme?.("light"),
          },
          {
            id: "theme-dark",
            group: "Theme",
            label: "Dark theme",
            icon: <Moon size={15} />,
            selected: state.theme === "dark",
            onSelect: () => handlers.setTheme?.("dark"),
          },
          {
            id: "theme-system",
            group: "Theme",
            label: "System theme",
            icon: <Monitor size={15} />,
            selected: state.theme === "system",
            onSelect: () => handlers.setTheme?.("system"),
          },
        ]
      : []),
  ]

  const inspectItems: GammaActionMenuItem[] = [
    {
      id: "code",
      group: "Inspect & Source",
      label: "Dashboard as code",
      icon: <Braces size={15} />,
      selected: state.sourceOpen,
      onSelect: () => handlers.togglePanel("source"),
    },
    {
      id: "queries",
      group: "Inspect & Source",
      label: "Query inspector",
      icon: <Clock3 size={15} />,
      selected: state.inspectingQueries,
      onSelect: handlers.inspectQueries,
    },
    ...(state.history
      ? [
          {
            id: "history",
            group: "Inspect & Source",
            label: "Revision history",
            icon: <History size={15} />,
            onSelect: () => handlers.togglePanel("history"),
          },
        ]
      : []),
  ]

  const workspaceItems: GammaActionMenuItem[] = [
    ...(handlers.copyLink
      ? [
          {
            id: "copy-link",
            group: "Workspace",
            label: "Copy dashboard link",
            description: "Includes active variables & time range",
            icon: <Link2 size={15} />,
            onSelect: handlers.copyLink,
          },
        ]
      : []),
    {
      id: "manage",
      group: "Workspace",
      label: "Manage dashboards",
      icon: <Settings2 size={15} />,
      onSelect: () => handlers.togglePanel("manage"),
    },
    {
      id: "ai",
      group: "Workspace",
      label: "Build with AI",
      icon: <Sparkles size={15} />,
      onSelect: () => handlers.togglePanel("ai"),
    },
    {
      id: "providers",
      group: "Workspace",
      label: "Data sources",
      icon: <Database size={15} />,
      onSelect: () => handlers.togglePanel("providers"),
    },
    {
      id: "shortcuts",
      group: "Workspace",
      label: "Keyboard shortcuts",
      icon: <Keyboard size={15} />,
      onSelect: handlers.shortcuts,
    },
  ]

  if (!state.phoneShell) {
    return [...inspectItems, ...viewItems, ...workspaceItems]
  }

  const fixed = state.customRange ? "Fixed custom range" : undefined
  return [
    ...(state.managed
      ? [
          { id: "edit-copy", group: "Dashboard", label: "Edit a copy", icon: <Pencil size={15} />, onSelect: () => handlers.editCopy?.() },
          { id: "release", group: "Dashboard", label: "Release", icon: <Unlock size={15} />, onSelect: () => handlers.release?.() },
        ]
      : [{ id: "edit", group: "Dashboard", label: "Edit dashboard", icon: <Pencil size={15} />, onSelect: handlers.edit }]),
    ...inspectItems,
    ...viewItems,
    ...workspaceItems,
    ...refreshOptions.map<GammaActionMenuItem>((option) => ({
      id: `refresh-${option.value}`,
      group: "Auto refresh",
      label: option.label,
      description: fixed,
      disabled: state.customRange,
      selected: !state.customRange && state.refreshInterval === option.value,
      onSelect: () => handlers.refresh(option.value),
    })),
  ]
}
