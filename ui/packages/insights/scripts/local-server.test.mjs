import assert from "node:assert/strict"
import { spawn } from "node:child_process"
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs"
import { createServer } from "node:http"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { test } from "node:test"
import { answers, assertPortFree, listeningPids, resolveChromiumLaunchOptions, waitForServer } from "./local-server.mjs"

const MISSING = "paprika-no-such-lsof"

function freePort() {
  return new Promise((settle) => {
    const server = createServer().listen(0, "127.0.0.1", () => {
      const { port } = server.address()
      server.close(() => settle(port))
    })
  })
}

test("listeningPids is null when lsof is missing, so callers fall back to HTTP alone", () => {
  assert.equal(listeningPids(1, MISSING), null)
})

test("answers tells a serving port from a closed one", async () => {
  const server = createServer((_, response) => response.end("ok")).listen(0, "127.0.0.1")
  await new Promise((settle) => server.once("listening", settle))
  const { port } = server.address()
  try {
    assert.equal(await answers(`http://127.0.0.1:${port}/`), true)
    await assert.rejects(assertPortFree(port, `http://127.0.0.1:${port}/`, MISSING), /already in use/)
  } finally {
    await new Promise((settle) => server.close(settle))
  }
  assert.equal(await answers(`http://127.0.0.1:${port}/`, 500), false)
  await assertPortFree(port, `http://127.0.0.1:${port}/`, MISSING)
})

test("waitForServer waits for HTTP, then confirms the LISTEN pid where lsof exists, and reports when it cannot", async () => {
  const port = await freePort()
  const url = `http://127.0.0.1:${port}/`
  const script = `setTimeout(() => require("node:http").createServer((_, r) => r.end("ok")).listen(${port}, "127.0.0.1"), 300)`
  for (const lsof of ["lsof", MISSING]) {
    const server = spawn(process.execPath, ["-e", script], { stdio: "ignore" })
    try {
      const line = await waitForServer({ url, port, server, log: () => "", timeoutMs: 20_000, lsof })
      if (lsof === MISSING) assert.match(line, /lsof not found/)
      else if (listeningPids(port) !== null) assert.match(line, new RegExp(`LISTEN pid ${server.pid}\\b`))
    } finally {
      server.kill("SIGTERM")
      await new Promise((settle) => server.once("exit", settle))
    }
  }
})

test("waitForServer fails fast when the server exits before it answers", async () => {
  const port = await freePort()
  const server = spawn(process.execPath, ["-e", "process.exit(3)"], { stdio: "ignore" })
  await assert.rejects(
    waitForServer({ url: `http://127.0.0.1:${port}/`, port, server, log: () => "boom log", timeoutMs: 20_000, name: "The test server" }),
    /The test server did not start:\nboom log/,
  )
})

test("resolveChromiumLaunchOptions prefers explicit env, then default binary, then container headless shell", () => {
  const dir = mkdtempSync(join(tmpdir(), "paprika-chromium-"))
  try {
    const existingDefault = join(dir, "chrome")
    writeFileSync(existingDefault, "")
    const shellDir = join(dir, "browsers", "chrome-headless-shell-linux64")
    mkdirSync(shellDir, { recursive: true })
    const shellBin = join(shellDir, "chrome-headless-shell")
    writeFileSync(shellBin, "")

    assert.deepEqual(
      resolveChromiumLaunchOptions(existingDefault, { PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH: "/custom/chromium" }),
      { executablePath: "/custom/chromium" },
    )
    assert.deepEqual(resolveChromiumLaunchOptions(existingDefault, { PLAYWRIGHT_BROWSERS_PATH: join(dir, "browsers") }), {})
    assert.deepEqual(
      resolveChromiumLaunchOptions(join(dir, "missing"), { PLAYWRIGHT_BROWSERS_PATH: join(dir, "browsers") }),
      { executablePath: shellBin },
    )
    assert.deepEqual(resolveChromiumLaunchOptions(join(dir, "missing"), {}), {})
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})
