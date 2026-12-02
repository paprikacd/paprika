import { test } from "node:test"
import assert from "node:assert/strict"
import { readFileSync } from "node:fs"
import { generateCommand, generateTypes, outputFile, readSchemas } from "../scripts/generate-types.mjs"

// A minimal set of schemas with one keyword the generator does not know, to check that it refuses it.
function minimalSchemas(extra: Record<string, unknown>) {
  const dashboard = { type: "object", properties: { id: { type: "string" } }, required: ["id"], additionalProperties: false, ...extra }
  return {
    dashboard,
    savedQuery: { type: "object", properties: {}, additionalProperties: false },
    pluginConfigs: { $defs: {} },
  }
}

test("the generated types file is the generator's current output", () => {
  const generated = generateTypes(readSchemas())
  const committed = readFileSync(outputFile, "utf8")
  assert.equal(
    committed,
    generated,
    `src/types.generated.ts is stale; rewrite it with: cd sdk/typescript && ${generateCommand}`,
  )
})

test("the generator is deterministic", () => {
  const schemas = readSchemas()
  assert.equal(generateTypes(schemas), generateTypes(schemas))
})

test("the generated file uses no any and names the widget, layout and plugin config types", () => {
  const text = generateTypes(readSchemas())
  const code = text.split("\n").filter((line: string) =>!/^\s*(\/\*\*|\*|\/\/)/.test(line)).join("\n")
  assert.doesNotMatch(code, /:\s*any\b|\bany\[\]|<any>/)
  for (const name of ["export interface Dashboard", "export interface Widget", "export interface Layout", "export interface SavedQuery", "export interface PluginConfigs"]) {
    assert.ok(text.includes(name), `missing ${name}`)
  }
  assert.ok(text.includes('"connection-map": ConnectionMapConfig'))
})

test("the widget type is the union of the literal widget types", () => {
  const text = generateTypes(readSchemas())
  assert.ok(text.includes('type: "timeseries" | "bar" | "stat" | "table" | "traces" | "heatmap" | "plugin"'))
  assert.ok(text.includes("layout: Layout"))
})

test("a keyword the generator does not know fails and names the keyword and its pointer", () => {
  const schemas = minimalSchemas({ properties: { id: { type: "string", multipleOf: 2 } } })
  assert.throws(() => generateTypes(schemas), /unsupported JSON Schema keyword "multipleOf" at \/properties\/id/)
})

test("a keyword in a plugin config is refused with its pointer", () => {
  const schemas = minimalSchemas({})
  schemas.pluginConfigs = { $defs: { pie: { type: "object", properties: {}, dependentRequired: {} } } } as never
  assert.throws(() => generateTypes(schemas), /"dependentRequired" at \/\$defs\/pie/)
})
