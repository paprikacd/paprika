// Semantic status vocabulary for thresholds. A threshold names a status; each status resolves to a per-theme
// --gamma-status-* token (gamma/gamma-theme.module.css), so one document shares its meaning across themes.
// An explicit hex colour is a hue override and replaces the status mark for that band. The Go validator in
// internal/insights/schema_extensions.go mirrors statusLevels, and docs/design/insights/status-tokens.json mirrors the tokens.
import { readableTextColor } from "./appearance";

export const statusLevels = ["ok", "info", "warning", "critical", "unknown"] as const;
export type StatusLevel = (typeof statusLevels)[number];

/**
 * Severity order, higher is worse. The attention reducer (widget-attention.ts) and the record-table ranking share it, so a
 * status ranks the same way wherever a table or a tile orders by it.
 */
export const STATUS_RANK: Readonly<Record<StatusLevel, number>> = { critical: 4, warning: 3, unknown: 2, info: 1, ok: 0 };

/** The paint-relevant part of a threshold. A threshold must name a status, a colour or both. */
export type StatusMark = { status?: StatusLevel; color?: string };

/** Each block's --gamma-status-* values, mirrored from status-tokens.json by status.contract.test.ts. */
export type StatusTheme = "light" | "dark";
export const STATUS_HEX: Record<StatusTheme, Record<string, string>> = {
  light: {
    "--gamma-status-ok": "#4b9864",
    "--gamma-status-ok-soft": "#e5f2e8",
    "--gamma-status-ok-text": "#2f6b3f",
    "--gamma-status-ok-on": "#000000",
    "--gamma-status-info": "#6a63b0",
    "--gamma-status-info-soft": "#e9e8f6",
    "--gamma-status-info-text": "#4a438f",
    "--gamma-status-info-on": "#ffffff",
    "--gamma-status-warning": "#986111",
    "--gamma-status-warning-soft": "#faf5e8",
    "--gamma-status-warning-text": "#6e4a0d",
    "--gamma-status-warning-on": "#ffffff",
    "--gamma-status-critical": "#7f0a12",
    "--gamma-status-critical-soft": "#fff0ec",
    "--gamma-status-critical-text": "#7f0a12",
    "--gamma-status-critical-on": "#ffffff",
    "--gamma-status-unknown": "#5f636b",
    "--gamma-status-unknown-soft": "#efeeea",
    "--gamma-status-unknown-text": "#454a54",
    "--gamma-status-unknown-on": "#ffffff",
  },
  dark: {
    "--gamma-status-ok": "#498a5c",
    "--gamma-status-ok-soft": "#1c3126",
    "--gamma-status-ok-text": "#83b69b",
    "--gamma-status-ok-on": "#000000",
    "--gamma-status-info": "#8f86dc",
    "--gamma-status-info-soft": "#24223c",
    "--gamma-status-info-text": "#bdb7f3",
    "--gamma-status-info-on": "#000000",
    "--gamma-status-warning": "#cb9742",
    "--gamma-status-warning-soft": "#352f20",
    "--gamma-status-warning-text": "#dec48b",
    "--gamma-status-warning-on": "#000000",
    "--gamma-status-critical": "#ffd4cc",
    "--gamma-status-critical-soft": "#3c2522",
    "--gamma-status-critical-text": "#f29c8e",
    "--gamma-status-critical-on": "#000000",
    "--gamma-status-unknown": "#757a83",
    "--gamma-status-unknown-soft": "#1f232b",
    "--gamma-status-unknown-text": "#b9bcc2",
    "--gamma-status-unknown-on": "#000000",
  },
};

/** Light-theme marks: the var() fallback, and the hex that hex-only checks compare against. */
const LIGHT_MARKS = Object.fromEntries(statusLevels.map((level) => [level, STATUS_HEX.light[`--gamma-status-${level}`]])) as Record<StatusLevel, string>;

export type StatusPart = "" | "-soft" | "-text" | "-on";

/**
 * The CSS variable for a status. The mark carries a light fallback so it still paints outside the Insights scope;
 * the other parts need the scoped theme and have no fallback.
 */
export function statusToken(level: StatusLevel, part: StatusPart = ""): string {
  return part === "" ? `var(--gamma-status-${level}, ${LIGHT_MARKS[level]})` : `var(--gamma-status-${level}${part})`;
}

/** The concrete hex of one status token in one theme block, for checks and contrast adjustment. */
export function statusHex(theme: StatusTheme, level: StatusLevel, part: StatusPart = ""): string {
  return STATUS_HEX[theme][`--gamma-status-${level}${part}`];
}

/** Marks and fills: a threshold's hex hue override when it has one, otherwise its status mark. */
export function thresholdPaint(threshold: StatusMark | undefined): string | undefined {
  if (!threshold) return undefined;
  if (threshold.color !== undefined) return threshold.color;
  return threshold.status === undefined ? undefined : statusToken(threshold.status);
}

const CELL_LIGHT: Partial<Record<StatusLevel, string>> = { ok: "#d3e4d8", warning: "#e0ad66", critical: "#9c2f3a" };
const cellLevel = (threshold: StatusMark | undefined) => threshold?.color === undefined && threshold?.status && CELL_LIGHT[threshold.status] ? threshold.status : undefined;

/** A whole cell in a status: healthy is a quiet tint, so the cells that need a person stand out. A hex override fills as it is. */
export function cellPaint(threshold: StatusMark | undefined): string | undefined {
  const level = cellLevel(threshold);
  return level ? `var(--gamma-cell-${level}, ${CELL_LIGHT[level]})` : thresholdPaint(threshold);
}

/** Text on a cell painted by cellPaint. */
export function cellInk(threshold: StatusMark | undefined): string | undefined {
  const level = cellLevel(threshold);
  return level ? `var(--gamma-cell-${level}-on)` : thresholdInk(threshold);
}

/** Text in a threshold's colour: its hex override, or the status's text token (which meets 4.5:1 on the surfaces). */
export function thresholdText(threshold: StatusMark | undefined): string | undefined {
  if (!threshold) return undefined;
  if (threshold.color !== undefined) return threshold.color;
  return threshold.status === undefined ? undefined : statusToken(threshold.status, "-text");
}

/** Text drawn on a solid threshold fill: the status's on-fill ink, or the readable ink for a hex override. */
export function thresholdInk(threshold: StatusMark | undefined): string | undefined {
  if (!threshold) return undefined;
  if (threshold.color !== undefined) return readableTextColor(threshold.color);
  return threshold.status === undefined ? undefined : statusToken(threshold.status, "-on");
}

/** The hex twin of thresholdInk for one theme block: the status's on-fill ink, or the readable ink for a hex override. */
export function thresholdInkHex(threshold: StatusMark | undefined, theme: StatusTheme = "light"): string | undefined {
  if (!threshold) return undefined;
  if (threshold.color !== undefined) return readableTextColor(threshold.color);
  return threshold.status === undefined ? undefined : statusHex(theme, threshold.status, "-on");
}

/**
 * A plain hex for a threshold in one theme block, for checks and swatches that need a number rather than a theme
 * token. It is the hue override, or that block's mark for a status-only threshold.
 */
export function thresholdHex(threshold: StatusMark | undefined, theme: StatusTheme = "light"): string | undefined {
  if (!threshold) return undefined;
  if (threshold.color !== undefined) return threshold.color;
  return threshold.status === undefined ? undefined : statusHex(theme, threshold.status);
}
