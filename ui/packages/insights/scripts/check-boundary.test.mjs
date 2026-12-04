import assert from "node:assert/strict"
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { dirname, join } from "node:path"
import { test } from "node:test"
import { checkBoundary } from "./check-boundary.mjs"

// Statements are built from parts so this file's own text holds no import the scanner would read.
const importFrom = (specifier) => `import { x } ${"from"} ${JSON.stringify(specifier)}\nexport const y = x\n`
const dynamicImport = (specifier) => `export const load = () => ${"import"}(${JSON.stringify(specifier)})\n`
const requireOf = (specifier) => `const m = ${"require"}(${JSON.stringify(specifier)})\nmodule.exports = m\n`
// A template literal with no substitution is a static specifier too.
const tick = "`"
const templateImport = (specifier) => `export const load = () => ${"import"}(${tick}${specifier}${tick})\n`
const templateRequire = (specifier) => `const m = ${"require"}(${tick}${specifier}${tick})\nmodule.exports = m\n`

// Writes a fixture repository (path → text) and returns the violations checkBoundary reports for it.
function violationsFor(files) {
  const repoRoot = mkdtempSync(join(tmpdir(), "insights-boundary-"))
  try {
    for (const [path, text] of Object.entries(files)) {
      mkdirSync(dirname(join(repoRoot, path)), { recursive: true })
      writeFileSync(join(repoRoot, path), text)
    }
    return checkBoundary({ repoRoot, packageDir: join(repoRoot, "ui/packages/insights") }).violations
  } finally {
    rmSync(repoRoot, { recursive: true, force: true })
  }
}

test("out: a package module importing a path outside the package is reported", () => {
  assert.deepEqual(violationsFor({ "ui/packages/insights/src/a.ts": importFrom("../../../src/lib/clipboard") }), [
    { file: "ui/packages/insights/src/a.ts", specifier: "../../../src/lib/clipboard", rule: "out" },
  ])
})

test("out: the console's @/ alias is an import out of the package", () => {
  assert.deepEqual(violationsFor({ "ui/packages/insights/src/b.ts": importFrom("@/gen/paprika/insights/v1/checks_pb") }), [
    { file: "ui/packages/insights/src/b.ts", specifier: "@/gen/paprika/insights/v1/checks_pb", rule: "out" },
  ])
})

test("out: package scripts and the dev host are checked too, dynamic imports and require included", () => {
  assert.deepEqual(
    violationsFor({
      "ui/packages/insights/scripts/s.mjs": dynamicImport("../../../../hack/x.mjs"),
      "ui/packages/insights/dev/d.cjs": requireOf("../../../src/y"),
    }),
    [
      { file: "ui/packages/insights/dev/d.cjs", specifier: "../../../src/y", rule: "out" },
      { file: "ui/packages/insights/scripts/s.mjs", specifier: "../../../../hack/x.mjs", rule: "out" },
    ],
  )
})

test("out exemption: a contract test may import repository files", () => {
  assert.deepEqual(violationsFor({ "ui/packages/insights/src/c.contract.test.ts": dynamicImport("../../../../demo/insights-gallery/dashboards.mjs") }), [])
})

test("out exemption: imports inside the package and bare package imports are fine", () => {
  assert.deepEqual(
    violationsFor({
      "ui/packages/insights/src/a.ts": importFrom("./gen/paprika/insights/v1/checks_pb"),
      "ui/packages/insights/src/shell/b.ts": importFrom("../schema") + importFrom("zod"),
    }),
    [],
  )
})

test("in: a console module importing a package path is reported", () => {
  assert.deepEqual(violationsFor({ "ui/src/lib/a.ts": importFrom("../../packages/insights/src/drilldown") }), [
    { file: "ui/src/lib/a.ts", specifier: "../../packages/insights/src/drilldown", rule: "in" },
  ])
})

test("in: a deep subpath of the package name is reported", () => {
  assert.deepEqual(violationsFor({ "ui/e2e/a.mjs": importFrom("@paprika/insights-ui/src/schema.ts") }), [
    { file: "ui/e2e/a.mjs", specifier: "@paprika/insights-ui/src/schema.ts", rule: "in" },
  ])
})

test("in: repository tooling outside ui is checked too", () => {
  assert.deepEqual(
    violationsFor({
      "hack/insights-patch/apply.mjs": importFrom("../../ui/packages/insights/src/dashboard-patch.ts"),
      "demo/insights-gallery/dashboards.mjs": dynamicImport("../../ui/packages/insights/src/slo.ts"),
    }),
    [
      { file: "demo/insights-gallery/dashboards.mjs", specifier: "../../ui/packages/insights/src/slo.ts", rule: "in" },
      { file: "hack/insights-patch/apply.mjs", specifier: "../../ui/packages/insights/src/dashboard-patch.ts", rule: "in" },
    ],
  )
})

test("in exemption: the console may import the package name and its declared entries", () => {
  assert.deepEqual(
    violationsFor({
      "ui/src/lib/a.test.ts": importFrom("@paprika/insights-ui/testing"),
      "ui/src/app/page.tsx": importFrom("@paprika/insights-ui/core") + dynamicImport("@paprika/insights-ui/app"),
      "ui/e2e/b.mjs": importFrom("@paprika/insights-ui") + importFrom("@paprika/insights-ui/mock") + importFrom("@paprika/insights-ui/embed"),
    }),
    [],
  )
})

test("next: a Next import in package source is reported", () => {
  assert.deepEqual(violationsFor({ "ui/packages/insights/src/link.tsx": importFrom("next/link") + importFrom("next") }), [
    { file: "ui/packages/insights/src/link.tsx", specifier: "next", rule: "next" },
    { file: "ui/packages/insights/src/link.tsx", specifier: "next/link", rule: "next" },
  ])
})

test("env: process.env in package source is reported", () => {
  assert.deepEqual(violationsFor({ "ui/packages/insights/src/theme.ts": "export const home = process.env.NEXT_PUBLIC_HOME\n" }), [
    { file: "ui/packages/insights/src/theme.ts", specifier: "process.env", rule: "env" },
  ])
})

test("env exemption: tests and the contract path resolver may read the environment", () => {
  assert.deepEqual(
    violationsFor({
      "ui/packages/insights/src/theme.test.ts": "process.env.TZ = 'UTC'\n",
      "ui/packages/insights/src/contract-paths.ts": "export const root = () => process.env.PAPRIKA_REPO_ROOT\n",
    }),
    [],
  )
})

test("lab exemption: the lab may import package source and reach out of the package", () => {
  assert.deepEqual(
    violationsFor({
      "ui/packages/insights/lab/src/a.tsx": importFrom("../../src/schema"),
      "ui/packages/insights/lab/tests/b.test.ts": importFrom("../../../../../landing/index.html"),
      "ui/packages/insights/lab/src/c.ts": "export const host = process.env.WIDGET_LAB_HOST\n",
    }),
    [],
  )
})

test("node_modules is skipped", () => {
  assert.deepEqual(
    violationsFor({
      "ui/packages/insights/node_modules/x/index.js": requireOf("../../../../src/lib/a"),
      "ui/src/node_modules/y/index.js": requireOf("../../../packages/insights/src/schema"),
    }),
    [],
  )
})

test("an import in a comment is not an import", () => {
  assert.deepEqual(
    violationsFor({ "ui/src/lib/a.ts": `// ${importFrom("../../packages/insights/src/x").split("\n")[0]}\n/*\n ${requireOf("../../packages/insights/src/y").split("\n")[0]}\n*/\n` }),
    [],
  )
})

test("in: a template-literal import() reaching into the package is reported", () => {
  assert.deepEqual(violationsFor({ "hack/x/a.mjs": templateImport("../../ui/packages/insights/src/e.ts") }), [
    { file: "hack/x/a.mjs", specifier: "../../ui/packages/insights/src/e.ts", rule: "in" },
  ])
})

test("in: a template-literal require() reaching into the package is reported", () => {
  assert.deepEqual(violationsFor({ "ui/e2e/b.cjs": templateRequire("../packages/insights/src/f") }), [
    { file: "ui/e2e/b.cjs", specifier: "../packages/insights/src/f", rule: "in" },
  ])
})

test("a template literal with a substitution cannot be resolved statically and is not reported", () => {
  const dollar = "$"
  assert.deepEqual(
    violationsFor({
      "ui/e2e/c.mjs": templateImport(`../packages/insights/src/${dollar}{name}.ts`),
      "ui/packages/insights/src/d.ts": templateRequire(`../../../src/${dollar}{name}`),
    }),
    [],
  )
})
