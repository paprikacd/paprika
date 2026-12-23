// The chart browser in a real browser: one line runs through every chart type, each has a page and an address of its
// own that draws its examples from the example library in the space kept for them, one more page says how charts are
// drawn, and the console's menu goes there from a dashboard and back to the list.
import assert from "node:assert/strict"
import { mkdir, readFile } from "node:fs/promises"
import { fileURLToPath } from "node:url"
import { resolve, join } from "node:path"
import { chromium } from "playwright"
import { dashboardLibrary, openInsightsPlace } from "./gamma-controls.mjs"

const root = resolve(fileURLToPath(new URL("../../", import.meta.url)))
const base = process.env.INSIGHTS_E2E_URL || "http://127.0.0.1:3015"
const output = join(root, "artifacts/insights/chart-browser")
// One note for each chart type; the unit tests check the notes against the widget registry.
const chartTypes = ((await readFile(join(root, "ui/packages/insights/src/chart-browser/chart-types.ts"), "utf8")).match(/^    group: "/gm) ?? []).length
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
  const entries = () => page.getByRole("navigation", { name: "Chart types" }).locator("[data-chart-type]")
  const listed = () => entries().evaluateAll(items => items.map(item => item.getAttribute("data-chart-type")))
  const stops = () => page.getByRole("tablist", { name: "Chart types" }).getByRole("tab")
  const examples = () => page.locator("[data-chart-detail]").getByRole("list", { name: / examples$/ }).getByRole("button")
  const source = () => page.locator("[data-widget-source]")
  /** Opens each example of the chosen chart type in turn and waits for its tile. Returns how many there were. */
  async function eachExample(label, visit = async () => {}) {
    await page.locator("figure [data-widget-id]").first().waitFor({ state: "visible", timeout: 20000 })
    const names = await examples().locator("strong").allInnerTexts()
    for (const [index, name] of names.entries()) {
      await examples().nth(index).click()
      const tile = page.locator("figure [data-widget-id]")
      await tile.waitFor({ state: "visible", timeout: 20000 })
      await settled(tile, `${label}: ${name}`)
      await visit(tile, name)
    }
    return names.length
  }
  /** How far the example reaches past the space kept for it. */
  const spill = () => page.locator("figure").evaluateAll(figures => Math.max(0, ...figures.map(figure => {
    const tile = figure.querySelector("[data-widget-id]"), frame = figure.querySelector(":scope > div")
    if (!tile || !frame) return 0
    const inner = tile.getBoundingClientRect(), outer = frame.getBoundingClientRect()
    return Math.max(inner.bottom - outer.bottom, inner.right - outer.right, outer.left - inner.left, outer.top - inner.top)
  })))
  async function pick(name, option) {
    await page.getByRole("combobox", { name }).click()
    await page.getByRole("option", { name: option, exact: true }).click()
  }
  const open = query => page.goto(`${base}/dashboard/insights/?view=charts&example=1${query}`)

  await check("every chart type is on the line with a drawing of its own, and its page draws its examples in the space kept for them", async () => {
    assert.ok(chartTypes > 20, "chart-types.ts must list the chart types")
    await open("")
    await page.getByRole("heading", { level: 1, name: "Chart types" }).waitFor()
    assert.equal(await entries().count(), chartTypes)
    const drawings = await entries().evaluateAll(items => items.map(item => item.querySelector("svg")?.innerHTML ?? ""))
    assert.equal(new Set(drawings).size, chartTypes, "Two chart types share a drawing")
    assert.ok(drawings.every(Boolean), "A chart type has no drawing")
    assert.equal(await overflows(), false, "The line widened the viewport")
    await page.screenshot({ path: join(output, "overview.png"), fullPage: true })
    for (const id of await listed()) {
      await open(`&chart=${id}`)
      await page.locator(`[data-chart-detail="${id}"]`).waitFor()
      const count = await eachExample(id, async (tile, name) => {
        const title = (await tile.locator("h3, h2").first().innerText().catch(() => "")).trim()
        // A tile whose dashboard reads its variables from the data shows before its first query starts, so give the
        // content a moment to arrive before judging it.
        await tile.evaluate((element, length) => new Promise(done => { const until = Date.now() + 20000; const wait = () => element.innerText.trim().length > length || Date.now() > until ? done() : setTimeout(wait, 100); wait() }), title.length)
        assert.ok((await tile.innerText()).trim().length > title.length, `${id}: the example ${name} has no visible content`)
        const geometry = await tile.evaluate(element => ({
          tileH: element.getBoundingClientRect().height,
          frameH: element.closest("figure")?.querySelector(":scope > div")?.getBoundingClientRect().height ?? 0,
        }))
        assert.ok(geometry.tileH >= Math.min(geometry.frameH - 24, 90), `${id}: the example ${name} collapsed to ${Math.round(geometry.tileH)}px inside a ${Math.round(geometry.frameH)}px preview frame`)
        const over = await spill()
        assert.ok(over <= 1, `${id}: the example ${name} runs ${over}px out of the space kept for it`)
      })
      assert.ok(count > 0, `${id}: no example`)
      assert.equal(await overflows(), false, `${id} widened the viewport`)
    }
  })

  await check("a chart's page has its family's charts as stops, its look beside it, and its source below", async () => {
    await open("&chart=stacked-timeseries")
    await page.getByRole("heading", { level: 1, name: "Over time" }).waitFor()
    assert.ok(await stops().count() > 1, "The family's charts are not on the line")
    for (const part of ["figure", '[data-testid="chart-style-studio"]', "[data-widget-source]"]) await page.locator(part).first().waitFor({ state: "attached" })
    const place = await page.evaluate(() => {
      const box = selector => { const r = document.querySelector(selector).getBoundingClientRect(); return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, width: r.width } }
      return { line: box('[role="tablist"][aria-label="Chart types"]'), chart: box("figure"), style: box('[data-testid="chart-style-studio"]'), source: box("[data-widget-source]") }
    })
    assert.ok(place.line.bottom <= place.chart.top, "The line is not above the chart")
    assert.ok(place.chart.right <= place.style.left && place.style.width < 340, "The look is not a column beside the chart")
    assert.ok(place.chart.bottom <= place.source.top, "The source is not below the chart")
    // The arrow keys move along the line without choosing; Enter chooses.
    await page.locator('[role="tab"][aria-selected="true"]').focus()
    await page.keyboard.press("End")
    assert.equal(await page.locator('[role="tab"][aria-selected="true"]').getAttribute("data-chart-type"), "stacked-timeseries")
    const last = await stops().last().getAttribute("data-chart-type")
    await page.keyboard.press("Enter")
    await page.locator(`[data-chart-detail="${last}"]`).waitFor()
    assert.equal(await page.locator('[role="tab"][aria-selected="true"]').getAttribute("data-chart-type"), last)
    await page.screenshot({ path: join(output, "detail.png"), fullPage: true })
  })

  await check("a look is tried on the chart, shown in its source, and reset", async () => {
    await open("&chart=timeseries")
    await page.locator("figure [data-widget-id]").waitFor({ state: "visible", timeout: 20000 })
    const saved = await source().locator("pre").innerText()
    await page.getByRole("group", { name: "Grid line style" }).getByRole("button", { name: "Dotted" }).click()
    assert.match(await source().locator("pre").innerText(), /"gridStyle": "dotted"/)
    await page.getByTestId("randomise-style").click()
    await page.getByTestId("reset-style").click()
    assert.equal(await source().locator("pre").innerText(), saved)
  })

  await check("on a narrow screen the line runs down the page, and a family's stops scroll sideways", async () => {
    await page.setViewportSize({ width: 390, height: 844 })
    await open("")
    await entries().first().waitFor()
    assert.equal(await overflows(), false, "The chart types widened a phone viewport")
    await open("&chart=streamgraph")
    const line = page.getByRole("tablist", { name: "Chart types" })
    await line.waitFor()
    const metrics = await line.evaluate(element => ({ left: element.scrollLeft, width: element.clientWidth, full: element.scrollWidth }))
    assert.ok(metrics.full > metrics.width + 100 && metrics.left > 50, `The chosen stop was not brought into view (${JSON.stringify(metrics)})`)
    assert.equal(await overflows(), false, "The line widened a phone viewport")
    await page.setViewportSize({ width: 1440, height: 1000 })
  })

  await check("a group, a data kind and a search narrow the chart types", async () => {
    await open("")
    await pick("Chart group", "Maps and flows")
    assert.deepEqual((await listed()).sort(), ["connection-map", "geo-heatmap", "lock-tree", "pipeline-topology"])
    await pick("Chart group", "All groups")
    await pick("Data kind", "Traces")
    assert.deepEqual(await listed(), ["traces"])
    await pick("Data kind", "All data")
    await page.getByRole("searchbox", { name: "Search chart types" }).fill("histogram")
    assert.deepEqual(await listed(), ["distribution-heatmap", "histogram"])
    await page.getByRole("searchbox", { name: "Search chart types" }).fill("no such chart")
    await page.getByText(/^No chart matches/).waitFor()
    await page.getByRole("button", { name: "Clear filters" }).click()
    assert.equal(await entries().count(), chartTypes)
  })

  await check("a chart type has its own address, and Back returns to the one before", async () => {
    await open("")
    await page.getByRole("link", { name: /^Time series/ }).click()
    await page.getByRole("tabpanel", { name: "Time series", exact: true }).waitFor()
    await page.getByRole("tab", { name: "Stacked time series" }).click()
    await page.getByRole("tabpanel", { name: "Stacked time series", exact: true }).waitFor()
    assert.equal(new URL(page.url()).searchParams.get("chart"), "stacked-timeseries")
    await page.locator("figure [data-widget-id]").waitFor({ state: "visible", timeout: 20000 })
    assert.deepEqual(await examples().locator("strong").allInnerTexts(), ["Requests by status class", "Transactions & Tuple Operations", "Generation mix"])
    assert.equal(await page.locator("figure").count(), 1, "One example shows at a time")
    assert.match(await page.locator("[data-chart-detail]").getByRole("link").first().getAttribute("href"), /\?example=1&dashboard=example-paprika-storefront-service$/)
    assert.match(await source().locator("pre").innerText(), /"pluginId": "stacked-timeseries"/)
    assert.ok(await page.getByRole("rowheader", { name: /Stack display/ }).isVisible(), "The settings list the plugin's fields")
    await page.goBack()
    await page.getByRole("tabpanel", { name: "Time series", exact: true }).waitFor()
    await page.goBack()
    await page.getByRole("heading", { level: 1, name: "Chart types" }).waitFor()
    assert.equal(new URL(page.url()).searchParams.get("chart"), null)
  })

  await check("every example fits on a phone and in the landing page's frame", async () => {
    for (const [width, height] of [[390, 844], [1100, 775]]) {
      await page.setViewportSize({ width, height })
      for (const id of ["pipeline-topology", "stacked-timeseries", "slo-summary", "record-table", "stat"]) {
        await open(`&chart=${id}`)
        await page.locator(`[data-chart-detail="${id}"]`).waitFor()
        await eachExample(`${id} at ${width}px`, async (_tile, name) => {
          const over = await spill()
          assert.ok(over <= 1, `${id} at ${width}px: the example ${name} runs ${over}px out of the space kept for it`)
        })
        assert.equal(await overflows(), false, `${id} widened a ${width}px viewport`)
      }
    }
    await page.setViewportSize({ width: 1440, height: 1000 })
  })

  await check("one page says how charts are drawn, from a real chart and the registry", async () => {
    await open("")
    await page.getByRole("link", { name: "How charts are drawn" }).click()
    await page.getByRole("heading", { level: 1, name: "How charts are drawn" }).waitFor()
    assert.equal(new URL(page.url()).searchParams.get("guide"), "1")
    await settled(page.locator("figure [data-widget-id]"), "guide")
    await page.getByRole("button", { name: "Threshold", exact: true }).click()
    await page.getByRole("heading", { level: 2, name: "Threshold" }).waitFor()
    assert.equal(await page.locator('[data-chart-browser] a[href*="chart="]').count(), chartTypes)
    await page.screenshot({ path: join(output, "guide.png"), fullPage: true })
  })

  await check("the menu opens the chart browser, which returns to the sample dashboards", async () => {
    await page.goto(`${base}/dashboard/insights/?example=1&dashboard=example-paprika-storefront-edge`)
    await page.getByRole("heading", { name: "Edge and traffic · Sample", exact: true }).waitFor()
    await openInsightsPlace(page, "Chart types")
    await page.getByRole("heading", { level: 1, name: "Chart types" }).waitFor()
    const back = page.locator("[data-chart-browser]").getByRole("link", { name: "Dashboards", exact: true })
    assert.match(await back.getAttribute("href"), /\?panel=dashboards&example=1$/)
    await back.click()
    await dashboardLibrary(page).getByRole("button", { name: "Edge and traffic · Sample", exact: true }).waitFor()
  })

  await check("a widget's source offers Terraform as the fourth form, and stays inside a phone's page", async () => {
    for (const width of [1440, 390]) {
      await page.setViewportSize({ width, height: 1000 })
      await open("&chart=stat")
      await source().waitFor()
      assert.deepEqual(await source().getByRole("radio").allTextContents(), ["JSON", "YAML", "TS", "TF"])
      await source().getByRole("radio", { name: "Terraform" }).click()
      assert.equal(await source().getByRole("radio", { name: "Terraform" }).getAttribute("aria-checked"), "true")
      const pre = source().locator("pre")
      await pre.evaluate(element => new Promise(done => { const wait = () => element.textContent.startsWith("widget {") ? done() : setTimeout(wait, 50); wait() }))
      assert.equal(await source().getByRole("button", { name: "Copy", exact: true }).isEnabled(), true)
      assert.equal(await overflows(), false, `the source widened a ${width}px viewport`)
    }
    await page.setViewportSize({ width: 1440, height: 1000 })
  })

  await check("the chart browser makes no live provider requests and has no runtime errors", async () => {
    assert.deepEqual(liveRequests, [])
    assert.deepEqual(errors, [])
  })
} finally {
  await browser.close()
}
