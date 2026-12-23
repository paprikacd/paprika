"use client"

import { useState } from "react"
import { Section } from "../page/page"
import type { RepositoryWorkspace } from "../shell/lazy-panels"
import { KIND_LABELS, type ChartType } from "./chart-type"
import { CHART_TYPE_NOTES } from "./chart-types"
import { ExampleChart } from "./example"
import { RouteLink, type ChartRouter } from "./route"
import { ChartSketch } from "./sketch"
import { findSpecimen } from "./specimen"
import css from "./chart-guide.module.css"

/** The parts of a chart. `set` names where an author sets it; `example` is the time series example that shows it. */
const PARTS: readonly { readonly name: string; readonly rule: string; readonly set: string; readonly example: 0 | 1 }[] = [
  { name: "Title and unit", example: 0, set: "title, unit", rule: "The title names the signal, and the unit is said once. A chart with one series needs no legend, because the title already says it." },
  { name: "Scale and grid", example: 0, set: "options.min, options.max, options.gridStyle", rule: "One scale for each chart, with thin level lines behind the data. There are never two scales on one picture." },
  { name: "Series and their names", example: 0, set: "options.seriesColors, options.palette, options.showLegend", rule: "The leading line is ink and heavier. The others are thinner. A colour belongs to a series, not to its rank, and text never takes it." },
  { name: "Threshold", example: 1, set: "options.thresholds", rule: "The value where the state changes: a dashed line with its label on it. Thresholds go up from the lowest value that means something, and each one names a state." },
  { name: "Reference line", example: 0, set: "options.referenceLines", rule: "A goal to compare with: a dotted line with a label. It never shades the chart." },
  { name: "Event", example: 0, set: "annotationSource", rule: "A thin upright line with a small square label. One that lasts shades the time it took. Its colour is ink, unless it is a warning or critical." },
  { name: "Missing data", example: 0, set: "nothing: it follows the samples", rule: "Hatching means there is no data here, and it is used for nothing else. A gap is never drawn as zero or joined up." },
  { name: "Status", example: 1, set: "a threshold's status", rule: "Green, amber and deep red, each with a shape of its own: a disc, a triangle and a diamond. A state never rests on colour alone." },
  { name: "Reading", example: 0, set: "options.showTooltip, options.tooltipView", rule: "Point anywhere, or use the arrow keys, to read every series at that moment." },
]

/** How charts are drawn: one real chart with the rule of each of its parts, then every type and plugin the registry has. */
export function ChartGuide({ types, workspace, end, router }: {
  types: readonly ChartType[]; workspace: RepositoryWorkspace | undefined; end: number; router: ChartRouter
}) {
  const [name, setName] = useState(PARTS[2].name)
  const part = PARTS.find(item => item.name === name) ?? PARTS[0]
  const specimen = CHART_TYPE_NOTES.timeseries.specimens[part.example]
  const found = workspace && findSpecimen(workspace.repositoryExamples, specimen)
  const builtIn = types.filter(type => type.definition.type !== "plugin")
  const plugins = types.filter(type => type.definition.type === "plugin").sort((a, b) => a.definition.label.localeCompare(b.definition.label))
  return (
    <div className={css.page}>
      <div className={css.top}>
        <div className={css.chart}>
          <ExampleChart found={found} workspace={workspace} end={end} />
        </div>
        <div className={css.parts}>
          <ul aria-label="Parts of a chart">
            {PARTS.map(item => (
              <li key={item.name}><button type="button" aria-pressed={item.name === part.name} onClick={() => setName(item.name)}>{item.name}</button></li>
            ))}
          </ul>
          <div className={css.rule} role="status">
            <h2>{part.name}</h2>
            <p>{part.rule}</p>
            <p>Set by <code>{part.set}</code></p>
          </div>
        </div>
      </div>
      <Section title="Widget types" meta={`${builtIn.length} built in, and plugin, which takes an id and its settings`}>
        <ul className={css.types}>
          {builtIn.map(({ definition }) => (
            <li key={definition.id}>
              <RouteLink router={router} to={{ chart: definition.id }} className={css.type}>
                <ChartSketch id={definition.id} />
                <code>{definition.type}</code>{" "}
                <span>{definition.label}</span>
              </RouteLink>
            </li>
          ))}
        </ul>
      </Section>
      <Section title="Plugins" meta={`${plugins.length}, by name and id`}>
        <ul className={css.plugins}>
          {plugins.map(({ definition }) => (
            <li key={definition.id}>
              <RouteLink router={router} to={{ chart: definition.id }} className={css.plugin}>
                <span>{definition.label}</span>{" "}
                <code title={KIND_LABELS[definition.dataKind]}>{definition.id}</code>
              </RouteLink>
            </li>
          ))}
        </ul>
      </Section>
    </div>
  )
}
