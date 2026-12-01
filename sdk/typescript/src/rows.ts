// compileRows turns a dashboard written with rows into one with layouts. It follows
// internal/insights/ascode/rows.go rule for rule and message for message, and is held to the
// same fixture, docs/design/insights/conformance/rows.json.
//
// One difference: the Go compiler reads the source's text, so it can tell 3 from 3.0 or 1e1.
// Here the source is already parsed, so any number that is an integer is accepted.

const columns = 12
const minHeight = 1
const maxHeight = 24
const defaultHeight = 4

interface Placed {
  widget: Record<string, unknown>
  id: string
  width: number
  height: number
}

// compileRows returns the source with rows replaced by widgets, at the position rows held. A
// source without a rows key is returned as it is. The source is never changed.
export function compileRows(source: unknown): unknown {
  if (!isObject(source) || !Object.hasOwn(source, "rows")) return source
  if (Object.hasOwn(source, "widgets")) {
    throw new Error("a dashboard has rows or widgets, not both")
  }
  const rows = source.rows
  if (!Array.isArray(rows)) throw new Error("rows must be a list")
  const widgets = compileList(rows)
  const out: Record<string, unknown> = {}
  for (const key of Object.keys(source)) {
    if (key === "rows") out.widgets = widgets
    else out[key] = source[key]
  }
  return out
}

// compileList lays out every row from the top down and returns the widgets of all rows.
function compileList(rows: unknown[]): Record<string, unknown>[] {
  const out: Record<string, unknown>[] = []
  let y = 0
  rows.forEach((row, index) => {
    const { widgets, tallest } = compileRow(index + 1, row)
    let x = 0
    for (const placed of widgets) {
      out.push(withLayout(placed.widget, { x, y, w: placed.width, h: placed.height }))
      x += placed.width
    }
    y += tallest
  })
  return out
}

// compileRow checks one row and places its widgets. The row is as tall as its tallest widget.
function compileRow(number: number, row: unknown): { widgets: Placed[]; tallest: number } {
  if (!isObject(row)) throw new Error(`row ${number} is not an object`)
  let height = defaultHeight
  let list: unknown = undefined
  for (const [name, value] of Object.entries(row)) {
    if (name === "widgets") {
      list = value
    } else if (name === "h") {
      if (!integerIn(value, minHeight, maxHeight)) {
        throw new Error(`row ${number} h must be an integer from ${minHeight} to ${maxHeight}`)
      }
      height = value
    } else {
      throw new Error(`row ${number} has an unknown key ${JSON.stringify(name)}`)
    }
  }
  if (list !== undefined && !Array.isArray(list)) {
    throw new Error(`row ${number} widgets must be a list`)
  }
  if (!Array.isArray(list) || list.length === 0) {
    throw new Error(`row ${number} has no widgets`)
  }
  return place(number, list, height)
}

// place checks a row's widgets and gives each its width in columns and its height.
function place(number: number, list: unknown[], rowHeight: number): { widgets: Placed[]; tallest: number } {
  const widgets = list.map((widget, index) => placeWidget(number, index + 1, widget, rowHeight))
  let spanned = 0
  let tallest = 0
  const unspanned: string[] = []
  for (const placed of widgets) {
    if (placed.width !== 0) spanned += placed.width
    else unspanned.push(placed.id)
    if (placed.height > tallest) tallest = placed.height
  }
  if (spanned > columns) {
    throw new Error(`row ${number}: spans add up to ${spanned} columns, more than ${columns}`)
  }
  const left = columns - spanned
  if (unspanned.length > left) {
    throw new Error(
      `row ${number}: ${unspanned.length} widgets without span but only ${left} columns left (no column for widget ${JSON.stringify(unspanned[left])})`,
    )
  }
  shareColumns(widgets, left, unspanned.length)
  return { widgets, tallest }
}

// placeWidget reads one widget's span and h, and refuses a layout.
function placeWidget(number: number, index: number, widget: unknown, rowHeight: number): Placed {
  if (!isObject(widget)) throw new Error(`row ${number} widget ${index} is not an object`)
  const id = typeof widget.id === "string" ? widget.id : ""
  const placed: Placed = { widget, id, width: 0, height: rowHeight }
  for (const [name, value] of Object.entries(widget)) {
    if (name === "layout") {
      throw new Error(`row ${number} widget ${JSON.stringify(id)} carries layout`)
    }
    if (name === "span") {
      if (!integerIn(value, 1, columns)) {
        throw new Error(`row ${number} widget ${JSON.stringify(id)} span must be an integer from 1 to ${columns}`)
      }
      placed.width = value
    }
    if (name === "h") {
      if (!integerIn(value, minHeight, maxHeight)) {
        throw new Error(`row ${number} widget ${JSON.stringify(id)} h must be an integer from ${minHeight} to ${maxHeight}`)
      }
      placed.height = value
    }
  }
  return placed
}

// shareColumns gives the widgets without a span the columns the spans leave, in whole columns;
// the leftmost take one more when they do not divide evenly.
function shareColumns(widgets: Placed[], left: number, unspanned: number): void {
  if (unspanned === 0) return
  const base = Math.floor(left / unspanned)
  const extra = left % unspanned
  let seen = 0
  for (const placed of widgets) {
    if (placed.width !== 0) continue
    placed.width = base
    if (seen < extra) placed.width++
    seen++
  }
}

// withLayout copies a widget with its keys in source order, without span and h, and layout last.
function withLayout(widget: Record<string, unknown>, layout: { x: number; y: number; w: number; h: number }) {
  const out: Record<string, unknown> = {}
  for (const [key, value] of Object.entries(widget)) {
    if (key !== "span" && key !== "h") out[key] = value
  }
  out.layout = layout
  return out
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value)
}

function integerIn(value: unknown, low: number, high: number): value is number {
  return typeof value === "number" && Number.isInteger(value) && value >= low && value <= high
}
