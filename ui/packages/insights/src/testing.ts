// The ./testing entry: what repository tooling outside the package uses (ui/e2e, demo/insights-gallery, hack/*).
//
// Node scripts load this file through type stripping (`node --test`, `node e2e/…`), so every module behind a value
// export below must be strippable: explicit .ts extensions on its relative imports, no .tsx or stylesheet in its import
// graph, and only erasable TypeScript. schema.ts, workspace-transfer.ts, example-catalog-query.ts and
// repository-examples/index.ts are not (extensionless imports, a path to the host bridge's .tsx, a parameter property,
// a JSON import without an attribute), so they are exported as types only: Node erases `export type` without loading
// the module. scripts/testing-entry.test.mjs loads this file with plain Node to keep it that way.

// Query step prediction (ui/e2e/query-step.mjs).
export * from "./query-step.ts"
// SLO query compilation (demo/insights-gallery).
export * from "./slo.ts"
// Dashboard patches (hack/insights-patch, hack/dashboard-presentation, ui/e2e).
export * from "./dashboard-patch.ts"
// Dashboard grid geometry, for frames and checks sized to a tile (ui/e2e, the console's application frame test).
export { DENSE_GRID, GRID_COLUMNS, STANDARD_GRID, rowsToPixels } from "./grid-geometry.ts"
// Deterministic fixtures for the e2e suites and the demo gallery.
export * from "./testing/fixtures/reference-dashboard-data.ts"
export * from "./testing/fixtures/rich-chart-data.ts"
export * from "./plugins/kubernetes-fixtures.ts"
export * from "./plugins/kubernetes-queries.ts"

// Document, transfer and example types.
export type {
  Dashboard,
  DataKind,
  Provider,
  QueryRequest,
  QueryResult,
  RecordColumn,
  RecordFrame,
  SavedQuery,
  Widget,
} from "./schema.ts"
export type { DashboardBundle } from "./workspace-transfer.ts"
export type { FixtureDefinition, FixtureSeries } from "./example-catalog-query.ts"
export type { RepositoryExample } from "./repository-examples/index.ts"
