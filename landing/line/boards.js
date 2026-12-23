// The six dashboards of the Insights demo, on sample data: two events each, three signals on one timeline, then the charts.
// Events and signals are read by the page; the charts are drawn into it when the site is built.
export const BOARDS = [
  {
    name: 'Storefront',
    seed: 0,
    say: 'Checkout got slow after release 42 and settled after release 43.',
    events: [
      { ago: 439, name: 'Release 42' },
      { ago: 220, name: 'Release 43' },
    ],
    signals: [
      { name: 'Requests', unit: 'a second', base: 412, swing: 60, bump: 0, top: 600, digits: 0, note: 'Steady with the day' },
      { name: 'Time to answer', unit: 'ms, slowest 5%', base: 161, swing: 22, bump: 190, top: 500, goal: 300, digits: 0, note: 'Goal under 300 ms' },
      { name: 'Errors', unit: '%', base: 0.21, swing: 0.08, bump: 1.6, top: 3, goal: 1, digits: 2, note: 'Goal under 1%' },
    ],
    charts: [
      { drawing: 'traces', title: 'One slow checkout, end to end', columns: 3, height: 400 },
      { drawing: 'distribution-heatmap', title: 'Every request, not one percentile', columns: 3, height: 400 },
      { drawing: 'slo-summary', title: 'Availability goal', columns: 2, height: 320 },
      { drawing: 'pie', title: 'Requests by region', columns: 2, height: 320 },
      { drawing: 'bar', title: 'Requests by endpoint', columns: 2, height: 320 },
      { drawing: 'status-history-2', title: 'What checkout depends on', columns: 3, height: 280 },
      { drawing: 'table', title: 'p95 latency by endpoint', columns: 3, height: 280 },
    ],
  },
  {
    name: 'Kubernetes',
    seed: 3,
    say: 'One node was replaced this morning. Everything found a new home.',
    events: [
      { ago: 612, name: 'Node drained', bad: true },
      { ago: 560, name: 'Node replaced' },
    ],
    signals: [
      { name: 'CPU in use', unit: 'cores', base: 7.1, swing: 0.7, bump: -1.9, top: 20, goal: 18, digits: 1, note: '18 cores to give out' },
      { name: 'Memory in use', unit: 'GiB', base: 28.4, swing: 1.4, bump: -7, top: 40, goal: 34, digits: 1, note: '34 GiB to give out' },
      { name: 'Pods waiting', unit: 'pods', base: 0.4, swing: 0.5, bump: 14, top: 20, digits: 0, note: 'None for long' },
    ],
    charts: [
      { drawing: 'kubernetes-placement', title: 'Where the pods run', columns: 3, height: 410 },
      { drawing: 'kubernetes-resource-bars-2', title: 'What each node has left', columns: 3, height: 410 },
      { drawing: 'kubernetes-throttle-matrix', title: 'Pods held back by their CPU limit', columns: 3, height: 350 },
      { drawing: 'kubernetes-resource-trend-2', title: 'Memory in one namespace', columns: 3, height: 350 },
      { drawing: 'heatmap-2', title: 'Deployments that are up', columns: 3, height: 320 },
      { drawing: 'table-2', title: 'Pods that restarted', columns: 3, height: 320 },
    ],
  },
  {
    name: 'PostgreSQL',
    seed: 6,
    say: 'Migration 118 held a lock on orders for twenty minutes.',
    events: [
      { ago: 300, name: 'Migration 118 begins', bad: true },
      { ago: 280, name: 'Lock let go' },
    ],
    signals: [
      { name: 'Queries', unit: 'a second', base: 3600, swing: 420, bump: -1500, top: 6000, digits: 0, note: 'Dipped while orders was locked' },
      { name: 'Connections', unit: 'of 200', base: 118, swing: 12, bump: 74, top: 200, goal: 180, digits: 0, note: 'Pool is full at 200' },
      { name: 'Waiting on locks', unit: 'sessions', base: 1.2, swing: 1.1, bump: 38, top: 50, digits: 0, note: 'None for long' },
    ],
    charts: [
      { drawing: 'streamgraph', title: 'What the database waits for', columns: 3, height: 340 },
      { drawing: 'lock-tree', title: 'Who is blocking whom', columns: 3, height: 340 },
      { drawing: 'record-table', title: 'Slowest queries', columns: 4, height: 390 },
      { drawing: 'record-list', title: 'What to do next', columns: 2, height: 390 },
      { drawing: 'histogram', title: 'How long queries take', columns: 2, height: 320 },
      { drawing: 'box-plot', title: 'Query time by table', columns: 2, height: 320 },
      { drawing: 'record-treemap', title: 'Table size by schema', columns: 2, height: 320 },
      { drawing: 'scatter-quadrant-2', title: 'Which table needs a vacuum', columns: 3, height: 320 },
      { drawing: 'directional-traffic-2', title: 'WAL written and replayed', columns: 3, height: 320 },
    ],
  },
  {
    name: 'Reliability',
    seed: 9,
    say: 'Search has spent its whole budget for the month. Checkout has half of its left.',
    events: [
      { ago: 439, name: 'Release 42' },
      { ago: 220, name: 'Release 43' },
    ],
    signals: [
      { name: 'Availability', unit: '%', base: 99.97, swing: 0.012, bump: -0.31, floor: 99, top: 100, goal: 99.9, digits: 2, note: 'Goal 99.9%' },
      { name: 'Budget spent', unit: 'times the plan', base: 0.7, swing: 0.3, bump: 5.2, top: 8, goal: 1, digits: 1, note: 'One means on plan' },
      { name: 'Checks that pass', unit: 'of 90', base: 87.2, swing: 0.6, bump: -9, top: 90, digits: 0, note: 'From three regions' },
    ],
    charts: [
      { drawing: 'uptime-timeline', title: 'Long incidents by service', columns: 3, height: 340 },
      { drawing: 'slo-summary-2', title: 'Goals by service', columns: 3, height: 340 },
      { drawing: 'status-grid', title: 'Checks from three regions', columns: 2, height: 320 },
      { drawing: 'uptime-calendar', title: 'Long incidents, checkout', columns: 2, height: 320 },
      { drawing: 'incident-calendar', title: 'Incident minutes by day', columns: 2, height: 320 },
      { drawing: 'records-bar', title: 'Releases by week', columns: 3, height: 300 },
      { drawing: 'timeseries-2', title: 'How fast the budget goes', columns: 3, height: 300 },
    ],
  },
  {
    name: 'Edge',
    seed: 12,
    say: 'Most people come from Sydney, and the cache answers most of them.',
    events: [
      { ago: 505, name: 'Cache rule changed', bad: true },
      { ago: 430, name: 'Rule put back' },
    ],
    signals: [
      { name: 'Traffic out', unit: 'Mbps', base: 606, swing: 90, bump: 240, top: 1200, digits: 0, note: 'Up while the cache missed' },
      { name: 'Answered by the cache', unit: '%', base: 91, swing: 2, bump: -38, top: 100, goal: 85, digits: 0, note: 'Goal over 85%' },
      { name: 'Time to first byte', unit: 'ms', base: 64, swing: 8, bump: 71, top: 250, goal: 150, digits: 0, note: 'Goal under 150 ms' },
    ],
    charts: [
      { drawing: 'geo-heatmap', title: 'Where requests come from', columns: 4, height: 360 },
      { drawing: 'threshold-gauge', title: 'Load by location', columns: 2, height: 360 },
      { drawing: 'connection-map', title: 'Who is connected, and from where', columns: 4, height: 340 },
      { drawing: 'heatmap', title: 'Availability by location', columns: 2, height: 340 },
      { drawing: 'small-multiples', title: 'p95 latency by region', columns: 4, height: 320 },
      { drawing: 'stat-2', title: 'Traffic coming in', columns: 2, height: 320 },
      { drawing: 'record-table-2', title: 'Risk by source', columns: 3, height: 390 },
      { drawing: 'pipeline-topology-2', title: 'The path of a request', columns: 3, height: 390 },
    ],
  },
  {
    name: 'Inference',
    seed: 15,
    say: 'The new model answers sooner, on the same number of GPUs.',
    events: [
      { ago: 439, name: 'New model at half' },
      { ago: 220, name: 'New model for everyone' },
    ],
    signals: [
      { name: 'Tokens', unit: 'thousand a second', base: 38, swing: 4, bump: 9, top: 80, digits: 1, note: 'Up with the new model' },
      { name: 'Time to first token', unit: 'ms, slowest 5%', base: 420, swing: 36, bump: -120, top: 800, goal: 500, digits: 0, note: 'Goal under 500 ms' },
      { name: 'GPUs busy', unit: '%', base: 71, swing: 6, bump: 11, top: 100, goal: 90, digits: 0, note: 'Room to spare under 90%' },
    ],
    stays: true,
    charts: [
      { drawing: 'distribution-heatmap-2', title: 'Every first token', columns: 3, height: 360 },
      { drawing: 'status-grid-2', title: 'GPUs right now', columns: 3, height: 360 },
      { drawing: 'small-multiples-2', title: 'Time to first token by model', columns: 4, height: 320 },
      { drawing: 'pie-2', title: 'Requests by model', columns: 2, height: 320 },
      { drawing: 'status-history-3', title: 'GPU use by rack', columns: 4, height: 340 },
      { drawing: 'bar-2', title: 'Requests by region', columns: 2, height: 340 },
    ],
  },
];
