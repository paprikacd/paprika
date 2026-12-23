// Exercise the shipped catalog in a fresh browser, not a separate renderer fixture.
import assert from "node:assert/strict"
import { mkdir, readFile, writeFile } from "node:fs/promises"
import { fileURLToPath } from "node:url"
import { resolve, join } from "node:path"
import { chromium } from "playwright"
import {openInsightsPlace} from "./gamma-controls.mjs"

const root=resolve(fileURLToPath(new URL("../../",import.meta.url)))
const base=process.env.INSIGHTS_E2E_URL || "http://127.0.0.1:3015"
const output=join(root,"artifacts/insights/repository-examples/browser")
const catalog=JSON.parse(await readFile(join(root,"ui/packages/insights/src/repository-examples/catalog.json"),"utf8"))
const reports=[],errors=[],liveRequests=[]
await mkdir(output,{recursive:true})
const browser=await chromium.launch({headless:true})
const context=await browser.newContext({viewport:{width:1440,height:1000}})
const page=await context.newPage()
page.on("pageerror",error=>errors.push(error.message))
page.on("request",request=>{if(new URL(request.url()).pathname.startsWith("/api/insights"))liveRequests.push(new URL(request.url()).pathname)})
async function check(name,run){await run();reports.push({name,passed:true});console.log(`PASS ${name}`)}
async function open(dashboard,theme){
  await page.goto(`${base}/dashboard/insights/?example=1&dashboard=${encodeURIComponent(dashboard.id)}`)
  await page.getByRole("heading",{name:dashboard.title,exact:true}).waitFor()
  await page.evaluate(value=>{localStorage.setItem("paprika-insights-theme",value);window.dispatchEvent(new Event("paprika-insights-theme-change"))},theme)
}
try{
  for(const theme of ["light","dark"]){
    for(const entry of catalog){for(const dashboard of entry.sample.dashboards){
      await check(`${theme}: ${dashboard.title} renders every source widget`,async()=>{
        await open(dashboard,theme)
        for(const widget of dashboard.widgets){
          const tile=page.locator(`[data-widget-id="${widget.id}"]`)
          await tile.scrollIntoViewIfNeeded()
          await tile.getByRole("status",{name:"Loading widget"}).waitFor({state:"hidden",timeout:20000})
          // Allow the query effect after an intersection becomes visible.
          await page.waitForFunction(id=>{const element=document.querySelector(`[data-widget-id="${id}"]`);return element && !element.querySelector('[aria-busy="true"]')},widget.id)
          const alerts=await tile.getByRole("alert").allTextContents()
          assert.deepEqual(alerts,[],`${dashboard.id}/${widget.id}: ${alerts.join(" ")}`)
          // A dashboard whose variables load from the data shows its tiles before their first query starts, so
          // give the content a moment to arrive before judging it.
          await page.waitForFunction(({id,title})=>(document.querySelector(`[data-widget-id="${id}"]`)?.innerText.trim().length??0)>title.length,{id:widget.id,title:widget.title},{timeout:20000}).catch(()=>{})
          assert.ok((await tile.innerText()).trim().length>widget.title.length,`${dashboard.id}/${widget.id}: widget has no visible content`)
        }
        const overflow=await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth+1)
        assert.equal(overflow,false,"Dashboard widened the viewport")
        await page.evaluate(()=>scrollTo(0,0))
        await page.screenshot({path:join(output,`${dashboard.id}-${theme}.png`)})
      })
    }}
  }
  await check("Gallery exposes provenance and portable query closure",async()=>{
    await openInsightsPlace(page,"Dashboards")
    await page.getByRole("button",{name:"Examples",exact:true}).click()
    await page.getByRole("region",{name:"Repository examples"}).waitFor()
    const entry=catalog.find(item=>item.id==="uptime-overview")
    await page.getByRole("textbox",{name:"Find an example"}).fill(entry.title)
    await page.getByRole("button").filter({has:page.getByText(entry.title,{exact:true})}).click()
    await page.getByText("Source provenance",{exact:true}).click()
    assert.ok((await page.getByRole("region",{name:"Repository examples"}).innerText()).includes(entry.source.revision))
    const saved=page.waitForEvent("download")
    await page.getByRole("button",{name:"Download bundle"}).click()
    const download=await saved
    const path=await download.path()
    const exported=JSON.parse(await readFile(path,"utf8"))
    assert.equal(exported.kind,"PaprikaDashboardLibrary")
    assert.equal(exported.schemaVersion,1)
    assert.deepEqual(exported.dashboards,entry.sample.dashboards)
    assert.deepEqual(exported.savedQueries,entry.sample.savedQueries)
    await page.getByRole("button",{name:"Close examples"}).click()
  })
  await check("Kubernetes explorer follows a drilldown and filters by a chosen pod",async()=>{
    const tile=id=>page.locator(`[data-widget-id="${id}"]`)
    const choose=async(id,name)=>{
      await tile(id).scrollIntoViewIfNeeded()
      await tile(id).getByRole("button",{name}).first().click()
      // Choosing a mark also opens its detail card. Close it, so it cannot cover the tile's header.
      await page.keyboard.press("Escape");await page.mouse.move(5,5)
    }
    const variables=()=>JSON.parse(new URL(page.url()).searchParams.get("vars")??"{}")
    await page.goto(`${base}/dashboard/insights/?example=1&dashboard=example-paprika-kubernetes-cluster`)
    await page.getByRole("heading",{name:"Cluster · Sample",exact:true}).waitFor()
    // One deployment has a replica waiting for a node. Its cell opens the workload dashboard for that deployment.
    await choose("cluster-deployment-availability",/^search: 67%/)
    await tile("cluster-deployment-availability").getByRole("button",{name:/Open related dashboard/}).click()
    await page.getByRole("menuitem",{name:/Open workload/}).click()
    await page.getByRole("heading",{name:"Workload · Sample",exact:true}).waitFor()
    assert.deepEqual(variables(),{deployment:"search",namespace:"catalog"})
    assert.ok(new URL(page.url()).searchParams.get("from"),"A drilldown carries the time range")
    await tile("workload-availability").getByText("Below desired").first().waitFor()
    assert.match(await tile("workload-availability").innerText(),/67/)
    // On the namespace dashboard a pod's bar sets the Pods variable, and the pod charts narrow to it.
    await page.goto(`${base}/dashboard/insights/?example=1&dashboard=example-paprika-kubernetes-namespace`)
    await page.getByRole("heading",{name:"Namespace · Sample",exact:true}).waitFor()
    await tile("namespace-memory-by-pod").scrollIntoViewIfNeeded()
    await tile("namespace-memory-by-pod").getByText(/payments-api-/).first().waitFor()
    await choose("namespace-pod-resources",/ledger-d3w6m.*usage/)
    await page.waitForFunction(()=>(new URL(location.href).searchParams.get("vars")??"").includes("ledger-d3w6m"))
    assert.deepEqual(variables(),{namespace:"payments",pod:["ledger-d3w6m"]})
    await tile("namespace-memory-by-pod").scrollIntoViewIfNeeded()
    await page.waitForFunction(()=>!/payments-api-/.test(document.querySelector('[data-widget-id="namespace-memory-by-pod"]')?.textContent??"payments-api-"))
    assert.match(await tile("namespace-memory-by-pod").innerText(),/ledger-d3w6m/)
    assert.deepEqual(await page.locator('[data-widget-id^="namespace-"] [role="alert"]').allTextContents(),[])
  })
  await check("Existing edited workspace survives reload",async()=>{
    const queriesBefore=await page.evaluate(()=>JSON.parse(localStorage.getItem("paprika.insights.example-queries.v1")))
    assert.ok(Array.isArray(queriesBefore) && queriesBefore.length>0,"Seeded queries must persist independently of dashboard references")
    const dashboard=catalog[0].sample.dashboards[0]
    await page.evaluate(value=>localStorage.setItem("paprika-insights-example-v1",JSON.stringify({dashboards:[{...value,title:"My preserved example"}],activeId:value.id})),dashboard)
    await page.goto(`${base}/dashboard/insights/?example=1&dashboard=${dashboard.id}`)
    await page.getByRole("heading",{name:"My preserved example",exact:true}).waitFor()
    const stored=await page.evaluate(()=>JSON.parse(localStorage.getItem("paprika-insights-example-v1")))
    assert.equal(stored.dashboards.length,1)
    assert.equal(stored.dashboards[0].title,"My preserved example")
    const queriesAfter=await page.evaluate(()=>JSON.parse(localStorage.getItem("paprika.insights.example-queries.v1")))
    assert.deepEqual(queriesAfter,queriesBefore,"Removing dashboards must preserve orphaned saved queries and their versions")
  })
  await check("A workspace stored on an earlier visit gains the dashboards added since, and a link to one opens",async()=>{
    // An earlier visit stored the library as it was then, and nothing recorded which later additions it has been offered.
    const dashboard=catalog[0].sample.dashboards[0]
    await page.evaluate(value=>{localStorage.setItem("paprika-insights-example-v1",JSON.stringify({dashboards:[{...value,title:"My preserved example"}],activeId:value.id}));localStorage.removeItem("paprika-insights-example-library-v1")},dashboard)
    await page.goto(`${base}/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service`)
    await page.getByRole("heading",{name:"Service health · Sample",exact:true}).waitFor()
    const stored=await page.evaluate(()=>JSON.parse(localStorage.getItem("paprika-insights-example-v1")))
    assert.equal(stored.dashboards[0].title,"My preserved example")
    assert.deepEqual(stored.dashboards.slice(1).map(item=>item.id),["example-paprika-kubernetes-cluster","example-paprika-kubernetes-namespace","example-paprika-kubernetes-workload","example-paprika-storefront-service","example-paprika-storefront-reliability","example-paprika-storefront-edge","example-paprika-studies-grid","example-paprika-studies-inference","example-paprika-studies-market",
      // paprika-charts added the paprika-showcase collection, offered to returning visitors as a library addition.
      "example-paprika-atlas-command","example-paprika-platform-command","example-paprika-finops-mesh","example-paprika-signal-lab"])
    // The dashboards' event markers read saved queries, which arrive with the dashboards.
    const queries=await page.evaluate(()=>JSON.parse(localStorage.getItem("paprika.insights.example-queries.v1")))
    for(const id of ["ex-paprika-storefront-events","ex-paprika-storefront-incidents","ex-paprika-studies-inference-events"]) assert.ok(queries.some(query=>query.id===id),`The added dashboards' saved query ${id} must be added with them`)
    const tile=page.locator('[data-widget-id="service-latency-quantiles"]')
    await tile.scrollIntoViewIfNeeded()
    await page.waitForFunction(()=>{const element=document.querySelector('[data-widget-id="service-latency-quantiles"]');return element && !element.querySelector('[aria-busy="true"]')})
    assert.deepEqual(await tile.getByRole("alert").allTextContents(),[])
    // A dashboard removed after that stays removed on the next visit.
    await page.evaluate(()=>{const workspace=JSON.parse(localStorage.getItem("paprika-insights-example-v1"));workspace.dashboards=workspace.dashboards.filter(item=>item.id!=="example-paprika-storefront-edge");localStorage.setItem("paprika-insights-example-v1",JSON.stringify(workspace))})
    await page.reload()
    await page.getByRole("heading",{name:"Service health · Sample",exact:true}).waitFor()
    assert.equal((await page.evaluate(()=>JSON.parse(localStorage.getItem("paprika-insights-example-v1")))).dashboards.some(item=>item.id==="example-paprika-storefront-edge"),false)
  })
  await check("Sample mode makes no live provider requests and has no runtime errors",async()=>{assert.deepEqual(liveRequests,[]);assert.deepEqual(errors,[])})
}catch(error){
  await page.screenshot({path:join(output,"failure.png"),fullPage:true}).catch(()=>{})
  await writeFile(join(output,"failure.txt"),`${error.stack}\n${await page.locator("body").innerText()}\n${JSON.stringify(errors)}`)
  process.exitCode=1
  console.error(error.message)
}finally{
  await writeFile(join(output,"report.json"),JSON.stringify({reports,errors,liveRequests},null,2))
  await context.close();await browser.close()
}
