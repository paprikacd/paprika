import { describe, expect, it, vi } from "vitest";
import { dashboardActionItems, type DashboardActionHandlers } from "./dashboard-actions";

function handlers(): DashboardActionHandlers {
  return { edit: vi.fn(), togglePanel: vi.fn(), inspectQueries: vi.fn(), refresh: vi.fn(), shortcuts: vi.fn() };
}

describe("dashboardActionItems", () => {
  it("keeps the Manage and Build with AI pair outside the phone shell, with the shortcut list", () => {
    const h = handlers();
    const items = dashboardActionItems({ phoneShell: false, refreshInterval: 0, customRange: false }, h);
    // The settings (cog) menu groups the inspection panels before the workspace tools on every shell.
    expect(items.map(item => [item.label, item.group])).toEqual([
      ["Dashboard as code", "Inspect & Source"],
      ["Query inspector", "Inspect & Source"],
      ["Manage dashboards", "Workspace"],
      ["Build with AI", "Workspace"],
      ["Data sources", "Workspace"],
      ["Keyboard shortcuts", "Workspace"],
    ]);
    items.find(item => item.label === "Keyboard shortcuts")?.onSelect();
    expect(h.shortcuts).toHaveBeenCalledOnce();
  });

  it("adds Revision history to both shells only when the dashboard has history", () => {
    const h = handlers();
    const desktop = dashboardActionItems({ phoneShell: false, refreshInterval: 0, customRange: false, history: true }, h);
    const history = desktop.find(item => item.label === "Revision history");
    expect(history?.group).toBe("Inspect & Source");
    history?.onSelect();
    expect(h.togglePanel).toHaveBeenCalledWith("history");
    const phone = dashboardActionItems({ phoneShell: true, refreshInterval: 0, customRange: false, history: true }, h);
    expect(phone.find(item => item.label === "Revision history")?.group).toBe("Inspect & Source");
    expect(dashboardActionItems({ phoneShell: true, refreshInterval: 0, customRange: false }, h).some(item => item.label === "Revision history")).toBe(false);
  });

  it("lists every phone action in groups, Edit first", () => {
    const items = dashboardActionItems({ phoneShell: true, refreshInterval: 0, customRange: false }, handlers());
    expect(items.map(item => [item.label, item.group])).toEqual([
      ["Edit dashboard", "Dashboard"],
      ["Dashboard as code", "Inspect & Source"],
      ["Query inspector", "Inspect & Source"],
      ["Manage dashboards", "Workspace"],
      ["Build with AI", "Workspace"],
      ["Data sources", "Workspace"],
      ["Keyboard shortcuts", "Workspace"],
      ["Auto refresh off", "Auto refresh"],
      ["Every 15 s", "Auto refresh"],
      ["Every 30 s", "Auto refresh"],
      ["Every 1 min", "Auto refresh"],
    ]);
  });

  it("marks the current refresh interval and leaves the choices enabled", () => {
    const items = dashboardActionItems({ phoneShell: true, refreshInterval: 30, customRange: false }, handlers());
    const radios = items.filter(item => item.group === "Auto refresh");
    expect(radios.map(item => item.selected)).toEqual([false, false, true, false]);
    expect(radios.some(item => item.disabled)).toBe(false);
  });

  it("disables the refresh choices under a fixed custom range and explains why", () => {
    const items = dashboardActionItems({ phoneShell: true, refreshInterval: 30, customRange: true }, handlers());
    const radios = items.filter(item => item.group === "Auto refresh");
    expect(radios.every(item => item.disabled)).toBe(true);
    expect(radios.every(item => item.description === "Fixed custom range")).toBe(true);
    expect(radios.some(item => item.selected)).toBe(false);
  });

  it("routes each item to its handler", () => {
    const h = handlers();
    const items = dashboardActionItems({ phoneShell: true, refreshInterval: 0, customRange: false }, h);
    const byId = Object.fromEntries(items.map(item => [item.id, item]));
    byId.edit.onSelect();
    byId.code.onSelect();
    byId.queries.onSelect();
    byId.manage.onSelect();
    byId.ai.onSelect();
    byId["refresh-15"].onSelect();
    expect(h.edit).toHaveBeenCalledTimes(1);
    expect(h.togglePanel).toHaveBeenCalledWith("source");
    expect(h.togglePanel).toHaveBeenCalledWith("manage");
    expect(h.togglePanel).toHaveBeenCalledWith("ai");
    expect(h.inspectQueries).toHaveBeenCalledTimes(1);
    expect(h.refresh).toHaveBeenCalledWith(15);
  });
});
