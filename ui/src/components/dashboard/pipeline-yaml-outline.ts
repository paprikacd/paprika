/** A step as it stands in the text: its name, its lines, and what it waits for. */
export interface OutlineStep {
  name: string
  /** Counted from 0. */
  line: number
  lastLine: number
  after: string[]
}

const unquote = (value: string) => value.trim().replace(/^(["'])(.*)\1$/, "$2")
const indentOf = (line: string) => line.length - line.trimStart().length

/**
 * Finds the steps in a pipeline while it is being typed. It only reads what it
 * needs to draw them, so half-written YAML still gives a drawing; whether the
 * manifest is right is for the server to say.
 */
export function outlinePipelineYaml(yaml: string): OutlineStep[] {
  const lines = yaml.split("\n")
  const start = lines.findIndex((line) => /^\s*steps:\s*(#.*)?$/.test(line))
  if (start < 0) return []
  const steps: OutlineStep[] = []
  let itemIndent = -1
  let listIndent = -1
  let inList = false
  let blockIndent = -1

  for (let index = start + 1; index < lines.length; index++) {
    const line = lines[index]
    if (!line.trim() || line.trimStart().startsWith("#")) continue
    const indent = indentOf(line)
    const text = line.trim()
    // The body of a script may hold anything, "- name:" included.
    if (blockIndent >= 0) {
      if (indent > blockIndent) {
        steps[steps.length - 1].lastLine = index
        continue
      }
      blockIndent = -1
    }
    if (itemIndent < 0) {
      if (!text.startsWith("- ")) break
      itemIndent = indent
    }
    if (indent < itemIndent || (indent === itemIndent && !text.startsWith("- "))) break

    if (indent === itemIndent) {
      steps.push({ name: "", line: index, lastLine: index, after: [] })
      inList = false
    }
    const step = steps[steps.length - 1]
    step.lastLine = index
    const field = indent === itemIndent ? text.slice(2).trim() : text
    const fieldIndent = indent === itemIndent ? indent + 2 : indent
    if (inList && field.startsWith("- ") && indent >= listIndent) {
      step.after.push(unquote(field.slice(2)))
      continue
    }
    inList = false
    const [, key, value] = /^([\w-]+):\s*(.*)$/.exec(field) ?? []
    if (!key || fieldIndent !== itemIndent + 2) continue
    if (/^[|>][-+\d]*$/.test(value)) blockIndent = fieldIndent
    if (key === "name") step.name = unquote(value)
    if (key === "depends" || key === "dependsOn") {
      if (value.startsWith("[")) {
        step.after = value.replace(/^\[|\].*$/g, "").split(",").map(unquote).filter(Boolean)
      } else if (!value) {
        inList = true
        listIndent = fieldIndent
      }
    }
  }
  return steps.filter((step) => step.name)
}
