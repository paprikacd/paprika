// Walks the compiled console against a running stack, without a browser: opens the dashboard, follows its links, and
// reports every page with a failed request, a thrown error, an unreadable value or a control without a name.
//   node e2e/walk-console.mjs [http://127.0.0.1:3100] [--phone] [--theme dark] [--per-route 2] [--json report.json]
// Run from ui/. Start the stack with `task local:dev`. It exits non-zero when a page has a problem.
import { spawn } from "node:child_process"
import { readFileSync, writeFileSync } from "node:fs"
import { cpus } from "node:os"
import { fileURLToPath } from "node:url"
import { parseArgs } from "node:util"

const { values, positionals } = parseArgs({
  allowPositionals: true,
  options: { phone: { type: "boolean" }, theme: { type: "string", default: "light" }, "per-route": { type: "string", default: "2" }, json: { type: "string" }, start: { type: "string", multiple: true } },
})
const origin = new URL(positionals[0] ?? "http://127.0.0.1:3100").origin
if (!/^(127\.0\.0\.1|localhost|\[::1\])$/.test(new URL(origin).hostname)) throw new Error("walk-console only opens a stack on this machine")
const perRoute = Number(values["per-route"])
const options = { theme: values.theme, ...(values.phone ? { width: 390, height: 844 } : {}) }
const pageScript = fileURLToPath(new URL("walk-page.mjs", import.meta.url))

// The application page keeps most of its sections behind five names, so they are read from the page's own list.
const sections = [...readFileSync(new URL("../src/app/dashboard/application/application-tabs.tsx", import.meta.url), "utf8").matchAll(/\{ id: "(\w+)", label:/g)].map((match) => match[1]).slice(1)

// Two addresses are the same kind of page when only the names in them differ.
const kindOf = (address) => {
  const { pathname, searchParams } = new URL(address, origin)
  return `${pathname}?${[...searchParams].map(([key, value]) => (/^(tab|panel|view|section|kind|mode)$/.test(key) ? `${key}=${value}` : key)).sort().join("&")}`
}

function openPage({ address, press }) {
  return new Promise((resolve) => {
    const child = spawn(process.execPath, [pageScript, origin + address, JSON.stringify({ ...options, steps: press ? [press] : [] })], { stdio: ["ignore", "pipe", "pipe"] })
    let out = "", err = ""
    child.stdout.on("data", (data) => { out += data })
    child.stderr.on("data", (data) => { err = (err + data).slice(-600) })
    const timer = setTimeout(() => child.kill("SIGKILL"), 45_000)
    child.on("close", () => {
      clearTimeout(timer)
      try { resolve({ address, press, ...JSON.parse(out.trim().split("\n").at(-1)) }) } catch { resolve({ address, press, errors: [`the page did not finish: ${err.trim() || "no output"}`], failures: [], suspicious: [], unnamed: [], duplicateIds: [], badReferences: [], links: [], tabs: [], length: 0 }) }
    })
  })
}

const starts = values.start ?? ["/dashboard/"]
const queue = starts.map((address) => ({ address }))
const seen = new Set(starts)
const tabbed = new Set()
const kinds = new Map()
const reports = []
async function worker(state) {
  for (;;) {
    const next = queue.shift()
    if (!next) { if (!state.busy) return; await new Promise((resolve) => setTimeout(resolve, 100)); continue }
    state.busy++
    const report = await openPage(next)
    state.busy--
    reports.push(report)
    for (const link of report.links) {
      if (seen.has(link) || !link.startsWith("/dashboard/")) continue
      seen.add(link)
      const kind = kindOf(link)
      const count = kinds.get(kind) ?? 0
      if (count >= perRoute) continue
      kinds.set(kind, count + 1)
      queue.push({ address: link })
    }
    // Press each tab once for every kind of page, on a fresh copy of it. A count in a tab's name may have changed by then.
    const kind = kindOf(next.address)
    if (next.press || tabbed.has(kind)) continue
    tabbed.add(kind)
    if (/^\/dashboard\/application\/\?/.test(next.address) && !/[?&]tab=/.test(next.address)) for (const section of sections) { const address = `${next.address}&tab=${section}`; if (!seen.has(address)) queue.push({ address }); seen.add(address) }
    if (!/[?&]tab=/.test(next.address)) for (const tab of report.tabs.slice(1)) queue.push({ address: next.address, press: tab.replace(/\s*\d+$/, "") })
  }
}
const state = { busy: 0 }
await Promise.all(Array.from({ length: Math.max(2, cpus().length) }, () => worker(state)))

const problemsOf = (report) => [
  ...(report.settled === false ? ["still loading after 15 s"] : []),
  ...(report.length < 20 ? ["the page is empty"] : []),
  ...(report.headings !== undefined && report.headings !== 1 && !/[?&]embed=/.test(report.address) ? [`${report.headings} main headings`] : []),
  ...report.errors, ...report.failures,
  ...report.suspicious.map((value) => `unreadable value: ${value}`),
  ...(report.skippedLevels ?? []).map((value) => `skipped heading level: ${value}`),
  ...report.unnamed.map((value) => `control without a name: ${value}`),
  ...report.duplicateIds.map((value) => `repeated id: ${value}`),
  ...report.badReferences.map((value) => `points at nothing: ${value}`),
]
const nameOf = (report) => report.address + (report.press ? `  > ${report.press}` : "")
reports.sort((a, b) => nameOf(a).localeCompare(nameOf(b)))
let bad = 0
for (const report of reports) {
  const problems = problemsOf(report)
  if (problems.length) bad++
  console.log(`${problems.length ? "FAIL" : "ok  "} ${nameOf(report)}  ${report.heading ?? ""}`)
  for (const problem of problems) console.log(`       ${problem}`)
}
if (values.json) writeFileSync(values.json, JSON.stringify(reports, null, 1))
console.log(`\n${reports.length} pages, ${bad} with a problem`)
process.exit(bad ? 1 : 0)
