/**
 * Document capabilities of the bundled plugins: which document features a plugin's renderer supports. Built-in widget
 * types are decided where they are used; this table covers plugins only.
 *
 * This file imports nothing, so the Zod schema, the canvas and the editors can read it without an import cycle.
 * widget-plugin-list.contract.test.ts writes it into docs/design/insights/widget-plugins.json, and the Go lint reads that file.
 * Change an entry here, then regenerate the list with UPDATE_WIDGET_PLUGINS=1.
 */
export interface PluginDocumentCapabilities {
  /** Event markers can be drawn on the plot. */
  annotations?: true;
  /** The tooltip view controls apply to the plugin. */
  tooltipView?: true;
  /** A deliberate activation can set selectionBindings. */
  selection?: true;
}

export const PLUGIN_DOCUMENT_CAPABILITIES = Object.freeze({
  "stacked-timeseries": { annotations: true, tooltipView: true },
  "distribution-heatmap": { annotations: true, tooltipView: true },
  "small-multiples": { annotations: true, tooltipView: true },
  "directional-traffic": { annotations: true, tooltipView: true },
  "geo-heatmap": { tooltipView: true, selection: true },
  "connection-map": { tooltipView: true, selection: true },
  "pie": { tooltipView: true, selection: true },
  "record-list": { selection: true },
  "record-matrix": { tooltipView: true, selection: true },
  "record-table": { tooltipView: true, selection: true },
  "record-treemap": { tooltipView: true, selection: true },
  "records-bar": { tooltipView: true, selection: true },
  "records-line": { tooltipView: true, selection: true },
  "status-history": { annotations: true, tooltipView: true, selection: true },
  // The Kubernetes marks activate through the shared observation owner, so their selection bindings apply.
  "kubernetes-placement": { tooltipView: true, selection: true },
  "kubernetes-resource-bars": { tooltipView: true, selection: true },
  "kubernetes-resource-trend": { tooltipView: true, selection: true },
  "kubernetes-throttle-matrix": { tooltipView: true, selection: true },
  "incident-calendar": { tooltipView: true },
  "pipeline-topology": { tooltipView: true },
  "slo-summary": {},
  "status-grid": { tooltipView: true },
  "threshold-gauge": { tooltipView: true },
  "uptime-calendar": { tooltipView: true },
  "uptime-timeline": { tooltipView: true },
  "histogram": { tooltipView: true, selection: true },
  "box-plot": { tooltipView: true, selection: true },
  "scatter-quadrant": { tooltipView: true, selection: true },
  "lock-tree": { tooltipView: true, selection: true },
  "streamgraph": { tooltipView: true, selection: true },
} satisfies Record<string, PluginDocumentCapabilities>);

/** True when the plugin id is listed in the table with the capability set. Unknown ids support nothing. */
export function pluginSupports(id: string | undefined, capability: keyof PluginDocumentCapabilities): boolean {
  if (id === undefined || !Object.prototype.hasOwnProperty.call(PLUGIN_DOCUMENT_CAPABILITIES, id)) return false;
  const entry: PluginDocumentCapabilities = PLUGIN_DOCUMENT_CAPABILITIES[id as keyof typeof PLUGIN_DOCUMENT_CAPABILITIES];
  return entry[capability] === true;
}
