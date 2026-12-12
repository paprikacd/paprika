// Browser contract for the exported console. Serve ui/out on loopback.
// Only the read RPCs below are fixtures. No provider credentials or spend.
import assert from "node:assert/strict"
import { readFile } from "node:fs/promises"
import { join } from "node:path"
import { chromium } from "playwright"
import { routeAnonymousAuthConfiguration } from "./anonymous-auth-fixture.mjs"

const url = new URL(process.env.PAPRIKA_COMPUTE_URL)
assert.equal(url.hostname, "127.0.0.1")
assert.equal(url.pathname, "/dashboard/compute/")
const namespace = url.searchParams.get("namespace") || "team"
const traceId = "11".repeat(16)
const workers = ["kind","agent37","boat","partner-x"].map((provider, i) => ({
  provider, runtime: i ? "sandbox" : "kubernetes", name: provider+"-01",
  workerAgent: i ? "micropod" : "kubelet", health: i === 3 ? "Unknown" : "Ready",
  ...(i === 1 ? {hourlyRate:{currency:"USD",amountMicros:"123456"}} : {}),
}))
const pods = workers.flatMap((w, i) => [0,1].map(index => ({
  worker:w.name, runtime:w.runtime, provider:w.provider, namespace, uid:w.provider+index,
  name:w.provider+"-build-"+index, phase:"Running", ready:true, createdAt:new Date(Date.now()-120000+index*1000).toISOString(),
  controllerKind:"Job", scheduledMillis:"1000", startupMillis:i === 3 ? undefined : String([1000,4000,2000][i] * (index+1)),
  traceId:i === 1 && index === 1 ? traceId : "", containers: [{name:"build", ready:true}],
})))
const browser = await chromium.launch()
try {
  const page = await browser.newPage({viewport:{width:1440,height:960}})
  const errors = []
  page.on("pageerror", e => errors.push(e.message))
  page.setDefaultTimeout(30000)
  await routeAnonymousAuthConfiguration(page)
  await page.route("**/paprika.v1.PaprikaService/*", route => {
    const method = route.request().url().split("/").pop()
    if (method === "ListCompute") return route.fulfill({json:{
      workers:workers.map(w => ({...w,usage:{cpuMillicores:"250",memoryBytes:"1048576",observedAt:new Date().toISOString()}})),pods,
    }})
    if (method === "ListWorkloads") return route.fulfill({json:{workloads:[{namespace,name:"build",adapter:"agent37",usage:{
      accruedCharge:{currency:"AUD",amountMicros:"55000"},
    }}]}})
    if (method === "GetComputePod") return route.fulfill({json:{pod: pods.find(p=>p.uid===route.request().postDataJSON().uid)}})
    return route.fulfill({status:404})
  })
  await page.route("**/api/insights/providers*", route => route.fulfill({json:[]}))
  await page.goto(url.href)
  const board = page.getByRole("region",{name:"Provider comparison"})
  await board.getByText("USD 0.123456",{exact:true}).waitFor()
  await board.getByText("AUD 0.055",{exact:true}).waitFor()
  await board.getByRole("list").getByText("4 s / 8 s",{exact:true}).waitFor()
  const capture = async name => {
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth <= window.innerWidth))
    await board.evaluate(node => node.scrollIntoView({block:"start"}))
    if (process.env.PAPRIKA_SCREENSHOTS) await board.screenshot({path:join(process.env.PAPRIKA_SCREENSHOTS,name+".png")})
  }
  await capture("compute-comparison")
  const toggle = board.getByText("Startup by controller",{exact:true})
  await toggle.click()
  await board.getByRole("button",{name:/agent37-build-1 · 8 s/}).click()
  await page.getByText(/After placement 7 s/).waitFor()
  await toggle.click()
  await board.getByRole("button",{name:"CPU",exact:true}).click()
  assert.equal(await board.getByText("250 mCPU",{exact:true}).count(),4)
  await board.getByRole("button",{name:"Memory",exact:true}).click()
  assert.equal(await board.getByText("1 MiB",{exact:true}).count(),4)
  const receipt = page.waitForEvent("download")
  await board.getByRole("button",{name:"Download comparison as JSON"}).click()
  const report = JSON.parse(await readFile(await (await receipt).path(),"utf8"))
  assert.equal(report.workersByProvider.length,4)
  assert.equal(report.workersByProvider[0].startup.p95Ms,8000)
  assert.equal(report.sandboxChargesByAdapter[0].amounts[0].amountMicros,"55000")
  await board.getByRole("button",{name:/Inspect partner-x/}).click()
  await page.getByRole("list",{name:"Sandbox partner-x Pods"}).waitFor()
  await board.getByRole("button",{name:/Open latest Agent37 trace/}).click()
  await page.getByRole("region",{name:"Trace",exact:true}).getByText(traceId).waitFor()
  await page.getByRole("group",{name:"Compute runtime"}).getByRole("button",{name:"Kubernetes"}).click()
  assert.equal(await board.getByText("Accrued charges").count(),0)
  assert.equal(await board.getByRole("listitem").count(),1)
  await page.getByRole("button",{name:"All runtimes"}).click()
  await page.setViewportSize({width:390,height:844})
  await board.getByRole("button",{name:"Startup",exact:true}).click()
  await capture("compute-comparison-phone")
  assert.deepEqual(errors,[])
  console.log("Passed four provider groups, resource metrics, cost separation, JSON export, inventory, trace selection and mobile layout.")
} finally {
  await browser.close()
}
