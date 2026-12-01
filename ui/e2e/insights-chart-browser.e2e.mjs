// The chart browser in a real browser: every chart type draws its preview from the example library, each type has a
// page of its own, and the sidebar link goes there and comes back to the dashboard it left.
import assert from "node:assert/strict"
import { mkdir, readFile } from "node:fs/promises"
import { fileURLToPath } from "node:url"
import { resolve, join } from "node:path"
import { chromium } from "playwright"

const root = resolve(fileURLToPath(new URL("../../", import.meta.url)))
const base = process.env.INSIGHTS_E2E_URL || "http://127.0.0.1:3015"
const output = join(root, "artifacts/insights/chart-browser")
// One note for each chart type; the unit tests check the notes against the widget registry.
const chartTypes = ((await readFile(join(root, "ui/src/features/insights/chart-browser/chart-types.ts"), "utf8")).match(/^    group: "/gm) ?? []).length
const errors = [], liveRequests = []
await mkdir(output, { recursive: true })
const browser = await chromium.launch({ headless: true })
const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } })
const page = await context.newPage()
page.on("pageerror", error => errors.push(error.message))
page.on("request", request => { if (new URL(request.url()).pathname.startsWith("/api/insights")) liveRequests.push(new URL(request.url()).pathname) })
async function check(name, run) { await run(); console.log(`PASS ${name}`) }
/** Waits for a preview to finish loading and fails on any error it shows. */
async function settled(tile, label) {
  await tile.scrollIntoViewIfNeeded()
  await tile.getByRole("status", { name: "Loading widget" }).waitFor({ state: "hidden", timeout: 20000 })
  await tile.evaluate(element => new Promise(done => { const wait = () => element.querySelector('[aria-busy="true"]') ? setTimeout(wait, 50) : done(); wait() }))
  assert.deepEqual(await tile.getByRole("alert").allTextContents(), [], `${label}: the preview shows an error`)
}
const overflows = () => page.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1)

try {
  await check("every chart type has a card whose preview draws", async () => {
    assert.ok(chartTypes > 20, "chart-types.ts must list the chart types")
    await page.goto(`${base}/dashboard/insights/?view=charts&example=1`)
    await page.getByRole("heading", { level: 1, name: "Chart types" }).waitFor()
    const cards = page.locator("[data-chart-type]")
    assert.equal(await cards.count(), chartTypes)
    for (const id of await cards.evaluateAll(items => items.map(item => item.getAttribute("data-chart-type")))) {
      const card = page.locator(`[data-chart-type="${id}"]`)
      await card.scrollIntoViewIfNeeded()
      const tile = card.locator("[data-widget-id]")
      await tile.waitFor({ state: "visible", timeout: 20000 })
      await settled(tile, id)
      const title = (await tile.locator("h3, h2").first().innerText().catch(() => "")).trim()
      // A tile whose dashboard reads its variables from the data shows before its first query starts, so give the
      // content a moment to arrive before judging it.
      await tile.evaluate((element, length) => new Promise(done => { const until = Date.now() + 20000; const wait = () => element.innerText.trim().length > length || Date.now() > until ? done() : setTimeout(wait, 100); wait() }), title.length)
      assert.ok((await tile.innerText()).trim().length > title.length, `${id}: the preview has no visible content`)
    }
    assert.equal(await overflows(), false, "The chart browser widened the viewport")
    await page.evaluate(() => scrollTo(0, 0))
    await page.screenshot({ path: join(output, "overview.png") })
  })

  await check("a group and a search narrow the list", async () => {
    await page.getByRole("button", { name: /^Maps and flows/ }).click()
    assert.deepEqual(await page.locator("[data-chart-type]").evaluateAll(items => items.map(item => item.getAttribute("data-chart-type")).sort()), ["connection-map", "geo-heatmap", "pipeline-topology"])
    await page.getByRole("button", { name: /^All/ }).click()
    await page.getByRole("searchbox", { name: "Search chart types" }).fill("histogram")
    assert.deepEqual(await page.locator("[data-chart-type]").evaluateAll(items => items.map(item => item.getAttribute("data-chart-type"))), ["distribution-heatmap"])
    await page.getByRole("searchbox", { name: "Search chart types" }).fill("")
  })

  await check("a chart type has its own page, and Back returns to the list", async () => {
    await page.locator('[data-chart-type="stacked-timeseries"] button').first().click()
    await page.getByRole("heading", { level: 1, name: "Stacked time series" }).waitFor()
    assert.equal(new URL(page.url()).searchParams.get("chart"), "stacked-timeseries")
    const specimens = page.locator("figure")
    assert.equal(await specimens.count(), 2)
    for (let index = 0; index < 2; index++) await settled(specimens.nth(index).locator("[data-widget-id]"), `stacked-timeseries example ${index + 1}`)
    assert.match(await specimens.first().getByRole("link").getAttribute("href"), /\?example=1&dashboard=example-paprika-storefront-service$/)
    assert.ok(await page.getByRole("rowheader", { name: /Stack display/ }).isVisible(), "The settings table lists the plugin's fields")
    await specimens.first().getByText("Widget JSON", { exact: true }).click()
    assert.match(await specimens.first().locator("pre").innerText(), /"pluginId": "stacked-timeseries"/)
    await page.screenshot({ path: join(output, "detail.png") })
    await page.goBack()
    await page.getByRole("heading", { level: 1, name: "Chart types" }).waitFor()
    assert.equal(new URL(page.url()).searchParams.get("chart"), null)
  })

  await check("a chart type's own address opens it directly, on a phone too", async () => {
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto(`${base}/dashboard/insights/?view=charts&example=1&chart=pipeline-topology`)
    await page.getByRole("heading", { level: 1, name: "Pipeline topology" }).waitFor()
    await settled(page.locator("figure [data-widget-id]").first(), "pipeline-topology on a phone")
    assert.equal(await overflows(), false, "A chart type page widened a phone viewport")
    await page.goto(`${base}/dashboard/insights/?view=charts&example=1`)
    await page.locator("[data-chart-type]").first().waitFor()
    assert.equal(await overflows(), false, "The chart list widened a phone viewport")
    await page.setViewportSize({ width: 1440, height: 1000 })
  })

  await check("the sidebar opens the chart browser, which returns to the dashboard it left", async () => {
    await page.goto(`${base}/dashboard/insights/?example=1&dashboard=example-paprika-storefront-edge`)
    await page.getByRole("heading", { name: "Edge and traffic · Sample", exact: true }).waitFor()
    await page.getByRole("button", { name: new RegExp(`^Chart types ${chartTypes}$`) }).click()
    await page.getByRole("heading", { level: 1, name: "Chart types" }).waitFor()
    const back = page.getByRole("link", { name: "Dashboards" })
    assert.match(await back.getAttribute("href"), /\?example=1&dashboard=example-paprika-storefront-edge$/)
    await back.click()
    await page.getByRole("heading", { name: "Edge and traffic · Sample", exact: true }).waitFor()
  })

  await check("the chart browser makes no live provider requests and has no runtime errors", async () => {
    assert.deepEqual(liveRequests, [])
    assert.deepEqual(errors, [])
  })
} finally {
  await browser.close()
}
