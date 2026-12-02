import { Dashboard, stat } from "../../../../sdk/typescript/src/index.ts"

export default new Dashboard("overlap", {
  title: "Overlap",
  timeRange: "1h",
  refreshInterval: 30,
  widgets: [
    stat("a", "A", { providerId: "prometheus", query: "up", unit: "req/s", layout: { x: 0, y: 0, w: 6, h: 4 } }),
    stat("b", "B", { providerId: "prometheus", query: "up", unit: "req/s", layout: { x: 4, y: 0, w: 6, h: 4 } }),
  ],
})
