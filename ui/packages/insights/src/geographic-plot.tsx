"use client";

import {
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type MouseEventHandler,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
  type WheelEvent as ReactWheelEvent,
} from "react";
import { Minus, Plus, RotateCcw } from "lucide-react";
import { worldLandPath } from "./plugins/world-land";
import {
  getCountryBordersPath,
  getCountryFeatures,
  getStateBordersPath,
  MAP_CARTOGRAPHIC_LABELS,
} from "./map-geometry";
import { formatLatLabel, formatLonLabel, regionViewport, type MapRegionId } from "./map-regions";
import {
  computeZoomedViewport,
  createInitialZoomState,
  panByNormalizedDelta,
  visibleCartographicLabels,
  zoomAroundAnchor,
  type MapZoomState,
} from "./map-viewport-math";
import styles from "./geographic-plot.module.css";

export type MapStyleName = "editorial" | "radar" | "topo" | "minimal";
export type { MapRegionId } from "./map-regions";

function gridTicks(min: number, max: number, step: number): number[] {
  const first = Math.ceil(min / step) * step;
  const ticks: number[] = [];
  for (let v = first; v <= max; v += step) ticks.push(v);
  return ticks;
}

/**
 * One fitted WGS84 plane for every record map. Land, country borders, state/province
 * borders, graticule, labels, and HTML observation overlays share the exact same
 * zoom/pan viewport math so markers and hex bins stay pixel-aligned at 1x–8x zoom.
 */
export function GeographicPlot({
  children,
  showGrid = false,
  showCoordinates = false,
  onClickCapture,
  density = false,
  mapStyle = "editorial",
  mapRegion = "global",
  mapZoomEnabled = true,
  mapMaxZoom = 8,
  mapInitialZoom = 1,
  mapShowCountryBorders = true,
  mapShowStateBorders,
  mapShowLabels = false,
}: {
  children: ReactNode;
  showGrid?: boolean;
  showCoordinates?: boolean;
  onClickCapture?: MouseEventHandler<HTMLDivElement>;
  density?: boolean;
  mapStyle?: MapStyleName;
  mapRegion?: MapRegionId;
  mapZoomEnabled?: boolean;
  mapMaxZoom?: number;
  mapInitialZoom?: number;
  mapShowCountryBorders?: boolean;
  mapShowStateBorders?: boolean;
  mapShowLabels?: boolean;
}) {
  const baseVp = useMemo(() => regionViewport(mapRegion), [mapRegion]);
  const { region } = baseVp;
  const effectiveMaxZoom = mapZoomEnabled ? Math.max(1, Math.min(16, mapMaxZoom)) : 1;

  const [zoomState, setZoomState] = useState<MapZoomState>(() =>
    createInitialZoomState(mapZoomEnabled ? mapInitialZoom : 1, effectiveMaxZoom),
  );
  const [hoveredCountry, setHoveredCountry] = useState<string | null>(null);
  const [dragging, setDragging] = useState(false);

  const planeRef = useRef<HTMLDivElement>(null);
  const dragRef = useRef<{
    pointerId: number;
    startX: number;
    startY: number;
    lastX: number;
    lastY: number;
    moved: boolean;
  } | null>(null);

  // Reset zoom/pan when region, zoom capability, or initial zoom changes, while rendering so no frame shows a stale zoom.
  const zoomKey = `${mapRegion}|${mapZoomEnabled}|${mapInitialZoom}|${effectiveMaxZoom}`;
  const [zoomFor, setZoomFor] = useState(zoomKey);
  if (zoomFor !== zoomKey) {
    setZoomFor(zoomKey);
    setZoomState(createInitialZoomState(mapZoomEnabled ? mapInitialZoom : 1, effectiveMaxZoom));
  }

  const activeVp = useMemo(() => computeZoomedViewport(baseVp, zoomState), [baseVp, zoomState]);
  const countryBordersPath = useMemo(() => (mapShowCountryBorders ? getCountryBordersPath() : ""), [mapShowCountryBorders]);
  const showStatesResolved =
    mapShowStateBorders !== undefined
      ? mapShowStateBorders
      : Boolean(region.defaultStateBorders || activeVp.effectiveScale >= 2.2);
  const stateBordersPath = useMemo(() => (showStatesResolved ? getStateBordersPath() : ""), [showStatesResolved]);
  const countryFeatures = useMemo(() => (mapShowCountryBorders ? getCountryFeatures() : []), [mapShowCountryBorders]);

  const isRadar = mapStyle === "radar";
  const isTopo = mapStyle === "topo";

  const lonMinVis = activeVp.x0 / 2 - 180;
  const lonMaxVis = (activeVp.x0 + activeVp.width) / 2 - 180;
  const latMaxVis = 90 - activeVp.y0 / 2;
  const latMinVis = 90 - (activeVp.y0 + activeVp.height) / 2;

  const baseStep = isTopo ? Math.max(5, Math.floor(region.gridStep / 2)) : region.gridStep;
  const step = zoomState.zoom >= 4 ? Math.max(2, Math.round(baseStep / 4)) : zoomState.zoom >= 2 ? Math.max(3, Math.round(baseStep / 2)) : baseStep;
  const gridLons = gridTicks(lonMinVis, lonMaxVis, step);
  const gridLats = gridTicks(latMinVis, latMaxVis, step);

  const centerX = activeVp.x0 + activeVp.width / 2;
  const centerY = activeVp.y0 + activeVp.height / 2;
  const radarBaseR = Math.min(activeVp.width, activeVp.height) * 0.22;
  const showEquator = latMinVis < 0 && latMaxVis > 0;
  const equatorTopPct = (((90 - 0) * 2 - activeVp.y0) / activeVp.height) * 100;

  const labels = useMemo(
    () =>
      mapShowLabels
        ? visibleCartographicLabels(MAP_CARTOGRAPHIC_LABELS, activeVp, {
            showCountryLabels: true,
            showStateLabels: showStatesResolved,
          })
        : [],
    [mapShowLabels, activeVp, showStatesResolved],
  );

  const zoomStep = (factor: number, anchorX = 0.5, anchorY = 0.5) => {
    if (!mapZoomEnabled) return;
    setZoomState((cur) => zoomAroundAnchor(cur, cur.zoom * factor, anchorX, anchorY, effectiveMaxZoom));
  };

  const resetZoom = () => {
    setZoomState(createInitialZoomState(1, effectiveMaxZoom));
  };

  const handleWheel = (event: ReactWheelEvent<HTMLDivElement>) => {
    if (!mapZoomEnabled) return;
    // Only intercept wheel when zoomed in OR holding Ctrl/Meta/Alt so dashboard vertical scroll is never trapped.
    if (zoomState.zoom <= 1.01 && !event.ctrlKey && !event.metaKey && !event.altKey) return;
    const rect = planeRef.current?.getBoundingClientRect();
    if (!rect || rect.width <= 0 || rect.height <= 0) return;
    event.preventDefault();
    const anchorX = Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width));
    const anchorY = Math.max(0, Math.min(1, (event.clientY - rect.top) / rect.height));
    const factor = event.deltaY < 0 ? 1.28 : 1 / 1.28;
    setZoomState((cur) => zoomAroundAnchor(cur, cur.zoom * factor, anchorX, anchorY, effectiveMaxZoom));
  };

  const handleDoubleClick: MouseEventHandler<HTMLDivElement> = (event) => {
    if (!mapZoomEnabled) return;
    if (event.target instanceof Element && event.target.closest("button")) return;
    const rect = planeRef.current?.getBoundingClientRect();
    if (!rect || rect.width <= 0 || rect.height <= 0) return;
    const anchorX = Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width));
    const anchorY = Math.max(0, Math.min(1, (event.clientY - rect.top) / rect.height));
    if (zoomState.zoom >= effectiveMaxZoom - 0.1) {
      resetZoom();
    } else {
      zoomStep(1.75, anchorX, anchorY);
    }
  };

  const handlePointerDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (!mapZoomEnabled || zoomState.zoom <= 1.01 || event.button !== 0) return;
    if (event.target instanceof Element && event.target.closest("button")) return;
    dragRef.current = {
      pointerId: event.pointerId,
      startX: event.clientX,
      startY: event.clientY,
      lastX: event.clientX,
      lastY: event.clientY,
      moved: false,
    };
    event.currentTarget.setPointerCapture?.(event.pointerId);
  };

  const handlePointerMove = (event: ReactPointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current;
    if (!drag || drag.pointerId !== event.pointerId) return;
    const rect = planeRef.current?.getBoundingClientRect();
    if (!rect || rect.width <= 0 || rect.height <= 0) return;
    const dx = event.clientX - drag.lastX;
    const dy = event.clientY - drag.lastY;
    if (!drag.moved && Math.hypot(event.clientX - drag.startX, event.clientY - drag.startY) > 3) {
      drag.moved = true;
      setDragging(true);
    }
    if (drag.moved) {
      drag.lastX = event.clientX;
      drag.lastY = event.clientY;
      setZoomState((cur) => panByNormalizedDelta(cur, dx / rect.width, dy / rect.height, effectiveMaxZoom));
    }
  };

  const endDrag = (event: ReactPointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current;
    if (!drag || drag.pointerId !== event.pointerId) return;
    if (event.currentTarget.hasPointerCapture?.(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId);
    }
    dragRef.current = null;
    if (dragging) setDragging(false);
  };

  const markerInvScale = 1 / Math.pow(zoomState.zoom, 0.72);
  const overlayTransform =
    zoomState.zoom > 1.001 || zoomState.panX > 0.0001 || zoomState.panY > 0.0001
      ? `scale(${zoomState.zoom}) translate(${(-zoomState.panX * 100).toFixed(4)}%, ${(-zoomState.panY * 100).toFixed(4)}%)`
      : undefined;

  return (
    <div
      className={styles.surface}
      data-geographic-plot=""
      data-map-style={mapStyle}
      data-map-region={region.id}
      data-map-zoom-enabled={mapZoomEnabled ? "true" : "false"}
      data-map-zoom={zoomState.zoom.toFixed(2)}
      data-country-borders={mapShowCountryBorders ? "true" : "false"}
      data-state-borders={showStatesResolved ? "true" : "false"}
      data-coordinates={showCoordinates || undefined}
    >
      <div className={styles.hudTopRight}>
        {region.id !== "global" && (
          <span className={styles.regionBadge} aria-label={`Map region: ${region.label}`}>
            {region.label}
          </span>
        )}
        {zoomState.zoom > 1.01 && (
          <span className={styles.zoomReadout} aria-label={`Map zoom ${zoomState.zoom.toFixed(1)}x`}>
            {zoomState.zoom.toFixed(1)}×
          </span>
        )}
      </div>

      {mapZoomEnabled && (
        <div className={styles.zoomControls} role="group" aria-label="Map zoom controls">
          <button
            type="button"
            className={styles.zoomBtn}
            aria-label="Zoom in map"
            disabled={zoomState.zoom >= effectiveMaxZoom - 0.01}
            onClick={() => zoomStep(1.5)}
          >
            <Plus size={13} />
          </button>
          <button
            type="button"
            className={styles.zoomBtn}
            aria-label="Zoom out map"
            disabled={zoomState.zoom <= 1.01}
            onClick={() => zoomStep(1 / 1.5)}
          >
            <Minus size={13} />
          </button>
          {zoomState.zoom > 1.01 && (
            <button
              type="button"
              className={styles.zoomBtn}
              aria-label="Reset map zoom"
              onClick={resetZoom}
            >
              <RotateCcw size={12} />
            </button>
          )}
        </div>
      )}

      {hoveredCountry && (
        <span className={styles.hoverRegion} aria-live="polite">
          {hoveredCountry}
        </span>
      )}

      <div
        ref={planeRef}
        className={styles.plane}
        style={
          {
            "--map-aspect": baseVp.aspect,
            "--map-zoom": zoomState.zoom,
            "--map-marker-inv-scale": markerInvScale,
          } as CSSProperties
        }
        data-map-plane=""
        data-geo-plane="map"
        data-map-style={mapStyle}
        data-map-region={region.id}
        data-land-status="ready"
        data-density={density || undefined}
        data-pannable={mapZoomEnabled && zoomState.zoom > 1.01 ? "true" : undefined}
        data-dragging={dragging || undefined}
        role="group"
        aria-label={`Geographic map · ${region.label} · WGS84 equirectangular projection${mapZoomEnabled ? ` · ${zoomState.zoom.toFixed(1)}x zoom` : ""}`}
        onClickCapture={onClickCapture}
        onWheel={handleWheel}
        onDoubleClick={handleDoubleClick}
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerUp={endDrag}
        onPointerCancel={endDrag}
      >
        <svg viewBox={activeVp.viewBox} preserveAspectRatio="xMidYMid meet" aria-hidden="true">
          <path d={worldLandPath} fillRule="evenodd" className={styles.land} data-geographic-land="natural-earth-110m" />
          {mapShowCountryBorders && countryFeatures.length > 0 && (
            <g className={styles.countryLayer} data-country-shapes="">
              {countryFeatures.map((country) => (
                <path
                  key={country.id}
                  d={country.path}
                  className={styles.countryShape}
                  onMouseEnter={() => setHoveredCountry(country.name)}
                  onMouseLeave={() => setHoveredCountry((cur) => (cur === country.name ? null : cur))}
                />
              ))}
            </g>
          )}
          {showStatesResolved && stateBordersPath && (
            <path d={stateBordersPath} className={styles.stateBorders} data-state-borders-layer="" />
          )}
          {mapShowCountryBorders && countryBordersPath && (
            <path d={countryBordersPath} className={styles.countryBorders} data-country-borders-layer="" />
          )}
          {(showGrid || isTopo) &&
            gridLons.map((lon) => {
              const x = (lon + 180) * 2;
              return (
                <line
                  key={`lon-${lon}`}
                  x1={x}
                  x2={x}
                  y1={activeVp.y0}
                  y2={activeVp.y0 + activeVp.height}
                  className={styles.grid}
                  strokeDasharray={isTopo && lon % (step * 2) !== 0 ? "2 4" : undefined}
                />
              );
            })}
          {(showGrid || isTopo) &&
            gridLats.map((lat) => {
              const y = (90 - lat) * 2;
              return (
                <line
                  key={`lat-${lat}`}
                  x1={activeVp.x0}
                  x2={activeVp.x0 + activeVp.width}
                  y1={y}
                  y2={y}
                  className={styles.grid}
                  strokeDasharray={lat === 0 ? undefined : isTopo ? "3 3" : undefined}
                />
              );
            })}
          {isRadar && (
            <g className={styles.radarOverlay}>
              <circle cx={centerX} cy={centerY} r={radarBaseR} />
              <circle cx={centerX} cy={centerY} r={radarBaseR * 2} />
              <circle cx={centerX} cy={centerY} r={radarBaseR * 3} />
              <line x1={activeVp.x0} y1={centerY} x2={activeVp.x0 + activeVp.width} y2={centerY} />
              <line x1={centerX} y1={activeVp.y0} x2={centerX} y2={activeVp.y0 + activeVp.height} />
            </g>
          )}
        </svg>

        {labels.length > 0 && (
          <div className={styles.labelLayer} aria-hidden="true">
            {labels.map((item) => (
              <span
                key={`${item.kind}-${item.code}`}
                className={item.kind === "state" ? styles.stateLabel : styles.countryLabel}
                style={{ left: `${item.leftPct}%`, top: `${item.topPct}%` }}
              >
                {item.code}
              </span>
            ))}
          </div>
        )}

        <div className={styles.overlayClip}>
          <div className={styles.overlayLayer} style={overlayTransform ? { transform: overlayTransform } : undefined}>
            {children}
          </div>
        </div>

        {showCoordinates && (
          <>
            <span className={`${styles.coordinate} ${styles.north}`}>{formatLatLabel(Math.round(latMaxVis))}</span>
            <span className={`${styles.coordinate} ${styles.south}`}>{formatLatLabel(Math.round(latMinVis))}</span>
            <span className={`${styles.coordinate} ${styles.west}`}>{formatLonLabel(Math.round(lonMinVis))}</span>
            <span className={`${styles.coordinate} ${styles.east}`}>{formatLonLabel(Math.round(lonMaxVis))}</span>
            {showEquator && (
              <span className={`${styles.coordinate} ${styles.equator}`} style={{ top: `${equatorTopPct}%` }}>
                0°
              </span>
            )}
          </>
        )}
      </div>
    </div>
  );
}
