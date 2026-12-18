import { chartMarkColor } from "./chart-kit/contrast";
import { NAMED_PALETTES } from "./series-palette";
import { describe, expect, it } from "vitest";
import {
  contrastRatio,
  readableTextColor,
  widgetTextColor,
} from "./appearance";

describe("widget appearance contrast", () => {
  it("adapts low-contrast palette marks and keeps readable colours on each surface", () => {
    for (const paper of ["#ffffff", "#edf0f3", "#262b36", "#18191a", "#808080"]) {
      for (const hue of Object.values(NAMED_PALETTES).flat()) {
        const ink = chartMarkColor(hue, paper);
        expect(contrastRatio(ink, paper)).toBeGreaterThanOrEqual(3);
        if (contrastRatio(hue, paper) >= 3) expect(ink).toBe(hue);
      }
    }
  });

  it("uses WCAG relative luminance for black, white and the Gamma muted token", () => {
    expect(contrastRatio("#000000", "#ffffff")).toBeCloseTo(21);
    expect(contrastRatio("#ffffff", "#000000")).toBeCloseTo(21);
    expect(contrastRatio("#626e65", "#626e65")).toBeCloseTo(1);
    for (const surface of ["#ffffff", "#fafaf7", "#f1f2ed"])
      expect(contrastRatio("#626e65", surface)).toBeGreaterThanOrEqual(4.5);
  });

  it("keeps default labels legible on dark and light custom backgrounds", () => {
    expect(readableTextColor("#102030")).toBe("#ffffff");
    expect(readableTextColor("#fafaf7")).toBe("#27332e");
    expect(
      contrastRatio(readableTextColor("#808080"), "#808080"),
    ).toBeGreaterThanOrEqual(4.5);
    expect(
      contrastRatio(readableTextColor("#102030"), "#102030"),
    ).toBeGreaterThan(4.5);
  });

  it("falls back to black or white on a mid-tone where neither white nor Gamma ink reaches 4.5:1", () => {
    // #808080 gives about 3.95:1 with white and 3.6:1 with Gamma ink; black reaches 5.3:1.
    expect(readableTextColor("#808080")).toBe("#000000");
    expect(contrastRatio(readableTextColor("#808080"), "#808080")).toBeGreaterThanOrEqual(4.5);
    for (const background of ["#7a7a7a", "#8a8f94", "#d94f45", "#4c8466", "#3d8fd9", "#c08a28"])
      expect(contrastRatio(readableTextColor(background), background)).toBeGreaterThanOrEqual(4.5);
  });

  it("keeps the paprika-charts colour when it already meets 4.5:1", () => {
    // paprika-charts prefers white text on accent fills, then Gamma ink; both are kept whenever they pass.
    expect(readableTextColor("#1f6f4a")).toBe("#ffffff");
    expect(contrastRatio("#ffffff", "#1f6f4a")).toBeGreaterThanOrEqual(4.5);
    expect(readableTextColor("#e8c547")).toBe("#27332e");
    expect(contrastRatio("#27332e", "#e8c547")).toBeGreaterThanOrEqual(4.5);
  });

  it("never rewrites an explicit color choice and leaves the uncustomized theme in control", () => {
    expect(widgetTextColor()).toBeUndefined();
    expect(widgetTextColor({ background: "#102030" })).toBe("#ffffff");
    expect(
      widgetTextColor({ background: "#102030", textColor: "#102030" }),
    ).toBe("#102030");
  });
});
