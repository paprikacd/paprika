// Run against the loopback URL printed by sandbox:local -serve -console-dir.
// The browser uses the same exported route, Connect service and configured provider as a user.
import assert from "node:assert/strict"
import { randomBytes, randomUUID } from "node:crypto"
import { mkdir, writeFile } from "node:fs/promises"
import path from "node:path"
import { chromium } from "playwright"
import { exerciseInterfaces } from "./workloads-interfaces.mjs"
import { observeAgent } from "./workloads-agent.mjs"

const url = new URL(process.env.PAPRIKA_WORKLOADS_URL)
const namespace = "paprika-sandbox-local"
assert.equal(url.protocol, "http:")
assert.equal(url.hostname, "127.0.0.1")
assert.equal(url.pathname, "/dashboard/workloads/")
assert.equal(url.searchParams.get("namespace"), namespace)
const artifactDir = process.env.PAPRIKA_SCREENSHOTS
const browser = await chromium.launch()
const page = await browser.newPage({ viewport: { width: 1440, height: 960 } })
page.setDefaultTimeout(30_000)
const name = `browser-${randomUUID().slice(0, 8)}`
const rpc = method => `${url.origin}/paprika.v1.PaprikaService/${method}`
// Give both browser RPCs an actual client span identity before sending them.
const traceId = randomBytes(16).toString("hex")
const rpcSpans = new Map(["CreateWorkload", "CreateWorkloadRun"].map(method => [method, randomBytes(8).toString("hex")]))
for (const [method, id] of rpcSpans) {
  await page.route(rpc(method), route => route.continue({ headers: { ...route.request().headers(), traceparent: `00-${traceId}-${id}-01` } }), { times: 1 })
}
let uid
let witness
async function detail() {
  const response = await page.request.post(rpc("GetWorkload"), { data: { namespace, name, uid }, headers: { "Connect-Protocol-Version": "1" } })
  assert.equal(response.status(), 200)
  return response.json()
}

async function submit(command, expectedCode, output) {
  await page.getByRole("button", { name: "Submit a run", exact: true }).click()
  const dialog = page.getByRole("dialog")
  await dialog.getByLabel("Executable").fill(command[0])
  await dialog.getByLabel("Arguments (one per line)").fill(command.slice(1).join("\n"))
  const name = await dialog.getByLabel("Run name").inputValue()
  await dialog.getByRole("button", { name: "Submit a run" }).click()
  await page.getByRole("button", { name: /^Runs \(/ }).click()
  const item = page.getByRole("listitem").filter({ has: page.getByText(name, { exact: true }) })
  await item.getByText(new RegExp(`Exit ${expectedCode}\\b`)).waitFor({ timeout: 60_000 })
  const phase = expectedCode === 0 ? "Succeeded" : "Failed"
  await item.getByText(phase, { exact: true }).waitFor()
  if (witness) {
    const run = (await detail()).runs.find(r => r.name === name)
    assert.equal(run.phase, phase)
    assert.equal(run.exitCode, expectedCode)
    witness.checkRun(name, command, output, run, "ui")
  }
  return name
}

try {
  await page.goto(url.href)
  await page.getByRole("button", { name: "Create workload", exact: true }).click()
  const dialog = page.getByRole("dialog")
  await dialog.getByLabel("Project", { exact: true }).fill("research-team")
  await dialog.getByLabel("Workload name").fill(name)
  await dialog.getByLabel("Container image").fill("busybox:1.37")
  if (process.env.PAPRIKA_AGENT_KUBECONFIG) await dialog.getByLabel("Provider labels (optional)").fill("provider=paprika-agent")
  const creating = page.waitForResponse(r => r.url() === rpc("CreateWorkload"))
  await dialog.getByRole("button", { name: "Create workload" }).click()
  const response = await creating
  assert.equal(response.status(), 200)
  uid = (await response.json()).workload.uid
  assert.ok(uid)
  await page.getByRole("row").filter({ has: page.getByRole("button", { name, exact: true }) }).getByText("Ready", { exact: true }).waitFor({ timeout: 120_000 })
  await page.getByRole("button", { name, exact: true }).click()
  if (process.env.PAPRIKA_AGENT_KUBECONFIG) {
    witness = observeAgent(process.env.PAPRIKA_AGENT_KUBECONFIG, namespace, (await detail()).workload)
  }
  const nonce = "paprika-" + randomUUID()
  const commandStart = Date.now()
  const runResponse = page.waitForResponse(r => r.url() === rpc("CreateWorkloadRun"))
  const uiRunName = await submit(["/bin/echo", nonce], 0, nonce + "\n")
  if (witness) {
    const trace = witness.provisioningTrace({request: response.request().timing(), runRequest: (await runResponse).request().timing(), command: commandStart, verifiedAt: Date.now(), traceId, rpcSpans})
    if (artifactDir) {
      await mkdir(artifactDir, { recursive: true })
      await writeFile(path.join(artifactDir, "sandbox-provisioning.json"), JSON.stringify(trace, null, 2) + "\n")
    }
    await submit(["/bin/hostname"], 0, witness.podName + "\n")
    await submit(["/bin/false"], 1, null)
    await exerciseInterfaces(page, url.origin, { namespace, name, uid }, witness, uiRunName)
    if (artifactDir) {
      await mkdir(artifactDir, { recursive: true })
      await page.screenshot({ path: path.join(artifactDir, "workloads-runs.png"), fullPage: true })
    }
  }
  await page.getByRole("button", { name: "Overview", exact: true }).click()
  await page.getByRole("heading", { name: "Resource usage" }).waitFor()
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 960 })
    await page.evaluate(() => document.fonts.ready)
    assert.ok(await page.evaluate(width => document.documentElement.scrollWidth <= width, width), `Horizontal overflow at ${width}px`)
    if (artifactDir) {
      await mkdir(artifactDir, { recursive: true })
      await page.screenshot({ path: path.join(artifactDir, `workloads-${width}.png`), fullPage: true })
    }
  }
  await page.getByRole("button", { name: "Inventory", exact: true }).click()
  const row = page.getByRole("button", { name, exact: true })
  assert.ok(await row.evaluate(el => el === document.activeElement), "Inventory returns focus to the chosen instance")
  await row.press("Enter")
  await page.getByRole("button", { name: "Terminate", exact: true }).click()
  await dialog.getByLabel(`Enter ${name} to confirm`).fill(name)
  await dialog.getByRole("button", { name: "Terminate workload" }).click()
  // The narrow inspector hides the inventory even while the workload exists.
  // Confirm deletion against the API and then the visible inventory.
  const deadline = Date.now() + 30_000
  while (true) {
    const inventory = await page.request.post(rpc("ListWorkloads"), { data: { namespace }, headers: { "Connect-Protocol-Version": "1" } })
    assert.equal(inventory.status(), 200)
    if (!((await inventory.json()).workloads ?? []).some(w => w.uid === uid)) break
    assert.ok(Date.now() < deadline, "Timed out waiting for the selected UID to be cleaned up")
    await new Promise(done => setTimeout(done, 200))
  }
  await page.setViewportSize({ width: 1440, height: 960 })
  await page.getByRole("button", { name: "Refresh workloads" }).click()
  await page.getByRole("heading", { name: "Workload inventory" }).waitFor()
  await row.waitFor({ state: "detached" })
  if (witness) {
    witness.checkCleanup()
    if (artifactDir) await writeFile(path.join(artifactDir, "agent-receipt.json"), JSON.stringify(witness.proof, null, 2) + "\n")
    console.log("PAPRIKA_AGENT_RECEIPT", JSON.stringify(witness.proof))
  }
  uid = undefined
  console.log("Passed workload creation, execution, responsive inventory and cleanup.")
} finally {
  try {
    if (uid) await page.request.post(rpc("TerminateWorkload"), { data: { namespace, name, uid }, headers: { "Connect-Protocol-Version": "1" } })
  } finally {
    await browser.close()
  }
}
