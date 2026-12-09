import { useEffect, useState } from "react"

/**
 * The TypeScript program each example widget is written as. The file is generated from the example library by the
 * Go test that keeps it fresh (cmd/paprika-insights/chart_sources_test.go), and it is loaded the first time a visitor
 * chooses the TypeScript form, so the first view does not carry it.
 */
export interface ChartSource {
  readonly typescript: string
  /** The widget block the Terraform form shows. Absent for a widget the Terraform printer cannot write as a block. */
  readonly terraform?: string
}
export type ChartSources = Readonly<Record<string, ChartSource>>

export type ChartSourcesState =
  | { readonly status: "loading" }
  | { readonly status: "ready"; readonly sources: ChartSources }
  | { readonly status: "failed" }

let loaded: Promise<ChartSources> | undefined

/** Loads the generated file once. A failed load is kept, so the browser does not retry it on every choice. */
export function loadChartSources(): Promise<ChartSources> {
  loaded ??= import("./chart-sources.generated.json").then(module => module.default as ChartSources)
  return loaded
}

/** The sources, once they are wanted: nothing loads until the visitor asks for the TypeScript form. */
export function useChartSources(wanted: boolean): ChartSourcesState {
  const [state, setState] = useState<ChartSourcesState>({ status: "loading" })
  useEffect(() => {
    if (!wanted) return
    let current = true
    loadChartSources().then(
      sources => { if (current) setState({ status: "ready", sources }) },
      () => { if (current) setState({ status: "failed" }) },
    )
    return () => { current = false }
  }, [wanted])
  return state
}

/** The key of a widget in the generated file: its dashboard's id and its own. */
export function chartSourceKey(dashboardId: string, widgetId: string): string {
  return `${dashboardId}/${widgetId}`
}
