// Shared by the local server scripts (serve.mjs, dev-check.mjs, embed-check.mjs). Readiness is an HTTP answer, which
// works everywhere. Where lsof exists, the LISTEN pid is also checked against the process the script started, so a
// stale server squatting on the port cannot pass for it; where lsof is missing, that check is skipped and said so.
import { execFileSync, spawnSync } from "node:child_process"
import { existsSync } from "node:fs"
import { join } from "node:path"

const sleep = (ms) => new Promise((settle) => setTimeout(settle, ms))

/** Resolves the vite binary from the package, ui/ workspace, or repo root node_modules. */
export function resolveViteBin(packageRoot) {
  for (const candidate of [
    join(packageRoot, "node_modules", ".bin", "vite"),
    join(packageRoot, "..", "..", "node_modules", ".bin", "vite"),
    join(packageRoot, "..", "..", "..", "node_modules", ".bin", "vite"),
  ]) {
    if (existsSync(candidate)) return candidate
  }
  return "vite"
}

/**
 * Resolves Chromium launch options for Playwright checks. Prefers PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH when set,
 * otherwise Playwright's default binary when present, falling back to a pre-installed headless shell under
 * PLAYWRIGHT_BROWSERS_PATH in container environments.
 */
export function resolveChromiumLaunchOptions(defaultExecutablePath, env = process.env) {
  const explicit = env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH?.trim()
  if (explicit) return { executablePath: explicit }
  if (defaultExecutablePath && existsSync(defaultExecutablePath)) return {}
  const browsersPath = env.PLAYWRIGHT_BROWSERS_PATH?.trim()
  if (browsersPath) {
    const headlessShell = join(browsersPath, "chrome-headless-shell-linux64", "chrome-headless-shell")
    if (existsSync(headlessShell)) return { executablePath: headlessShell }
  }
  return {}
}

/** Whether `command` (lsof) can run here. */
export function lsofAvailable(command = "lsof") {
  const result = spawnSync(command, ["-v"], { stdio: "ignore" })
  return !(result.error && result.error.code === "ENOENT")
}

/** The pids listening on `port`, or null when lsof is not available. */
export function listeningPids(port, command = "lsof") {
  if (!lsofAvailable(command)) return null
  try {
    return execFileSync(command, ["-nP", `-iTCP:${port}`, "-sTCP:LISTEN", "-t"], { encoding: "utf8" }).trim().split("\n").filter(Boolean)
  } catch {
    // lsof exits 1 when nothing listens.
    return []
  }
}

/** lsof's LISTEN lines for `port`, or "" when nothing listens or lsof is not available. */
export function listenLine(port, command = "lsof") {
  if (!lsofAvailable(command)) return ""
  try {
    return execFileSync(command, ["-nP", `-iTCP:${port}`, "-sTCP:LISTEN"], { encoding: "utf8" }).trim()
  } catch {
    return ""
  }
}

/** Whether `url` answers HTTP at all (any status) within `timeoutMs`. */
export async function answers(url, timeoutMs = 2_000) {
  try {
    const response = await fetch(url, { signal: AbortSignal.timeout(timeoutMs) })
    await response.body?.cancel()
    return true
  } catch {
    return false
  }
}

/** `pid` and its descendants. */
export function ownPids(pid) {
  try {
    const children = execFileSync("pgrep", ["-P", String(pid)], { encoding: "utf8" }).trim().split("\n").filter(Boolean)
    return [String(pid), ...children.flatMap((child) => ownPids(child))]
  } catch {
    return [String(pid)]
  }
}

/** Rejects when something already holds `port`: lsof's LISTEN pids where lsof exists, and any HTTP answer on `url`. */
export async function assertPortFree(port, url, command = "lsof") {
  const pids = listeningPids(port, command)
  if (pids?.length) throw new Error(`Port ${port} is already in use (pid ${pids.join(", ")}). Stop that process first.`)
  if (await answers(url, 1_000)) throw new Error(`Port ${port} is already in use (${url} answers). Stop that process first.`)
}

/**
 * Waits until `url` answers HTTP, then, where lsof exists, checks that every LISTEN pid on `port` is `server` or one of
 * its descendants. Rejects when `server` exits first or `timeoutMs` passes. Returns a line describing what was checked.
 */
export async function waitForServer({ url, port, server, log, timeoutMs, lsof = "lsof", name = "The server" }) {
  const deadline = Date.now() + timeoutMs
  while (!(await answers(url))) {
    if (server.exitCode !== null || server.signalCode !== null) throw new Error(`${name} did not start:\n${log()}`)
    if (Date.now() > deadline) throw new Error(`${name} did not answer at ${url} within ${Math.round(timeoutMs / 1000)} s:\n${log()}`)
    await sleep(250)
  }
  const pids = listeningPids(port, lsof)
  if (pids === null) return `${url} answers (lsof not found, so the LISTEN pid is not checked)`
  const own = ownPids(server.pid)
  if (!pids.length || !pids.every((pid) => own.includes(pid)))
    throw new Error(`Port ${port} is held by ${pids.join(", ") || "nothing lsof can see"}, not this script's server ${server.pid}`)
  return `${url} (LISTEN pid ${pids.join(", ")}, started by this script)`
}
