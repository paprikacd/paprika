// The chart browser in a real browser: a list beside the chart names every chart type (a row above it on a narrow
// screen), the chosen one draws its examples from the example library in the space kept for them, each type has an
// address of its own, and the console's menu goes there from a dashboard and back to the list of dashboards.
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
  const tabs = () => page.getByRole("tablist", { name: "Chart types" }).getByRole("tab")
  /** The tabs of the chosen chart type: its examples and its settings. */
  const views = () => page.locator('[data-chart-detail] [role="tablist"]').getByRole("tab")
  /** Opens each example tab of the chosen chart type in turn and waits for its tile. Returns how many there were. */
  async function eachExample(label, visit = async () => {}) {
    const names = (await views().allInnerTexts()).filter(name => name !== "Settings")
    for (const [index, name] of names.entries()) {
      await views().nth(index).click()
      const tile = page.locator("figure:visible [data-widget-id]")
      await tile.waitFor({ state: "visible", timeout: 20000 })
      await settled(tile, `${label}: ${name}`)
      await visit(tile, name)
    }
    return names.length
  }
  const listed = () => tabs().evaluateAll(items => items.map(item => item.getAttribute("data-chart-type")))
  /** How far any example reaches past the space kept for it: out of its frame, or the frame into the source beside or under it. */
  const spill = () => page.locator("figure:visible").evaluateAll(figures => Math.max(0, ...figures.map(figure => {
    const tile = figure.querySelector("[data-widget-id]"), frame = figure.querySelector(":scope > div"), source = figure.querySelector("figcaption")
    if (!tile || !frame) return 0
    const inner = tile.getBoundingClientRect(), outer = frame.getBoundingClientRect()
    let over = Math.max(inner.bottom - outer.bottom, inner.right - outer.right, outer.left - inner.left, outer.top - inner.top)
    if (source) {
      const beside = source.getBoundingClientRect()
      const width = Math.min(outer.right, beside.right) - Math.max(outer.left, beside.left), height = Math.min(outer.bottom, beside.bottom) - Math.max(outer.top, beside.top)
      if (width > 1 && height > 1) over = Math.max(over, Math.min(width, height))
    }
    return over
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
      const count = await eachExample(id, async (tile, name) => {
        const title = (await tile.locator("h3, h2").first().innerText().catch(() => "")).trim()
        // A tile whose dashboard reads its variables from the data shows before its first query starts, so give the
        // content a moment to arrive before judging it.
        await tile.evaluate((element, length) => new Promise(done => { const until = Date.now() + 20000; const wait = () => element.innerText.trim().length > length || Date.now() > until ? done() : setTimeout(wait, 100); wait() }), title.length)
        assert.ok((await tile.innerText()).trim().length > title.length, `${id}: the example ${name} has no visible content`)
        const geometry = await tile.evaluate(element => {
          const tileBox = element.getBoundingClientRect()
          const frameBox = element.closest("figure")?.querySelector(":scope > div")?.getBoundingClientRect()
          return { tileH: tileBox.height, frameH: frameBox?.height ?? 0 }
        })
        assert.ok(geometry.tileH >= Math.min(geometry.frameH - 24, 90), `${id}: the example ${name} collapsed to ${Math.round(geometry.tileH)}px inside a ${Math.round(geometry.frameH)}px preview frame`)
        const over = await spill()
        assert.ok(over <= 1, `${id}: the example ${name} runs ${over}px out of the space kept for it`)
      })
      assert.ok(count > 0, `${id}: no example`)
    }
    assert.equal(await overflows(), false, "The chart browser widened the viewport")
    await page.evaluate(() => scrollTo(0, 0))
    await page.locator('[role="tab"][data-chart-type="timeseries"]').click()
    await page.screenshot({ path: join(output, "overview.png") })
  })

  await check("the chart list and the chart pane stand side by side, fit within the viewport, and scroll inside themselves", async () => {
    const rail = page.getByRole("tablist", { name: "Chart types" })
    assert.equal(await rail.getAttribute("aria-orientation"), "vertical")
    const place = await page.evaluate(() => {
      const box = selector => { const r = document.querySelector(selector).getBoundingClientRect(); return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, width: r.width } }
      return { list: box('[aria-label="Choose a chart type"]'), chart: box("[data-chart-detail]"), header: box("[data-chart-browser] header"), page: { scroll: document.documentElement.scrollHeight, height: innerHeight } }
    })
    assert.ok(place.list.right <= place.chart.left, "The chart list is not beside the chart pane")
    assert.ok(place.list.width < 320, `The chart list is ${place.list.width}px wide: it should be a narrow column`)
    assert.ok(Math.abs(place.list.top - place.chart.top) <= 1,
      `The chart list (${place.list.top}) and the chart pane (${place.chart.top}) do not share a top edge`)
    assert.ok(place.chart.bottom <= place.list.bottom + 1 && place.chart.bottom > place.chart.top + 200,
      `The chart pane (${place.chart.top} to ${place.chart.bottom}) does not size cleanly within the chart list height (${place.list.top} to ${place.list.bottom})`)
    assert.ok(place.list.top >= place.header.bottom && place.list.bottom <= place.page.height, "The panes do not fit between the header and the bottom of the window")
    assert.ok(place.page.height - place.list.bottom < 40, "The panes leave the bottom of the window empty")
    assert.ok(place.page.scroll <= place.page.height + 1, "The page scrolls: the panes should fill the window and scroll inside themselves")
    const metrics = () => rail.evaluate(element => ({ top: element.scrollTop, height: element.clientHeight, full: element.scrollHeight, wide: element.scrollWidth - element.clientWidth }))
    const before = await metrics()
    assert.ok(before.full > before.height + 100, "The chart list does not scroll: every chart type fits, or it grew with its list")
    assert.ok(before.wide <= 1, "The chart list scrolls sideways beside the chart")
    await rail.evaluate(element => element.scrollTo({ top: 400, behavior: "instant" }))
    assert.ok((await metrics()).top > 300 && await page.evaluate(() => scrollY) === 0, "Scrolling the chart list moved the page")
    // What a tab shows scrolls inside the chart pane, under the tab row, when it is taller than the pane.
    await page.locator('[role="tab"][data-chart-type="record-table"]').click()
    await page.locator('[data-chart-detail="record-table"]').waitFor()
    await views().filter({ hasText: "Settings" }).click()
    const pane = page.locator('[data-chart-detail] [role="tabpanel"]:visible')
    const room = await pane.evaluate(element => { const style = getComputedStyle(element); const row = element.parentElement.querySelector('[role="tablist"]').getBoundingClientRect(), box = element.getBoundingClientRect(); return { scrolls: style.overflowY === "auto", top: box.top, tabs: row.bottom, bottom: box.bottom, frame: element.closest("[data-chart-detail]").getBoundingClientRect().bottom } })
    assert.ok(room.scrolls, "A tab's content does not scroll inside the chart pane")
    assert.ok(room.top >= room.tabs - 1 && room.bottom <= room.frame + 1, "A tab's content is not held between the tab row and the bottom of the chart pane")
    await page.locator('[role="tab"][data-chart-type="timeseries"]').click()
    // The arrow keys move along the list without choosing; End reaches the last chart type and brings it into view.
    await page.locator('[role="tablist"][aria-label="Chart types"] [role="tab"][aria-selected="true"]').focus()
    await page.keyboard.press("ArrowDown")
    assert.equal(await page.evaluate(() => document.activeElement.getAttribute("data-chart-type")), (await listed())[1])
    assert.equal(await page.locator('[data-chart-type][aria-selected="true"]').getAttribute("data-chart-type"), "timeseries")
    await page.keyboard.press("End")
    await page.waitForFunction(() => { const tab = document.activeElement.getBoundingClientRect(), list = document.querySelector('[role="tablist"][aria-label="Chart types"]').getBoundingClientRect(); return tab.bottom <= list.bottom + 1 && tab.top >= list.top - 1 })
    await page.keyboard.press("Enter")
    assert.equal(await page.locator('[data-chart-type][aria-selected="true"]').getAttribute("data-chart-type"), (await listed()).at(-1))
    assert.equal(await overflows(), false, "The chart browser widened the viewport")
  })

  await check("on a narrow screen the selector lies above the chart and scrolls sideways", async () => {
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto(`${base}/dashboard/insights/?view=charts&example=1`)
    const rail = page.getByRole("tablist", { name: "Chart types" })
    await rail.waitFor()
    assert.equal(await rail.getAttribute("aria-orientation"), "horizontal")
    const place = await page.evaluate(() => ({ list: document.querySelector('[role="tablist"][aria-label="Chart types"]').getBoundingClientRect().bottom, chart: document.querySelector("[data-chart-detail]").getBoundingClientRect().top }))
    assert.ok(place.list <= place.chart, "The chart selector is not above the chart area")
    const metrics = () => rail.evaluate(element => ({ left: element.scrollLeft, width: element.clientWidth, full: element.scrollWidth, height: element.getBoundingClientRect().height }))
    const before = await metrics()
    assert.ok(before.full > before.width + 100, "The row of chart types does not scroll")
    assert.ok(before.height < 110, "The row of chart types wrapped onto more than one line")
    await page.getByRole("button", { name: "Scroll the chart types forward" }).click()
    await page.waitForFunction(left => document.querySelector('[role="tablist"][aria-label="Chart types"]').scrollLeft > left + 100, before.left)
    await page.getByRole("button", { name: "Scroll the chart types back" }).click()
    await page.waitForFunction(() => document.querySelector('[role="tablist"][aria-label="Chart types"]').scrollLeft < 4)
    assert.equal(await overflows(), false, "The row of chart types widened a phone viewport")
    await page.setViewportSize({ width: 1440, height: 1000 })
    await page.goto(`${base}/dashboard/insights/?view=charts&example=1`)
    await page.getByRole("tabpanel", { name: "Time series", exact: true }).waitFor()
  })

  await check("a group, a data kind and a search narrow the selector", async () => {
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
    assert.equal(await tabs().count(), chartTypes)
  })

  await check("a chart type has its own address, and Back returns to the one before", async () => {
    await page.goto(`${base}/dashboard/insights/?view=charts&example=1`)
    await page.getByRole("tabpanel", { name: "Time series", exact: true }).waitFor()
    await page.getByRole("tab", { name: /^Stacked time series/ }).click()
    await page.getByRole("tabpanel", { name: "Stacked time series", exact: true }).waitFor()
    assert.equal(new URL(page.url()).searchParams.get("chart"), "stacked-timeseries")
    // Its tabs: one for each example, then its settings. When to use it is at the foot of the pane under every tab.
    assert.deepEqual(await views().allInnerTexts(), ["Requests by status class", "Transactions & Tuple Operations", "Generation mix", "Settings"])
    assert.equal(await eachExample("stacked-timeseries"), 3)
    await views().first().click()
    const example = page.locator("figure:visible")
    assert.equal(await example.count(), 1, "One example shows at a time")
    assert.match(await example.getByRole("link").getAttribute("href"), /\?example=1&dashboard=example-paprika-storefront-service$/)
    // The widget's JSON is beside the preview, to read or copy.
    assert.match(await example.locator("pre").innerText(), /"pluginId": "stacked-timeseries"/)
    const beside = await example.evaluate(figure => { const frame = figure.querySelector(":scope > div").getBoundingClientRect(), source = figure.querySelector("figcaption").getBoundingClientRect(); return source.left >= frame.right && Math.abs(source.top - frame.top) < 4 })
    assert.ok(beside, "On a wide screen an example's source should stand beside its preview, not leave the pane empty")
    await views().filter({ hasText: "Settings" }).click()
    assert.ok(await page.getByRole("rowheader", { name: /Stack display/ }).isVisible(), "The settings tab lists the plugin's fields")
    assert.equal(await page.locator("figure:visible").count(), 0, "The settings tab still shows an example")
    const foot = await page.evaluate(() => { const facts = document.querySelector("[data-chart-detail] dl").getBoundingClientRect(), pane = document.querySelector("[data-chart-detail]").getBoundingClientRect(); return { visible: facts.height > 20, atFoot: Math.abs(facts.bottom - pane.bottom) < 4 } })
    assert.ok(foot.visible && foot.atFoot, "When to use it should stay at the foot of the chart pane under the Settings tab too")
    await views().first().click()
    await page.screenshot({ path: join(output, "detail.png") })
    await page.goBack()
    await page.getByRole("tabpanel", { name: "Time series", exact: true }).waitFor()
    assert.equal(new URL(page.url()).searchParams.get("chart"), null)
  })

  await check("a chart type's own address opens it directly, and every example fits on a phone and in the landing page's frame", async () => {
    for (const [width, height] of [[390, 844], [1100, 775]]) {
      await page.setViewportSize({ width, height })
      for (const id of ["pipeline-topology", "stacked-timeseries", "slo-summary", "record-table", "stat"]) {
        await page.goto(`${base}/dashboard/insights/?view=charts&example=1&chart=${id}`)
        await page.locator(`[data-chart-detail="${id}"]`).waitFor()
        await eachExample(`${id} at ${width}px`, async (tile, name) => {
          const over = await spill()
          assert.ok(over <= 1, `${id} at ${width}px: the example ${name} runs ${over}px out of the space kept for it`)
        })
        assert.equal(await overflows(), false, `${id} widened a ${width}px viewport`)
        // The chosen chart type is in view in the selector.
        assert.ok(await page.locator('[data-chart-type][aria-selected="true"]').evaluate(tab => { const box = tab.getBoundingClientRect(), list = tab.parentElement.getBoundingClientRect(); return box.left >= list.left - 1 && box.right <= list.right + 1 && box.top >= list.top - 1 && box.bottom <= list.bottom + 1 }), `${id} at ${width}px: the chosen chart type is scrolled out of the selector`)
      }
    }
    await page.setViewportSize({ width: 1440, height: 1000 })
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

  await check("a widget's source offers Terraform as the fourth form, and Copy copies the block", async () => {
    await page.setViewportSize({ width: 1440, height: 1000 })
    await page.goto(`${base}/dashboard/insights/?view=charts&example=1&chart=stat`)
    await page.locator('[data-chart-detail="stat"]').waitFor()
    const source = page.locator("figure:visible figcaption").first()
    await source.waitFor()
    assert.deepEqual(await source.getByRole("radio").allTextContents(), ["JSON", "YAML", "TS", "TF"])
    await source.getByRole("radio", { name: "Terraform" }).click()
    assert.equal(await source.getByRole("radio", { name: "Terraform" }).getAttribute("aria-checked"), "true")
    const pre = source.locator("pre")
    await pre.evaluate(element => new Promise(done => { const wait = () => element.textContent.startsWith("widget {") ? done() : setTimeout(wait, 50); wait() }))
    assert.match(await pre.textContent(), /^widget \{/)
    assert.equal(await source.getByRole("button", { name: "Copy", exact: true }).isEnabled(), true)
  })

  await check("the source form switch stays inside its source on a phone", async () => {
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto(`${base}/dashboard/insights/?view=charts&example=1&chart=stat`)
    await page.locator('[data-chart-detail="stat"]').waitFor()
    const source = page.locator("figure:visible figcaption").first()
    await source.waitFor()
    const edges = await source.evaluate(caption => {
      const formSwitch = caption.querySelector('[role="radiogroup"]').getBoundingClientRect()
      const box = caption.getBoundingClientRect()
      return { switchRight: formSwitch.right, captionRight: box.right, switchLeft: formSwitch.left, captionLeft: box.left }
    })
    assert.ok(edges.switchRight <= edges.captionRight + 1, `the switch ends ${edges.switchRight - edges.captionRight}px past its source (${JSON.stringify(edges)})`)
    assert.ok(edges.switchLeft >= edges.captionLeft - 1, "the switch starts left of its source")
    assert.equal(await overflows(), false, "the source form switch widened a 390px viewport")
    await page.setViewportSize({ width: 1440, height: 1000 })
  })

  await check("the chart browser makes no live provider requests and has no runtime errors", async () => {
    assert.deepEqual(liveRequests, [])
    assert.deepEqual(errors, [])
  })
} finally {
  await browser.close()
}
