import type { MapViewport } from "./map-regions";
import type { CartographicLabel } from "./map-geometry";

export interface MapZoomState {
  /** Magnification inside the active region viewport (1 = full region, up to maxZoom). */
  readonly zoom: number;
  /** Normalized [0, 1 - 1/zoom] horizontal offset of the zoomed window inside the base region. */
  readonly panX: number;
  /** Normalized [0, 1 - 1/zoom] vertical offset of the zoomed window inside the base region. */
  readonly panY: number;
}

export interface ZoomedViewport {
  readonly x0: number;
  readonly y0: number;
  readonly width: number;
  readonly height: number;
  readonly viewBox: string;
  /** Effective global magnification (`720 / width`), useful for detail/label thresholds. */
  readonly effectiveScale: number;
}

export function clampZoomState(state: MapZoomState, maxZoom = 8): MapZoomState {
  const safeMax = Math.max(1, Math.min(16, Number.isFinite(maxZoom) ? maxZoom : 8));
  const zoom = Math.max(1, Math.min(safeMax, Number.isFinite(state.zoom) ? state.zoom : 1));
  const maxPan = Math.max(0, 1 - 1 / zoom);
  const panX = Math.max(0, Math.min(maxPan, Number.isFinite(state.panX) ? state.panX : 0));
  const panY = Math.max(0, Math.min(maxPan, Number.isFinite(state.panY) ? state.panY : 0));
  return { zoom, panX, panY };
}

export function createInitialZoomState(initialZoom = 1, maxZoom = 8): MapZoomState {
  const safeZoom = Math.max(1, Math.min(maxZoom, Number.isFinite(initialZoom) ? initialZoom : 1));
  const offset = (1 - 1 / safeZoom) / 2;
  return clampZoomState({ zoom: safeZoom, panX: offset, panY: offset }, maxZoom);
}

/**
 * Zooms to `nextZoom` while keeping normalized viewport point `(anchorX, anchorY)` in [0, 1]
 * stationary under the user's cursor or focal center.
 */
export function zoomAroundAnchor(
  current: MapZoomState,
  nextZoom: number,
  anchorX = 0.5,
  anchorY = 0.5,
  maxZoom = 8,
): MapZoomState {
  const clampedTarget = Math.max(1, Math.min(Math.max(1, maxZoom), nextZoom));
  const contentX = current.panX + anchorX / current.zoom;
  const contentY = current.panY + anchorY / current.zoom;
  return clampZoomState(
    {
      zoom: clampedTarget,
      panX: contentX - anchorX / clampedTarget,
      panY: contentY - anchorY / clampedTarget,
    },
    maxZoom,
  );
}

/**
 * Pans by normalized drag delta (`deltaScreenX = dragPxX / planeWidthPx`).
 * Dragging right (`deltaScreenX > 0`) shifts the window left (`panX` decreases).
 */
export function panByNormalizedDelta(
  current: MapZoomState,
  deltaScreenX: number,
  deltaScreenY: number,
  maxZoom = 8,
): MapZoomState {
  if (current.zoom <= 1) return { zoom: 1, panX: 0, panY: 0 };
  return clampZoomState(
    {
      zoom: current.zoom,
      panX: current.panX - deltaScreenX / current.zoom,
      panY: current.panY - deltaScreenY / current.zoom,
    },
    maxZoom,
  );
}

export function computeZoomedViewport(base: MapViewport, state: MapZoomState): ZoomedViewport {
  const width = base.width / state.zoom;
  const height = base.height / state.zoom;
  const x0 = base.x0 + state.panX * base.width;
  const y0 = base.y0 + state.panY * base.height;
  return {
    x0,
    y0,
    width,
    height,
    viewBox: `${x0.toFixed(3)} ${y0.toFixed(3)} ${width.toFixed(3)} ${height.toFixed(3)}`,
    effectiveScale: 720 / Math.max(1, width),
  };
}

export interface PositionedLabel {
  readonly code: string;
  readonly name: string;
  readonly kind: "country" | "state";
  /** Percentage [0, 100] inside the current zoomed viewport. */
  readonly leftPct: number;
  readonly topPct: number;
}

/**
 * Filters cartographic labels to those visible inside the zoomed viewport and appropriate
 * for the current effective scale and border layers.
 */
export function visibleCartographicLabels(
  labels: readonly CartographicLabel[],
  zoomed: ZoomedViewport,
  options: { showCountryLabels: boolean; showStateLabels: boolean },
): PositionedLabel[] {
  const out: PositionedLabel[] = [];
  for (const item of labels) {
    if (item.kind === "country" && !options.showCountryLabels) continue;
    if (item.kind === "state" && !options.showStateLabels) continue;
    if (zoomed.effectiveScale < item.minScale) continue;
    // Hide the large country code once state labels dominate its territory.
    if (item.kind === "country" && options.showStateLabels && (item.code === "USA" || item.code === "AUS" || item.code === "CAN") && zoomed.effectiveScale >= 3.2) {
      continue;
    }
    const sx = (item.lon + 180) * 2;
    const sy = (90 - item.lat) * 2;
    const leftPct = ((sx - zoomed.x0) / zoomed.width) * 100;
    const topPct = ((sy - zoomed.y0) / zoomed.height) * 100;
    if (leftPct < 3 || leftPct > 97 || topPct < 5 || topPct > 95) continue;
    out.push({ code: item.code, name: item.name, kind: item.kind, leftPct, topPct });
  }
  return out;
}
