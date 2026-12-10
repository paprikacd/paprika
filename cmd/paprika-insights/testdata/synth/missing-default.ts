import { Dashboard, stat } from "../../../../sdk/typescript/src/index.ts"

export const dashboard = new Dashboard("unexported", {
  title: "Unexported",
  timeRange: "1h",
  refreshInterval: 30,
  widgets: [
    stat("a", "A", { providerId: "prometheus", query: "up", unit: "req/s", layout: { x: 0, y: 0, w: 6, h: 4 } }),
  ],
})
