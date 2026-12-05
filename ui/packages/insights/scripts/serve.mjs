#!/usr/bin/env node
// Starts a dev or preview server and, once its port listens, prints the URL and the LISTEN line from lsof, so whoever
// tests against it can confirm the pid is this server and not a stale one. The servers use Vite's strictPort, so an
// occupied port fails the start instead of moving.
//
// Usage: node scripts/serve.mjs <port> <command> [args...]
// Example: node scripts/serve.mjs 4317 npx vite
import { execFileSync, spawn } from "node:child_process"

const [portArg, command, ...args] = process.argv.slice(2)
const port = Number(portArg)
if (!Number.isInteger(port) || !command) {
  console.error("usage: node scripts/serve.mjs <port> <command> [args...]")
  process.exit(2)
}

function listenLine() {
  try {
    return execFileSync("lsof", ["-nP", `-iTCP:${port}`, "-sTCP:LISTEN"], { encoding: "utf8" }).trim()
  } catch {
    // lsof exits 1 when nothing listens (and is missing on some systems).
    return ""
  }
}

const occupied = listenLine()
if (occupied) {
  console.error(`Port ${port} is already in use. Stop that process first:\n${occupied}`)
  process.exit(1)
}

const child = spawn(command, args, { stdio: "inherit" })
const deadline = Date.now() + 120_000
const poll = setInterval(() => {
  const line = listenLine()
  if (line) {
    clearInterval(poll)
    console.log(`\nServing http://localhost:${port}/`)
    console.log(`LISTEN (lsof -nP -iTCP:${port} -sTCP:LISTEN):\n${line}\n`)
  } else if (Date.now() > deadline) {
    clearInterval(poll)
    console.error(`Nothing listens on ${port} after 120 s.`)
  }
}, 500)

for (const signal of ["SIGINT", "SIGTERM"]) process.on(signal, () => child.kill(signal))
child.on("exit", (code, signal) => {
  clearInterval(poll)
  process.exit(code ?? (signal ? 1 : 0))
})
