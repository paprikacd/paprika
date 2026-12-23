// Temporary, branch claude/one-line-check only. Job logs of these runners do not reach GitHub, so say what failed in annotations.
// node e2e/look-say.mjs <title> <log> <suites|specs|plain> [most]
import { readFileSync, existsSync } from "node:fs"
const [title, file, kind, most = "9"] = process.argv.slice(2)
if (!existsSync(file)) process.exit(0)
const text = readFileSync(file, "utf8").replace(/\u001b\[[0-9;?]*[A-Za-z]/g, "").replace(/\r/g, "\n")
const size = 3600
const blocks = []
const pack = parts => { let now = ""; for (const p of parts) { const b = p.slice(0, size); if (now && now.length + b.length + 2 > size) { blocks.push(now); now = "" } now += (now ? "\n\n" : "") + b } if (now) blocks.push(now) }
if (kind === "suites") {
  const last = new Map()
  for (const part of text.split(/\n(?=== e2e\/)/).slice(1)) { const [, name] = part.match(/^== (\S+)/) ?? []; if (name) last.set(name, part.split(/\n  \[(?:passed|failed|flaky|timed out)\]/)[0]) }
  const summary = text.slice(text.lastIndexOf("Insights suite summary"))
  const failed = new Set([...summary.matchAll(/^ {2}(?:failed|timed out|flaky)\s+\S+ s\s+(\S+)/gm)].map(m => m[1]))
  pack([summary.split("\n").filter(l => !/^ {2}passed/.test(l)).join("\n"), ...[...last].filter(([n]) => !failed.size || failed.has(n)).map(([, p]) => {
    const lines = p.split("\n").filter(l => l.trim() && !/node_modules|node:internal|^\s+at .*\(node:/.test(l))
    const at = lines.findIndex((l, i) => i && /(Error\b.*:|Timeout \d+ms|not ok)/.test(l))
    const passed = lines.filter(l => /^(PASS|ok) /.test(l))
    return [lines[0], `(${passed.length} passed before it) ${passed.at(-1)?.slice(0, 160) ?? ""}`, ...(at < 0 ? lines.slice(-22) : lines.slice(at, at + 24)), ...lines.filter(l => /e2e\/insights[^ ]*mjs:\d+/.test(l)).slice(0, 3)].map(l => l.slice(0, 300)).join("\n").slice(0, 1750)
  })])
} else if (kind === "specs") {
  const failures = text.split(/\n(?=  \d+\) )/).slice(1)
  const seen = new Set()
  const tail = text.split("\n").filter(l => /^\s+(\d+ (failed|passed|flaky|skipped|did not run)|\[chromium)/.test(l)).slice(-60).join("\n")
  pack([tail, ...failures.map(f => f.split(/\n\s+(?:Retry #1|attachment #1|Error Context)/)[0]).filter(f => { const k = f.split("\n")[0]; return !seen.has(k) && seen.add(k) }).map(f => f.split("\n").filter(l => l.trim()).slice(0, 40).join("\n").slice(0, 1750))])
} else pack(text.split("\n").reduce((all, l) => { const x = all.at(-1); if (x && x.length + l.length < 1700) all[all.length - 1] = x + "\n" + l; else all.push(l.slice(0, 1700)); return all }, []))
const enc = s => s.replace(/%/g, "%25").replace(/\r/g, "%0D").replace(/\n/g, "%0A")
blocks.slice(0, +most).forEach((b, i) => console.log(`::${["notice", "warning", "error"][Math.floor(i / 10)]} title=${title} ${i + 1} of ${blocks.length}::${enc(b)}`))
