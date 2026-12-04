// @vitest-environment node
import { readdirSync, readFileSync } from "node:fs"
import { basename, matchesGlob, relative } from "node:path"
import { fileURLToPath } from "node:url"
import { describe, expect, it } from "vitest"

// package.json "sideEffects" names the files that do have side effects, so every other file may be skipped when none
// of its exports is used. Only the two entry barrels are meant to be skippable: a host that imports one name from
// ./core (the console's sign-out imports deleteInsightsSnapshots on every page) must not load the client and schema
// behind the other names. Every other module, CSS included, keeps its side effects, so a registration or stylesheet
// import is never dropped.
const root = fileURLToPath(new URL("..", import.meta.url))
const patterns = (JSON.parse(readFileSync(`${root}/package.json`, "utf8")) as { sideEffects: string[] }).sideEffects

// Bundlers match a pattern without a slash against the file name, and a pattern with one against the package path.
const hasSideEffects = (path: string) =>
  patterns.some((pattern) => (pattern.includes("/") ? matchesGlob(`./${path}`, pattern) : matchesGlob(basename(path), pattern)))

function sourceFiles(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) =>
    entry.isDirectory() ? sourceFiles(`${dir}/${entry.name}`) : [relative(root, `${dir}/${entry.name}`)],
  )
}

describe("package sideEffects", () => {
  it("lets a bundler skip only the entry barrels", () => {
    const skippable = sourceFiles(`${root}/src`).filter((path) => !hasSideEffects(path))
    expect(skippable.sort()).toEqual(["src/core.ts", "src/index.ts"])
  })

  it("keeps the entry barrels free of side effects", () => {
    for (const entry of ["src/core.ts", "src/index.ts"]) {
      const code = readFileSync(`${root}/${entry}`, "utf8").replace(/\/\/.*$/gm, "").replace(/\/\*[\s\S]*?\*\//g, "")
      // Re-exports only: a statement other than `export … from` would run when the barrel is skipped.
      for (const statement of code.split(/(?<=["'])\s*\n(?=\S)/).map((part) => part.trim()).filter(Boolean))
        expect(statement, entry).toMatch(/^export\s[\s\S]*\sfrom\s+["'][^"']+["']$/)
    }
  })
})
