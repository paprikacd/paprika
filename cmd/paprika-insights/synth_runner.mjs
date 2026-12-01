// synth_runner.mjs runs one Paprika Insights TypeScript source and writes what it exports as JSON.
// It is embedded in paprika-insights and started as: node synth_runner.mjs SOURCE RESULT.
//
// The result is a file, not standard output, so anything the source prints stays on the
// standard output and standard error that the command passes through. The result is one of:
//   {"items": [document, ...]}                     the documents, each a plain JSON object
//   {"error": message, "kind": "export"}          the default export is not a document
//   {"error": message, "kind": "throw", "at": line} the source threw; at names its stack line
import { writeFileSync } from "node:fs"
import { pathToFileURL } from "node:url"

const [, , sourcePath, resultPath] = process.argv
const sourceURL = pathToFileURL(sourcePath).href
const advice = "export a Dashboard, a document, a saved query or a bundle"

// exportError is a default export that is not a document. It is reported as such, not as a throw.
class ExportError extends Error {}

function resolve(value) {
  if (value !== null && (typeof value === "object" || typeof value === "function") && typeof value.toJSON === "function") {
    return value.toJSON()
  }
  return value
}

function describe(value) {
  if (value === undefined) return "undefined"
  if (value === null) return "null"
  if (Array.isArray(value)) return "an array"
  if (typeof value === "object") return "an object"
  return `a ${typeof value}`
}

function isDocument(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value)
}

// documentsOf reads the default export as a list of documents. An array is flattened one level,
// and each value is taken through toJSON first.
function documentsOf(exported) {
  const top = resolve(exported)
  const list = Array.isArray(top) ? top : [top]
  const items = []
  list.forEach((element) => {
    const value = resolve(element)
    const parts = Array.isArray(value) ? value.map(resolve) : [value]
    for (const part of parts) {
      if (!isDocument(part)) {
        const where = Array.isArray(top) ? `an item of the default export is ${describe(part)}` : `the default export is ${describe(part)}`
        throw new ExportError(`${where}: ${advice}`)
      }
      items.push(part)
    }
  })
  if (items.length === 0) {
    throw new ExportError(`the default export holds no documents: ${advice}`)
  }
  return items
}

// stackLine is the first line of the error's stack that names the source file.
function stackLine(error) {
  const lines = String(error?.stack ?? "").split("\n")
  const line = lines.find((text) => text.includes(sourceURL) || text.includes(sourcePath))
  return line === undefined ? "" : line.trim()
}

function messageOf(error) {
  return error instanceof Error ? error.message : String(error)
}

function report(result) {
  writeFileSync(resultPath, JSON.stringify(result))
}

try {
  const module = await import(sourceURL)
  report({ items: documentsOf(module.default) })
} catch (error) {
  if (error instanceof ExportError) {
    report({ error: error.message, kind: "export" })
  } else {
    report({ error: messageOf(error), kind: "throw", at: stackLine(error) })
  }
}
