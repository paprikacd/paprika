"use client"

import { useRef, useState, type CSSProperties } from "react"
import { Search } from "lucide-react"
import { GammaSelect } from "../gamma/select"
import { useLineEntry } from "../page/page"
import { CHART_GROUPS, type ChartGroupId } from "./chart-types"
import { KIND_LABELS, type ChartType, type DataKind } from "./chart-type"
import { RouteLink, type ChartRouter } from "./route"
import { ChartSketch } from "./sketch"
import css from "./overview.module.css"

/** Families on one stretch of the line, before it turns. */
const PER_STRETCH = 2

/** Every chart type, on one line that runs through the families. A search and two filters narrow it. */
export function ChartOverview({ types, router }: { types: readonly ChartType[]; router: ChartRouter }) {
  const [search, setSearch] = useState("")
  const [group, setGroup] = useState<ChartGroupId | "all">("all")
  const [kind, setKind] = useState<DataKind | "all">("all")
  const term = search.trim().toLowerCase()
  const visible = types.filter(type =>
    (group === "all" || type.note.group === group) &&
    (kind === "all" || type.definition.dataKind === kind) &&
    (!term || `${type.definition.label} ${type.definition.description} ${type.note.goodFor}`.toLowerCase().includes(term)))
  const filtered = group !== "all" || kind !== "all" || term !== ""
  const families = CHART_GROUPS.map(item => ({ ...item, types: visible.filter(type => type.note.group === item.id) })).filter(item => item.types.length > 0)
  const stretches = Array.from({ length: Math.ceil(families.length / PER_STRETCH) }, (_, at) => families.slice(at * PER_STRETCH, (at + 1) * PER_STRETCH))
  const entry = useRef<HTMLSpanElement>(null)
  useLineEntry(entry)
  return (
    <>
      <div className={css.filters}>
        <label className={css.search}>
          <Search size={15} aria-hidden="true" />
          <input type="search" aria-label="Search chart types" placeholder="Find a chart" value={search} onChange={event => setSearch(event.target.value)} />
        </label>
        <GammaSelect aria-label="Chart group" value={group} onValueChange={value => setGroup(value as ChartGroupId | "all")}
          options={[{ value: "all", label: "All groups" }, ...CHART_GROUPS.map(item => ({ value: item.id, label: item.label }))]} />
        <GammaSelect aria-label="Data kind" value={kind} onValueChange={value => setKind(value as DataKind | "all")}
          options={[{ value: "all", label: "All data" }, ...(Object.keys(KIND_LABELS) as DataKind[]).map(value => ({ value, label: KIND_LABELS[value] }))]} />
        <p className={css.count} role="status">
          {filtered ? `${visible.length} of ${types.length} chart types` : `${types.length} chart types`}
        </p>
        {filtered && <button type="button" className={css.clear} onClick={() => { setSearch(""); setGroup("all"); setKind("all") }}>Clear filters</button>}
      </div>
      <nav className={css.line} aria-label="Chart types">
        {/* The line itself. The stretches below draw the rest of it. */}
        <span ref={entry} className={css.entry} data-line-entry aria-hidden="true" />
        {stretches.map((stretch, at) => (
          <div key={stretch[0].id} className={css.stretch} data-turn={at === stretches.length - 1 ? undefined : at % 2 ? "left" : "right"}>
            {stretch.map(family => (
              <section key={family.id} className={css.family} aria-labelledby={`chart-family-${family.id}`} style={{ "--charts": family.types.length } as CSSProperties}>
                <div className={css.familyHead}>
                  <h2 id={`chart-family-${family.id}`}>{family.question}</h2>
                  <span>{family.label}</span>
                </div>
                <ul>
                  {family.types.map(({ definition }) => (
                    <li key={definition.id}>
                      <RouteLink router={router} to={{ chart: definition.id }} className={css.chart} data-chart-type={definition.id}>
                        <ChartSketch id={definition.id} />
                        <strong>{definition.label}</strong>{" "}
                        <small>{KIND_LABELS[definition.dataKind]}</small>
                      </RouteLink>
                    </li>
                  ))}
                </ul>
              </section>
            ))}
          </div>
        ))}
      </nav>
      {visible.length === 0 && <p className={css.empty}>No chart matches. Try another word, group or data kind.</p>}
    </>
  )
}
