import { dirname, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"

// src -> insights -> packages -> ui -> repo
const here = dirname(fileURLToPath(import.meta.url))
const defaultRoot = resolve(here, "..", "..", "..", "..")

function currentRoot(): string {
  return process.env.PAPRIKA_REPO_ROOT || defaultRoot
}

/** The repository root. PAPRIKA_REPO_ROOT overrides the location derived from this file. */
export const repoRoot: string = currentRoot()

/** Resolve a path under the repository root; PAPRIKA_REPO_ROOT is read at call time. */
export function repoPath(...segments: string[]): string {
  return join(currentRoot(), ...segments)
}
