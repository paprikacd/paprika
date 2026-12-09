import { dirname, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"

// src -> insights -> packages -> ui -> repo
const here = dirname(fileURLToPath(import.meta.url))
const defaultRoot = resolve(here, "..", "..", "..", "..")

/** The repository root. PAPRIKA_REPO_ROOT overrides the location derived from this file; it is read at call time. */
export function repoRootDir(): string {
  return process.env.PAPRIKA_REPO_ROOT || defaultRoot
}

/** Resolve a path under the repository root; PAPRIKA_REPO_ROOT is read at call time. */
export function repoPath(...segments: string[]): string {
  return join(repoRootDir(), ...segments)
}
