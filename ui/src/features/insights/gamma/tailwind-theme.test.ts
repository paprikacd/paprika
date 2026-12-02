import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

const here = dirname(fileURLToPath(import.meta.url));
const themePath = join(here, "tailwind-theme.css");
const tokensPath = join(here, "gamma-theme.module.css");

const theme = readFileSync(themePath, "utf8");
const tokens = readFileSync(tokensPath, "utf8");

/** Utilities named in the Task 1 interface, mapped to their theme key. */
const UTILITY_KEYS = [
  "--color-gamma-ink",
  "--color-gamma-muted",
  "--color-gamma-bg",
  "--color-gamma-page",
  "--color-gamma-border",
  "--color-gamma-hairline",
  "--color-gamma-accent",
  "--color-gamma-danger",
  "--color-gamma-chart-grid",
  "--color-gamma-chart-axis",
  "--radius-gamma-small",
  "--radius-gamma-control",
  "--radius-gamma-panel",
  "--radius-gamma-pill",
  "--font-gamma-ui",
  "--font-gamma-code",
];

describe("tailwind-theme.css", () => {
  it("has exactly one @theme inline block", () => {
    const blocks = theme.match(/@theme inline\s*\{/g) ?? [];
    expect(blocks).toHaveLength(1);
  });

  it("references only gamma custom properties declared in gamma-theme.module.css", () => {
    const referenced = [...theme.matchAll(/var\((--gamma-[a-z0-9-]+)/g)].map(
      (match) => match[1],
    );
    expect(referenced.length).toBeGreaterThan(0);
    for (const name of new Set(referenced)) {
      expect(tokens, `${name} is not declared`).toMatch(
        new RegExp(`${name}:`),
      );
    }
  });

  it.each(UTILITY_KEYS)("declares %s", (key) => {
    expect(theme).toMatch(new RegExp(`${key}:\\s*var\\(--gamma-`));
  });
});
