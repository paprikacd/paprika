import { Dashboard, stat } from "../../../../sdk/typescript/src/index.ts"

console.log("hello from the source")
process.stdout.write("raw output without a newline")

export default new Dashboard("noisy", {
  title: "Noisy",
  timeRange: "1h",
  refreshInterval: 30,
  widgets: [
    stat("a", "A", { providerId: "prometheus", query: "up", unit: "req/s", layout: { x: 0, y: 0, w: 6, h: 4 } }),
  ],
})
