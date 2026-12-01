import { Dashboard, stat } from "../../../../sdk/typescript/src/index.ts"

function providerFor(id: string): string {
  throw new Error(`no provider named ${id}`)
}

export default new Dashboard("thrown", {
  title: "Thrown",
  timeRange: "1h",
  refreshInterval: 30,
  widgets: [
    stat("a", "A", { providerId: providerFor("prometheus"), query: "up", unit: "req/s", layout: { x: 0, y: 0, w: 6, h: 4 } }),
  ],
})
