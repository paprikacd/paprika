import assert from "node:assert/strict"
import { test } from "node:test"
import ts from "typescript"
import { chartFiles } from "./export-charts.mjs"

test("the portable chart graph needs no Insights workspace, Vite plugins or CSS loader", () => {
  const files = chartFiles()
  const manifest = JSON.parse(files.get("package.json"))
  for (const entry of Object.values(manifest.exports)) assert.ok(files.has(entry.slice(2)))
  assert.ok(files.has("event-ticks.tsx"))
  assert.ok(files.has("chart-kit/sampling.ts"))
  assert.ok(files.has("chart-kit/windows.ts"))
  assert.ok(files.has("chart-kit/window-state.ts"))
  assert.deepEqual(Object.keys(manifest.peerDependencies), ["react"])
  assert.equal(manifest.peerDependenciesMeta.react.optional, true)
  assert.equal(manifest.sideEffects, false)
})

test("bundlers that skip the host JSX config for node_modules need no global React", () => {
  for (const [fileName, source] of chartFiles()) {
    if (!fileName.endsWith(".tsx")) continue
    const { outputText } = ts.transpileModule(source, {
      fileName, compilerOptions: { jsx: ts.JsxEmit.React, module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
    })
    assert.doesNotMatch(outputText, /\bReact\.createElement\(/, fileName)
  }
})
