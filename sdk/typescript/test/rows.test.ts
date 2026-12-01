import { test } from "node:test"
import assert from "node:assert/strict"
import { readFileSync } from "node:fs"
import { fileURLToPath } from "node:url"
import { compileRows } from "../src/rows.ts"

// The shared fixture that the Go compiler's test also reads.
const fixturePath = fileURLToPath(new URL("../../../docs/design/insights/conformance/rows.json", import.meta.url))
const fixture = JSON.parse(readFileSync(fixturePath, "utf8")) as {
  cases: { name: string; source: unknown; document?: unknown; refused?: string }[]
}

test("the fixture holds cases", () => {
  assert.ok(fixture.cases.length > 0)
})

for (const c of fixture.cases) {
  test(`rows fixture: ${c.name}`, () => {
    if (c.refused !== undefined) {
      assert.throws(() => compileRows(c.source), (error: unknown) => {
        assert.ok(error instanceof Error)
        assert.ok(error.message.includes(c.refused as string), `message ${JSON.stringify(error.message)} lacks ${JSON.stringify(c.refused)}`)
        return true
      })
      return
    }
    assert.notEqual(c.document, undefined, "a case needs either a document or a refused text")
    // Key order is part of the contract, so compare the serialised text rather than deep-equal.
    assert.equal(JSON.stringify(compileRows(c.source)), JSON.stringify(c.document))
  })
}

test("a source without rows is returned as it is", () => {
  const source = { schemaVersion: 1, id: "plain", widgets: [{ id: "a", span: 3, h: 9 }] }
  assert.equal(compileRows(source), source)
})

test("a source that is not an object is returned as it is", () => {
  assert.deepEqual(compileRows([1, 2.5, "x"]), [1, 2.5, "x"])
  assert.equal(compileRows(null), null)
})

test("compileRows does not change its source", () => {
  const source = {
    schemaVersion: 1,
    id: "d",
    rows: [{ h: 2, widgets: [{ id: "a", span: 6, h: 3 }, { id: "b" }] }],
  }
  const before = JSON.stringify(source)
  compileRows(source)
  assert.equal(JSON.stringify(source), before)
})
