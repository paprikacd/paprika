// The chart browser in a real browser: a selector that scrolls sideways lists every chart type, the chosen one draws
// its examples from the example library in the space kept for them, each type has an address of its own, and the
// sidebar link goes there and comes back to the dashboard it left.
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
  const tabs = () => page.getByRole("tablist", { name: "Chart types" }).getByRole("tab")
  const listed = () => tabs().evaluateAll(items => items.map(item => item.getAttribute("data-chart-type")))
  /** How far any example reaches past the space kept for it: into its caption, or out of its figure. */
  const spill = () => page.locator("figure").evaluateAll(figures => Math.max(0, ...figures.map(figure => {
    const tile = figure.querySelector("[data-widget-id]"), caption = figure.querySelector("figcaption"), box = figure.getBoundingClientRect()
    if (!tile) return 0
    const edge = tile.getBoundingClientRect()
    return Math.max(caption ? edge.bottom - caption.getBoundingClientRect().top : 0, edge.right - box.right, box.left - edge.left)
  })))
  async function pick(name, option) {
    await page.getByRole("combobox", { name }).click()
    await page.getByRole("option", { name: option, exact: true }).click()
  }

  await check("every chart type is in the selector with an icon of its own, and draws its examples in the space kept for them", async () => {
    assert.ok(chartTypes > 20, "chart-types.ts must list the chart types")
    await page.goto(`${base}/dashboard/insights/?view=charts&example=1`)
    await page.getByRole("heading", { level: 1, name: "Chart types" }).waitFor()
    assert.equal(await tabs().count(), chartTypes)
    const icons = await tabs().evaluateAll(items => items.map(item => item.querySelector("svg")?.innerHTML ?? ""))
    assert.equal(new Set(icons).size, chartTypes, "Two chart types share an icon")
    assert.ok(icons.every(Boolean), "A chart type has no icon")
    for (const id of await listed()) {
      await page.locator(`[role="tab"][data-chart-type="${id}"]`).click()
      await page.locator(`[data-chart-detail="${id}"]`).waitFor()
      const figures = page.locator("figure")
      assert.ok(await figures.count() > 0, `${id}: no example`)
      for (let index = 0; index < await figures.count(); index++) {
        const tile = figures.nth(index).locator("[data-widget-id]")
        await tile.scrollIntoViewIfNeeded()
        await tile.waitFor({ state: "visible", timeout: 20000 })
        await settled(tile, id)
        const title = (await tile.locator("h3, h2").first().innerText().catch(() => "")).trim()
        // A tile whose dashboard reads its variables from the data shows before its first query starts, so give the
        // content a moment to arrive before judging it.
        await tile.evaluate((element, length) => new Promise(done => { const until = Date.now() + 20000; const wait = () => element.innerText.trim().length > length || Date.now() > until ? done() : setTimeout(wait, 100); wait() }), title.length)
        assert.ok((await tile.innerText()).trim().length > title.length, `${id}: example ${index + 1} has no visible content`)
      }
      const over = await spill()
      assert.ok(over <= 1, `${id}: an example runs ${over}px out of the space kept for it`)
    }
    assert.equal(await overflows(), false, "The chart browser widened the viewport")
    await page.evaluate(() => scrollTo(0, 0))
    await page.locator('[role="tab"][data-chart-type="timeseries"]').click()
    await page.screenshot({ path: join(output, "overview.png") })
  })

  await check("the selector scrolls sideways, by its buttons and by the keys", async () => {
    const rail = page.getByRole("tablist", { name: "Chart types" })
    const metrics = () => rail.evaluate(element => ({ left: element.scrollLeft, width: element.clientWidth, full: element.scrollWidth }))
    const before = await metrics()
    assert.ok(before.full > before.width + 100, "The selector does not scroll: every chart type fits, or it wrapped")
    assert.ok(await rail.evaluate(element => element.getBoundingClientRect().height) < 110, "The selector wrapped onto more than one row")
    await page.getByRole("button", { name: "Scroll the chart types forward" }).click()
    await page.waitForFunction(left => document.querySelector('[role="tablist"]').scrollLeft > left + 100, before.left)
    await page.getByRole("button", { name: "Scroll the chart types back" }).click()
    await page.waitForFunction(() => document.querySelector('[role="tablist"]').scrollLeft < 4)
    // The arrow keys move along the row without choosing; End reaches the last chart type and brings it into view.
    await page.locator('[role="tab"][aria-selected="true"]').focus()
    await page.keyboard.press("ArrowRight")
    assert.equal(await page.evaluate(() => document.activeElement.getAttribute("data-chart-type")), (await listed())[1])
    assert.equal(await page.locator('[role="tab"][aria-selected="true"]').getAttribute("data-chart-type"), "timeseries")
    await page.keyboard.press("End")
    await page.waitForFunction(() => { const tab = document.activeElement.getBoundingClientRect(), row = document.querySelector('[role="tablist"]').getBoundingClientRect(); return tab.right <= row.right + 1 && tab.left >= row.left - 1 })
    await page.keyboard.press("Enter")
    assert.equal(await page.locator('[role="tab"][aria-selected="true"]').getAttribute("data-chart-type"), (await listed()).at(-1))
    assert.equal(await overflows(), false, "Scrolling the selector widened the viewport")
  })

  await check("a group, a data kind and a search narrow the selector", async () => {
    await pick("Chart group", "Maps and flows")
    assert.deepEqual((await listed()).sort(), ["connection-map", "geo-heatmap", "pipeline-topology"])
    await pick("Chart group", "All groups")
    await pick("Data kind", "Traces")
    assert.deepEqual(await listed(), ["traces"])
    await pick("Data kind", "All data")
    await page.getByRole("searchbox", { name: "Search chart types" }).fill("histogram")
    assert.deepEqual(await listed(), ["distribution-heatmap"])
    await page.getByRole("searchbox", { name: "Search chart types" }).fill("no such chart")
    await page.getByText(/^No chart matches/).waitFor()
    await page.getByRole("button", { name: "Clear filters" }).click()
    assert.equal(await tabs().count(), chartTypes)
  })

  await check("a chart type has its own address, and Back returns to the one before", async () => {
    await page.goto(`${base}/dashboard/insights/?view=charts&example=1`)
    await page.getByRole("tabpanel", { name: "Time series" }).waitFor()
    await page.getByRole("tab", { name: /^Stacked time series/ }).click()
    await page.getByRole("tabpanel", { name: "Stacked time series" }).waitFor()
    assert.equal(new URL(page.url()).searchParams.get("chart"), "stacked-timeseries")
    const specimens = page.locator("figure")
    assert.equal(await specimens.count(), 3)
    for (let index = 0; index < 3; index++) await settled(specimens.nth(index).locator("[data-widget-id]"), `stacked-timeseries example ${index + 1}`)
    assert.match(await specimens.first().getByRole("link").getAttribute("href"), /\?example=1&dashboard=example-paprika-storefront-service$/)
    assert.ok(await page.getByRole("rowheader", { name: /Stack display/ }).isVisible(), "The settings table lists the plugin's fields")
    await specimens.first().getByText("Widget JSON", { exact: true }).click()
    assert.match(await specimens.first().locator("pre").innerText(), /"pluginId": "stacked-timeseries"/)
    await page.screenshot({ path: join(output, "detail.png") })
    await page.goBack()
    await page.getByRole("tabpanel", { name: "Time series" }).waitFor()
    assert.equal(new URL(page.url()).searchParams.get("chart"), null)
  })

  await check("a chart type's own address opens it directly, and every example fits on a phone and in the landing page's frame", async () => {
    for (const [width, height] of [[390, 844], [1100, 775]]) {
      await page.setViewportSize({ width, height })
      for (const id of ["pipeline-topology", "stacked-timeseries", "slo-summary", "record-table", "stat"]) {
        await page.goto(`${base}/dashboard/insights/?view=charts&example=1&chart=${id}`)
        await page.locator(`[data-chart-detail="${id}"]`).waitFor()
        const figures = page.locator("figure")
        for (let index = 0; index < await figures.count(); index++) await settled(figures.nth(index).locator("[data-widget-id]"), `${id} at ${width}px`)
        const over = await spill()
        assert.ok(over <= 1, `${id} at ${width}px: an example runs ${over}px out of the space kept for it`)
        assert.equal(await overflows(), false, `${id} widened a ${width}px viewport`)
        // The chosen chart type is in view in the selector.
        assert.ok(await page.locator('[role="tab"][aria-selected="true"]').evaluate(tab => { const box = tab.getBoundingClientRect(), row = tab.parentElement.getBoundingClientRect(); return box.left >= row.left - 1 && box.right <= row.right + 1 }), `${id} at ${width}px: the chosen chart type is scrolled out of the selector`)
      }
    }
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
