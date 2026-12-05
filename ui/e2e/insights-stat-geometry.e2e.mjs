// Stat card geometry parity: every part of every stat card is compared against e2e/fixtures/stat-geometry-baseline.json,
// rectangles within 1 px, font sizes and visibility equal.
// The baseline was re-recorded (STAT_GEOMETRY_RECORDING) from the paprika-charts port, which deliberately changed every
// card's geometry: the grid pitch went from 58/16 px to 52/10 px (dense 25/8/4 to 24/6/6), and the stat sparkline,
// tones and padding were restyled. The earlier baseline came from the code before the stat card rewrite, and its
// listed deviations described that code's scrolled bodies, so they went with it. It was re-recorded once more when the
// tiny reading tier went from 90 to 100 px wide (the one-column cards' readings, which overhung their 91 px bodies at
// 1440 px, take the tiny size; 18 values of the two one-column cards changed). Re-record it only for a deliberate
// change to how stat cards look, and say which change in the commit.
import assert from "node:assert/strict"
import { readFileSync, writeFileSync } from "node:fs"
import { resolve } from "node:path"
import { fileURLToPath } from "node:url"
import { chromium } from "playwright"
import { createReferenceDashboardEnvironment } from "./fixtures/reference-dashboard-environment.mjs"
import { geometryCells, recordStatGeometry } from "./fixtures/stat-geometry.mjs"

/** Allowed deviations: { cell: "<case>/<width>/<widget>/<part>", reason }. Each is checked against the baseline's own numbers. */
export const ALLOWED_DEVIATIONS = []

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
