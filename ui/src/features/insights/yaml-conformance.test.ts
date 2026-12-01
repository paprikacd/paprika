import { readFileSync } from "node:fs"
import { describe, expect, it } from "vitest"
import { parseYamlValue } from "./schema"

// vitest runs from ui/, so the shared fixtures sit one level up.
const fixturePath = "../docs/design/insights/conformance/yaml.json"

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
