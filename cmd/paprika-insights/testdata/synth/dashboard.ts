import { Dashboard, stat } from "../../../../sdk/typescript/src/index.ts"

export default new Dashboard("synth-stat", {
  title: "Synth stat",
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
