import { test } from "vitest";
import assert from "node:assert/strict";
import {
  getCountryBordersPath,
  getCountryFeatures,
  getStateBordersPath,
  linesToSvgPath,
  MAP_CARTOGRAPHIC_LABELS,
} from "./map-geometry";
import { regionViewport } from "./map-regions";
import {
  computeZoomedViewport,
  createInitialZoomState,
  panByNormalizedDelta,
  visibleCartographicLabels,
  zoomAroundAnchor,
} from "./map-viewport-math";

test("map-geometry generates non-empty vector country borders, state borders, and country features", () => {
  const countryBorders = getCountryBordersPath();
  const stateBorders = getStateBordersPath();
  const countries = getCountryFeatures();

  assert.ok(countryBorders.startsWith("M"), "country borders path should start with M");
  assert.ok(countryBorders.length > 10_000, `expected rich Natural Earth border geometry, got ${countryBorders.length} chars`);
  assert.ok(stateBorders.startsWith("M"), "state borders path should start with M");
  assert.ok(stateBorders.length > 5_000, `expected US + AU + CA + UK state border geometry, got ${stateBorders.length} chars`);
  assert.ok(countries.length > 150, `expected >150 country polygons, got ${countries.length}`);
  assert.ok(countries.some((c) => c.name === "United States of America" || c.name === "Australia"));
});

test("linesToSvgPath splits antimeridian jumps instead of drawing horizontal lines across the map", () => {
  const path = linesToSvgPath([
    [
      [175, 10],
      [-175, 10],
      [-170, 12],
    ],
  ]);
  const moveCount = (path.match(/M/g) ?? []).length;
  assert.equal(moveCount, 2, "antimeridian jump should start a new subpath with M");
});

test("map-viewport-math keeps anchor point fixed during zoom and clamps pan cleanly", () => {
  const base = regionViewport("global");
  const start = createInitialZoomState(1, 8);
  assert.deepEqual(start, { zoom: 1, panX: 0, panY: 0 });

  // Zoom 2x around (0.25, 0.4) -> content point (0.25, 0.4) should stay at (0.25, 0.4)
  const zoomed = zoomAroundAnchor(start, 2, 0.25, 0.4, 8);
  assert.equal(zoomed.zoom, 2);
  const contentAfterX = zoomed.panX + 0.25 / zoomed.zoom;
  const contentAfterY = zoomed.panY + 0.4 / zoomed.zoom;
  assert.ok(Math.abs(contentAfterX - 0.25) < 1e-6);
  assert.ok(Math.abs(contentAfterY - 0.4) < 1e-6);

  // Panning far past top-left clamps to 0; far past bottom-right clamps to 1 - 1/zoom = 0.5
  const clampedTopLeft = panByNormalizedDelta(zoomed, 5, 5, 8);
  assert.equal(clampedTopLeft.panX, 0);
  assert.equal(clampedTopLeft.panY, 0);

  const clampedBottomRight = panByNormalizedDelta(zoomed, -5, -5, 8);
  assert.equal(clampedBottomRight.panX, 0.5);
  assert.equal(clampedBottomRight.panY, 0.5);

  const vp = computeZoomedViewport(base, zoomed);
  assert.equal(vp.width, base.width / 2);
  assert.equal(vp.height, base.height / 2);
  assert.equal(vp.effectiveScale, 2);
});

test("visibleCartographicLabels reveals US state codes on US region and country codes globally", () => {
  const globalVp = computeZoomedViewport(regionViewport("global"), createInitialZoomState(1, 8));
  const globalLabels = visibleCartographicLabels(MAP_CARTOGRAPHIC_LABELS, globalVp, {
    showCountryLabels: true,
    showStateLabels: false,
  });
  assert.ok(globalLabels.some((l) => l.code === "USA"));
  assert.ok(!globalLabels.some((l) => l.kind === "state"));

  const usVp = computeZoomedViewport(regionViewport("us"), createInitialZoomState(1, 8));
  const usLabels = visibleCartographicLabels(MAP_CARTOGRAPHIC_LABELS, usVp, {
    showCountryLabels: true,
    showStateLabels: true,
  });
  assert.ok(usLabels.some((l) => l.code === "CA" && l.kind === "state"));
  assert.ok(usLabels.some((l) => l.code === "TX" && l.kind === "state"));
  assert.ok(usLabels.some((l) => l.code === "NY" && l.kind === "state"));
});
