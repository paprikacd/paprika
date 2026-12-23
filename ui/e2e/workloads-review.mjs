// Exercise the exported console with the read responses recorded by hack/sandbox-local.
// Run after building ui/out. Only the loopback server and recorded requests are used.
import assert from "node:assert/strict"
import { createServer } from "node:http"
import { mkdir, readFile, realpath, stat, writeFile } from "node:fs/promises"
import { basename, extname, join, resolve, sep } from "node:path"
import { fileURLToPath } from "node:url"
import { chromium } from "playwright"
import { serveAnonymousAuthConfiguration } from "./anonymous-auth-fixture.mjs"

const root = await realpath(fileURLToPath(new URL("../out/", import.meta.url)))
const output = resolve(process.argv[2] || "artifacts/workloads")
const fixture = JSON.parse(await readFile(new URL("./fixtures/workloads-local.json", import.meta.url), "utf8"))
const html = await readFile(join(root, "dashboard/workloads/index.html"), "utf8")
const base = html.match(/href="([^"]*?)\/_next\//)?.[1] ?? ""
const mime = { ".js": "text/javascript", ".txt": "text/plain", ".css": "text/css", ".html": "text/html", ".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".svg": "image/svg+xml", ".png": "image/png", ".ico": "image/x-icon" }
let listState = "normal"
let releaseList
const unexpected = []
const receipts = []
const server = createServer(async (req, res) => {
  try {
    if (serveAnonymousAuthConfiguration(req, res)) return
    const path = new URL(req.url, "http://localhost").pathname
    if (path.startsWith("/paprika.v1.PaprikaService/")) {
      const method = basename(path)
      // The console's live feeds are framed, not JSON. This fixture has none, so the page keeps to reading on a timer.
      if (req.headers["content-type"]?.startsWith("application/connect+")) { req.resume(); res.writeHead(404).end(); return }
      let raw = ""
      for await (const chunk of req) raw += chunk
      const input = JSON.parse(raw || "{}")
      const json = (data, status = 200) => {
        res.writeHead(status, { "content-type": "application/json", "cache-control": "no-store" })
        res.end(JSON.stringify(data))
      }
      if (method === "ListWorkloads") {
        if (listState === "loading") await new Promise(done => { releaseList = done })
        if (listState === "error") return json({ code: "unavailable", message: "Inventory temporarily offline" }, 503)
        return json({ workloads: listState === "empty" ? [] : fixture.workloads })
      }
      if (method === "GetWorkload") {
        const selected = fixture.details.find(d => d.workload.uid === input.uid && d.workload.name === input.name && d.workload.namespace === input.namespace)
        assert.ok(selected, "Detail must identify the exact instance")
        return json(selected)
      }
      if (["ListRollouts", "ListRolloutHistory", "GetSystemStatus", "GetSystemHealth", "QueryApplications", "ListAnalysisRuns", "GetDataSources"].includes(method)) return json({})
      unexpected.push(method)
      return json({ code: "unimplemented", message: "Outside the read fixture" }, 501)
    }
    // Only serve files inside the export, including deployments with a Next base path.
    if (!path.startsWith(base + "/")) { res.writeHead(404).end(); return }
    let file = resolve(root, "." + decodeURIComponent(path.slice(base.length)))
    if (file !== root && !file.startsWith(root + sep)) { res.writeHead(403).end(); return }
    if ((await stat(file)).isDirectory()) file = join(file, "index.html")
    const resolved = await realpath(file)
    if (!resolved.startsWith(root + sep)) { res.writeHead(403).end(); return }
    res.writeHead(200, { "content-type": mime[extname(file)] || "application/octet-stream" }).end(await readFile(resolved))
  } catch (e) {
    if (e.code !== "ENOENT") unexpected.push(e.message)
    if (!res.headersSent) res.writeHead(e.code === "ENOENT" ? 404 : 500)
    res.end()
  }
})

await mkdir(output, { recursive: true })
await new Promise((done, reject) => { server.once("error", reject); server.listen(0, "127.0.0.1", done) })
const origin = "http://127.0.0.1:" + server.address().port
let browser
try {
  browser = await chromium.launch({ headless: true })
  for (const [width, height] of [[1440, 900], [390, 844]]) {
    const mobile = width === 390
    const context = await browser.newContext({ viewport: { width, height }, deviceScaleFactor: 1, isMobile: mobile, hasTouch: mobile, locale: "en-US", timezoneId: "UTC", colorScheme: "light", reducedMotion: "reduce" })
    const page = await context.newPage()
    page.setDefaultTimeout(12000)
    page.on("pageerror", error => unexpected.push(error.message))
    await context.route("**/*", route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
    const open = (route = "workloads") => page.goto(origin + base + "/dashboard/" + route + "/?namespace=paprika-sandbox-local")
    const button = name => page.getByRole("button", { name, exact: true })
    const link = name => page.getByRole("link", { name, exact: true })
    const tab = name => page.getByRole("group", { name: "Workloads by state" }).getByRole("button", { name: new RegExp("^" + name) })
    const shot = async (state, reset = true) => {
      await page.evaluate(async reset => {
        await document.fonts.ready
        if (reset) window.scrollTo(0, 0)
        await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)))
      }, reset)
      const values = await page.evaluate(() => {
        const h = document.querySelector("h1")
        const board = document.querySelector("[data-line-entry]")
        const rect = el => el ? { y: Math.round(el.getBoundingClientRect().top), height: Math.round(el.getBoundingClientRect().height) } : null
        const buttons = [...document.querySelectorAll("button")].filter(x => x.getClientRects().length)
        return { route: location.pathname + location.search, scrollY, width: innerWidth, documentWidth: document.documentElement.scrollWidth, fonts: document.fonts.status,
          titleFont: h ? getComputedStyle(h).fontFamily : "", canvas: getComputedStyle(document.body).backgroundColor, border: board && getComputedStyle(board).borderColor,
          overflow: [...document.querySelectorAll("body *")].filter(el => el.getBoundingClientRect().right > document.documentElement.clientWidth + 1 && getComputedStyle(el).position !== "fixed").slice(0, 12).map(el => [el.tagName,el.getAttribute("data-slot") || el.className?.toString().slice(0, 65),Math.round(el.getBoundingClientRect().right)]),
          row: rect([...document.querySelectorAll("a")].find(x => x.textContent.trim() === "image-review")), action: rect(buttons.find(x => x.textContent.trim() === "Submit a run")),
          focus: document.activeElement?.textContent?.trim().slice(0, 55) }
      })
      const file = state + "-" + width + ".png"
      await page.screenshot({ path: join(output, file), animations: "disabled" })
      receipts.push({ file, height, dpr: 1, theme: "light", ...values })
    }
    await open()
    await link("console-build").waitFor()
    if (!mobile) await page.getByText("AUD 0.0015", { exact: true }).waitFor()
    await shot("inventory")
    const toolbar = button("Search commands")
    assert.ok(await toolbar.isVisible(), "Command palette has an accessible trigger")
    await toolbar.click()
    const commands = page.getByRole("dialog", { name: "Search commands" })
    await commands.getByRole("combobox").fill("Workloads")
    await commands.getByRole("option", { name: /Workloads/ }).waitFor()
    await page.keyboard.press("Escape")
    if (mobile) {
      await page.getByRole("button", { name: /^Fleet scope/ }).click()
      await page.getByText("Stage", { exact: true }).first().waitFor()
      await page.keyboard.press("Escape")
      await page.getByRole("dialog", { name: "Fleet scope" }).waitFor({ state: "detached" })
      const target = await link("image-review").boundingBox()
      assert.ok(target.height >= 44, "Touch row must be at least 44 CSS pixels tall")
    } else {
      const brand = page.locator("[data-dashboard-desktop-sidebar] img")
      assert.ok(await brand.evaluate(img => img.complete && img.naturalWidth > 0), "Paprika mark loads from the export prefix")
    }
    const filter = page.getByRole("searchbox", { name: "Filter workloads" })
    await filter.pressSequentially("image-review")
    await link("console-build").waitFor({ state: "detached" })
    assert.equal(new URL(page.url()).searchParams.get("q"), "image-review")
    await filter.fill("no-matches")
    await button("Clear the filters").click()
    await link("console-build").waitFor()
    await tab("In trouble").click()
    await link("console-build").waitFor({ state: "detached" })
    await tab("All").click()
    await link("image-review").focus()
    await page.keyboard.press("Enter")
    await page.getByText(/the local fixture models busybox/).first().waitFor()
    assert.ok(await button("Submit a run").isDisabled())
    await shot("failed-detail", false)
    const readiness = await page.getByRole("region", { name: "Readiness condition" }).boundingBox()
    const usage = await page.getByRole("group", { name: "Processor" }).boundingBox()
    assert.ok(readiness && usage && readiness.y < usage.y, "Failed readiness comes before the use")
    assert.equal(await page.getByRole("table", { name: "Workloads" }).count(), 0)
    await link("All workloads").click()
    await link("image-review").waitFor()
    assert.ok(await link("image-review").evaluate(el => el === document.activeElement), "Back restores the selected row")
    await link("console-build").click()
    await page.getByRole("region", { name: "About this workload" }).getByText(/^AUD 0\.0015/).waitFor()
    await page.getByRole("group", { name: "Processor" }).getByText("0 mCPU", { exact: true }).waitFor()
    await page.getByRole("table", { name: "Runs" }).getByText("console-echo", { exact: true }).waitFor()
    await shot("run-history", false)
    await button("Setup").click()
    await page.getByText(fixture.workloads[0].uid, { exact: true }).waitFor()
    await button("Submit a run").click()
    await page.getByRole("dialog").waitFor()
    await page.keyboard.press("Escape")
    await link("All workloads").click()
    await button("Create workload").click()
    await page.getByRole("dialog").waitFor()
    await shot("create", false)
    await page.keyboard.press("Escape")
    listState = "loading"
    await open()
    await page.getByRole("heading", { name: "Reading workloads" }).waitFor()
    await shot("loading")
    listState = "empty"; releaseList()
    await page.getByText("No workloads in this scope", { exact: true }).waitFor()
    await shot("empty")
    listState = "error"
    await open()
    await button("Try again").waitFor()
    await shot("error")
    listState = "normal"
    await button("Try again").click()
    await link("console-build").waitFor()
    await open("rollouts")
    await page.getByText("No rollouts in flight", { exact: true }).waitFor()
    await shot("rollouts")
    await context.close()
  }
  assert.deepEqual(unexpected, [])
  const overflow = receipts.filter(r => r.documentWidth > (r.file.endsWith("-390.png") ? 390 : 1440))
  assert.deepEqual(overflow.map(r => [r.file, r.documentWidth]), [], "Document overflow")
} finally {
  releaseList?.()
  await browser?.close()
  server.closeAllConnections()
  await new Promise(done => server.close(done))
  await writeFile(join(output, "capture.json"), JSON.stringify({ fixture: "workloads-local.json", receipts, unexpected }, null, 2))
}
console.log("Verified", receipts.length, "Workloads and Rollouts desktop/mobile captures")
