// Stat card geometry parity. The card's structure changed (measured box, no scrolling, Tailwind) and was never meant to
// change how any card looks, so every part of every stat card is compared against the geometry recorded from the code
// before that change (e2e/fixtures/stat-geometry-baseline.json): rectangles within 1 px, font sizes and visibility equal.
// Regenerate the baseline only from the pre-rewrite code. Deviations are allowed one by one below, each with a reason,
// and the only accepted reason is that the part lay outside the card body, or the card scrolled, in the baseline itself.
import assert from "node:assert/strict"
import { readFileSync, writeFileSync } from "node:fs"
import { resolve } from "node:path"
import { fileURLToPath } from "node:url"
import { chromium } from "playwright"
import { createReferenceDashboardEnvironment } from "./fixtures/reference-dashboard-environment.mjs"
import { geometryCells, recordStatGeometry } from "./fixtures/stat-geometry.mjs"

/** Allowed deviations: { cell: "<case>/<width>/<widget>/<part>", reason }. Each is checked against the baseline's own numbers. */
// The "One row parts" card has five series, so the previous layout drew its "more series" note in a 29 px body: the note lay
// below the body (baseline y 54 to 68 against a body of y 28 to 57) and the body scrolled (scrollHeight 40, clientHeight 29).
// A scrolled body no longer centres its content, so the baseline reading, change and trend sat 1.5 px higher than in the
// non-scrolling body this card has now, and the note is not drawn. Each part below is one that moved or vanished for that reason.
const ONE_ROW_NOTE_SCROLLED = "In the baseline the card scrolled (scrollHeight 40 against clientHeight 29) because its one-line series note lay below the body; the part moved with, or was, that overflow."
// The "Ingress explored" card is one row with the Explore button, which leaves a 22 px body. The baseline reading was 23.1 px tall
// (baseline y 35.5 to 58.6 against a body of y 35 to 57) and the body scrolled (scrollHeight 26, clientHeight 22), so the reading
// was cut by its own card. It now takes a one-em line (21 px) at the same top edge, so the figure is whole inside the body.
const EXPLORE_ROW_CUT = "In the baseline the reading's line box (23.1 px) ran past the 22 px body, which scrolled (scrollHeight 26); the reading is now 21 px tall from the same top, so it is not cut."
export const ALLOWED_DEVIATIONS = [
  { cell: "compact-kpi/1512/explore/reading", reason: EXPLORE_ROW_CUT },
  { cell: "compact-kpi/1512/explore/value", reason: EXPLORE_ROW_CUT },
  { cell: "compact-kpi/1024/explore/reading", reason: EXPLORE_ROW_CUT },
  { cell: "compact-kpi/1024/explore/value", reason: EXPLORE_ROW_CUT },
  { cell: "compact-kpi/768/explore/reading", reason: EXPLORE_ROW_CUT },
  { cell: "compact-kpi/768/explore/value", reason: EXPLORE_ROW_CUT },
  { cell: "stat-parts/1512/oneRow/compactNote", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/1512/oneRow/delta", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/1512/oneRow/reading", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/1512/oneRow/sparkline", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/1512/oneRow/unit", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/1512/oneRow/value", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/1024/oneRow/compactNote", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/1024/oneRow/delta", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/1024/oneRow/reading", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/1024/oneRow/sparkline", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/1024/oneRow/unit", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/1024/oneRow/value", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/768/oneRow/compactNote", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/768/oneRow/delta", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/768/oneRow/reading", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/768/oneRow/sparkline", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/768/oneRow/unit", reason: ONE_ROW_NOTE_SCROLLED },
  { cell: "stat-parts/768/oneRow/value", reason: ONE_ROW_NOTE_SCROLLED },
]

const TOLERANCE = 1
const repository = resolve(fileURLToPath(new URL("../../", import.meta.url)))
const baseline = JSON.parse(readFileSync(new URL("./fixtures/stat-geometry-baseline.json", import.meta.url), "utf8"))

/** Proof that the baseline part was outside its card body, or its card scrolled. */
function provenInBaseline(cell) {
  const [caseName, width, widget, ...rest] = cell.split("/")
  const entry = baseline[`${caseName}/${width}/${widget}`]
  const part = entry?.parts[rest.join("/")]
  if (!entry || !part?.rect) return false
  const root = entry.parts.root.rect
  const outside = part.rect.x < root.x - TOLERANCE || part.rect.y < root.y - TOLERANCE || part.rect.x + part.rect.w > root.x + root.w + TOLERANCE || part.rect.y + part.rect.h > root.y + root.h + TOLERANCE
  const scrolled = entry.body.scrollHeight > entry.body.clientHeight + 1 || entry.body.scrollWidth > entry.body.clientWidth + 1
  return outside || scrolled
}
const allowed = new Map()
for (const { cell, reason } of ALLOWED_DEVIATIONS) {
  assert.ok(reason && reason.length > 20, `${cell}: an allowed deviation needs a written reason`)
  assert.ok(provenInBaseline(cell), `${cell}: the baseline does not show this part outside its card body or its card scrolled`)
  allowed.set(cell, reason)
}

export function compareGeometry(before, after) {
  const failures = []
  let compared = 0, skipped = 0
  const none = { present: false, visible: false, rect: null }
  const cells = new Set([...before.keys(), ...after.keys()])
  for (const cell of [...cells].sort()) {
    const was = before.get(cell) ?? none, now = after.get(cell) ?? none
    const report = (field, a, b) => { if (allowed.has(cell)) skipped++; else failures.push({ cell, field, before: a, after: b }) }
    if (was.visible !== now.visible) report("visible", was.visible, now.visible)
    else if (was.visible) {
      for (const key of ["x", "y", "w", "h"]) {
        compared++
        if (Math.abs(was.rect[key] - now.rect[key]) > TOLERANCE) report(key, was.rect[key], now.rect[key])
      }
    }
    if (was.fontSize !== undefined || now.fontSize !== undefined) if (was.visible && now.visible && was.fontSize !== now.fontSize) report("fontSize", was.fontSize, now.fontSize)
  }
  return { failures, compared, skipped }
}

const environment = await createReferenceDashboardEnvironment(repository, process.env.INSIGHTS_E2E_URL || "http://127.0.0.1:3015")
const browser = await chromium.launch({ headless: true })
try {
  const recording = await recordStatGeometry(environment, browser)
  // For diagnosing a failure: STAT_GEOMETRY_RECORDING=<file> keeps what this run measured.
  if (process.env.STAT_GEOMETRY_RECORDING) writeFileSync(process.env.STAT_GEOMETRY_RECORDING, `${JSON.stringify(recording, null, 1)}\n`)
  const { failures, compared, skipped } = compareGeometry(geometryCells(baseline), geometryCells(recording))
  const widgets = Object.keys(baseline).length
  for (const failure of failures) console.log(`DIFF ${failure.cell} ${failure.field}: before ${JSON.stringify(failure.before)} after ${JSON.stringify(failure.after)}`)
  console.log(`${widgets} widget renders, ${compared} rectangle values compared, ${failures.length} differ, ${skipped} allowed (${allowed.size} listed deviations)`)
  assert.equal(failures.length, 0, `${failures.length} stat card geometry values differ from the baseline`)
  console.log("PASS stat card geometry matches its baseline")
} finally { await browser.close(); await environment.close() }
