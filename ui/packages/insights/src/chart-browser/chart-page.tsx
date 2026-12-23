"use client"

import { useMemo, useState } from "react"
import { Section } from "../page/page"
import type { RepositoryWorkspace } from "../shell/lazy-panels"
import type { WidgetDefinition } from "../widget-registry"
import type { ChartSourcesState } from "./chart-sources"
import { KIND_LABELS, type ChartType } from "./chart-type"
import { ExampleChart, useStyledExample } from "./example"
import { CHART_PANEL_ID } from "./family-line"
import { PageLink } from "./page-link"
import { findSpecimen } from "./specimen"
import { StyleStudio } from "./style-studio"
import { GENERATED_FORMS, WidgetSource, type SourceFormId } from "./widget-source"
import css from "./chart-page.module.css"

/**
 * One chart type: an example of it drawn large with its look beside it, when to use it, its other examples, its
 * settings and the widget's source. The look can be changed freely: nothing here is saved.
 */
export function ChartPage({ type, workspace, end, exampleHref, sourceForm, onSourceForm, sources }: {
  type: ChartType
  workspace: RepositoryWorkspace | undefined
  end: number
  exampleHref: (dashboardId: string) => string
  sourceForm: SourceFormId
  onSourceForm: (form: SourceFormId) => void
  sources: ChartSourcesState
}) {
  const { definition, note } = type
  const examples = useMemo(() => note.specimens.map(specimen => workspace && findSpecimen(workspace.repositoryExamples, specimen)), [workspace, note])
  const [at, setAt] = useState(0)
  const example = useStyledExample(examples[at])
  const { found } = example
  // A changed look has no generated program, so the source goes back to the widget itself.
  const restyled = <Args extends unknown[]>(change: (...args: Args) => void) => (...args: Args) => {
    change(...args)
    if (GENERATED_FORMS.includes(sourceForm)) onSourceForm("json")
  }
  return (
    <div id={CHART_PANEL_ID} role="tabpanel" aria-label={definition.label} className={css.page} data-chart-detail={definition.id}>
      <div className={css.top}>
        <div className={css.chart}>
          <p className={css.from}>
            {found ? <>From <PageLink href={exampleHref(found.dashboard.id)}>{found.dashboard.title}</PageLink>. </> : null}
            {KIND_LABELS[definition.dataKind]}, {definition.type === "plugin" ? "plugin" : "built in"}. Sample data.
          </p>
          <ExampleChart found={found} workspace={workspace} end={end} />
        </div>
        {found && (
          <StyleStudio
            widget={found.widget}
            baseWidget={examples[at]?.widget}
            workspace={workspace}
            end={end}
            isCustomized={example.customized}
            activeLook={example.look}
            onRandomise={restyled(example.onRandomise)}
            onRandomiseTooltip={restyled(example.onRandomiseTooltip)}
            onReset={example.onReset}
            onLook={restyled(example.onLook)}
            onPatch={restyled(example.onPatch)}
          />
        )}
      </div>
      <div className={css.columns}>
        <div className={css.advice}>
          <Section title="Good for"><p>{note.goodFor}</p></Section>
          <Section title="What it needs"><p>{note.needs}</p></Section>
        </div>
        <Section title="Examples">
          <ul className={css.examples} aria-label={`${definition.label} examples`}>
            {examples.map((item, index) => (
              <li key={`${note.specimens[index].dashboard}/${note.specimens[index].widget}`}>
                <button type="button" aria-pressed={index === at} onClick={() => setAt(index)}>
                  {/* Until the library has loaded, and for an example that is gone, it is numbered. */}
                  <strong>{item?.widget.title ?? `Example ${index + 1}`}</strong>
                  {item && <small>{item.dashboard.title}</small>}
                </button>
              </li>
            ))}
          </ul>
        </Section>
      </div>
      <Settings definition={definition} />
      {found && <WidgetSource dashboardId={found.dashboard.id} widget={found.widget} styled={example.customized} form={sourceForm} onForm={onSourceForm} sources={sources} />}
    </div>
  )
}

function Settings({ definition }: { definition: WidgetDefinition }) {
  const fields = definition.configFields ?? []
  if (!fields.length) return null
  return (
    <Section title="Settings" meta={`${fields.length} of its own, set in the chart editor`}>
      <div className={css.tableScroll} tabIndex={0} role="region" aria-label={`${definition.label} settings, scrollable`}>
        <table className={css.settings} aria-label={`${definition.label} settings`}>
          <thead><tr><th scope="col">Setting</th><th scope="col">Kind</th><th scope="col">Notes</th></tr></thead>
          <tbody>
            {fields.map(field => (
              <tr key={field.key}>
                <th scope="row">{field.label}<code>{field.key}</code></th>
                <td>{field.kind === "select" ? (field.options ?? []).map(option => option.label).join(", ") : field.kind === "boolean" ? "On or off"
                  : field.kind === "number" ? `Number${field.min !== undefined && field.max !== undefined ? `, ${field.min} to ${field.max}` : ""}` : "Text"}</td>
                <td>{field.help ?? ""}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Section>
  )
}
