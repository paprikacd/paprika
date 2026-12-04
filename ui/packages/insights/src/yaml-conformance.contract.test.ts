import { readFileSync, writeFileSync } from "node:fs"
import { stringify } from "yaml"
import { afterAll, describe, expect, it } from "vitest"
import { parseYamlValue } from "./schema"
import { repoPath } from "./contract-paths"

// vitest runs from ui/, so the shared fixtures sit one level up.
const fixturePath = repoPath("docs/design/insights/conformance/yaml.json")
const printedPath = repoPath("docs/design/insights/conformance/yaml-printed.json")

type Case = { name: string; yaml: string; json?: unknown; refused?: boolean }
const fixture = JSON.parse(readFileSync(fixturePath, "utf8")) as { cases: Case[] }

describe("YAML conformance (console reader is the reference)", () => {
  for (const item of fixture.cases) {
    it(item.name, () => {
      if (item.refused) expect(() => parseYamlValue(item.yaml)).toThrow()
      else expect(parseYamlValue(item.yaml)).toEqual(item.json)
    })
  }
})

// Each printed case holds the Go printer's YAML (goYaml) and the console's own
// stringify with lineWidth 0 (consoleYaml). UPDATE_CONFORMANCE=1 rewrites consoleYaml.
type PrintedCase = { name: string; json: unknown; goYaml: string; consoleYaml: string }
type PrintedFile = { $comment: string; cases: PrintedCase[] }
const printed = JSON.parse(readFileSync(printedPath, "utf8")) as PrintedFile
const updating = process.env.UPDATE_CONFORMANCE === "1"

describe("printed YAML conformance", () => {
  afterAll(() => {
    if (updating) writeFileSync(printedPath, `${JSON.stringify(printed, null, 2)}\n`)
  })

  for (const item of printed.cases) {
    it(item.name, () => {
      if (updating) {
        item.consoleYaml = stringify(item.json, { lineWidth: 0 })
        return
      }
      expect(parseYamlValue(item.goYaml)).toEqual(item.json)
      expect(stringify(item.json, { lineWidth: 0 })).toEqual(item.consoleYaml)
      expect(parseYamlValue(item.consoleYaml)).toEqual(item.json)
    })
  }
})
