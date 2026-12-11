// Generates src/types.generated.ts from the published Insights JSON Schemas.
//
// Run from sdk/typescript: node scripts/generate-types.mjs
//
// The generator reads dashboard.schema.json, saved-query.schema.json and
// widget-plugin-configs.schema.json from docs/design/insights. It understands
// the keywords those files use and throws, naming the keyword and its JSON
// pointer, on any other keyword, so a schema change cannot slip past it
// unnoticed. Where a construct has no precise TypeScript form (the conditional
// rules on a widget, for example), the type is the broader one and the doc
// comment says what the server additionally checks.

import { readFileSync, writeFileSync } from "node:fs"
import { dirname, resolve } from "node:path"
import { fileURLToPath } from "node:url"

const packageRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..")

export const schemaDirectory = resolve(packageRoot, "../../docs/design/insights")
export const outputFile = resolve(packageRoot, "src/types.generated.ts")
export const generateCommand = "node scripts/generate-types.mjs"

const schemaFiles = {
  dashboard: "dashboard.schema.json",
  savedQuery: "saved-query.schema.json",
  pluginConfigs: "widget-plugin-configs.schema.json",
}

// Keywords the generator turns into types.
const TYPED_KEYWORDS = new Set([
  "type", "properties", "required", "additionalProperties", "items", "prefixItems", "enum", "const",
  "anyOf", "oneOf", "allOf", "if", "then", "else", "$ref", "$defs",
])
// Annotations that do not change the type.
const ANNOTATION_KEYWORDS = new Set(["$schema", "$id", "$comment", "title", "description", "examples", "default", "x-dataKind"])
// Constraints a TypeScript type cannot state; the server checks them.
const CONSTRAINT_KEYWORDS = new Set([
  "propertyNames", "format", "pattern", "minLength", "maxLength", "minimum", "maximum", "minItems", "maxItems",
])
const KNOWN_KEYWORDS = new Set([...TYPED_KEYWORDS, ...ANNOTATION_KEYWORDS, ...CONSTRAINT_KEYWORDS])

// Definitions that are any JSON value. They are typed unknown rather than expanded, because they refer to themselves.
const OPAQUE_DEFINITIONS = new Set(["dashboard#/$defs/__schema0"])

// Named declarations, keyed by "<schema label>#<pointer>".
const FIXED_NAMES = new Map([
  ["dashboard#", "Dashboard"],
  ["dashboard#/properties/widgets/items", "Widget"],
  ["dashboard#/properties/widgets/items/properties/layout", "Layout"],
  ["dashboard#/properties/widgets/items/properties/options", "WidgetOptions"],
  ["savedQuery#", "SavedQuery"],
])

export function readSchemas(directory = schemaDirectory) {
  const schemas = {}
  for (const [label, file] of Object.entries(schemaFiles)) {
    schemas[label] = JSON.parse(readFileSync(resolve(directory, file), "utf8"))
  }
  return schemas
}

function escapePointer(segment) {
  return segment.replaceAll("~", "~0").replaceAll("/", "~1")
}

function unescapePointer(segment) {
  return segment.replaceAll("~1", "/").replaceAll("~0", "~")
}

function isSchemaObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value)
}

// checkKeywords throws on the first keyword the generator does not know, naming the file and the pointer.
function checkKeywords(node, pointer, file) {
  if (!isSchemaObject(node)) return
  for (const key of Object.keys(node)) {
    if (!KNOWN_KEYWORDS.has(key)) {
      throw new Error(`unsupported JSON Schema keyword "${key}" at ${pointer || "/"} of ${file}`)
    }
  }
  const visit = (sub, at) => checkKeywords(sub, at, file)
  for (const [name, sub] of Object.entries(node.properties ?? {})) {
    visit(sub, `${pointer}/properties/${escapePointer(name)}`)
  }
  for (const [name, sub] of Object.entries(node.$defs ?? {})) {
    visit(sub, `${pointer}/$defs/${escapePointer(name)}`)
  }
  if (isSchemaObject(node.items)) visit(node.items, `${pointer}/items`)
  if (Array.isArray(node.prefixItems)) {
    node.prefixItems.forEach((sub, i) => visit(sub, `${pointer}/prefixItems/${i}`))
  }
  if (isSchemaObject(node.additionalProperties)) visit(node.additionalProperties, `${pointer}/additionalProperties`)
  for (const key of ["anyOf", "oneOf", "allOf"]) {
    ;(node[key] ?? []).forEach((sub, i) => visit(sub, `${pointer}/${key}/${i}`))
  }
  for (const key of ["if", "then", "else"]) {
    if (isSchemaObject(node[key])) visit(node[key], `${pointer}/${key}`)
  }
}

function literal(value) {
  return JSON.stringify(value)
}

function propertyName(name) {
  return /^[A-Za-z_$][A-Za-z0-9_$]*$/.test(name) ? name : JSON.stringify(name)
}

function pascal(id) {
  return id
    .split(/[^A-Za-z0-9]+/)
    .filter(Boolean)
    .map((part) => part[0].toUpperCase() + part.slice(1))
    .join("")
}

// A subschema that contributes to a type rather than only constraining it.
function isTyped(node) {
  return isSchemaObject(node) && ["type", "const", "enum", "$ref", "properties", "items", "prefixItems", "anyOf", "oneOf"].some((k) => k in node)
}

// notesOf lists the rules at a node that the type does not express.
function notesOf(node, pointer) {
  const notes = []
  if (!isSchemaObject(node)) return notes
  if (node.if !== undefined) notes.push(`the condition at ${pointer}`)
  for (const [i, entry] of (node.allOf ?? []).entries()) {
    if (!isSchemaObject(entry) || !("if" in entry)) {
      throw new Error(`unsupported allOf entry without an if at ${pointer}/allOf/${i}`)
    }
    notes.push(`the rule at ${pointer}/allOf/${i}`)
  }
  for (const key of ["anyOf", "oneOf"]) {
    ;(node[key] ?? []).forEach((member, i) => {
      if (!isTyped(member)) notes.push(`the alternatives at ${pointer}/${key}/${i}`)
    })
  }
  return notes
}

function docComment(node, pointer, indent) {
  const text = []
  if (isSchemaObject(node) && typeof node.description === "string") {
    text.push(...node.description.split("\n"))
  }
  const notes = notesOf(node, pointer)
  if (notes.length > 0) {
    if (text.length > 0) text.push("")
    text.push(`Checked by the server and not expressed here: ${notes.join("; ")}.`)
  }
  if (text.length === 0) return ""
  const pad = " ".repeat(indent)
  const lines = text.map((line) => `${pad} * ${line.replaceAll("*/", "*\\/")}`.trimEnd())
  return [`${pad}/**`, ...lines, `${pad} */`].map((line) => `${line}\n`).join("")
}

class Generator {
  constructor(schemas) {
    this.roots = { ...schemas }
    this.names = new Map(FIXED_NAMES)
    this.stack = new Set()
    for (const id of Object.keys(schemas.pluginConfigs.$defs ?? {})) {
      const name = `${pascal(id)}Config`
      this.names.set(`pluginConfigs#/$defs/${escapePointer(id)}`, name)
    }
    const seen = new Set()
    for (const name of this.names.values()) {
      if (seen.has(name)) throw new Error(`two schema declarations are named ${name}`)
      seen.add(name)
    }
  }

  nodeAt(label, pointer) {
    let node = this.roots[label]
    for (const segment of pointer.split("/").slice(1)) {
      node = node?.[unescapePointer(segment)]
    }
    if (node === undefined) throw new Error(`no schema at ${label}${pointer}`)
    return node
  }

  typeOf(node, label, pointer, indent) {
    if (node === undefined || node === true || (isSchemaObject(node) && Object.keys(node).length === 0)) {
      return "unknown"
    }
    if (node === false) return "never"
    const named = this.names.get(`${label}#${pointer}`)
    if (named) return named
    if ("const" in node) return literal(node.const)
    if (Array.isArray(node.enum)) return node.enum.map(literal).join(" | ")
    if (node.$ref !== undefined) return this.refType(node.$ref, label, pointer, indent)

    const base = this.baseType(node, label, pointer, indent)
    const alternatives = []
    for (const key of ["anyOf", "oneOf"]) {
      ;(node[key] ?? []).forEach((member, i) => {
        if (isTyped(member)) alternatives.push(this.typeOf(member, label, `${pointer}/${key}/${i}`, indent))
      })
    }
    const union = [...new Set(alternatives)].join(" | ")
    if (base && union) return `${base} & (${union})`
    return union || base || "unknown"
  }

  refType(ref, label, pointer, indent) {
    const match = /^#\/\$defs\/([^/]+)$/.exec(ref)
    if (!match) throw new Error(`unsupported $ref "${ref}" at ${label}${pointer}`)
    const definition = unescapePointer(match[1])
    const key = `${label}#/$defs/${definition}`
    if (OPAQUE_DEFINITIONS.has(key)) return "unknown"
    const named = this.names.get(key)
    if (named) return named
    if (this.stack.has(key)) throw new Error(`recursive $ref ${ref} at ${label}${pointer} is not supported`)
    const target = this.roots[label].$defs?.[definition]
    if (target === undefined) throw new Error(`no definition for ${ref} at ${label}${pointer}`)
    this.stack.add(key)
    try {
      return this.typeOf(target, label, `/$defs/${escapePointer(definition)}`, indent)
    } finally {
      this.stack.delete(key)
    }
  }

  baseType(node, label, pointer, indent) {
    const at = `${label}${pointer}`
    switch (node.type) {
      case "string":
        return "string"
      case "number":
      case "integer":
        return "number"
      case "boolean":
        return "boolean"
      case "null":
        return "null"
      case "array": {
        if (Array.isArray(node.prefixItems)) {
          const tuple = node.prefixItems.map((sub, i) => this.typeOf(sub, label, `${pointer}/prefixItems/${i}`, indent))
          return `[${tuple.join(", ")}]`
        }
        if (node.items === undefined) return "unknown[]"
        if (Array.isArray(node.items)) throw new Error(`tuple items are not supported at ${at}`)
        const item = this.typeOf(node.items, label, `${pointer}/items`, indent)
        return /[|&]/.test(item) ? `(${item})[]` : `${item}[]`
      }
      case "object":
        return this.objectType(node, label, pointer, indent)
      case undefined:
        if (node.items !== undefined) return this.baseType({ ...node, type: "array" }, label, pointer, indent)
        if (node.properties !== undefined || node.additionalProperties !== undefined) {
          return this.objectType(node, label, pointer, indent)
        }
        return null
      default:
        throw new Error(`unsupported type "${node.type}" at ${at}`)
    }
  }

  // objectType returns a literal type for an object: a body when it has properties, a Record otherwise.
  objectType(node, label, pointer, indent) {
    const properties = node.properties ?? {}
    const names = Object.keys(properties)
    if (names.length === 0) {
      const extra = node.additionalProperties
      if (extra === false) return "Record<string, never>"
      if (extra === undefined || extra === true) return "Record<string, unknown>"
      return `Record<string, ${this.typeOf(extra, label, `${pointer}/additionalProperties`, indent)}>`
    }
    return this.body(node, label, pointer, indent)
  }

  // body renders an object with properties as a braced member list.
  body(node, label, pointer, indent) {
    const required = new Set(node.required ?? [])
    const pad = " ".repeat(indent + 2)
    const lines = []
    for (const name of Object.keys(node.properties)) {
      const sub = node.properties[name]
      const subPointer = `${pointer}/properties/${escapePointer(name)}`
      const optional = required.has(name) ? "" : "?"
      lines.push(
        `${docComment(sub, subPointer, indent + 2)}${pad}${propertyName(name)}${optional}: ${this.typeOf(sub, label, subPointer, indent + 2)}`,
      )
    }
    if (node.additionalProperties === undefined || node.additionalProperties === true || isSchemaObject(node.additionalProperties)) {
      lines.push(`${pad}[key: string]: unknown`)
    }
    return `{\n${lines.join("\n")}\n${" ".repeat(indent)}}`
  }

  declarations() {
    const out = []
    const fixed = [
      ["dashboard", "", "Dashboard"],
      ["dashboard", "/properties/widgets/items", "Widget"],
      ["dashboard", "/properties/widgets/items/properties/layout", "Layout"],
      ["dashboard", "/properties/widgets/items/properties/options", "WidgetOptions"],
      ["savedQuery", "", "SavedQuery"],
    ]
    for (const [label, pointer, name] of fixed) {
      out.push(this.declare(label, pointer, name))
    }
    for (const id of Object.keys(this.roots.pluginConfigs.$defs ?? {})) {
      const pointer = `/$defs/${escapePointer(id)}`
      out.push(this.declare("pluginConfigs", pointer, this.names.get(`pluginConfigs#${pointer}`)))
    }
    const pluginLines = Object.keys(this.roots.pluginConfigs.$defs ?? {}).map(
      (id) => `  ${propertyName(id)}: ${this.names.get(`pluginConfigs#/$defs/${escapePointer(id)}`)}`,
    )
    out.push(`export interface PluginConfigs {\n${pluginLines.join("\n")}\n}`)
    return out
  }

  declare(label, pointer, name) {
    const node = this.nodeAt(label, pointer)
    const doc = docComment(node, pointer, 0)
    if (isSchemaObject(node.properties)) {
      return `${doc}export interface ${name} ${this.body(node, label, pointer, 0)}`
    }
    return `${doc}export type ${name} = ${this.typeOf(node, label, pointer, 0)}`
  }
}

// generateTypes returns the text of src/types.generated.ts for the given parsed schemas.
export function generateTypes(schemas) {
  for (const [label, file] of Object.entries(schemaFiles)) {
    checkKeywords(schemas[label], "", file)
  }
  const header = [
    "// Code generated by scripts/generate-types.mjs from dashboard.schema.json,",
    "// saved-query.schema.json and widget-plugin-configs.schema.json. Do not edit.",
    `// Regenerate with: ${generateCommand} (from sdk/typescript).`,
  ].join("\n")
  const declarations = new Generator(schemas).declarations()
  return `${header}\n\n${declarations.join("\n\n")}\n`
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  writeFileSync(outputFile, generateTypes(readSchemas()))
}
