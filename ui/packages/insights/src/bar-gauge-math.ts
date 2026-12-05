import type { Threshold } from "./schema";
import { thresholdPaint } from "./status";

/** Default Grafana-inspired continuous thermal spectrum (cool blue -> emerald -> amber -> orange -> crimson). */
export const DEFAULT_GRADIENT_STOPS: readonly string[] = [
  "#4c8bf5",
  "#48b89f",
  "#73bf69",
  "#f2cc0c",
  "#ff9830",
  "#f2495c",
];

function parseHex(hex: string): [number, number, number] | null {
  const clean = hex.trim();
  const match = /^#([0-9a-f]{6})$/i.exec(clean);
  if (!match) return null;
  const int = parseInt(match[1], 16);
  return [(int >> 16) & 255, (int >> 8) & 255, int & 255];
}

function toHex(r: number, g: number, b: number): string {
  const clamp = (n: number) => Math.max(0, Math.min(255, Math.round(n))).toString(16).padStart(2, "0");
  return `#${clamp(r)}${clamp(g)}${clamp(b)}`;
}

/** Extracts hex stops from widget thresholds when custom hexes are present, else returns the default Grafana spectrum. */
export function gradientSpectrumStops(thresholds?: readonly Threshold[]): readonly string[] {
  if (!thresholds?.length) return DEFAULT_GRADIENT_STOPS;
  const hexes = thresholds
    .map((t) => t.color)
    .filter((c): c is string => typeof c === "string" && /^#[0-9a-f]{6}$/i.test(c));
  if (hexes.length >= 2) return hexes;
  return DEFAULT_GRADIENT_STOPS;
}

/** Builds a smooth full-width CSS linear-gradient string for Grafana gradient bar gauges. */
export function buildGradientBarBackground(thresholds?: readonly Threshold[]): string {
  const stops = gradientSpectrumStops(thresholds);
  if (stops.length === 1) return stops[0];
  const formatted = stops.map((color, idx) => `${color} ${Math.round((idx / (stops.length - 1)) * 100)}%`);
  return `linear-gradient(90deg, ${formatted.join(", ")})`;
}

/** Smoothly interpolates the exact hex color at `fraction` (0..1) along the gradient spectrum (used for value readout & LCD cells). */
export function interpolateGradientColor(fraction: number, thresholds?: readonly Threshold[]): string {
  const stops = gradientSpectrumStops(thresholds);
  const clamped = Math.max(0, Math.min(1, Number.isFinite(fraction) ? fraction : 0));
  if (stops.length === 1) return stops[0];
  const scaled = clamped * (stops.length - 1);
  const lowIndex = Math.min(stops.length - 2, Math.floor(scaled));
  const t = scaled - lowIndex;
  const a = parseHex(stops[lowIndex]);
  const b = parseHex(stops[lowIndex + 1]);
  if (!a || !b) return stops[Math.round(scaled)] ?? DEFAULT_GRADIENT_STOPS[0];
  return toHex(a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t);
}

/** Resolves a Grafana Basic bar gauge fill (translucent body) + bright solid leading edge color. */
export function basicBarColors(baseColor: string): { fill: string; edge: string } {
  return {
    fill: `color-mix(in srgb, ${baseColor} 36%, transparent)`,
    edge: baseColor,
  };
}

/** Computes a stable normalized fraction (0..1) for a table gauge cell. */
export function barGaugeFraction(value: number, min: number, max: number): number {
  const span = max - min;
  if (!Number.isFinite(value) || !Number.isFinite(span) || span <= 0) return 0;
  return Math.max(0, Math.min(1, (value - min) / span));
}

/** Resolves threshold color for an LCD segment at its midpoint position along [min, max]. */
export function lcdSegmentColor(
  segIndex: number,
  segments: number,
  min: number,
  max: number,
  thresholds: readonly Threshold[] | undefined,
  fallbackColor: string,
  thresholdLookup: (val: number, list?: readonly Threshold[]) => Threshold | undefined,
): string {
  const fraction = (segIndex + 0.5) / Math.max(1, segments);
  const segValue = min + fraction * (max - min);
  const matched = thresholdLookup(segValue, thresholds);
  return thresholdPaint(matched) ?? interpolateGradientColor(fraction, thresholds) ?? fallbackColor;
}
