import { renderToStaticMarkup } from "react-dom/server"
import { describe, expect, it } from "vitest"
import { CHART_TYPE_NOTES } from "./chart-types"
import { CHART_SKETCHES, ChartSketch } from "./sketch"

describe("chart sketches", () => {
  it("draw every chart type the browser lists, and nothing else", () => {
    expect(Object.keys(CHART_SKETCHES).sort()).toEqual(Object.keys(CHART_TYPE_NOTES).sort())
  })
  it("are all different, carry no text and use tokens only", () => {
    const drawings = Object.keys(CHART_SKETCHES).map(id => renderToStaticMarkup(<>{CHART_SKETCHES[id]}</>))
    expect(new Set(drawings).size).toBe(drawings.length)
    for (const drawing of drawings) {
      expect(drawing).not.toMatch(/<text|#[0-9a-f]{3,8}\b|NaN/)
      expect(drawing.length).toBeGreaterThan(80)
    }
  })
  it("leave an empty frame for a type they do not know", () => {
    expect(renderToStaticMarkup(<ChartSketch id="later" />)).toContain("stroke-dasharray")
  })
})
