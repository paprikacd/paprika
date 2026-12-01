import { Dashboard, bundle, row, savedQuery, timeseries } from "../../../../sdk/typescript/src/index.ts"

const tiles = new Dashboard("tiles", {
  title: "Tiles",
  timeRange: "1h",
  refreshInterval: 30,
  rows: [
    row({ h: 4 },
      timeseries("a", "A", { providerId: "prometheus", query: "up", unit: "req/s", span: 6 }),
      timeseries("b", "B", { providerId: "prometheus", query: "up", unit: "req/s" }),
    ),
  ],
})

export default bundle(
  tiles,
  savedQuery("requests", { name: "Requests", providerId: "prometheus", kind: "metrics", query: "up" }),
)
