// The accent tone of a stat tile: the tile is painted with its band's colour, and its text needs an ink measured against
// the colour that is actually painted in the active theme, not a fallback.
import { readableTextColor } from "./appearance";
import { thresholdHex, thresholdInkHex, thresholdPaint, type StatusMark } from "./status";

const HEX = /^#[0-9a-f]{6}$/i;
const VAR_FALLBACK = /,\s*(#[0-9a-f]{6})\s*\)\s*$/i;
/** The tile colour when there is no band and no widget colour. */
export const STAT_ACCENT_DEFAULT = "#0e7490";

export type StatAccent = {
  /** The CSS paint: a status token (resolved per theme by CSS) or a hex. */
  paint: string;
  /** The hex the paint resolves to in the theme, which the ink is measured against. */
  surface: string;
  /** Text on the tile: the status's on-fill ink for a status mark, otherwise white, Gamma ink or black, whichever reads. */
  ink: string;
  /** The colour the gradient fades towards. It moves away from the ink, so contrast only grows across the tile. */
  shade: string;
  /** The tile's background. */
  background: string;
};

/** An accent stat's paint and ink for its matched band (or the widget colour) in one theme. */
export function statAccent(band: StatusMark | undefined, color: string | undefined, theme: "light" | "dark"): StatAccent {
  const paint = thresholdPaint(band) ?? color ?? STAT_ACCENT_DEFAULT;
  const colorHex = color && HEX.test(color) ? color : VAR_FALLBACK.exec(color ?? "")?.[1];
  const surface = thresholdHex(band, theme) ?? colorHex ?? STAT_ACCENT_DEFAULT;
  const ink = thresholdInkHex(band, theme) ?? readableTextColor(surface);
  const shade = ink === "#ffffff" ? "#000000" : "#ffffff";
  return { paint, surface, ink, shade, background: `linear-gradient(155deg, ${paint} 0%, color-mix(in srgb, ${paint} 86%, ${shade}) 100%)` };
}
