#!/usr/bin/env node
// postinstall: applies patches/ when this package is installed on its own (a copy outside the workspace). Inside the
// ui/ workspace, react-grid-layout is hoisted to ui/node_modules, which ui's own postinstall patches, so this skips.
import { spawnSync } from "node:child_process"
import { existsSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"

const root = join(dirname(fileURLToPath(import.meta.url)), "..")
if (!existsSync(join(root, "node_modules", "react-grid-layout"))) process.exit(0)

const bin = join(root, "node_modules", "patch-package", "index.js")
const result = spawnSync(process.execPath, [bin, "--patch-dir", "patches", "--error-on-fail"], { cwd: root, stdio: "inherit" })
process.exit(result.status ?? 1)
