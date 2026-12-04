import { expect, it } from "vitest";
import { dashboardSchema, type Dashboard, type SavedQuery } from "./schema";
import { chartFixtureCollections } from "./testing/fixtures/rich-chart-data";
import { repoPath } from "./contract-paths";

// The demo gallery lives outside the package, so it is loaded through the contract resolver.
type GalleryProviders = Record<"metrics" | "traces" | "records", string>;
const { galleryDocuments } = (await import(repoPath("demo/insights-gallery/dashboards.mjs"))) as {
  galleryDocuments: (providers: GalleryProviders) => { dashboards: Dashboard[]; savedQueries: SavedQuery[] };
};

it("sizes the generated five-source gauge without mutating original fixture geometry", () => {
  const before = structuredClone(chartFixtureCollections);
  const result = galleryDocuments({ metrics: "local-prometheus", traces: "local-tempo", records: "local-postgres" });
  const board = dashboardSchema.parse(result.dashboards.find(board => board?.id === "local-gallery-collection-control"));
  const gauge = board.widgets.find(widget => widget.id === "source-freshness")!;
  expect(gauge.layout).toEqual({ x: 8, y: 1, w: 4, h: 5 });
  expect(gauge.config).toMatchObject({ maxSeries: 5, seriesMode: "all", showThresholds: true, showStatus: true });
  expect(gauge.options).toMatchObject({ min: 0, max: 60 });
  expect(chartFixtureCollections).toEqual(before);
});
