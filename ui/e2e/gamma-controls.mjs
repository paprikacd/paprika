import assert from "node:assert/strict"

/** Commit a focused chart draft before operating on dashboard-level controls. */
export async function applyWidgetChanges(page) {
  const editor = page.getByRole("region", { name: "Widget editor", exact: true })
  if (await editor.isVisible()) {
    await editor.getByRole("button", { name: "Apply changes", exact: true }).click()
    await editor.waitFor({ state: "hidden" })
  }
}

/**
 * The header's visible buttons by the names suites use. paprika-charts renamed "Edit dashboard" to "Edit" (the compact
 * shell's icon-only button keeps the "Edit dashboard" name) and "Save dashboard" to "Save".
 */
const headerButtonNames = { "Edit dashboard": ["Edit", "Edit dashboard"], "Save dashboard": ["Save"] }

/**
 * Items of the Dashboard settings (cog) menu by the names suites use. paprika-charts moved History, Manage, Build with
 * AI, Code and Queries out of the header into this menu, and the phone shell's Dashboard actions menu became it too.
 */
const settingsMenuNames = {
  Code: "Dashboard as code",
  Queries: "Query inspector",
  History: "Revision history",
  Manage: "Manage dashboards",
}

const escapeRegExp = (value) => value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")

/** Open the Dashboard settings menu and choose an item. An item's description follows its label in its accessible name. */
export async function chooseDashboardSetting(page, label) {
  await page.getByRole("button", { name: "Dashboard settings", exact: true }).click()
  const menu = page.getByRole("menu", { name: "Dashboard settings", exact: true })
  await menu.waitFor()
  const name = new RegExp(`^${escapeRegExp(label)}(\\s|$)`)
  await menu.getByRole("menuitem", { name }).or(menu.getByRole("menuitemradio", { name })).first().click()
}

/** Open a dashboard action through its visible header button or the Dashboard settings menu. */
export async function activateDashboardAction(page, name) {
  if (name === "Save dashboard") await applyWidgetChanges(page)
  for (const candidate of headerButtonNames[name] ?? [name]) {
    const button = page.getByRole("button", { name: candidate, exact: true })
    if (await button.isVisible()) {
      await button.click()
      return
    }
  }
  await chooseDashboardSetting(page, settingsMenuNames[name] ?? name)
}

/** Start editing through whichever control this viewport shows: the Edit button, or the Dashboard settings menu on phones. Already editing is a no-op. */
export async function openDashboardEditor(page) {
  const title = page.getByRole("textbox", { name: "Dashboard title", exact: true })
  if (await title.isVisible()) return
  await activateDashboardAction(page, "Edit dashboard")
  await title.waitFor()
}

/** Choose through Gamma's visible button/listbox, including its body portal. */
export async function selectGammaOption(page, trigger, optionName) {
  assert.equal(await trigger.evaluate((element) => element.tagName), "BUTTON", "Gamma select must expose its real trigger")
  assert.equal(await trigger.getAttribute("role"), "combobox")
  await trigger.click()
  assert.equal(await trigger.getAttribute("aria-expanded"), "true")
  const listId = await trigger.getAttribute("aria-controls")
  assert.ok(listId, "Open Gamma select must reference its option list")
  const list = page.locator(`[id=${JSON.stringify(listId)}]`)
  await list.getByRole("option", { name: optionName, exact: typeof optionName === "string" }).click()
  await list.waitFor({ state: "hidden" })
  assert.equal(await trigger.getAttribute("aria-expanded"), "false")
  assert.equal(await trigger.evaluate((element) => document.activeElement === element), true, "Selection should return focus to the trigger")
}

/**
 * Toggle options of a several-value Gamma select. The panel stays open after each toggle and commits once when it
 * closes, so this clicks each named row and then closes the panel with Escape. Use it for GammaMultiSelect triggers.
 */
export async function toggleGammaOptions(page, trigger, optionNames) {
  assert.equal(await trigger.getAttribute("role"), "combobox")
  await trigger.click()
  assert.equal(await trigger.getAttribute("aria-expanded"), "true")
  const listId = await trigger.getAttribute("aria-controls")
  assert.ok(listId, "Open Gamma select must reference its option list")
  assert.equal(await page.locator(`[id=${JSON.stringify(listId)}]`).getAttribute("aria-multiselectable"), "true")
  const list = page.locator(`[id=${JSON.stringify(listId)}]`)
  for (const optionName of optionNames)
    await list.getByRole("option", { name: optionName, exact: true }).click()
  await trigger.press("Escape")
  await list.waitFor({ state: "hidden" })
  assert.equal(await trigger.getAttribute("aria-expanded"), "false")
}

/** Exercise the visible, app-owned confirmation; do not auto-accept browser dialogs. */
export async function respondToGammaConfirmation(page, action) {
  const dialog = page.getByRole("alertdialog")
  await dialog.waitFor()
  await dialog.getByRole("button", { name: action, exact: true }).click()
  await dialog.waitFor({ state: "hidden" })
}

/** Wait until a save or cancel has left edit mode: the title field is gone and the view's Edit control, or the settings menu, is present. */
export async function waitForDashboardView(page) {
  await page.getByRole("textbox", { name: "Dashboard title", exact: true }).waitFor({ state: "hidden" })
  await page.getByRole("button", { name: /^(Edit|Edit dashboard|Dashboard settings)$/ }).first().waitFor()
}

/** Variables sit in the toolbar, or in the native bottom sheet behind the phone chip. Opens the sheet when the chip is shown and returns the variables form. */
export async function openDashboardVariables(page) {
  const chip = page.getByRole("button", { name: /^Dashboard variables:/ })
  if (await chip.count() === 0) return page.getByRole("form", { name: "Dashboard variables", exact: true })
  if (await page.locator("dialog[open]").count() === 0) {
    await chip.click()
    await page.locator("dialog[open]").waitFor()
  }
  return page.locator("dialog[open]").locator("form")
}

/** Closes the phone variables sheet when it is open, because it is modal and makes the rest of the page inert. */
export async function closeDashboardVariables(page) {
  const sheet = page.locator("dialog[open]")
  if (await sheet.count() === 0) return
  await sheet.getByRole("button", { name: "Done", exact: true }).click()
  await sheet.waitFor({ state: "detached" })
}

/** Choose one option of a dashboard variable through the variables form: opens the phone sheet when shown, selects, and closes the sheet again so the page is not left inert. */
export async function selectDashboardVariable(page, name, optionName) {
  const form = await openDashboardVariables(page)
  await selectGammaOption(page, form.getByRole("combobox", { name, exact: true }), optionName)
  await closeDashboardVariables(page)
}

/**
 * Open a place of Insights from the console's menu: Dashboards, Explore, Logs, Events, Alerts, Workbenches, Sources or
 * Chart types. A narrow screen keeps the menu behind "Open navigation". A stop may carry a note after its name, such as
 * how many alerts are firing.
 */
export async function openInsightsPlace(page, name) {
  const stop = page.getByRole("navigation", { name: "Fleet sections", exact: true }).getByRole("link", { name: new RegExp(`^${escapeRegExp(name)}(\\s|$)`) }).locator("visible=true")
  // The menu arrives with the page, so wait for whichever of the two this screen has before choosing.
  const opener = page.getByRole("button", { name: "Open navigation", exact: true }).locator("visible=true")
  await stop.or(opener).first().waitFor()
  if (await stop.count() === 0) await opener.click()
  await stop.click()
}

/** The table that lists every dashboard, on the Dashboards page. */
export const dashboardLibrary = page => page.getByRole("table", { name: "Dashboards", exact: true })

/** Open a dashboard from the Dashboards page. With unsaved work the workspace asks first, so the heading is the caller's to await. */
export async function openFromLibrary(page, title) {
  await openInsightsPlace(page, "Dashboards")
  await dashboardLibrary(page).getByRole("button", { name: title, exact: true }).click()
}

/** The Dashboards page names the connected workspace. Read it there and come back with Back. */
export async function readConnectedWorkspace(page) {
  await openInsightsPlace(page, "Dashboards")
  await page.getByText("Connected workspace", { exact: true }).waitFor()
  await page.goBack()
  await page.getByRole("region", { name: "Dashboard workspace", exact: true }).waitFor()
}

/** Choose the Light, Dark or System theme from a dashboard. The console has one theme, so its settings menu offers none. */
export async function setDashboardTheme(page, theme) {
  await setInsightsThemePreference(page, theme)
}

/**
 * Set the Light, Dark or System theme from any view. The theme is a browser preference (paprika-insights-theme in
 * localStorage, applied on the paprika-insights-theme-change event); console-session.e2e.mjs sets it the same way.
 */
export async function setInsightsThemePreference(page, theme) {
  await page.evaluate(value => {
    localStorage.setItem("paprika-insights-theme", value)
    window.dispatchEvent(new Event("paprika-insights-theme-change"))
  }, theme.toLowerCase())
}

/**
 * The visible Save control: the header's "Save" (paprika-charts renamed it from "Save dashboard"), or the chart
 * workbench's own "Save dashboard" while a chart is focused.
 */
export function dashboardSaveButton(page) {
  return page.getByRole("button", { name: /^Save(?: dashboard)?$/ }).locator("visible=true")
}

/** The header's Edit control: "Edit" (paprika-charts renamed it from "Edit dashboard"), or the compact shell's icon-only "Edit dashboard". */
export function dashboardEditButton(page) {
  return page.getByRole("button", { name: /^Edit(?: dashboard)?$/ }).locator("visible=true")
}
