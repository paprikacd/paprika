import { Dashboard, stat } from "@paprika/insights"

export default new Dashboard("synth-bare", {
  title: "Synth bare import",
  timeRange: "1h",
  refreshInterval: 30,
  widgets: [
    stat("requests", "Requests", {
      providerId: "prometheus",
      query: "up",
      unit: "req/s",
      layout: { x: 0, y: 0, w: 6, h: 4 },
    }),
  ],
})
