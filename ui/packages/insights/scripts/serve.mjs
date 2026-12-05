#!/usr/bin/env node
// Starts a dev or preview server and, once its URL answers, prints it and the LISTEN line from lsof (where lsof
// exists), so whoever tests against it can confirm the pid is this server and not a stale one. The servers use Vite's
// strictPort, so an occupied port fails the start instead of moving.
//
// Usage: node scripts/serve.mjs <port> <command> [args...]
// Example: node scripts/serve.mjs 4317 npx vite
import { spawn } from "node:child_process"
import { answers, assertPortFree, listenLine, lsofAvailable } from "./local-server.mjs"

const [portArg, command, ...args] = process.argv.slice(2)
const port = Number(portArg)
if (!Number.isInteger(port) || !command) {
  console.error("usage: node scripts/serve.mjs <port> <command> [args...]")
  process.exit(2)
}
const url = `http://localhost:${port}/`

try {
  await assertPortFree(port, url)
} catch (error) {
  console.error(`${error.message}\n${listenLine(port)}`)
  process.exit(1)
}

const child = spawn(command, args, { stdio: "inherit" })
const deadline = Date.now() + 120_000
let polling = false
const poll = setInterval(async () => {
  if (polling) return
  polling = true
  const ready = await answers(url)
  polling = false
  if (ready) {
    clearInterval(poll)
    console.log(`\nServing ${url}`)
    if (lsofAvailable()) console.log(`LISTEN (lsof -nP -iTCP:${port} -sTCP:LISTEN):\n${listenLine(port)}\n`)
    else console.log("lsof not found: confirm the server's pid another way before testing against it.\n")
  } else if (Date.now() > deadline) {
    clearInterval(poll)
    console.error(`Nothing answers at ${url} after 120 s.`)
  }
}, 500)

for (const signal of ["SIGINT", "SIGTERM"]) process.on(signal, () => child.kill(signal))
child.on("error", (error) => {
  // The command could not start (not found, not executable): say so and exit, rather than wait for a port.
  clearInterval(poll)
  console.error(`Could not start ${command}: ${error.message}`)
  process.exit(1)
})
child.on("exit", (code, signal) => {
  clearInterval(poll)
  process.exit(code ?? (signal ? 1 : 0))
})
