import { existsSync } from "node:fs"
import { afterEach, describe, expect, it } from "vitest"
import { repoPath, repoRootDir } from "./contract-paths"

describe("contract-paths", () => {
  const original = process.env.PAPRIKA_REPO_ROOT
  afterEach(() => {
    if (original === undefined) delete process.env.PAPRIKA_REPO_ROOT
    else process.env.PAPRIKA_REPO_ROOT = original
  })

  it("resolves go.mod at the repository root", () => {
    delete process.env.PAPRIKA_REPO_ROOT
    expect(existsSync(repoPath("go.mod"))).toBe(true)
  })

  it("resolves ui/package.json", () => {
    delete process.env.PAPRIKA_REPO_ROOT
    expect(existsSync(repoPath("ui", "package.json"))).toBe(true)
  })

  it("honours PAPRIKA_REPO_ROOT", () => {
    process.env.PAPRIKA_REPO_ROOT = "/x"
    expect(repoPath("a")).toBe("/x/a")
    expect(repoRootDir()).toBe("/x")
  })
})
