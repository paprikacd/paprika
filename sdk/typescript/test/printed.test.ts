import { test } from "node:test"
import assert from "node:assert/strict"
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { fileURLToPath, pathToFileURL } from "node:url"

// The fixture the Go printer writes (internal/insights/ascode, print_typescript.go). Each case holds a document as
// JSON and the program the printer writes for it. Running the program through the builders must give the document.
const fixturePath = fileURLToPath(new URL("../../../docs/design/insights/conformance/typescript-printed.json", import.meta.url))
const fixture = JSON.parse(readFileSync(fixturePath, "utf8")) as {
  cases: { name: string; json: unknown; typescript: string }[]
}

// The package's own entry point, which the printed programs import by name.
const indexURL = pathToFileURL(fileURLToPath(new URL("../src/index.ts", import.meta.url))).href

// normalise takes a value through its JSON text, which is what the saved document is.
function normalise(value: unknown): unknown {
  return JSON.parse(JSON.stringify(value))
}

test("the fixture holds cases", () => {
  assert.ok(fixture.cases.length > 0)
})

for (const c of fixture.cases) {
  test(`printed program synthesises to its document: ${c.name}`, async () => {
    const dir = mkdtempSync(join(tmpdir(), "paprika-printed-"))
    try {
      // The printed import names the package; point it at this checkout so the program runs from a temporary directory.
      const program = c.typescript.replace('"@paprika/insights"', JSON.stringify(indexURL))
      const file = join(dir, "program.ts")
      writeFileSync(file, program)
      const module = (await import(pathToFileURL(file).href)) as { default: unknown }
      const value = module.default as { toJSON?: () => unknown } | null | undefined
      const document = typeof value?.toJSON === "function" ? value.toJSON() : value
      assert.deepStrictEqual(normalise(document), normalise(c.json))
    } finally {
      rmSync(dir, { recursive: true, force: true })
    }
  })
}
