"use client";

import { useMemo } from "react";
import { worldLandPath } from "./plugins/world-land";
import { getCountryBordersPath, getCountryFeatures, getStateBordersPath, MAP_CARTOGRAPHIC_LABELS } from "./map-geometry";
import { visibleCartographicLabels, type ZoomedViewport } from "./map-viewport-math";
import styles from "./geographic-plot.module.css";

/**
 * The geometry under a record map: the land outline, country shapes for hover naming, and state and country borders.
 * This module carries the Natural Earth and atlas data (about 100 KB gzip) and the label list, so geographic-plot.tsx
 * loads it lazily and a dashboard without a map never downloads it.
 */
export function MapLayers({ showCountryBorders, showStateBorders, onHoverCountry }: {
  showCountryBorders: boolean;
  showStateBorders: boolean;
  onHoverCountry: (update: (current: string | null) => string | null) => void;
}) {
  const countryBordersPath = useMemo(() => (showCountryBorders ? getCountryBordersPath() : ""), [showCountryBorders]);
  const stateBordersPath = useMemo(() => (showStateBorders ? getStateBordersPath() : ""), [showStateBorders]);
  const countryFeatures = useMemo(() => (showCountryBorders ? getCountryFeatures() : []), [showCountryBorders]);
  return (
    <>
      <path d={worldLandPath} fillRule="evenodd" className={styles.land} data-geographic-land="natural-earth-110m" />
      {showCountryBorders && countryFeatures.length > 0 && (
        <g className={styles.countryLayer} data-country-shapes="">
          {countryFeatures.map((country) => (
            <path
              key={country.id}
              d={country.path}
              className={styles.countryShape}
              onMouseEnter={() => onHoverCountry(() => country.name)}
              onMouseLeave={() => onHoverCountry((current) => (current === country.name ? null : current))}
            />
          ))}
        </g>
      )}
      {showStateBorders && stateBordersPath && (
        <path d={stateBordersPath} className={styles.stateBorders} data-state-borders-layer="" />
      )}
      {showCountryBorders && countryBordersPath && (
        <path d={countryBordersPath} className={styles.countryBorders} data-country-borders-layer="" />
      )}
    </>
  );
}

/** Country and state codes placed over the plane for the visible viewport. */
export function MapLabelLayer({ viewport, showStateLabels }: { viewport: ZoomedViewport; showStateLabels: boolean }) {
  const labels = useMemo(
    () => visibleCartographicLabels(MAP_CARTOGRAPHIC_LABELS, viewport, { showCountryLabels: true, showStateLabels }),
    [viewport, showStateLabels],
  );
  if (labels.length === 0) return null;
  return (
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
  );
}
