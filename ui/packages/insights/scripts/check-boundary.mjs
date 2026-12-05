#!/usr/bin/env node
// The extraction boundary of @paprika/insights-ui (docs/superpowers/specs/2026-12-04-insights-package-design.md):
// the package stands alone as if it lived in its own repository.
//
// - out:  nothing in the package's src/, dev/, embed-sandbox/ or scripts/ imports a path outside the package (the
//         console's @/ alias included). Contract tests (*.contract.test.*) may, through src/contract-paths.ts.
// - in:   nothing elsewhere in the repository imports a path inside the package. Importers use the package name and
//         the entries package.json declares.
// - next: package source does not import Next.
// - env:  package source does not read process.env, apart from tests and src/contract-paths.ts (test infrastructure).
//
// lab/ is the package's own tooling and may import src/ internals; it and node_modules are not scanned.
//
// Usage: node scripts/check-boundary.mjs (from anywhere). PAPRIKA_REPO_ROOT overrides the repository root.
import { existsSync, readdirSync, readFileSync, realpathSync } from "node:fs"
import { basename, dirname, join, relative, resolve, sep } from "node:path"
import { fileURLToPath, pathToFileURL } from "node:url"

const PACKAGE_NAME = "@paprika/insights-ui"
const PUBLIC_ENTRIES = new Set([PACKAGE_NAME, ...["core", "app", "mock", "embed", "testing", "trace"].map((entry) => `${PACKAGE_NAME}/${entry}`)])
// Repository folders that may import the package, relative to the repository root.
const IMPORTER_DIRS = ["ui/src", "ui/e2e", "ui/scripts", "hack", "demo", "landing", "sdk", "internal/api/mcp/ui/src"]
const PACKAGE_DIRS = ["src", "dev", "scripts", "embed-sandbox"]
const SKIPPED_DIRS = new Set(["node_modules", "lab", ".next", "dist"])
const SOURCE_FILE = /\.(?:[cm]?[jt]s|[jt]sx)$/
// Files outside tests that may read the environment, relative to the package.
const ENV_EXEMPT = new Set(["src/contract-paths.ts"])

const SPECIFIER_PATTERNS = [
  // import … from "x", export … from "x" (one or more lines)
  /\b(?:import|export)\s[^;"'`]*?\bfrom\s*(["'])([^"'\n]+)\1/g,
  // import "x"
  /\bimport\s*(["'])([^"'\n]+)\1/g,
  // import("x"), or a template literal: import(`x`)
  /\bimport\s*\(\s*(["'`])([^"'`\n]+)\1\s*[,)]/g,
  // require("x"), or a template literal: require(`x`)
  /\brequire\s*\(\s*(["'`])([^"'`\n]+)\1\s*\)/g,
]

// Drops whole-line // comments and /* … */ comments that open a line, so commented-out code is not read as an import.
// Comment markers inside strings (URLs, globs) are left alone.
function withoutComments(text) {
  return text.replace(/^\s*\/\*[\s\S]*?\*\//gm, "").replace(/^\s*\/\/.*$/gm, "")
}

export function importSpecifiers(text) {
  const code = withoutComments(text)
  const specifiers = new Set()
  for (const pattern of SPECIFIER_PATTERNS)
    for (const match of code.matchAll(pattern)) {
      // A template literal with a substitution is computed at run time, so it cannot be resolved here.
      if (!match[2].includes("${")) specifiers.add(match[2])
    }
  return [...specifiers]
}

function sourceFiles(dir) {
  if (!existsSync(dir)) return []
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name)
    if (entry.isDirectory()) return SKIPPED_DIRS.has(entry.name) ? [] : sourceFiles(path)
    return entry.isFile() && SOURCE_FILE.test(entry.name) ? [path] : []
  })
}

const isInside = (path, dir) => path === dir || path.startsWith(dir + sep)
const isRelative = (specifier) => specifier.startsWith("./") || specifier.startsWith("../") || specifier === "." || specifier === ".."

// The real path of the nearest existing ancestor plus the rest, so a node_modules symlink into the package counts as
// the package and a path that does not exist yet compares on the same footing.
function realPath(path) {
  const absolute = resolve(path)
  if (existsSync(absolute)) return realpathSync(absolute)
  const parent = dirname(absolute)
  return parent === absolute ? absolute : join(realPath(parent), basename(absolute))
}

const target = (file, specifier) => realPath(resolve(dirname(file), specifier))

export function checkBoundary({ repoRoot, packageDir }) {
  const root = realPath(repoRoot)
  const pkg = realPath(packageDir)
  const violations = []
  const report = (file, specifier, rule) => violations.push({ file: relative(root, file).split(sep).join("/"), specifier, rule })

  for (const file of PACKAGE_DIRS.flatMap((dir) => sourceFiles(join(pkg, dir)))) {
    const text = readFileSync(file, "utf8")
    const local = relative(pkg, file).split(sep).join("/")
    const isTest = /\.test\./.test(local)
    for (const specifier of importSpecifiers(text)) {
      if (!/\.contract\.test\./.test(local)) {
        if (specifier.startsWith("@/") || (isRelative(specifier) && !isInside(target(file, specifier), pkg))) report(file, specifier, "out")
      }
      if (local.startsWith("src/") && (specifier === "next" || specifier.startsWith("next/"))) report(file, specifier, "next")
    }
    if (local.startsWith("src/") && !isTest && !ENV_EXEMPT.has(local) && /\bprocess\.env\b/.test(withoutComments(text))) report(file, "process.env", "env")
  }

  for (const file of IMPORTER_DIRS.flatMap((dir) => sourceFiles(join(root, dir)))) {
    if (isInside(file, pkg)) continue
    for (const specifier of importSpecifiers(readFileSync(file, "utf8"))) {
      if (specifier === PACKAGE_NAME || specifier.startsWith(`${PACKAGE_NAME}/`)) {
        if (!PUBLIC_ENTRIES.has(specifier)) report(file, specifier, "in")
      } else if (isRelative(specifier) && isInside(target(file, specifier), pkg)) {
        report(file, specifier, "in")
      }
    }
  }

  violations.sort((a, b) => a.file.localeCompare(b.file) || a.specifier.localeCompare(b.specifier) || a.rule.localeCompare(b.rule))
  return { violations }
}

if (process.argv[1] && import.meta.url === pathToFileURL(realpathSync(process.argv[1])).href) {
  const packageDir = fileURLToPath(new URL("..", import.meta.url))
  const repoRoot = process.env.PAPRIKA_REPO_ROOT || resolve(packageDir, "../../..")
  const { violations } = checkBoundary({ repoRoot, packageDir })
  for (const { file, specifier, rule } of violations) console.log(`${file}: ${specifier} (${rule})`)
  console.log(`${violations.length} violation${violations.length === 1 ? "" : "s"}`)
  process.exitCode = violations.length ? 1 : 0
}
