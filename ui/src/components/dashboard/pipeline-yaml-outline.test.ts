import { describe, expect, it } from "vitest"

import { outlinePipelineYaml } from "./pipeline-yaml-outline"
import { STARTER_PIPELINE_YAML } from "./pipeline-yaml-editor"

describe("outlinePipelineYaml", () => {
  it("finds the starter's steps, their lines and what they wait for", () => {
    const steps = outlinePipelineYaml(STARTER_PIPELINE_YAML)
    expect(steps.map((step) => [step.name, step.after])).toEqual([
      ["checkout", []],
      ["lint", ["checkout"]],
      ["test", ["checkout"]],
      ["package", ["lint", "test"]],
    ])
    const lines = STARTER_PIPELINE_YAML.split("\n")
    for (const step of steps) expect(lines[step.line]).toContain(`name: ${step.name}`)
    // An output has a name too, and is not a step.
    expect(steps.map((step) => step.name)).not.toContain("release-notes")
  })

  it("reads a list written on one line, and stops where the steps stop", () => {
    const steps = outlinePipelineYaml(
      'spec:\n  steps:\n  - name: "a"\n  - image: x\n    name: b\n    dependsOn: ["a"]\n  other:\n  - name: c\n',
    )
    expect(steps).toEqual([
      { name: "a", line: 2, lastLine: 2, after: [] },
      { name: "b", line: 3, lastLine: 5, after: ["a"] },
    ])
  })

  it("does not take a step from inside a script", () => {
    const steps = outlinePipelineYaml(
      "steps:\n  - name: a\n    script: |\n      cat <<EOF\n      - name: fake\n      EOF\n  - name: b\n",
    )
    expect(steps.map((step) => step.name)).toEqual(["a", "b"])
  })

  it("gives nothing for text without steps", () => {
    expect(outlinePipelineYaml("")).toEqual([])
    expect(outlinePipelineYaml("steps:\nkind: Pipeline")).toEqual([])
  })
})
