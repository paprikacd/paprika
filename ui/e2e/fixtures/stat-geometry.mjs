// Geometry of every part of every stat card on a page, in one shape for old and new code. The selectors use the data
// attributes both versions carry, and the class-name substring of the one part (the caption) the old code only marked by class.
// Rectangles are relative to the tile's top-left corner, so a page that scrolls or shifts measures the same.
import { FIXED_NOW, VIEWPORTS, statGeometryCases } from "./stat-geometry-dashboards.mjs"

/** Every stat widget on the page, keyed by widget id. Runs in the page; pass it to page.evaluate. */
export function readStatGeometry() {
  const out = {}
  for (const tile of document.querySelectorAll("article[data-widget-id]")) {
    const summary = tile.querySelector("[data-stat-summary]")
    if (!summary) continue
    const tileRect = tile.getBoundingClientRect()
    const round = value => Math.round(value * 10) / 10
    const rect = node => {
      const box = node.getBoundingClientRect()
      return { x: round(box.left - tileRect.left), y: round(box.top - tileRect.top), w: round(box.width), h: round(box.height) }
    }
    // A part is visible when it is laid out, not hidden, and larger than the 1 px box screen-reader text collapses to.
    const visible = node => {
      const style = getComputedStyle(node)
      const box = node.getBoundingClientRect()
      return style.display !== "none" && style.visibility !== "hidden" && Number(style.opacity) > 0 && box.width > 1.5 && box.height > 1.5
    }
    const part = node => {
      if (!node) return { present: false, visible: false, rect: null }
      const seen = visible(node)
      return { present: true, visible: seen, rect: seen ? rect(node) : null }
    }
    const fonts = node => node ? getComputedStyle(node).fontSize : null
    const root = summary.parentElement
    const value = tile.querySelector("[data-metric-value]")
    const unit = value?.querySelector(":scope > span") ?? null
    const parts = {
      tile: part(tile),
      root: part(root),
      title: part(tile.querySelector("h3")),
      reading: part(tile.querySelector("[data-stat-reading]")),
      value: { ...part(value), fontSize: fonts(value) },
      unit: { ...part(unit), fontSize: fonts(unit) },
      delta: part(tile.querySelector("[data-stat-delta]")),
      caption: part(tile.querySelector("[data-stat-caption], [class*='statMeta']")),
      sparkline: part(tile.querySelector("[data-stat-sparkline]")),
      steady: part(tile.querySelector("[data-stat-steady]")),
      bar: part(tile.querySelector("[data-stat-bar]")),
      extras: part(tile.querySelector("[data-stat-extras]")),
      note: part(tile.querySelector("[data-stat-extras] > span[role='status']")),
      compactNote: part(tile.querySelector("[data-stat-compact-note]")),
    }
    const chips = [...tile.querySelectorAll("[data-stat-chip], [data-stale-observation], [data-partial-observation]")]
    chips.forEach((node, index) => {
      const kind = node.hasAttribute("data-stat-chip") ? `chip-${node.getAttribute("data-stat-chip")}` : node.hasAttribute("data-stale-observation") ? "chip-stale" : "chip-partial"
      parts[`${kind}-${index}`] = part(node)
    })
    ;[...tile.querySelectorAll("[data-stat-extras] > div")].forEach((node, index) => { parts[`extra-row-${index}`] = part(node) })
    const style = getComputedStyle(root)
    out[tile.dataset.widgetId] = {
      parts,
      // Whether the card's body scrolled or clipped, kept to prove why an old part was outside it.
      body: { overflowY: style.overflowY, scrollHeight: root.scrollHeight, clientHeight: root.clientHeight, scrollWidth: root.scrollWidth, clientWidth: root.clientWidth },
    }
  }
  return out
}

/**
 * Renders every geometry case at every viewport on a fresh page with a frozen clock and reads the stat geometry.
 * Returns { "<case>/<width>/<widget id>": { parts, body } }.
 */
export async function recordStatGeometry(environment, browser, { log = () => {} } = {}) {
  const result = {}
  const cases = statGeometryCases(environment.providerIds.metrics)
  for (const { dashboard } of cases) await environment.api(`dashboards/${dashboard.id}`, "PUT", dashboard, { "If-None-Match": "*" })
  for (const { name, dashboard, resolver } of cases) for (const viewport of VIEWPORTS) {
    const { width, height, ...device } = viewport
    const context = await browser.newContext({ viewport: { width, height }, colorScheme: "dark", reducedMotion: "reduce", locale: "en-US", timezoneId: "UTC", ...device })
    const page = await context.newPage()
    await page.clock.setFixedTime(FIXED_NOW)
    await environment.installQueryFixture(page, resolver)
    try {
      await page.goto(`${environment.baseURL}/dashboard/insights/?dashboard=${dashboard.id}`, { waitUntil: "networkidle" })
      for (const widget of dashboard.widgets) {
        const reading = page.locator(`[data-widget-id="${widget.id}"] [data-metric-value]`).first()
        await reading.scrollIntoViewIfNeeded().catch(() => {})
        await reading.waitFor({ timeout: 30_000 })
      }
      await page.evaluate(() => document.fonts.ready)
      await page.waitForTimeout(1500)
      const geometry = await page.evaluate(readStatGeometry)
      for (const widget of dashboard.widgets) if (!geometry[widget.id]) throw new Error(`${name} ${width}: no stat geometry for ${widget.id}`)
      for (const [id, value] of Object.entries(geometry)) result[`${name}/${width}/${id}`] = value
      log(`${name} ${width}: ${Object.keys(geometry).length} widgets`)
    } finally { await context.close() }
  }
  return result
}

/** Flattens a recording to comparable cells: one per widget part, with its rectangle, visibility and font size. */
export function geometryCells(recording) {
  const cells = new Map()
  for (const [key, { parts }] of Object.entries(recording)) for (const [name, part] of Object.entries(parts)) cells.set(`${key}/${name}`, part)
  return cells
}
