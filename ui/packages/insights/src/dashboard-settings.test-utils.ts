import { fireEvent, screen, within } from "@testing-library/react"

/**
 * Chooses an item from the dashboard header's settings (cog) menu. It holds Dashboard as code, Query inspector,
 * Revision history, Compact density, the theme choices, Copy dashboard link, Manage dashboards, Build with AI, Data
 * sources and Keyboard shortcuts. Items that show an on/off state are menuitemradio; the rest are menuitem.
 */
export async function chooseDashboardSetting(label: string) {
  fireEvent.click(screen.getByRole("button", { name: "Dashboard settings" }))
  const menu = await screen.findByRole("menu", { name: "Dashboard settings" })
  // An item with a description has it in its accessible name, after the label.
  const escaped = label.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")
  const name = new RegExp("^" + escaped + "(\\s|$)")
  fireEvent.click(within(menu).queryByRole("menuitem", { name }) ?? within(menu).getByRole("menuitemradio", { name }))
}

/** The sidebar's library list. The topbar's Links row also names other dashboards, so lookups are scoped to it. */
export function sidebar() {
  return within(screen.getByRole("complementary", { name: "Insights navigation" }))
}

/** A dashboard entry in the sidebar's library list. */
export function sidebarDashboard(name: string) {
  return sidebar().getByRole("button", { name })
}

/** Waits for a dashboard entry in the sidebar's library list. */
export async function findSidebarDashboard(name: string) {
  return within(await screen.findByRole("complementary", { name: "Insights navigation" })).findByRole("button", { name })
}
