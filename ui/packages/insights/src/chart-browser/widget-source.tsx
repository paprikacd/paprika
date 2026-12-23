"use client"

import { useMemo, useState, type KeyboardEvent } from "react"
import { stringify } from "yaml"
import { Section } from "../page/page"
import type { Widget } from "../schema"
import { chartSourceKey, type ChartSourcesState } from "./chart-sources"
import css from "./chart-page.module.css"

/** The forms a widget's source can be shown in. One choice serves the whole browser. */
export type SourceFormId = "json" | "yaml" | "typescript" | "terraform"
/** `label` is what the switch shows; `name` is the form's full name, read out and used in the source's heading. */
const SOURCE_FORMS: readonly { readonly id: SourceFormId; readonly label: string; readonly name: string }[] = [
  { id: "json", label: "JSON", name: "JSON" },
  { id: "yaml", label: "YAML", name: "YAML" },
  { id: "typescript", label: "TS", name: "TypeScript" },
  { id: "terraform", label: "TF", name: "Terraform" },
]
/** The forms whose text comes from the generated chart sources file rather than from the widget itself. */
export const GENERATED_FORMS: readonly SourceFormId[] = ["typescript", "terraform"]

/** One line saying why a generated form has no text for an example. A Terraform block needs a layout of four whole numbers. */
function unavailableReason(form: SourceFormId, sources: ChartSourcesState, name: string): string {
  if (sources.status === "ready" && form === "terraform") return "Terraform is not available: the widget's layout is not four whole numbers, so it has no widget block."
  return `${name} is not available for this example.`
}

/** One example widget as text to read or copy: its JSON or YAML, or the program that writes it. */
export function WidgetSource({ dashboardId, widget, styled, form, onForm, sources }: {
  dashboardId: string
  widget: Widget
  /** The visitor changed its look, so the generated programs no longer describe it. */
  styled: boolean
  form: SourceFormId
  onForm: (form: SourceFormId) => void
  sources: ChartSourcesState
}) {
  const [copied, setCopied] = useState<"" | "done" | "failed">("")
  const generated = GENERATED_FORMS.includes(form) && !styled
  const waiting = generated && sources.status === "loading"
  const entry = generated && sources.status === "ready" ? sources.sources[chartSourceKey(dashboardId, widget.id)] : undefined
  const program = form === "typescript" ? entry?.typescript : form === "terraform" ? entry?.terraform : undefined
  // A form with no text for this widget shows its JSON, and says so.
  const unavailable = generated && !waiting && program === undefined
  const shown: SourceFormId = unavailable || (styled && GENERATED_FORMS.includes(form)) ? "json" : form
  const source = useMemo(() => {
    if (waiting) return "Loading…"
    if (GENERATED_FORMS.includes(shown)) return program ?? ""
    return shown === "yaml" ? stringify(widget, { lineWidth: 0 }) : JSON.stringify(widget, null, 2)
  }, [widget, shown, waiting, program])
  const nameOf = (id: SourceFormId) => SOURCE_FORMS.find(item => item.id === id)?.name ?? "JSON"
  const copy = () => {
    // The clipboard can be refused (a frame, an old browser). The source is on the page to select by hand.
    const settle = (state: "done" | "failed") => { setCopied(state); window.setTimeout(() => setCopied(""), 2400) }
    if (!navigator.clipboard) { settle("failed"); return }
    navigator.clipboard.writeText(source).then(() => settle("done"), () => settle("failed"))
  }
  return (
    <Section title="Widget source" className={css.source} data-widget-source="" meta={styled ? `${nameOf(shown)} · styled` : `Widget ${nameOf(shown)}`}
      actions={<>
        <SourceFormSwitch value={form} onChange={onForm} />
        <button type="button" className={css.quiet} onClick={copy} disabled={waiting}>{copied === "done" ? "Copied" : copied === "failed" ? "Select it below" : "Copy"}</button>
      </>}>
      {unavailable && <p className={css.unavailable} role="note">{unavailableReason(form, sources, nameOf(form))}</p>}
      <pre tabIndex={0} aria-label={`${widget.title}: widget ${nameOf(shown)}`}>{source}</pre>
    </Section>
  )
}

/** A radio group of the source forms: Left and Right move between them, and the chosen one is the tab stop. */
function SourceFormSwitch({ value, onChange }: { value: SourceFormId; onChange: (form: SourceFormId) => void }) {
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return
    event.preventDefault()
    const at = SOURCE_FORMS.findIndex(item => item.id === value)
    const next = SOURCE_FORMS[(at + (event.key === "ArrowRight" ? 1 : -1) + SOURCE_FORMS.length) % SOURCE_FORMS.length]
    onChange(next.id)
    const buttons = event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="radio"]')
    buttons[SOURCE_FORMS.indexOf(next)]?.focus()
  }
  return (
    <div role="radiogroup" aria-label="Source form" className={css.formSwitch} onKeyDown={onKeyDown}>
      {SOURCE_FORMS.map(item => {
        const chosen = item.id === value
        return (
          <button key={item.id} type="button" role="radio" aria-label={item.name} aria-checked={chosen} tabIndex={chosen ? 0 : -1} onClick={() => onChange(item.id)}>
            {item.label}
          </button>
        )
      })}
    </div>
  )
}
