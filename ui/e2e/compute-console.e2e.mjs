// Verify the exported console against the running, isolated compute demo.
import assert from "node:assert/strict"
import { mkdir, writeFile } from "node:fs/promises"
import path from "node:path"
import { chromium } from "playwright"

const url = new URL(process.env.PAPRIKA_COMPUTE_URL)
assert.equal(url.origin.startsWith("http://127.0.0.1:"), true)
assert.equal(url.pathname, "/dashboard/compute/")
const traceId = process.env.PAPRIKA_COMPUTE_TRACE_ID
const provider = process.env.PAPRIKA_COMPUTE_PROVIDER ?? "Local"
const evidence = process.env.PAPRIKA_SCREENSHOTS
if (evidence) await mkdir(evidence, { recursive: true })
const browser = await chromium.launch()
try {
  const page = await browser.newPage({viewport: {width: 1440, height: 1000}})
  page.setDefaultTimeout(30_000)
  await page.goto(url.href)
  await page.getByRole("group", {name: "Compute runtime"}).getByRole("button", {name: "Sandbox", exact: true}).click()
  await page.getByRole("list", {name: `Sandbox ${provider} workers`}).getByText("Ready", {exact: true}).waitFor()
  await page.getByRole("list", {name: `Sandbox ${provider} workers`}).getByText("Micropod", {exact: true}).waitFor()
  await page.getByRole("list", {name: `Sandbox ${provider} workers`}).getByRole("button", {name: /^Inspect VM /}).click()
  const vm = page.getByRole("region", {name: /^VM details for /})
  await vm.getByText("Scheduling capacity").waitFor()
  await vm.getByText("Disk", {exact: true}).waitFor()
  if (evidence) await page.screenshot({path: path.join(evidence, "sandbox-vm.png"), fullPage:true})
  await vm.getByRole("button", {name: "Close", exact: true}).click()
  await page.getByRole("list", {name: `Sandbox ${provider} Pods`}).getByRole("button", {name: /micropod-web/}).click()
  const containers = page.getByRole("region", {name: "Containers"})
  await containers.getByText(/docker:\/\/[a-f0-9]{64}/).waitFor()
  await containers.getByText(/\d+(\.\d+)? (KiB|MiB)/).waitFor()
  if (evidence) await page.screenshot({path: path.join(evidence, "micropod-containers.png"), fullPage:true})

  await page.getByRole("button", {name:"Logs",exact:true}).click()
  await page.getByLabel("Container logs").getByText("Micropod is serving").waitFor()
  if (evidence) await page.screenshot({path:path.join(evidence,"micropod-logs.png"),fullPage:true})

  await page.getByRole("button", {name:"Trace",exact:true}).click()
  const waterfall = page.getByRole("region", {name:`Trace ${traceId} waterfall`})
  await waterfall.getByText("node.pod.reconcile", {exact:true}).waitFor()
  await waterfall.getByText("cri.RunPodSandbox", {exact:true}).waitFor()
  await waterfall.getByText("kubectl.apply_to_ready", {exact:true}).waitFor()
  if (evidence) await page.screenshot({path:path.join(evidence,"micropod-trace.png"),fullPage:true})

  await page.getByRole("group", {name: "Compute runtime"}).getByRole("button", {name: "Instance", exact: true}).click()
  await page.getByRole("region", {name: "Instance"}).getByText("No workers or Pods reported for this runtime.").waitFor()
  await page.getByRole("group", {name: "Compute runtime"}).getByRole("button", {name: "Kubernetes", exact: true}).click()
  await page.getByRole("list", {name: /^Kubernetes .* Pods$/}).getByRole("button", {name:/kubernetes-web/}).click()
  await page.getByRole("region", {name:"Containers"}).getByText(/containerd:\/\/[a-f0-9]{64}/).waitFor()
  await page.getByRole("button", {name:"Logs",exact:true}).click()
  await page.getByLabel("Container logs").getByText("Kubernetes is serving").waitFor()
  if (evidence) await page.screenshot({path:path.join(evidence,"kubernetes-logs.png"),fullPage:true})

  const mobile = await browser.newPage({viewport:{width:390,height:844},isMobile:true,hasTouch:true})
  await mobile.goto(url.href)
  await mobile.getByRole("list",{name:`Sandbox ${provider} Pods`}).getByRole("button",{name:/micropod-web/}).click()
  await mobile.getByRole("button",{name:"Logs",exact:true}).click()
  await mobile.getByLabel("Container logs").waitFor()
  assert.equal(await mobile.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), true)
  if (evidence) await mobile.screenshot({path:path.join(evidence,"compute-mobile.png"),fullPage:true})
  if (evidence) await writeFile(path.join(evidence,"browser.json"), JSON.stringify({passed:true,traceId,viewports:[1440,390]})+"\n")
} finally {
  await browser.close()
}
