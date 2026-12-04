import { ESLint } from "eslint";
import { beforeAll, describe, expect, it } from "vitest";

// The lint guard keeps hover and focus grace out of insights hosts. These fixtures run the repo's own config.
const eslint = new ESLint({ cwd: process.cwd() });
const scheduled = "export const hide = (close: () => void) => setTimeout(close, 180);\n";

async function ruleIdsFor(filePath: string, code: string) {
  const [result] = await eslint.lintText(code, { filePath });
  return result.messages.map(message => message.ruleId);
}

describe("observation timer lint guard", () => {
  // The first lint pays for loading the config and the TypeScript parser.
  beforeAll(() => ruleIdsFor("src/plugins/records.tsx", "export {};\n"), 120_000);
  it.each([
    "src/plugins/records.tsx",
    "src/plugins/new-host.tsx",
    "src/chart-renderers.tsx",
    "src/renderers/stat.tsx",
    "src/fixture-renderers.tsx",
    "src/stat-sparkline.tsx",
    "src/plugins/slo-summary.tsx",
  ])("rejects setTimeout in %s", async filePath => {
    expect(await ruleIdsFor(filePath, scheduled)).toContain("no-restricted-syntax");
  }, 120_000);

  it("rejects window.setTimeout as well", async () => {
    const code = "export const hide = (close: () => void) => window.setTimeout(close, 180);\n";
    expect(await ruleIdsFor("src/plugins/records.tsx", code)).toContain("no-restricted-syntax");
  });

  it.each([
    "src/tooltip-dismiss.ts",
    "src/observation-owner.ts",
  ])("allows setTimeout in the owner itself, %s", async filePath => {
    expect(await ruleIdsFor(filePath, scheduled)).not.toContain("no-restricted-syntax");
  });
});
