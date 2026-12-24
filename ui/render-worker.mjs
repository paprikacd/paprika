import {createServer} from "node:http"
import {timingSafeEqual} from "node:crypto"
import {chromium} from "playwright"
import {dashboardProbe} from "./dashboard-probe.mjs"

const validID = /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$/
const validETag = /^"[a-f0-9]{64}"$/
// Each capture width has its own viewport height, so vh-sized layout is measured
// at a screen of that class. The gateway accepts the same widths.
const viewportHeights = {390: 980, 768: 980, 1512: 980, 2560: 1440}
const validWidths = Object.keys(viewportHeights).map(Number)
const validChartWidths = [390, 640, 768, 960, 1200, 1512, 2560]
const validChromes = new Set(["full", "canvas", "card"])
const maxBytes = 4 << 20
const maxTime = 20000
let browserPromise

const failureCategories=new Set([
  "render_failed","request_invalid","request_bounds","render_deadline",
  "browser_start","browser_context","ui_navigation","ui_readiness",
  "widget_readiness","widget_error","focus_unavailable","network_error",
  "redirect_rejected","insights_http","query_error","script_error","visual_check_failed",
  "revision_conflict","screenshot_bounds","screenshot_failed",
])

export class RenderError extends Error {
  constructor(category, status = 422, upstreamStatus) {
    super("dashboard rendering failed")
    this.category=failureCategories.has(category)?category:"render_failed"
    this.status=status
    this.upstreamStatus=upstreamStatus
  }
}

function renderFailure(error,aborted) {
  const known=error instanceof RenderError
  const category=aborted?"render_deadline":known&&failureCategories.has(error.category)?error.category:"render_failed"
  const status=aborted?504:known&&Number.isInteger(error.status)&&error.status>=400&&error.status<=599?error.status:422
  const headers={"X-Paprika-Render-Failure":category}
  if(known && Number.isInteger(error.upstreamStatus) && error.upstreamStatus>=100 && error.upstreamStatus<=599) {
    headers["X-Paprika-Render-Upstream-Status"]=String(error.upstreamStatus)
  }
  return {status,headers}
}

const validRanges = new Set(["15m","30m","1h","6h","24h","7d","30d"])

const allowedRenderKeys = new Set([
  "id","width","height","theme","focus_widget","widget_id","chrome","scale","padding","inspect","checks_only","variables","range","start","end",
])

export function parseRenderRequest(v) {
  if (!v || typeof v !== "object" || Array.isArray(v) ||
      Object.keys(v).some(k => !allowedRenderKeys.has(k))) throw Error("invalid payload")
  const widgetId = v.widget_id ?? ""
  if (typeof widgetId !== "string" || (widgetId && !validID.test(widgetId))) throw Error("invalid widget_id")
  const defaultWidth = widgetId ? 960 : 1512
  const {
    id,
    width = defaultWidth,
    height,
    theme = "dark",
    focus_widget: focusWidget = "",
    chrome = widgetId ? "card" : "full",
    scale = 1,
    padding,
    inspect = false,
    checks_only: checksOnly = false,
    variables,
    range = "",
    start = "",
    end = "",
  } = v
  const allowedWidthList = widgetId ? validChartWidths : validWidths
  if (typeof id!=="string" || !validID.test(id) || !allowedWidthList.includes(width) || !["light","dark"].includes(theme) || typeof focusWidget!=="string" ||
      (focusWidget && !validID.test(focusWidget)) || typeof checksOnly!=="boolean" || (checksOnly && focusWidget) ||
      (widgetId && (focusWidget || checksOnly))) throw Error("invalid dashboard preview arguments")
  if (typeof chrome !== "string" || !validChromes.has(chrome)) throw Error("invalid chrome mode")
  if (chrome === "card" && !widgetId) throw Error("card chrome requires widget_id")
  if (widgetId && chrome === "canvas") throw Error("canvas chrome cannot be combined with widget_id")
  if (scale !== 1 && scale !== 2) throw Error("scale must be 1 or 2")
  if (height !== undefined && (!widgetId || !Number.isInteger(height) || height < 240 || height > 1600)) throw Error("invalid height")
  if (padding !== undefined && (!Number.isInteger(padding) || padding < 0 || padding > 48)) throw Error("invalid padding")
  if (typeof inspect !== "boolean" || (inspect && !widgetId)) throw Error("inspect requires widget_id")
  if (typeof range!=="string" || typeof start!=="string" || typeof end!=="string") throw Error("invalid range arguments")
  if (range && (!validRanges.has(range) || start || end)) throw Error("invalid range arguments")
  if ((start && !end) || (!start && end)) throw Error("start and end must both be set")
  if (start) {
    const s=Date.parse(start), e=Date.parse(end)
    if (!Number.isFinite(s) || !Number.isFinite(e) || e<=s || e-s>31*86400*1000) throw Error("invalid start/end window")
  }
  let cleanVars
  if (variables !== undefined) {
    if (!variables || typeof variables !== "object" || Array.isArray(variables)) throw Error("invalid variables")
    const entries = Object.entries(variables)
    if (entries.length > 20) throw Error("too many variables")
    cleanVars = {}
    for (const [k, val] of entries) {
      if (!validID.test(k)) throw Error("invalid variable name")
      if (typeof val === "string") {
        if (val.length > 1024) throw Error("variable value too long")
        cleanVars[k] = val
      } else if (Array.isArray(val) && val.length <= 100 && val.every(item => typeof item === "string" && item.length <= 1024)) {
        cleanVars[k] = val
      } else {
        throw Error("invalid variable value")
      }
    }
  }
  return {
    id,
    width,
    theme,
    focusWidget,
    checksOnly,
    ...(cleanVars ? { variables: cleanVars } : {}),
    ...(range ? { range } : {}),
    ...(start ? { start, end } : {}),
    ...(widgetId ? { widgetId } : {}),
    ...(chrome !== "full" ? { chrome } : {}),
    ...(scale !== 1 ? { scale } : {}),
    ...(height !== undefined ? { height } : {}),
    ...(padding !== undefined ? { padding } : {}),
    ...(inspect ? { inspect } : {}),
  }
}

export function buildRenderPath(params) {
  const search = new URLSearchParams({dashboard: params.id})
  if (params.widgetId) {
    search.set("embed", params.widgetId)
    search.set("theme", params.theme)
  }
  if (params.variables && Object.keys(params.variables).length > 0) {
    const sorted = Object.fromEntries(Object.entries(params.variables).sort(([a],[b])=>a.localeCompare(b)))
    search.set("vars", JSON.stringify(sorted))
  }
  if (params.range) search.set("range", params.range)
  else if (params.start && params.end) {
    search.set("from", params.start)
    search.set("to", params.end)
  }
  const path = "/dashboard/insights/?" + search.toString()
  if (path.length > 8192) throw new RenderError("request_bounds", 413)
  return path
}

// A caller that asks for JSON receives the visual checks with the image (or instead
// of it, for checks_only). Any other caller keeps the PNG body it has always had.
export function wantsJSON(accept="") {
  return /(^|,)\s*application\/json\s*(;|,|$)/.test(accept)
}

// The response bounds the findings a caller receives, as the check wire form does.
export const maxCheckIssues = 32

export function allowedRequest(url, method, origin) {
  let u
  try { u=new URL(url) } catch { return false }
  if (u.origin!==origin || u.username || u.password) return false
  if (u.pathname.startsWith("/api/insights/")) {
    if (method==="GET") return /^\/api\/insights\/(providers|dashboards|saved-queries|schemas|observe-connection)(\/[a-zA-Z0-9_-]+)?$/.test(u.pathname)
    return method==="POST" && u.pathname==="/api/insights/query"
  }
  if (u.pathname.startsWith("/api/") || u.pathname.startsWith("/auth/") && u.pathname!=="/auth/config") return false
  return method==="GET" && (
    u.pathname.startsWith("/dashboard/insights/") ||
    u.pathname.startsWith("/_next/") ||
    u.pathname.startsWith("/images/") ||
    u.pathname.startsWith("/assets/") ||
    // The console's own marks: paprika's, and those of products and resources.
    u.pathname.startsWith("/brand/") ||
    u.pathname.startsWith("/brands/") ||
    u.pathname.startsWith("/kubernetes/") ||
    u.pathname==="/auth/config" ||
    u.pathname==="/favicon.ico" ||
    u.pathname==="/icon.png")
}

// A tile is still loading while it has a "Widget waiting to load" marker or any
// aria-busy descendant, which includes a tile waiting on a shared data source.
export const tileNotReadySelector='[aria-label="Widget waiting to load"],[aria-busy="true"]'
// A tile whose shared source failed is final, so it is rejected rather than awaited.
export const tileSourceUnavailableSelector='[data-widget-state="source-unavailable"]'

// The page client replays a busy shared listing (at most three times, each after its
// capped, jittered retryAfter). The worker does not replay it again, so a persistent busy
// spell costs one client replay cycle, and the worker's readiness and deadline decide the
// outcome. A busy tile stays aria-busy while the client retries.
export function supportsCapacityRetry(path,method) {
  return method==="POST" && path==="/api/insights/query" ||
    method==="GET" && /^\/api\/insights\/(providers|dashboards|saved-queries)(\/[a-zA-Z0-9_-]+)?$/.test(path)
}

function trusted(actual, expected) {
  if (typeof actual!=="string" || typeof expected!=="string") return false
  const a=Buffer.from(actual), b=Buffer.from(expected)
  return a.length===b.length && timingSafeEqual(a,b)
}

// A canceled request must release its slot even during browser startup. Any
// context that finishes opening after cancellation still needs to be closed.
function abortable(promise, signal, disposeLate=()=>{}) {
  return new Promise((resolve,reject)=>{
    let aborted=false
    const abort=()=>{aborted=true;reject(signal.reason)}
    signal.addEventListener("abort",abort,{once:true})
    if(signal.aborted)abort()
    promise.then(value=>{
      signal.removeEventListener("abort",abort)
      if(aborted)void disposeLate(value)
      else resolve(value)
    },error=>{signal.removeEventListener("abort",abort);reject(error)})
  })
}

function readBody(req,signal) {
  return new Promise((resolve,reject)=>{
    const chunks=[]
    let size=0
    const cleanup=()=>{req.off("data",data);req.off("end",end);req.off("error",error);signal.removeEventListener("abort",abort)}
    const error=reason=>{cleanup();reject(reason)}
    const abort=()=>error(signal.reason)
    const data=chunk=>{
      size+=chunk.length
      if(size>16384){error(new RenderError("request_bounds",413));req.resume();return}
      chunks.push(chunk)
    }
    const end=()=>{cleanup();resolve(Buffer.concat(chunks).toString("utf8"))}
    req.on("data",data);req.once("end",end);req.once("error",error)
    signal.addEventListener("abort",abort,{once:true})
    if(signal.aborted)abort()
  })
}

async function render(params, bearer, origin, signal, etag) {
  const started=performance.now()
  // Visual checks change what a failed query means, so the flag is read by the route handler too.
  const checking=params.checks===true
  const captureScale=params.scale??1
  const chrome=params.chrome??(params.widgetId?"card":"full")
  const pad=params.padding??(params.widgetId?20:chrome==="canvas"?24:0)
  const vpHeight=params.widgetId?(params.height??520):(viewportHeights[params.width]??980)
  signal.throwIfAborted()
  browserPromise ??= chromium.launch({headless:true,timeout:8000,args:["--no-sandbox"]}).catch(()=>{browserPromise=undefined;throw new RenderError("browser_start")})
  const b=await abortable(browserPromise,signal)
  const context=await abortable(b.newContext({viewport:{width:params.width,height:vpHeight},colorScheme:params.theme,
    timezoneId:"Australia/Melbourne",reducedMotion:"reduce",deviceScaleFactor:captureScale,serviceWorkers:"block"}),signal,c=>c.close().catch(()=>{}))
    .catch(()=>{throw new RenderError("browser_context")})
  const abort=()=>{void context.close().catch(()=>{})}
  signal.addEventListener("abort",abort,{once:true})
  let failure,observedETag,phase="browser_context"
  const fail=error=>{
    failure??=error
    // A known failed render must not sit in a UI readiness wait until the
    // outer deadline. Closing this request's context interrupts those waits.
    void context.close().catch(()=>{})
  }
  try {
    signal.throwIfAborted()
    await context.addInitScript(({token,theme,origin})=>{
      if(location.origin!==origin)return
      localStorage.setItem("paprika_id_token",token)
      localStorage.setItem("paprika-insights-theme",theme)
    },{token:bearer,theme:params.theme,origin})
    const page=await context.newPage()
    await page.route("**/*",async route=>{
      const req=route.request(), target=req.url()
      if (!allowedRequest(target,req.method(),origin)) {await route.abort("blockedbyclient");return}
      try {
        const headers={...req.headers()}
        if (new URL(target).pathname.startsWith("/api/insights/")) headers.authorization="Bearer "+bearer
        // Playwright's continue() carries overridden headers through redirects,
        // whose next URL does not run this route handler. Fetch exactly one
        // response so neither credentials nor browser requests leave the allowlist.
        const response=await route.fetch({headers,maxRedirects:0,timeout:maxTime})
        // Insights uses conditional reads during its regular document refresh.
        // 304 carries no navigation and must retain the UI's cached document.
        if(response.status()>=300 && response.status()<400 && response.status()!==304) {
          fail(new RenderError("redirect_rejected",422,response.status()))
          await route.abort("blockedbyclient").catch(()=>{})
          return
        }
        // With visual checks, a query error envelope is shown by its widget and attributed by the
        // probe, so the render continues. Document and listing reads still fail the render.
        if(!checking && new URL(target).pathname==="/api/insights/query" && response.ok()) {
          const result=await response.json()
          if(typeof result?.error==="string" && result.error.trim()) {
            fail(new RenderError("query_error",422,response.status()))
            await route.abort("failed").catch(()=>{})
            return
          }
        }
        await route.fulfill({response})
      } catch {
        fail(new RenderError("network_error"))
        await route.abort("failed").catch(()=>{})
      }
    })
    await page.routeWebSocket("**/*",ws=>ws.close())
    page.on("pageerror",()=>{fail(new RenderError("script_error"))})
    page.on("response",response=>{
      const path=new URL(response.url()).pathname
      // The canonical client retries explicit capacity rejection on these
      // read paths. Let it finish its bounded retry; persistent failures still
      // fail the widget/error/deadline checks below, never produce a PNG.
      const retry=response.status()===429 && supportsCapacityRetry(path,response.request().method())
      // A failed query under visual checks is attributed to its widget by the probe; see the route handler.
      const attributable=checking && path==="/api/insights/query" && response.request().method()==="POST"
      if (path.startsWith("/api/insights/") && response.status()>=400 && !retry && !attributable) fail(new RenderError("insights_http",422,response.status()))
      if(path==="/api/insights/dashboards/"+params.id && response.request().method()==="GET" && response.ok()) {
        observedETag=response.headers()["x-paprika-document-etag"]??response.headers().etag
        if(observedETag!==etag)fail(new RenderError("revision_conflict",409))
      }
    })
    const path=buildRenderPath(params)
    phase="ui_navigation"
    await page.goto(origin+path,{waitUntil:"domcontentloaded",timeout:maxTime})
    phase="ui_readiness"
    await page.getByTestId("dashboard-canvas").waitFor({state:"visible",timeout:maxTime})
    if (chrome==="canvas" || params.widgetId) {
      await page.addStyleTag({
        content: chrome==="canvas"
          ? `
            aside,
            nav[aria-label="Fleet sections"],
            [data-testid="navigation-backdrop"],
            [data-line-link],
            header[class*="sticky"] { display: none !important; }
            [data-dashboard-shell-content], #dashboard-main { min-height: 0 !important; padding: 0 !important; }
            [data-insights-theme] { min-height: 0 !important; height: auto !important; }
            [data-insights-theme] > aside { display: none !important; }
            section[aria-label="Dashboard workspace"] { width: 100% !important; max-width: 100% !important; padding: ${pad}px !important; box-sizing: border-box !important; }
            section[aria-label="Dashboard workspace"] ~ * { display: none !important; }
            [data-insights-theme] > div > div > *:not(section[aria-label="Dashboard workspace"]) { display: none !important; }
            section[aria-label="Dashboard workspace"] button[aria-label],
            section[aria-label="Dashboard workspace"] [role="toolbar"] { display: none !important; }
            [data-testid="dashboard-canvas"] button[aria-label] { display: revert !important; }
          `
          : `
            [data-insights-embed] { padding: ${pad}px !important; box-sizing: border-box !important; background: var(--gamma-bg) !important; }
            [data-insights-embed] > footer { display: none !important; }
          `,
      })
      await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))))
    }
    const tiles=page.locator("[data-widget-id]")
    // With visual checks a widget error is a finding with its widget id, and the
    // render continues. A PNG-only capture still fails on it, as it always has.
    const rejectWidgetErrors=async target=>{
      // An authorized dashboard can reference a provider the viewer cannot
      // read. That is rendered as an alert without making a failing HTTP call.
      // A tile whose shared source failed is a final state, never a screenshot.
      if(checking) return
      if(await target.locator('[role="alert"]:visible').count() || await target.locator(tileSourceUnavailableSelector).count()) throw new RenderError("widget_error")
    }
    await tiles.first().waitFor({state:"visible",timeout:maxTime})
    const count=await tiles.count()
    if (count<1 || count>48) throw Error("dashboard canvas has no bounded widgets")
    phase="widget_readiness"
    for (let i=0;i<count;i++) {
      const tile=tiles.nth(i)
      await tile.scrollIntoViewIfNeeded()
      // Wait for both deferred mounting and query completion. A skeleton is
      // never silently accepted as a completed screenshot.
      await page.waitForFunction(([id,notReady])=>{
        const tile=document.querySelector('[data-widget-id="'+id+'"]')
        return tile && !tile.querySelector(notReady)
      },[await tile.getAttribute("data-widget-id"),tileNotReadySelector],{timeout:maxTime})
      if(failure)throw failure
      await rejectWidgetErrors(tile)
    }
    const readyMs=Math.round(performance.now()-started)
    let checks=null,widgetSummaries=null,probeMs=0
    if (checking) {
      phase="visual_checks"
      let probed
      try { probed=await page.evaluate(dashboardProbe,{}) }
      catch { throw new RenderError("visual_check_failed") }
      if(failure)throw failure
      checks=probed.findings
      widgetSummaries=Array.isArray(probed.widgetSummaries)?probed.widgetSummaries:null
      probeMs=probed.probeMs
    }
    if (params.checksOnly) {
      signal.throwIfAborted()
      if(failure)throw failure
      if(observedETag!==etag)throw new RenderError("revision_conflict",409)
      return {checks:checkReport(checks),widgets:widgetSummaries,timings:{readyMs,probeMs,renderMs:Math.round(performance.now()-started)}}
    }
    let inspected=false
    if (params.focusWidget) {
      phase="focus_unavailable"
      const panel=page.locator('[data-widget-id="'+params.focusWidget+'"]')
      if (await panel.count()!==1) throw Error("focused widget is not visible")
      await panel.scrollIntoViewIfNeeded()
      const target=panel.locator('[data-stat-sparkline][tabindex="0"],svg[role="img"][tabindex="0"],svg[role="group"][tabindex="0"]').first()
      if(await target.count()!==1) throw new RenderError("focus_unavailable")
      // Keyboard inspection selects a recorded sample independently of where
      // its plotted line happens to sit. Blind central hover may hit no data.
      await target.focus()
      await target.press("End")
      await target.press("Enter")
      await page.waitForFunction(element=>{
        const isVisibleInspector=inspector=>{
          if(!inspector || !["tooltip","region"].includes(inspector.getAttribute("role")))return false
          const bounds=inspector.getBoundingClientRect()
          return bounds.width>0 && bounds.height>0 && getComputedStyle(inspector).visibility==="visible" &&
            (inspector.matches("[data-observation-value],[data-metric-value],[data-observation-state]") ||
              !!inspector.querySelector("[data-observation-value],[data-metric-value],[data-observation-state]"))
        }
        const ids=(element.getAttribute("aria-describedby")??"").split(/\s+/)
        if(ids.some(id=>isVisibleInspector(document.getElementById(id))))return true
        return isVisibleInspector(document.querySelector("[data-docked-inspector]"))
      },await target.elementHandle(),{timeout:3000})
      inspected=true
    } else if (params.widgetId && params.inspect) {
      phase="focus_unavailable"
      const panel=page.locator('[data-widget-id="'+params.widgetId+'"]')
      if (await panel.count()!==1) throw new RenderError("focus_unavailable")
      await panel.scrollIntoViewIfNeeded()
      const keyboardTarget=panel.locator('[data-stat-sparkline][tabindex="0"],svg[role="img"][tabindex="0"],svg[role="group"][tabindex="0"]').first()
      if (await keyboardTarget.count()===1) {
        await keyboardTarget.focus()
        await keyboardTarget.press("End")
        await keyboardTarget.press("Enter")
        inspected=true
      } else {
        const hoverTarget=panel.locator('[data-scatter-point] circle,[data-hist-bin] rect,[data-box-category] rect,[data-tree-node] rect,[data-visx-chart="streamgraph"] svg,[data-treemap-leaf],[data-record-mark],[data-observation="0"]').first()
        if (await hoverTarget.count()!==1) throw new RenderError("focus_unavailable")
        const box=await hoverTarget.boundingBox()
        if (!box) throw new RenderError("focus_unavailable")
        await page.mouse.move(box.x+box.width/2,box.y+box.height/2)
        inspected=true
      }
      // Allow tooltip and any embedded TooltipSubWidget query to settle cleanly.
      await page.waitForFunction(() => {
        const sub = document.querySelector("[data-tooltip-widget]")
        return !sub || sub.getAttribute("aria-busy") !== "true"
      }, undefined, {timeout: 3000}).catch(() => {})
      await page.waitForTimeout(150)
    } else await page.evaluate(()=>window.scrollTo(0,0))
    await page.evaluate(()=>document.fonts.ready)
    if(failure)throw failure
    await rejectWidgetErrors(page.getByTestId("dashboard-canvas"))
    signal.throwIfAborted()
    if(observedETag!==etag)throw new RenderError("revision_conflict",409)
    const isEmbedCard=params.widgetId && await page.locator("[data-insights-embed]").count()===1
    let clip
    if (params.widgetId && !isEmbedCard) {
      const panel=page.locator('[data-widget-id="'+params.widgetId+'"]')
      if (await panel.count()!==1) throw new RenderError("focus_unavailable")
      const box=await panel.boundingBox()
      if (!box || box.width<1 || box.height<1) throw new RenderError("screenshot_bounds",413)
      const docBounds=await page.evaluate(()=>({
        w:Math.max(document.documentElement.scrollWidth,window.innerWidth),
        h:Math.max(document.documentElement.scrollHeight,window.innerHeight),
      }))
      const x=Math.max(0,Math.floor(box.x-pad))
      const y=Math.max(0,Math.floor(box.y-pad))
      const w=Math.min(docBounds.w-x,Math.ceil(box.width+pad*2))
      const h=Math.min(docBounds.h-y,Math.ceil(box.height+pad*2))
      clip={x,y,width:Math.max(1,w),height:Math.max(1,h)}
    } else if (chrome==="canvas" && !params.focusWidget) {
      const bounds=await page.evaluate(extraPad=>{
        const canvas=document.querySelector('[data-testid="dashboard-canvas"]')
        const ws=document.querySelector('section[aria-label="Dashboard workspace"]')
        const docH=Math.max(document.documentElement.scrollHeight,document.body.scrollHeight)
        if (!canvas) return {docH,h:docH}
        const cr=canvas.getBoundingClientRect()
        const bottom=Math.max(cr.bottom+(window.scrollY??0), ws?ws.getBoundingClientRect().bottom+(window.scrollY??0):0)
        const h=Math.min(docH,Math.max(200,Math.ceil(bottom+extraPad)))
        return {docH,h}
      },pad)
      if (bounds.docH>12000) throw new RenderError("screenshot_bounds",413)
      if (bounds.h<bounds.docH) {
        clip={x:0,y:0,width:params.width,height:bounds.h}
      }
    } else if (!params.focusWidget && !params.widgetId && await page.evaluate(()=>Math.max(document.documentElement.scrollHeight,document.body.scrollHeight))>12000) {
      throw new RenderError("screenshot_bounds",413)
    }
    phase="screenshot_failed"
    const png=await page.screenshot({
      type:"png",
      fullPage:clip?false:!params.focusWidget && !isEmbedCard,
      ...(clip?{clip}:{}),
      animations:"disabled",
      timeout:maxTime,
    })
    if(failure)throw failure
    await rejectWidgetErrors(page.getByTestId("dashboard-canvas"))
    const pixelWidth=png.length>=24?png.readUInt32BE(16):0
    const pixelHeight=png.length>=24?png.readUInt32BE(20):0
    const maxPixelHeight=12000*captureScale
    if (png.length>maxBytes || pixelHeight>maxPixelHeight) throw new RenderError("screenshot_bounds",413)
    const capture={
      chrome,
      ...(params.widgetId?{widgetId:params.widgetId}:{}),
      inspected,
      scale:captureScale,
      padding:pad,
      pixelWidth,
      pixelHeight,
      cssWidth:Math.round(pixelWidth/captureScale),
      cssHeight:Math.round(pixelHeight/captureScale),
    }
    return {png,checks:checkReport(checks),widgets:widgetSummaries,capture,timings:{readyMs,probeMs,renderMs:Math.round(performance.now()-started)}}
  } catch(error) {
    throw failure??(error instanceof RenderError?error:new RenderError(phase))
  } finally {
    signal.removeEventListener("abort",abort)
    await context.close().catch(()=>{})
  }
}

// Severity rank for the report order: errors first, then warnings, then info.
const severityRank={SEVERITY_ERROR:0,SEVERITY_WARNING:1,SEVERITY_INFO:2}

// checkReport is the CheckReport list shape. Issues are ordered errors first, then
// page-level findings before widget findings, then probe order. The per-severity
// counts cover every finding, so a truncated list never hides how many errors there are.
export function checkReport(findings) {
  if (findings===null) return null
  const ordered=findings.map((finding,index)=>({finding,index})).sort((a,b)=>
    (severityRank[a.finding.severity]??3)-(severityRank[b.finding.severity]??3) ||
    (a.finding.widgetId?1:0)-(b.finding.widgetId?1:0) || a.index-b.index).map(item=>item.finding)
  const issues=ordered.slice(0,maxCheckIssues)
  const count=severity=>findings.filter(finding=>finding.severity===severity).length
  return {issues,total:findings.length,errorCount:count("SEVERITY_ERROR"),warningCount:count("SEVERITY_WARNING"),infoCount:count("SEVERITY_INFO"),truncated:findings.length>issues.length}
}

export function createRenderServer({secret,uiOrigin,renderPage=render,timeoutMs=maxTime}) {
  if (typeof secret!=="string" || Buffer.byteLength(secret)<32) throw Error("missing 32-byte render secret")
  const root=new URL(uiOrigin)
  if (root.protocol!=="http:" || root.pathname!=="/" || root.search || root.hash || root.username || root.password ||
      root.hostname==="0.0.0.0") throw Error("invalid fixed internal UI origin")
  let running=0
  const server=createServer(async(req,res)=>{
    res.setHeader("Cache-Control","no-store")
    res.setHeader("X-Content-Type-Options","nosniff")
    if(req.method==="GET" && req.url==="/healthz"){res.writeHead(200).end("ok");return}
    if (req.method!=="POST" || req.url!=="/render") {res.writeHead(404).end();return}
    if (!trusted(req.headers["x-paprika-render-secret"],secret) ||
        !/^Bearer [^\s]+$/.test(req.headers.authorization??"")) {res.writeHead(401).end();return}
    const etag=req.headers["x-paprika-dashboard-etag"]
    if(typeof etag!=="string" || !validETag.test(etag)){res.writeHead(400).end();return}
    if (running>=2) {res.setHeader("Retry-After","2");res.writeHead(429).end();return}
    running++
    const aborter=new AbortController()
    const timeout=setTimeout(()=>aborter.abort(new Error("render deadline exceeded")),timeoutMs)
    const disconnected=()=>{if (!res.writableEnded) aborter.abort()}
    res.once("close",disconnected)
    try {
      let payload
      try { payload=parseRenderRequest(JSON.parse(await readBody(req,aborter.signal))) }
      catch(error) { throw error instanceof RenderError?error:new RenderError("request_invalid") }
      const json=payload.checksOnly||wantsJSON(req.headers.accept)
      const result=await renderPage({...payload,checks:json},req.headers.authorization.slice(7),root.origin,aborter.signal,etag)
      aborter.signal.throwIfAborted()
      if (json) {
        const body=JSON.stringify({
          checks:result.checks,
          timings:result.timings,
          ...(result.widgets?{widgets:result.widgets}:{}),
          ...(result.capture?{capture:result.capture}:{}),
          ...(result.png?{png:result.png.toString("base64")}:{}),
        })
        res.writeHead(200,{"Content-Type":"application/json","Content-Length":Buffer.byteLength(body),"X-Paprika-Dashboard-ETag":etag}).end(body)
        return
      }
      const png=result.png
      res.writeHead(200,{"Content-Type":"image/png","Content-Length":png.length,"X-Paprika-Dashboard-ETag":etag}).end(png)
    } catch(error) {
      if (!res.headersSent && !res.destroyed) {
        const failure=renderFailure(error,aborter.signal.aborted)
        res.writeHead(failure.status,failure.headers).end()
      }
    } finally {
      clearTimeout(timeout)
      res.off("close",disconnected)
      running--
    }
  })
  server.headersTimeout=maxTime
  server.requestTimeout=maxTime
  return server
}

export async function closeRenderBrowser() {
  const pending=browserPromise
  browserPromise=undefined
  await pending?.then(browser=>browser.close())
}

if (process.argv[1] && import.meta.url===new URL("file://"+process.argv[1]).href) {
  const server=createRenderServer({secret:process.env.PAPRIKA_RENDER_SECRET,uiOrigin:process.env.PAPRIKA_RENDER_UI_ORIGIN})
  server.listen(9081,"127.0.0.1")
  process.once("SIGTERM",()=>{server.close();void closeRenderBrowser()})
}
