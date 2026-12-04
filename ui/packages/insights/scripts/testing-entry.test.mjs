import assert from "node:assert/strict"
import { spawnSync } from "node:child_process"
import { test } from "node:test"
import { fileURLToPath } from "node:url"

// Repository tooling (ui/e2e, hack/*, demo/insights-gallery) loads the ./testing entry with plain Node type stripping,
// not through a bundler. A value export whose module graph reaches a .tsx file, a stylesheet, a JSON import without
// an attribute, an extensionless relative import or non-erasable TypeScript breaks every one of them.
test("the ./testing entry loads under plain Node type stripping", () => {
  const entry = fileURLToPath(new URL("../src/testing.ts", import.meta.url))
  const script = `const m = await import(${JSON.stringify(entry)}); console.log(JSON.stringify(Object.keys(m).sort()))`
  const result = spawnSync(process.execPath, ["--input-type=module", "-e", script], { encoding: "utf8" })
  assert.equal(result.status, 0, result.stderr)
  const names = JSON.parse(result.stdout.trim().split("\n").at(-1))
  for (const name of ["applyDashboardPatch", "validateDashboardPatch", "mergePatch", "queryStep", "DEFAULT_TARGET_POINTS", "compileSloQuery", "chartFixtures", "chartFixtureCollections", "referenceDashboards", "referenceDashboardBundles", "resultForReferenceQuery", "kubernetesFixture", "KUBERNETES_PLUGIN_IDS"])
    assert.ok(names.includes(name), `./testing exports ${name}`)
})

test("the package name resolves ./testing to the real path, where Node strips types", () => {
  // ui/node_modules/@paprika/insights-ui is the workspace symlink. Node resolves it to ui/packages/insights, which is
  // not under node_modules, so type stripping is allowed. --preserve-symlinks would keep the node_modules path and fail.
  const ui = fileURLToPath(new URL("../../../", import.meta.url))
  const script = `const m = await import("@paprika/insights-ui/testing"); console.log(import.meta.resolve("@paprika/insights-ui/testing"), typeof m.queryStep)`
  const result = spawnSync(process.execPath, ["--input-type=module", "-e", script], { cwd: ui, encoding: "utf8" })
  assert.equal(result.status, 0, result.stderr)
  assert.match(result.stdout, /\/ui\/packages\/insights\/src\/testing\.ts function/)
})
