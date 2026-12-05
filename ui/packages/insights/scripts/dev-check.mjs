#!/usr/bin/env node
// The dev host smoke test. It starts the dev host (dev/, Vite on 4317 with strictPort), confirms the LISTEN pid is the
// server it started, and opens every top-level view in a fresh context of Playwright's bundled Chromium, all on the
// mock engine:
//
//  - Workspace: a dashboard (Service overview) with its mock-data widgets;
//  - the dashboard list (the sidebar library), opening a second dashboard from it;
//  - Explore, Data sources and Examples in the workspace;
//  - Chart Browser, Embed Widget and Integration (the embed mounted in a shadow root).
//
// Each view must render mock data, show no error-boundary text, and log no console or page error. Then it switches the
// mock scenario to incident-outage and checks that the charts change. The server stops on exit, also on failure.
//
// Usage: npm run dev:check (or task dev:check). Screenshots go to dist/dev-check/.
import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { existsSync, mkdirSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"
import { chromium } from "playwright"

const root = join(dirname(fileURLToPath(import.meta.url)), "..")
const PORT = 4317
const URL = `http://localhost:${PORT}/`
const shots = join(root, "dist", "dev-check")
// The first load compiles and pre-bundles the whole app, which is slow on a busy machine.
const FIRST_LOAD = 240_000
const LOAD = 90_000
const ERROR_TEXT = /encountered a render error|could not render this view|Something went wrong|Application error/i

function listening() {
  try {
    return execFileSync("lsof", ["-nP", `-iTCP:${PORT}`, "-sTCP:LISTEN", "-t"], { encoding: "utf8" }).trim().split("\n").filter(Boolean)
  } catch {
    return []
  }
}

function ownPids(pid) {
  try {
    const children = execFileSync("pgrep", ["-P", String(pid)], { encoding: "utf8" }).trim().split("\n").filter(Boolean)
    return [String(pid), ...children.flatMap((child) => ownPids(child))]
  } catch {
    return [String(pid)]
  }
}

if (listening().length) {
  console.error(`Port ${PORT} is already in use (pid ${listening().join(", ")}). Stop that process first.`)
  process.exit(1)
}

const local = join(root, "node_modules", ".bin", "vite")
const vite = existsSync(local) ? local : join(root, "..", "..", "node_modules", ".bin", "vite")
const server = spawn(vite, [], { cwd: root, stdio: ["ignore", "pipe", "pipe"] })
let serverLog = ""
server.stdout.on("data", (chunk) => (serverLog += chunk))
server.stderr.on("data", (chunk) => (serverLog += chunk))
const stop = () => { if (server.exitCode === null) server.kill("SIGTERM") }
for (const signal of ["SIGINT", "SIGTERM"]) process.on(signal, () => { stop(); process.exit(130) })

let browser
const results = []
const consoleErrors = []

async function check(name, run) {
  try {
    await run()
    results.push(name)
    console.log(`PASS ${name}`)
  } catch (error) {
    console.log(`FAIL ${name}`)
    throw error
  }
}

/** No error boundary text on the page, and no console or page error since the last view. */
async function clean(page, view) {
  const text = await page.evaluate(() => {
    const parts = [document.body.innerText]
    for (const element of document.querySelectorAll("*")) if (element.shadowRoot) parts.push(element.shadowRoot.textContent ?? "")
    return parts.join("\n")
  })
  assert.doesNotMatch(text, ERROR_TEXT, `${view}: error boundary text on the page`)
  const errors = consoleErrors.splice(0)
  assert.deepEqual(errors, [], `${view}: console errors:\n${errors.join("\n")}`)
}

/** The drawn paths of a chart, to tell whether its data changed. */
const chartPaths = (locator) => locator.locator("svg[role=img] path").evaluateAll((paths) => paths.map((path) => path.getAttribute("d")).join("|"))

try {
  const deadline = Date.now() + 120_000
  while (!listening().length) {
    if (Date.now() > deadline || server.exitCode !== null) throw new Error(`The dev host did not start:\n${serverLog}`)
    await new Promise((settle) => setTimeout(settle, 250))
  }
  const pids = listening()
  assert.ok(pids.every((pid) => ownPids(server.pid).includes(pid)), `Port ${PORT} is held by ${pids}, not this check's server ${server.pid}`)
  console.log(`Dev host at ${URL} (LISTEN pid ${pids.join(", ")}, started by this check)`)

  mkdirSync(shots, { recursive: true })
  browser = await chromium.launch()
  const context = await browser.newContext({ viewport: { width: 1512, height: 1000 } })
  const page = await context.newPage()
  page.on("console", (message) => { if (message.type() === "error") consoleErrors.push(message.text()) })
  page.on("pageerror", (error) => consoleErrors.push(`pageerror: ${error.message}`))
  const canvas = page.getByTestId("dashboard-canvas")

  await check("Workspace: a dashboard renders its mock-data widgets", async () => {
    await page.goto(URL, { waitUntil: "domcontentloaded", timeout: FIRST_LOAD })
    await canvas.waitFor({ timeout: FIRST_LOAD })
    await page.getByRole("heading", { name: "Service overview" }).waitFor({ timeout: LOAD })
    await canvas.getByText("Traffic over time", { exact: true }).waitFor({ timeout: LOAD })
    await canvas.locator("[data-widget-id='traffic'] svg[role=img] path").first().waitFor({ timeout: LOAD })
    assert.ok((await canvas.locator("[data-widget-id]").count()) >= 6, "fewer than six widgets")
    assert.match(await canvas.locator("[data-widget-id='requests']").innerText(), /\d/, "the request-rate stat shows no value")
    await page.screenshot({ path: join(shots, "workspace.png") })
    await clean(page, "workspace")
  })

  await check("Dashboard list: the library lists the mock dashboards and opens another", async () => {
    const library = page.getByRole("navigation", { name: "Dashboard library" })
    await library.waitFor({ timeout: LOAD })
    const entries = await library.getByRole("button").or(library.getByRole("link")).count()
    assert.ok(entries >= 8, `the library lists ${entries} entries`)
    await library.getByText("Cluster · Sample", { exact: true }).click()
    await page.getByRole("heading", { name: "Cluster · Sample" }).waitFor({ timeout: LOAD })
    await canvas.locator("[data-widget-id]").first().waitFor({ timeout: LOAD })
    await page.waitForTimeout(1500)
    await page.screenshot({ path: join(shots, "dashboard-list.png") })
    await clean(page, "dashboard list")
    await library.getByText("Service overview", { exact: true }).click()
    await page.getByRole("heading", { name: "Service overview" }).waitFor({ timeout: LOAD })
  })

  await check("Explore: the data source explorer opens on the mock providers", async () => {
    await page.getByRole("button", { name: /^Explore \d+/ }).click()
    const explorer = page.getByRole("region", { name: "Data source explorer" }).first()
    await explorer.waitFor({ timeout: LOAD })
    await page.waitForTimeout(1500)
    assert.match(await explorer.innerText(), /\S{3,}/, "the explorer is empty")
    await page.screenshot({ path: join(shots, "explore.png") })
    await clean(page, "explore")
  })

  for (const [name, pattern] of [["Data sources", /^Data sources \d+/], ["Examples", /^Examples \d+/]]) {
    await check(`${name}: the workspace panel opens with mock content`, async () => {
      await page.getByRole("button", { name: pattern }).click()
      const panel = page.getByRole("region", { name: new RegExp(name, "i") }).or(page.getByRole("dialog", { name: new RegExp(name, "i") })).first()
      await panel.waitFor({ timeout: LOAD })
      await page.waitForTimeout(1000)
      assert.match(await panel.innerText(), /\S{3,}/, `${name} is empty`)
      await page.screenshot({ path: join(shots, `${name.toLowerCase().replace(/\s+/g, "-")}.png`) })
      await clean(page, name)
      await page.keyboard.press("Escape")
    })
  }

  await check("Chart Browser: chart types render sample charts", async () => {
    await page.getByRole("navigation", { name: "Micro-frontend views" }).getByRole("button", { name: "Chart Browser" }).click()
    await page.getByRole("heading", { name: "Chart types" }).waitFor({ timeout: LOAD })
    await page.locator("[data-chart-browser] svg[role=img] path").first().waitFor({ timeout: LOAD })
    await page.screenshot({ path: join(shots, "chart-browser.png") })
    await clean(page, "chart browser")
  })

  await check("Embed Widget: the viewer's widget view renders one mock widget", async () => {
    await page.getByRole("navigation", { name: "Micro-frontend views" }).getByRole("button", { name: "Embed Widget" }).click()
    await canvas.locator("[data-widget-id='traffic'] svg[role=img] path").first().waitFor({ timeout: LOAD })
    assert.equal(await canvas.locator("[data-widget-id]").count(), 1)
    await page.screenshot({ path: join(shots, "embed-widget.png") })
    await clean(page, "embed widget")
  })

  await check("Integration: the embed mounts in a shadow root with mock widgets", async () => {
    await page.getByRole("navigation", { name: "Micro-frontend views" }).getByRole("button", { name: "Integration" }).click()
    const heading = page.getByRole("heading", { name: "Service overview" })
    await heading.waitFor({ timeout: LOAD })
    assert.ok(await heading.evaluate((element) => element.getRootNode() instanceof ShadowRoot), "the embed is not in a shadow root")
    await page.getByText("Request rate", { exact: true }).first().waitFor({ timeout: LOAD })
    await page.waitForTimeout(1000)
    await page.screenshot({ path: join(shots, "integration.png") })
    await clean(page, "integration")
  })

  await check("Scenario: incident-outage changes the charts", async () => {
    await page.getByRole("navigation", { name: "Micro-frontend views" }).getByRole("button", { name: "Workspace" }).click()
    const traffic = canvas.locator("[data-widget-id='traffic']")
    await traffic.locator("svg[role=img] path").first().waitFor({ timeout: LOAD })
    await page.waitForTimeout(1500)
    const before = await chartPaths(traffic)
    await page.getByRole("button", { name: "Mock Engine", exact: true }).click()
    await page.getByRole("button", { name: /Incident Outage/ }).click()
    await page.getByRole("button", { name: "Close Mock Engine drawer" }).click()
    await page.waitForFunction(
      (previous) => {
        const paths = [...document.querySelectorAll("[data-widget-id='traffic'] svg[role=img] path")].map((path) => path.getAttribute("d")).join("|")
        return paths.length > 0 && paths !== previous
      },
      before,
      { timeout: LOAD },
    )
    await page.waitForTimeout(1500)
    await page.screenshot({ path: join(shots, "incident-outage.png") })
    await clean(page, "incident-outage")
  })

  console.log(`\ndev-check: ${results.length} checks passed. Screenshots in ${shots}`)
} finally {
  await browser?.close()
  stop()
}
