// Loads one console page in jsdom against a running stack, waits for it to settle and reports what it found as JSON.
// jsdom runs the real bundle and the real requests but draws nothing: sizes, hover, motion and sticky positions need a
// browser suite. walk-console.mjs starts one of these for every page, so a page that hangs cannot stop the walk.
import { writeFileSync } from "node:fs"
import { webcrypto } from "node:crypto"
import { CookieJar, JSDOM, VirtualConsole } from "jsdom"

const [url, optionsJSON = "{}"] = process.argv.slice(2)
const { theme = "light", width = 1440, height = 900, settleMs = 900, limitMs = 15000, dump = "", steps = [] } = JSON.parse(optionsJSON)
const origin = new URL(url).origin
const errors = []
const failures = []
let pending = 0
let lastActivity = Date.now()
const note = (kind, value) => {
  const text = `${kind}: ${String(value?.stack ?? value?.message ?? value).split("\n").slice(0, 3).join(" | ").slice(0, 400)}`
  if (!errors.includes(text)) errors.push(text)
}
process.on("uncaughtException", (error) => note("uncaught", error))
process.on("unhandledRejection", (error) => { if (error?.name !== "AbortError") note("rejection", error) })

const consoleEvents = new VirtualConsole()
consoleEvents.on("jsdomError", (error) => { if (!/Not implemented|Could not parse CSS/.test(error.message)) note("page", error.detail ?? error) })
consoleEvents.on("error", (...args) => note("console.error", args.map((arg) => arg?.message ?? arg).join(" ")))

function matchMedia(query) {
  const pixels = (match) => Number(match[1]) * (match[2] === "px" ? 1 : 16)
  const max = /max-width:\s*([\d.]+)(px|r?em)/.exec(query)
  const min = /min-width:\s*([\d.]+)(px|r?em)/.exec(query)
  const matches = !(max && width > pixels(max)) && !(min && width < pixels(min))
    && !(/prefers-color-scheme:\s*dark/.test(query) && theme !== "dark")
    && !(/prefers-color-scheme:\s*light/.test(query) && theme === "dark")
    && !(/pointer:\s*coarse|hover:\s*none/.test(query) && width >= 600)
  return { matches, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false }
}

// The console is laid out by the browser. These stand in for the few measurements it reads, so virtual lists and
// charts mount their content instead of waiting for a size.
function installLayout(window) {
  const inline = (element, name) => { const value = element.style?.[name]; return value?.endsWith("px") ? parseFloat(value) : undefined }
  const sizes = { clientWidth: ["width", Math.max(width - 260, 320)], offsetWidth: ["width", Math.max(width - 260, 320)], clientHeight: ["height", height - 200], offsetHeight: ["height", 44] }
  for (const [name, [style, fallback]] of Object.entries(sizes)) {
    Object.defineProperty(window.HTMLElement.prototype, name, { configurable: true, get() { return inline(this, style) ?? fallback } })
  }
  window.Element.prototype.getBoundingClientRect = function () {
    const w = this.offsetWidth ?? width, h = this.offsetHeight ?? 44
    return { x: 0, y: 0, left: 0, top: 0, right: w, bottom: h, width: w, height: h, toJSON() {} }
  }
  window.ResizeObserver = class {
    constructor(callback) { this.callback = callback }
    observe(target) {
      const { width: w, height: h } = target.getBoundingClientRect()
      const size = [{ inlineSize: w, blockSize: h }]
      setTimeout(() => this.callback([{ target, contentRect: { x: 0, y: 0, left: 0, top: 0, right: w, bottom: h, width: w, height: h }, borderBoxSize: size, contentBoxSize: size }], this), 0)
    }
    unobserve() {}
    disconnect() {}
  }
  window.IntersectionObserver = class {
    constructor(callback) { this.callback = callback }
    observe(target) { setTimeout(() => this.callback([{ target, isIntersecting: !/sentinel/.test(target.dataset?.testid ?? ""), intersectionRatio: 1, boundingClientRect: target.getBoundingClientRect() }], this), 0) }
    unobserve() {}
    disconnect() {}
    takeRecords() { return [] }
  }
}

function installPlatform(window) {
  // A frame gets none of these stand-ins, so it is not loaded here. The walk opens its address as a page of its own.
  const { setAttribute } = window.Element.prototype
  window.HTMLIFrameElement.prototype.setAttribute = function (name, value) { setAttribute.call(this, name === "src" ? "data-src" : name, value) }
  window.matchMedia = matchMedia
  window.scrollTo = () => {}
  window.Element.prototype.scrollIntoView = () => {}
  window.Element.prototype.scrollTo = () => {}
  window.HTMLCanvasElement.prototype.getContext = () => null
  window.Range.prototype.getClientRects = () => []
  window.Range.prototype.getBoundingClientRect = window.Element.prototype.getBoundingClientRect
  window.DOMMatrixReadOnly = window.DOMMatrix = class { constructor() { Object.assign(this, { a: 1, b: 0, c: 0, d: 1, e: 0, f: 0, m22: 1 }) } }
  if (!window.CSS?.supports) window.CSS = { supports: () => true, escape: (value) => String(value).replace(/[^\w-]/g, "\\$&") }
  window.PointerEvent ??= class extends window.MouseEvent {}
  for (const name of ["Headers", "Request", "Response", "ReadableStream", "WritableStream", "TransformStream", "TextEncoder", "TextDecoder", "TextDecoderStream", "AbortController", "AbortSignal", "structuredClone", "Uint8Array", "CompressionStream", "DecompressionStream"]) window[name] = globalThis[name]
  if (!window.crypto?.subtle) Object.defineProperty(window, "crypto", { configurable: true, value: webcrypto })
  window.BroadcastChannel ??= class { postMessage() {} close() {} addEventListener() {} removeEventListener() {} }
  // Chunks read document.currentScript, which jsdom leaves empty while it runs one that was added later.
  const { get } = Object.getOwnPropertyDescriptor(window.Document.prototype, "currentScript")
  let lastScript = null
  Object.defineProperty(window.Document.prototype, "currentScript", { configurable: true, get() { return (lastScript = get.call(this) ?? [...this.querySelectorAll('script[src*="/_next/"]')].at(-1) ?? lastScript) } })
  Object.defineProperty(window, "innerWidth", { configurable: true, value: width })
  Object.defineProperty(window, "innerHeight", { configurable: true, value: height })
  window.localStorage.setItem("paprika-theme", theme)
  window.localStorage.setItem("paprika-insights-theme", theme)

  window.fetch = async (input, init) => {
    const target = new URL(typeof input === "string" ? input : input.url ?? String(input), window.location.href)
    // A live stream never finishes, so it must not hold the page open.
    const stream = /Stream|\/tail|\/events/.test(target.pathname)
    if (!stream) pending++
    lastActivity = Date.now()
    try {
      const request = typeof input === "string" || input instanceof URL ? target : input
      const response = await fetch(request, init)
      if (response.status >= 400) {
        const body = (await response.clone().text().catch(() => "")).slice(0, 200)
        const entry = `${response.status} ${init?.method ?? "GET"} ${target.pathname}${target.search} ${body}`
        if (!failures.includes(entry)) failures.push(entry)
      }
      return response
    } catch (error) {
      if (error?.name !== "AbortError") failures.push(`failed ${target.pathname} ${error.cause?.code ?? error.message}`)
      throw error
    } finally {
      if (!stream) pending--
      lastActivity = Date.now()
    }
  }
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
const started = Date.now()
async function settle(limit = limitMs) {
  const deadline = Date.now() + limit
  lastActivity = Date.now()
  while (Date.now() < deadline && (pending > 0 || Date.now() - lastActivity < settleMs)) await sleep(50)
  return Date.now() < deadline
}

const dom = await JSDOM.fromURL(url, {
  runScripts: "dangerously", resources: "usable", pretendToBeVisual: true, virtualConsole: consoleEvents, cookieJar: new CookieJar(),
  beforeParse(window) { installLayout(window); installPlatform(window) },
})
const { window } = dom
const { document } = window
const settled = await settle()
// Part of a page may still be on its way when the machine is busy.
for (let wait = 0; wait < 100 && !document.querySelector("h1"); wait++) await sleep(50)

const text = (element) => (element?.textContent ?? "").replace(/\s+/g, " ").trim()
const nameOf = (element) => (element.getAttribute("aria-label") || text(element) || element.title || (element.getAttribute("aria-labelledby") ?? "").split(" ").map((id) => text(document.getElementById(id))).join(" ") || [...(element.labels ?? [])].map(text).join(" ") || [...element.querySelectorAll("[alt],[aria-label],svg title")].map((node) => node.getAttribute("alt") || node.getAttribute("aria-label") || text(node)).join(" ")).trim()

// A step presses the first control with that name, as a person would find it.
for (const step of steps) {
  const wanted = [...document.querySelectorAll("button,a[href],[role=tab],[role=menuitem],[role=option],[role=switch],summary,input[type=checkbox],input[type=radio]")].find((element) => nameOf(element) === step) ?? [...document.querySelectorAll("button,a[href],[role=tab],summary")].find((element) => nameOf(element).startsWith(step))
  if (!wanted) { note("step", `nothing named ${JSON.stringify(step)}`); continue }
  for (const type of ["pointerdown", "mousedown", "pointerup", "mouseup"]) wanted.dispatchEvent(new window.PointerEvent(type, { bubbles: true, cancelable: true, button: 0 }))
  wanted.click()
  await settle(6000)
}

const visible = (element) => !element.closest("[hidden],[inert],[aria-hidden=true],dialog:not([open]),script,style,template")
const main = document.querySelector("main") ?? document.body
const words = document.createTreeWalker(document.body, window.NodeFilter.SHOW_TEXT)
const suspicious = new Set()
for (let node = words.nextNode(); node; node = words.nextNode()) {
  if (!node.parentElement || !visible(node.parentElement) || node.parentElement.closest("pre,code")) continue
  const value = node.data.trim()
  if (/\bundefined\b|\bNaN\b|\[object |Invalid Date|\bInfinity\b|1970|0001-01-01/.test(value)) suspicious.add(value.slice(0, 120))
}
const headings = [...document.querySelectorAll("h1")].filter(visible)
// A heading may go any number of levels back up, but only one level down at a time. An Insights panel keeps its
// own level wherever it is put, so panels are left out.
const levels = [...document.querySelectorAll("h1,h2,h3,h4,h5,h6")].filter((element) => visible(element) && !element.closest("[data-widget-type]")).map((element) => ({ level: Number(element.tagName[1]), name: text(element) }))
const ids = [...document.querySelectorAll("[id]")].map((element) => element.id)
const report = {
  url: window.location.href.replace(origin, ""), settled, ms: Date.now() - started, title: document.title,
  heading: text(headings[0]), headings: headings.length, length: text(main).length,
  skippedLevels: levels.flatMap(({ level, name }, index) => (index && level > levels[index - 1].level + 1 ? [`h${levels[index - 1].level} to h${level} at ${JSON.stringify(name.slice(0, 60))}`] : [])),
  errors, failures, suspicious: [...suspicious],
  alerts: [...document.querySelectorAll("[role=alert]")].filter(visible).map(text).filter(Boolean).slice(0, 6),
  loading: [...document.querySelectorAll("[aria-busy=true]")].filter(visible).length,
  unnamed: [...document.querySelectorAll("button,a[href],input:not([type=hidden]),select,textarea,[role=tab]")].filter((element) => visible(element) && !nameOf(element) && !element.getAttribute("placeholder")).map((element) => element.outerHTML.slice(0, 160)).slice(0, 5),
  duplicateIds: [...new Set(ids.filter((id, index) => ids.indexOf(id) !== index))].slice(0, 5),
  badReferences: [...document.querySelectorAll("[aria-labelledby],[aria-describedby]")].filter(visible).flatMap((element) => ["aria-labelledby", "aria-describedby"].flatMap((name) => (element.getAttribute(name) ?? "").split(/\s+/).filter((id) => id && !document.getElementById(id)).map((id) => `${name}=${id}`))).slice(0, 5),
  tabs: [...document.querySelectorAll("[role=tab]")].map(nameOf),
  links: [...new Set([...[...document.querySelectorAll("a[href]")].map((element) => element.href), ...[...document.querySelectorAll("iframe[data-src]")].map((element) => new URL(element.dataset.src, window.location.href).href)].filter((href) => href.startsWith(`${origin}/`)).map((href) => href.replace(origin, "").replace(/#.*/, "")))],
}
if (dump) {
  for (const input of document.querySelectorAll("input")) if (input.value) input.setAttribute("value", input.value)
  const sheets = await Promise.all([...document.querySelectorAll("link[rel=stylesheet]")].map(async (link) => (await fetch(link.href)).text()))
  sheets.push(...[...document.querySelectorAll("style")].map((style) => style.textContent))
  document.querySelectorAll("script,template,style").forEach((element) => element.remove())
  writeFileSync(dump, JSON.stringify({ css: sheets.join("\n"), html: document.body.outerHTML, htmlClass: document.documentElement.className, theme: document.documentElement.dataset.theme ?? "", origin }))
  report.text = text(main)
}
process.stdout.write(`${JSON.stringify(report)}\n`, () => process.exit(0))
