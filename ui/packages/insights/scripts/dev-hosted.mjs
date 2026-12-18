#!/usr/bin/env node
/**
 * Fast, single-process dev-server launcher for hosted/containerized previews.
 * Invokes Vite directly (skipping nested npm workspace shells) on 0.0.0.0:3000
 * with HMR disabled unless overridden via environment variables.
 */
import { spawn } from "node:child_process"
import { existsSync } from "node:fs"
import { dirname, resolve } from "node:path"
import { fileURLToPath } from "node:url"

const pkgDir = resolve(dirname(fileURLToPath(import.meta.url)), "..")
const repoRoot = resolve(pkgDir, "../../..")

const candidates = [
  resolve(pkgDir, "node_modules/vite/bin/vite.js"),
  resolve(repoRoot, "node_modules/vite/bin/vite.js"),
]
const viteBin = candidates.find((candidate) => existsSync(candidate))
if (!viteBin) {
  console.error("[dev-hosted] Could not find vite binary. Checked:", candidates.join(", "))
  process.exit(1)
}

const child = spawn(process.execPath, [viteBin, "--config", resolve(pkgDir, "vite.config.ts")], {
  cwd: pkgDir,
  stdio: "inherit",
  env: {
    ...process.env,
    INSIGHTS_DEV_HOST: process.env.INSIGHTS_DEV_HOST || "0.0.0.0",
    INSIGHTS_DEV_PORT: process.env.INSIGHTS_DEV_PORT || "3000",
    DISABLE_HMR: process.env.DISABLE_HMR ?? "true",
  },
})

for (const signal of ["SIGINT", "SIGTERM"]) {
  process.on(signal, () => {
    if (!child.killed) child.kill(signal)
  })
}

child.on("exit", (code, signal) => {
  if (signal) {
    process.kill(process.pid, signal)
    return
  }
  process.exit(code ?? 0)
})
