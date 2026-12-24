// The chart wall: one tile for each chart type of the console, in the order they hang. The console's chart browser decides
// which types there are and which example widget stands for each one (ui/packages/insights/src/chart-browser/chart-types.ts);
// hack/verify-landing-charts.mjs fails when this list and that one differ.
export const GROUPS = [
  { id: 'time', name: 'Over time' },
  { id: 'value', name: 'Single values' },
  { id: 'compare', name: 'Comparison' },
  { id: 'distribution', name: 'Distribution' },
  { id: 'status', name: 'Status' },
  { id: 'records', name: 'Tables' },
  { id: 'place', name: 'Maps and flows' },
  { id: 'kubernetes', name: 'Kubernetes' },
];

// The first tiles are the first screen of the wall; the rest wait behind "Show all".
export const FIRST = 15;

// type, name and group as people read them, which of the type's examples to draw, the width in lanes (of three) and the height in
// pixels. Charts fill their tile, and the wall may stretch a tile a little to close a gap below it.
export const WALL = [
  ['timeseries', 'Time series', 'time', 0, 2, 380],
  ['stat', 'Single value', 'value', 0, 1, 200],
  ['threshold-gauge', 'Gauge', 'value', 0, 1, 238],
  ['connection-map', 'Connection map', 'place', 1, 2, 390],
  ['geo-heatmap', 'Hexagon map', 'place', 0, 1, 430],
  ['pie', 'Pie and donut', 'compare', 0, 1, 290],
  ['uptime-calendar', 'Uptime calendar', 'status', 0, 1, 290],
  ['kubernetes-placement', 'Placement', 'kubernetes', 0, 2, 380],
  ['streamgraph', 'Streamgraph', 'time', 0, 2, 360],
  ['stacked-timeseries', 'Stacked areas', 'time', 0, 1, 350],
  ['bar', 'Bars', 'compare', 0, 1, 350],
  ['status-grid', 'Monitor grid', 'status', 0, 2, 200],
  ['distribution-heatmap', 'Density heatmap', 'distribution', 0, 1, 380],
  ['record-treemap', 'Treemap', 'compare', 0, 1, 410],
  ['pipeline-topology', 'Topology', 'place', 2, 2, 400],
  ['uptime-timeline', 'Uptime timeline', 'status', 0, 2, 500],
  ['record-matrix', 'Matrix', 'compare', 0, 1, 370],
  ['kubernetes-throttle-matrix', 'CPU held back', 'kubernetes', 0, 1, 320],
  ['kubernetes-resource-bars', 'Use against requests', 'kubernetes', 2, 1, 240],
  ['incident-calendar', 'Incident calendar', 'status', 1, 1, 450],
  ['records-line', 'Line from records', 'time', 0, 1, 270],
  ['scatter-quadrant', 'Scatter and bubble', 'compare', 0, 2, 380],
  ['slo-summary', 'Goal and budget', 'value', 0, 1, 340],
  ['kubernetes-resource-trend', 'Namespace trend', 'kubernetes', 0, 1, 320],
  ['lock-tree', 'Lock tree', 'place', 0, 2, 370],
  ['status-history', 'Status history', 'status', 0, 2, 330],
  ['directional-traffic', 'In and out', 'time', 0, 1, 310],
  ['box-plot', 'Box and whisker', 'distribution', 0, 1, 340],
  ['traces', 'Trace', 'records', 0, 3, 400],
  ['record-table', 'Records table', 'records', 0, 3, 390],
  ['small-multiples', 'Small multiples', 'time', 0, 3, 270],
  ['table', 'Metrics table', 'records', 1, 1, 260],
  ['heatmap', 'Status grid', 'status', 2, 1, 270],
  ['record-list', 'Record cards', 'records', 1, 2, 320],
  ['records-bar', 'Bars from records', 'compare', 1, 1, 280],
  ['histogram', 'Histogram', 'distribution', 0, 1, 310],
].map(([type, name, group, example, lanes, height]) => ({ type, name, group, example, lanes, height }));
