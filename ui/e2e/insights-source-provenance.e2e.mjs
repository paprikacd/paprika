// Verify source requirements in the shipped gallery against a real Insights store.
// This test reviews mappings only; it does not claim source telemetry is present.
import assert from "node:assert/strict"
import { mkdir, readFile, writeFile } from "node:fs/promises"
import { join, resolve } from "node:path"
import { fileURLToPath } from "node:url"
import { chromium } from "playwright"
import { createReferenceDashboardEnvironment } from "./fixtures/reference-dashboard-environment.mjs"
import { openInsightsPlace, selectGammaOption } from "./gamma-controls.mjs"
import { until } from "./insights-portable-fixture.mjs"

const root = resolve(fileURLToPath(new URL("../../", import.meta.url)))
const base = process.env.INSIGHTS_E2E_URL || "http://127.0.0.1:3015"
const output = join(root, "artifacts/insights/source-provenance")
const catalog = JSON.parse(await readFile(join(root, "ui/packages/insights/src/repository-examples/catalog.json"), "utf8"))
const liveEntries = catalog.filter(entry => entry.live && entry.providers.length > 0)
assert.ok(liveEntries.length > 0, "Expected at least one live catalog template with source requirements")
const welcome = { schemaVersion: 1, id: "welcome", title: "Source requirements", timeRange: "1h", refreshInterval: 0, widgets: [] }
const reports = [], errors = [], writeRequests = []
let environment, browser, context, page

try {
  await mkdir(output, { recursive: true })
  environment = await createReferenceDashboardEnvironment(root, base)
  await environment.api("dashboards/welcome", "PUT", welcome, { "If-None-Match": "*" })
  browser = await chromium.launch({ headless: true })
  for (const theme of ["light", "dark"]) {
    context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, reducedMotion: "reduce" })
    await context.addInitScript(value => localStorage.setItem("paprika-insights-theme", value), theme)
    page = await context.newPage()
    page.on("pageerror", error => errors.push(error.message))
    page.on("console", message => { if (message.type() === "error") errors.push(message.text()) })
    page.on("response", response => { if (response.status() >= 400) errors.push(`HTTP ${response.status()} ${response.url()}`) })
    page.on("request", request => {
      if (request.method() === "PUT" && request.url().includes("/api/insights/")) writeRequests.push(request.url())
    })
    await environment.installQueryFixture(page, () => {
      throw new Error("Reviewing a source must not imply live telemetry validation")
    })
    await page.goto(`${environment.baseURL}/dashboard/insights/?dashboard=welcome`)
    await page.getByRole("heading", { name: welcome.title, exact: true }).waitFor()
    await openInsightsPlace(page, "Dashboards")
    await page.getByRole("button", { name: "Examples", exact: true }).click()
    const gallery = page.getByRole("region", { name: "Repository examples", exact: true })
    for (const entry of liveEntries.slice(0, 5)) {
      await gallery.getByRole("textbox", { name: "Find an example" }).fill(entry.title)
      await gallery.getByRole("button").filter({ has: page.getByText(entry.title, { exact: true }) }).click()
      const importButton = gallery.getByRole("button", { name: `Import ${entry.live.dashboards.length} as new`, exact: true })
      let lastMapping
      for (const source of entry.providers) {
        const mapping = gallery.getByRole("combobox", { name: `Connect ${source.name}`, exact: true })
        await until(async () => await mapping.count() > 0 && !await mapping.isDisabled(), "Source review must finish loading")
        assert.match(await mapping.innerText(), /Choose a data source/, "Each template needs its own explicit mapping")
        const description = await mapping.evaluate(element => document.getElementById(element.getAttribute("aria-describedby"))?.textContent)
        assert.equal(description, source.description)
        assert.equal(await importButton.isDisabled(), true)
        const requiredCapabilities = source.capabilities ?? []
        const compatible =
          environment.providers.find(provider => provider.type === source.type && requiredCapabilities.every(cap => provider.capabilities.includes(cap))) ??
          environment.providers.find(provider => requiredCapabilities.every(cap => provider.capabilities.includes(cap)))
        assert.ok(compatible, `No compatible provider available for ${entry.id}/${source.id} (${source.type})`)
        await selectGammaOption(page, mapping, compatible.name)
        lastMapping = mapping
      }
      assert.equal(await importButton.isDisabled(), false)
      await lastMapping.scrollIntoViewIfNeeded()
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1), false)
      await page.screenshot({ path: join(output, `${entry.id}-${theme}.png`) })
      reports.push({ name: `${theme}: ${entry.id} requires an explicit ${entry.providers.map(source => source.id).join(", ")} mapping`, passed: true })
      await gallery.getByRole("button", { name: "All examples", exact: true }).click()
    }
    await context.close(); context = undefined
  }
  const upstreamEvidence = await (await fetch(`${environment.baseURL}/__test/requests`)).json()
  assert.deepEqual(errors, [])
  assert.deepEqual(environment.failures, [])
  assert.deepEqual(environment.queryCalls, [], "Reviewing a source must not imply live telemetry validation")
  assert.deepEqual(upstreamEvidence.queries ?? [], [], "Reviewing a source must not send upstream provider queries")
  assert.deepEqual(writeRequests, [], "Reviewing source choices does not persist an import")
  console.log(`PASS ${reports.length} light/dark source mapping reviews; no provider queries or imports`)
} catch (error) {
  await page?.screenshot({ path: join(output, "failure.png"), fullPage: true }).catch(() => {})
  reports.push({ passed: false, error: error.message, stack: error.stack, url: page?.url(), body: await page?.locator("body").innerText().catch(() => "") })
  console.error(error)
  process.exitCode = 1
} finally {
  await writeFile(join(output, "report.json"), JSON.stringify({ reports, errors }, null, 2))
  await context?.close(); await browser?.close(); await environment?.close()
}
