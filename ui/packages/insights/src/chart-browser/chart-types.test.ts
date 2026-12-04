import { describe, expect, it } from "vitest"
import { registerDefaultWidgetPlugins } from "../plugins/threshold-gauge"
import { repositoryExamples } from "../repository-examples"
import { getWidgetPlugins, widgetDefinitions } from "../widget-registry"
import { CHART_GROUPS, CHART_TYPE_NOTES } from "./chart-types"

registerDefaultWidgetPlugins()

const listed = [...widgetDefinitions, ...getWidgetPlugins()]
const dashboards = new Map(repositoryExamples.flatMap(example => example.sample.dashboards).map(dashboard => [dashboard.id, dashboard]))

describe("chart type notes", () => {
  it("describe every chart type the widget library lists, and nothing else", () => {
    expect(Object.keys(CHART_TYPE_NOTES).sort()).toEqual(listed.map(definition => definition.id).sort())
    const groups = new Set<string>(CHART_GROUPS.map(group => group.id))
    for (const [id, note] of Object.entries(CHART_TYPE_NOTES)) {
      expect(groups.has(note.group), id).toBe(true)
      expect(note.goodFor.length, id).toBeGreaterThan(30)
      expect(note.needs.length, id).toBeGreaterThan(20)
      expect(note.specimens.length, id).toBeGreaterThan(0)
    }
    // Every group has something in it.
    for (const group of groups) expect(Object.values(CHART_TYPE_NOTES).some(note => note.group === group), group).toBe(true)
  })

  it("draw each specimen from a widget of that type in the example library", () => {
    for (const [id, note] of Object.entries(CHART_TYPE_NOTES)) {
      for (const specimen of note.specimens) {
        const widget = dashboards.get(specimen.dashboard)?.widgets.find(item => item.id === specimen.widget)
        expect(widget, `${id}: ${specimen.dashboard} / ${specimen.widget}`).toBeDefined()
        expect(widget!.type === "plugin" ? widget!.pluginId : widget!.type, `${id}: ${specimen.widget}`).toBe(id)
      }
    }
  })
})
