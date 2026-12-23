// Temporary, branch claude/one-line-check only: open every page the fixture links to, in a real browser, and keep a picture and what went wrong.
import { mkdir, writeFile } from "node:fs/promises"
import path from "node:path"
import { chromium } from "playwright"

const [base, output] = process.argv.slice(2)
await mkdir(output, { recursive: true })
const seeds = ["/dashboard/", "/dashboard/applications/", "/dashboard/applicationsets/", "/dashboard/map/", "/dashboard/workloads/", "/dashboard/compute/", "/dashboard/compute/providers/", "/dashboard/compute/sandboxes/", "/dashboard/stream/", "/dashboard/clusters/", "/dashboard/repositories/", "/dashboard/templates/", "/dashboard/rollouts/", "/dashboard/release-trains/", "/dashboard/diff/", "/dashboard/pipelines/", "/dashboard/pipelines/runs/", "/dashboard/pipelines/studio/", "/dashboard/pipelines/editor/", "/dashboard/pipelines/actions/", "/dashboard/pipelines/agents/", "/dashboard/pipelines/effects/", ...["", "agents/", "ai-traces/", "atlas/", "memory/", "missions/", "recovery/", "resilience/"].map(p => `/dashboard/pipelines/intelligence/${p}`), "/dashboard/observability/", "/dashboard/agents/", "/dashboard/agents/connect/", "/login/", "/mcp/consent/",
  ...["dashboards", "explore", "logs", "events", "alerts", "workbenches", "providers"].map(p => `/dashboard/insights/?example=1&panel=${p}`)]
// One page per shape: the same route with other names in its query counts once, but every tab, panel and view counts.
const shape = href => {
  const u = new URL(href, base)
  const keep = [...u.searchParams].map(([k, v]) => /^(tab|panel|view|example|runtime|mode|section)$/.test(k) ? `${k}=${v}` : k).sort()
  return u.pathname.replace(/\/?$/, "/") + "?" + keep.join("&")
}
const seen = new Set(), queue = []
const add = href => { const s = shape(href); if (!seen.has(s) && queue.length < 130) { seen.add(s); queue.push(href) } }
seeds.forEach(add)
const browser = await chromium.launch()
const report = []
const looks = [["light", 1440, 900], ["dark", 1440, 900], ["light", 390, 844]]
const contexts = await Promise.all(looks.map(async ([theme, width, height]) => {
  const context = await browser.newContext({ viewport: { width, height }, colorScheme: theme, reducedMotion: "reduce" })
  await context.addInitScript(t => localStorage.setItem("paprika-insights-theme", t), theme)
  return context
}))
async function visit(href, index) {
  await Promise.all(looks.map(async ([theme, width], i) => {
    const page = await contexts[i].newPage()
    const problems = []
    page.on("pageerror", e => problems.push("page error: " + String(e.stack || e.message).slice(0, 400)))
    page.on("console", m => { if (m.type() === "error") problems.push("console: " + m.text().slice(0, 300)) })
    page.on("response", r => { if (r.status() >= 400) problems.push(`${r.status()} ${new URL(r.url()).pathname}`) })
    const file = `${String(index).padStart(3, "0")}-${theme}-${width}.png`
    let facts = {}
    try {
      await page.goto(base + href, { waitUntil: "load", timeout: 30_000 })
      await page.waitForTimeout(2500)
      if (i === 0) for (const next of await page.$$eval("main a[href], nav a[href]", as => as.map(a => a.getAttribute("href")))) if (/^\/(dashboard|login|mcp)/.test(next)) add(next)
      facts = await page.evaluate(() => {
        const shown = e => { const r = e.getBoundingClientRect(), s = getComputedStyle(e); return r.width > 1 && r.height > 1 && s.visibility !== "hidden" && s.opacity !== "0" && r.bottom > 0 }
        const small = [], wide = [], cut = []
        for (const e of document.querySelectorAll("body *")) {
          if (!shown(e) || e.closest("[aria-hidden=true],svg,canvas,.sr-only") || /^Skip to/.test(e.textContent)) continue
          const own = [...e.childNodes].some(n => n.nodeType === 3 && n.data.trim())
          const s = getComputedStyle(e), r = e.getBoundingClientRect(), label = `${e.tagName.toLowerCase()} "${e.textContent.trim().slice(0, 40)}"`
          if (own && parseFloat(s.fontSize) < 11.95) small.push(`${s.fontSize} ${label}`)
          if (own && r.right > innerWidth + 1 && !e.closest("[data-scroll-x],table,pre") ) { let p = e.parentElement, scrolls = false; for (; p && p !== document.body; p = p.parentElement) if (/auto|scroll|hidden|clip/.test(getComputedStyle(p).overflowX)) { scrolls = true; break } if (!scrolls) wide.push(label) }
          if (own && s.overflow !== "visible" && e.scrollHeight > e.clientHeight + 4 && s.overflowY === "hidden" && s.webkitLineClamp === "none") cut.push(label)
        }
        return { h1: [...document.querySelectorAll("h1")].filter(shown).map(h => h.textContent.trim()), overflow: document.documentElement.scrollWidth - innerWidth, small: small.slice(0, 5), wide: wide.slice(0, 5), cut: cut.slice(0, 5), bad: (document.body.innerText.match(/undefined|NaN|\[object [A-Z]\w*\]/g) || []).slice(0, 3), busy: document.querySelectorAll("[aria-busy=true]").length, height: document.documentElement.scrollHeight }
      })
      await page.screenshot({ path: path.join(output, file), fullPage: facts.height < 3200, timeout: 20_000 })
    } catch (e) { problems.push("walk: " + String(e.message).slice(0, 300)) }
    report.push({ index, href, theme, width, file, ...facts, problems: [...new Set(problems)] })
    await page.close()
  }))
}
let next = 0
await Promise.all(Array.from({ length: 4 }, async () => {
  for (let idle = 0; idle < 40;) { if (next >= queue.length) { idle++; await new Promise(r => setTimeout(r, 250)); continue } idle = 0; const i = next++; await visit(queue[i], i) }
}))
await browser.close()
report.sort((a, b) => a.index - b.index || a.width - b.width)
await writeFile(path.join(output, "walk.json"), JSON.stringify(report, null, 1))
const lines = []
const said = new Map()
for (const r of report) {
  const notes = [r.overflow > 0 && `sideways by ${r.overflow}px`, r.h1?.length !== 1 && `h1: ${JSON.stringify(r.h1)}`, r.small?.length && `small: ${r.small.join(" | ")}`, r.wide?.length && `wide: ${r.wide.join(" | ")}`, r.cut?.length && `cut: ${r.cut.join(" | ")}`, r.bad?.length && `text: ${r.bad}`, ...r.problems].filter(Boolean)
  for (const n of notes) said.set(n, [...(said.get(n) ?? []), `${r.index}${r.theme[0]}${r.width === 390 ? "p" : ""}`])
}
lines.push(`${queue.length} pages, ${report.length} pictures, ${report.filter(r => r.busy).length} still loading`)
for (const [n, where] of [...said].sort((a, b) => b[1].length - a[1].length)) lines.push(`${n}  @ ${where.length > 12 ? where.slice(0, 12).join(" ") + ` and ${where.length - 12} more` : where.join(" ")}`)
lines.push("", ...queue.map((h, i) => `${i} ${h}  ${report.find(r => r.index === i)?.h1?.join("/") ?? ""}`))
console.log(lines.join("\n"))
await writeFile(path.join(output, "walk.txt"), lines.join("\n"))
