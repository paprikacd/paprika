// Run against the loopback URL printed by sandbox:local -serve -console-dir.
// The browser uses the same exported route, Connect service and emulator as a user.
import assert from "node:assert/strict"
import { randomUUID } from "node:crypto"
import { mkdir } from "node:fs/promises"
import path from "node:path"
import { chromium } from "playwright"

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
let uid
try {
  await page.goto(url.href)
  await page.getByRole("button", { name: "Create workload", exact: true }).click()
  const dialog = page.getByRole("dialog")
  await dialog.getByLabel("Project", { exact: true }).fill("research-team")
  await dialog.getByLabel("Workload name").fill(name)
  await dialog.getByLabel("Container image").fill("busybox:1.37")
  const creating = page.waitForResponse(r => r.url() === rpc("CreateWorkload"))
  await dialog.getByRole("button", { name: "Create workload" }).click()
  const response = await creating
  assert.equal(response.status(), 200)
  uid = (await response.json()).workload.uid
  assert.ok(uid)
  await page.getByRole("row").filter({ has: page.getByRole("button", { name, exact: true }) }).getByText("Ready", { exact: true }).waitFor()
  await page.getByRole("button", { name, exact: true }).click()
  await page.getByRole("button", { name: "Submit a run", exact: true }).click()
  await dialog.getByLabel("Executable").fill("/bin/echo")
  await dialog.getByLabel("Arguments (one per line)").fill("browser receipt")
  const run = await dialog.getByLabel("Run name").inputValue()
  await dialog.getByRole("button", { name: "Submit a run" }).click()
  await page.getByRole("button", { name: /^Runs \(/ }).click()
  await page.getByText(run, { exact: true }).waitFor()
  await page.getByText(/Exit 0/).waitFor()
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
  await page.getByRole("table", { name: "Workload inventory" }).waitFor()
  await row.waitFor({ state: "detached" })
  uid = undefined
  console.log("Passed workload creation, execution, responsive inventory and cleanup.")
} finally {
  try {
    if (uid) await page.request.post(rpc("TerminateWorkload"), { data: { namespace, name, uid }, headers: { "Connect-Protocol-Version": "1" } })
  } finally {
    await browser.close()
  }
}
