#!/usr/bin/env node
// The embed isolation check. It serves the sandbox (embed-sandbox/, built into dist/embed-sandbox with a copy of
// dist/embed) on 4318, opens it in Playwright's bundled Chromium, and checks that the shadow-DOM embed and a hostile host
// page do not reach each other:
//
//  (a) a widget title inside the shadow root computes the same styles with and without the host's stylesheets;
//  (b) a host <button> keeps its red background after the embed mounts;
//  (c) the time-range menu, a chart tooltip and the chart data dialog open inside the shadow root;
//  (d) changing variables and the time range and following a drilldown leave location.href and history.length alone,
//      and the drilldown reaches the host's onNavigate;
//  (e) with <html class="dark"> and prefers-color-scheme: dark, an embed whose theme is "light" renders light;
//  (f) two embeds on one page navigate independently, each under its own basePath;
//  (g) data-mfe-version is the package.json version.
//
// Usage: npm run build && npm run embed:check (embed:check builds the sandbox first). Screenshots go to
// dist/embed-check/. Exits non-zero on the first failed check.
import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { existsSync, mkdirSync, readFileSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"
import { chromium } from "playwright"

const root = join(dirname(fileURLToPath(import.meta.url)), "..")
const PORT = 4318
const URL = `http://localhost:${PORT}/`
const version = JSON.parse(readFileSync(join(root, "package.json"), "utf8")).version
const shots = join(root, "dist", "embed-check")

function listening() {
  try {
    return execFileSync("lsof", ["-nP", `-iTCP:${PORT}`, "-sTCP:LISTEN", "-t"], { encoding: "utf8" }).trim().split("\n").filter(Boolean)
  } catch {
    return []
  }
}

if (!existsSync(join(root, "dist", "embed-sandbox", "embed", "element.js"))) {
  console.error("The sandbox is not built. Run: npm run build && npm run embed:check")
  process.exit(1)
}
if (listening().length) {
  console.error(`Port ${PORT} is already in use (pid ${listening().join(", ")}). Stop that process first.`)
  process.exit(1)
}

const vite = join(root, "node_modules", ".bin", "vite")
const viteBin = existsSync(vite) ? vite : join(root, "..", "..", "node_modules", ".bin", "vite")
const server = spawn(viteBin, ["preview", "--mode", "sandbox"], { cwd: root, stdio: ["ignore", "pipe", "pipe"] })
let serverLog = ""
server.stdout.on("data", (chunk) => (serverLog += chunk))
server.stderr.on("data", (chunk) => (serverLog += chunk))

const results = []
let browser
async function check(name, run) {
  try {
    await run()
    results.push(`PASS ${name}`)
    console.log(`PASS ${name}`)
  } catch (error) {
    console.log(`FAIL ${name}`)
    throw error
  }
}

/** The descendants of the process that started the server, so the LISTEN pid can be confirmed as ours. */
function ownPids(pid) {
  try {
    const children = execFileSync("pgrep", ["-P", String(pid)], { encoding: "utf8" }).trim().split("\n").filter(Boolean)
    return [String(pid), ...children.flatMap((child) => ownPids(child))]
  } catch {
    return [String(pid)]
  }
}

try {
  const deadline = Date.now() + 60_000
  while (!listening().length) {
    if (Date.now() > deadline || server.exitCode !== null) throw new Error(`The sandbox server did not start:\n${serverLog}`)
    await new Promise((settle) => setTimeout(settle, 250))
  }
  const pids = listening()
  assert.ok(pids.every((pid) => ownPids(server.pid).includes(pid)), `Port ${PORT} is held by ${pids}, not this check's server ${server.pid}`)
  console.log(`Sandbox at ${URL} (LISTEN pid ${pids.join(", ")}, started by this check)`)

  mkdirSync(shots, { recursive: true })
  browser = await chromium.launch()
  const context = await browser.newContext({ viewport: { width: 1512, height: 1000 }, colorScheme: "dark" })
  const page = await context.newPage()
  const pageErrors = []
  page.on("pageerror", (error) => pageErrors.push(error.message))
  await page.goto(URL)
  await page.waitForFunction(() => window.__insightsEmbedReady === true, null, { timeout: 60_000 })
  const dashboard = page.locator("#dashboard-embed")
  const charts = page.locator("#charts-embed")
  // Playwright's locators pierce open shadow roots.
  await dashboard.getByRole("heading", { name: "Service overview" }).waitFor({ timeout: 60_000 })
  const widgetTitle = dashboard.getByText("Traffic over time", { exact: true }).first()
  await widgetTitle.waitFor({ timeout: 60_000 })
  await charts.getByRole("heading", { name: "Chart types" }).waitFor({ timeout: 60_000 })
  await page.waitForTimeout(1500)
  await page.screenshot({ path: join(shots, "sandbox-1512.png"), fullPage: true })

  const start = await page.evaluate(() => ({ href: location.href, length: history.length }))

  await check("(g) data-mfe-version is the package version", async () => {
    assert.equal(await dashboard.getAttribute("data-mfe-version"), version)
    const inner = await dashboard.evaluate((host) => host.shadowRoot.querySelector("[data-insights-embed-root]").getAttribute("data-mfe-version"))
    assert.equal(inner, version)
  })

  await check("(e) the embed follows theme=light on a dark host page with prefers-color-scheme: dark", async () => {
    const host = await page.evaluate(() => ({ dark: document.documentElement.classList.contains("dark"), scheme: matchMedia("(prefers-color-scheme: dark)").matches }))
    assert.deepEqual(host, { dark: true, scheme: true })
    const surface = await dashboard.evaluate((element) => {
      const viewer = element.shadowRoot.querySelector("[data-insights-viewer]")
      return { theme: viewer.getAttribute("data-insights-theme"), background: getComputedStyle(viewer).backgroundColor }
    })
    assert.equal(surface.theme, "light")
    const [r, g, b] = surface.background.match(/[\d.]+/g).map(Number)
    const luminance = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255
    assert.ok(luminance > 0.85, `expected a light surface, got ${surface.background}`)
  })

  await check("(b) a host button keeps background: red after the embed mounts", async () => {
    const background = await page.locator("#host-button").evaluate((button) => getComputedStyle(button).backgroundColor)
    assert.equal(background, "rgb(255, 0, 0)")
  })

  await check("(a) a widget title computes the same styles with and without the host's stylesheets", async () => {
    // The widget title, and other text the host could reach by inheritance through the shadow boundary.
    const samples = [
      widgetTitle,
      dashboard.getByRole("heading", { name: "Service overview" }),
      dashboard.locator("[data-widget-id='traffic']").getByText("Explore", { exact: true }).first(),
      dashboard.getByRole("combobox", { name: "Time range" }),
      charts.getByRole("heading", { name: "Chart types" }),
    ]
    const properties = ["font-family", "font-size", "font-weight", "letter-spacing", "line-height", "color", "text-transform", "background-color", "display", "word-spacing"]
    const read = () => Promise.all(samples.map((sample) => sample.evaluate((element, names) => {
      const style = getComputedStyle(element)
      return Object.fromEntries(names.map((name) => [name, style.getPropertyValue(name)]))
    }, properties)))
    const withHost = await read()
    await page.evaluate(() => document.querySelectorAll("link[rel=stylesheet], style").forEach((sheet) => { sheet.disabled = true }))
    // Document-level rules (font faces, @property) stay: they are the embed's own, declared in the document by the bundle.
    await page.evaluate(() => document.querySelectorAll("style[data-paprika-insights-fonts]").forEach((sheet) => { sheet.disabled = false }))
    const without = await read()
    await page.evaluate(() => document.querySelectorAll("link[rel=stylesheet], style").forEach((sheet) => { sheet.disabled = false }))
    assert.deepEqual(withHost, without)
  })

  await check("(c) the time-range menu, a chart tooltip and the chart data dialog open inside the shadow root", async () => {
    const inShadow = (locator) => locator.evaluate((element) => element.getRootNode() instanceof ShadowRoot && !document.contains(element))
    await dashboard.getByRole("combobox", { name: "Time range" }).click()
    const listbox = dashboard.getByRole("listbox")
    await listbox.waitFor()
    assert.ok(await inShadow(listbox), "the time-range menu is not in the shadow root")
    assert.equal(await page.evaluate(() => document.querySelectorAll("[data-gamma-portal]").length), 0)
    await page.keyboard.press("Escape")
    await listbox.waitFor({ state: "detached" })

    const chart = dashboard.locator("[data-widget-id='traffic'] svg[role=img]").first()
    const box = await chart.boundingBox()
    assert.ok(box, "the traffic chart has no box")
    await page.mouse.move(box.x + box.width * 0.6, box.y + box.height * 0.5)
    await page.mouse.move(box.x + box.width * 0.62, box.y + box.height * 0.5)
    const tooltip = dashboard.locator("[data-placement]").first()
    await tooltip.waitFor({ timeout: 10_000 })
    assert.ok(await inShadow(tooltip), "the chart tooltip is not in the shadow root")
    await page.mouse.move(5, 5)

    await dashboard.locator("[data-widget-id='traffic']").getByRole("button", { name: /Inspect chart data/ }).first().click()
    const dialog = dashboard.locator("dialog[open]")
    await dialog.waitFor()
    assert.ok(await inShadow(dialog), "the chart data dialog is not in the shadow root")
    await page.screenshot({ path: join(shots, "sandbox-data-dialog.png") })
    await page.keyboard.press("Escape")
    await dialog.waitFor({ state: "detached" })
  })

  await check("(d) variables, the time range and a drilldown leave the host's address and history alone", async () => {
    await dashboard.getByRole("form", { name: "Dashboard variables" }).getByRole("combobox", { name: "Service", exact: true }).click()
    await dashboard.getByRole("option", { name: /payments/ }).click()
    await dashboard.getByRole("combobox", { name: "Time range" }).click()
    await dashboard.getByRole("option", { name: /6 hours/ }).click()
    await dashboard.getByRole("button", { name: /Open related dashboard from Request rate/ }).click()
    await dashboard.getByRole("menuitem", { name: /Storefront service/ }).click()
    await page.waitForFunction(() => window.__insightsNavigations.some((entry) => entry.instance === "dashboard"), null, { timeout: 15_000 })
    const after = await page.evaluate(() => ({ href: location.href, length: history.length }))
    assert.deepEqual(after, start)
    const navigations = await page.evaluate(() => window.__insightsNavigations)
    const drilldown = navigations.find((entry) => entry.instance === "dashboard")
    assert.match(drilldown.href, /^\/host-a\/insights\/\?dashboard=example-paprika-storefront-service/)
  })

  await check("(f) two embeds on one page navigate independently, each under its own basePath", async () => {
    const before = await page.evaluate(() => window.__insightsNavigations.length)
    await charts.getByRole("link", { name: /Dashboards/ }).click()
    await page.waitForFunction((count) => window.__insightsNavigations.length > count, before)
    const navigations = await page.evaluate(() => window.__insightsNavigations)
    const fromCharts = navigations.filter((entry) => entry.instance === "charts")
    const fromDashboard = navigations.filter((entry) => entry.instance === "dashboard")
    assert.deepEqual(fromCharts.map((entry) => entry.href), ["/host-b/charts/"])
    assert.ok(fromDashboard.length === 1 && fromDashboard[0].href.startsWith("/host-a/insights/"), JSON.stringify(navigations))
    assert.deepEqual(await page.evaluate(() => ({ href: location.href, length: history.length })), start)
  })

  // A record of the embed at the four widths, light and dark (the dark one is the embed's theme prop, not the page's).
  for (const theme of ["light", "dark"]) {
    if (theme === "dark") await page.evaluate(() => { const element = document.getElementById("dashboard-embed"); element.props = { ...element.props, theme: "dark" } })
    for (const width of [1512, 1024, 768, 390]) {
      await page.setViewportSize({ width, height: 1000 })
      await page.waitForTimeout(600)
      await dashboard.screenshot({ path: join(shots, `dashboard-${theme}-${width}.png`) })
    }
  }

  assert.deepEqual(pageErrors, [], `page errors: ${pageErrors.join("\n")}`)
  console.log(`\nembed-check: ${results.length} checks passed. Screenshots in ${shots}`)
} finally {
  await browser?.close()
  server.kill("SIGTERM")
}
