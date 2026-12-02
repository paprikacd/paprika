import type {
  Dashboard as DashboardDocument,
  Layout,
  PluginConfigs,
  SavedQuery,
  Widget,
} from "./types.generated.ts"
import { compileRows } from "./rows.ts"

export type { Dashboard as DashboardDocument, Layout, PluginConfigs, SavedQuery, Widget } from "./types.generated.ts"
export { compileRows } from "./rows.ts"

// A widget as the builders return it. Its layout is optional because a widget in a row takes none; the server
// requires one in the saved document, which Dashboard.toJSON writes from the rows.
export type WidgetDraft = Omit<Widget, "layout"> & { layout?: Layout }

// A widget inside a row: it may give a span and an h, and must not give a layout.
export type RowWidget = Omit<WidgetDraft, "layout"> & { span?: number; h?: number }

export interface Row {
  h?: number
  widgets: RowWidget[]
}

// The props of a built-in widget. The id, title and type come from the builder's arguments.
export type WidgetProps = Omit<Widget, "id" | "title" | "type" | "layout" | "pluginId"> & {
  layout?: Layout
  span?: number
  h?: number
}

// The props of a plugin widget. The config is the plugin's own type when the plugin is in the schema bundle,
// and any record otherwise.
export type PluginProps<K extends string> = Omit<WidgetProps, "config"> & {
  config?: K extends keyof PluginConfigs ? PluginConfigs[K] : Record<string, unknown>
}

export type SavedQueryProps = Omit<SavedQuery, "schemaVersion" | "id">

// A dashboard's props: everything in the document except schemaVersion and id, with either widgets or rows.
export type DashboardProps = Omit<DashboardDocument, "schemaVersion" | "id" | "widgets"> &
  ({ widgets: WidgetDraft[] } | { rows: Row[] })

export interface Bundle {
  kind: "PaprikaDashboardLibrary"
  schemaVersion: 1
  dashboards: DashboardDocument[]
  savedQueries: SavedQuery[]
}

// Dashboard holds a dashboard's id and props. toJSON gives the saved document, and JSON.stringify uses it.
export class Dashboard {
  #id: string
  #props: Record<string, unknown>

  constructor(id: string, props: DashboardProps) {
    const record = { ...(props as unknown as Record<string, unknown>) }
    for (const reserved of ["schemaVersion", "id"]) {
      if (Object.hasOwn(record, reserved)) {
        throw new TypeError(`dashboard props must not carry ${reserved}; the class writes it`)
      }
    }
    // Compile once now, so rows that are wrong fail where the dashboard is written.
    compileRows({ schemaVersion: 1, id, ...record })
    this.#id = id
    this.#props = record
  }

  toJSON(): DashboardDocument {
    const document = compileRows({ schemaVersion: 1, id: this.#id, ...this.#props })
    return structuredClone(document) as DashboardDocument
  }
}

function widgetOf(type: Widget["type"], id: string, title: string, props: object): WidgetDraft {
  return { id, title, type, ...props } as WidgetDraft
}

export function row(props: { h?: number }, ...widgets: RowWidget[]): Row {
  return { ...props, widgets }
}

export function stat(id: string, title: string, props: WidgetProps): WidgetDraft {
  return widgetOf("stat", id, title, props)
}

export function timeseries(id: string, title: string, props: WidgetProps): WidgetDraft {
  return widgetOf("timeseries", id, title, props)
}

export function table(id: string, title: string, props: WidgetProps): WidgetDraft {
  return widgetOf("table", id, title, props)
}

export function bar(id: string, title: string, props: WidgetProps): WidgetDraft {
  return widgetOf("bar", id, title, props)
}

export function heatmap(id: string, title: string, props: WidgetProps): WidgetDraft {
  return widgetOf("heatmap", id, title, props)
}

export function traces(id: string, title: string, props: WidgetProps): WidgetDraft {
  return widgetOf("traces", id, title, props)
}

export function plugin<K extends string>(pluginId: K, id: string, title: string, props: PluginProps<K>): WidgetDraft {
  return { id, title, type: "plugin", pluginId, ...props } as WidgetDraft
}

export function savedQuery(id: string, props: SavedQueryProps): SavedQuery {
  return { schemaVersion: 1, id, ...props } as SavedQuery
}

// bundle groups dashboards and saved queries into one document. A dashboard is a Dashboard or a plain
// dashboard document; a saved query is recognised by its kind.
export function bundle(...items: (Dashboard | DashboardDocument | SavedQuery)[]): Bundle {
  const dashboards: DashboardDocument[] = []
  const savedQueries: SavedQuery[] = []
  for (const item of items) {
    if (item instanceof Dashboard) {
      dashboards.push(item.toJSON())
    } else if ("kind" in item) {
      savedQueries.push(structuredClone(item))
    } else {
      dashboards.push(structuredClone(item))
    }
  }
  return { kind: "PaprikaDashboardLibrary", schemaVersion: 1, dashboards, savedQueries }
}
