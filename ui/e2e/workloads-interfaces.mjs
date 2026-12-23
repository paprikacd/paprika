import assert from "node:assert/strict"
import { randomUUID } from "node:crypto"
import { readFile } from "node:fs/promises"
import { setTimeout as delay } from "node:timers/promises"

// Drive the wire protocols independently of the browser's own API client.
async function connectMcp(origin, token) {
  const endpoint = new URL("/mcp", origin)
  const headers = { "Content-Type": "application/json", Accept: "application/json, text/event-stream", Authorization: "Bearer " + token }
  let next = 0
  async function request(method, params, notification = false) {
    const id = notification ? undefined : ++next
    const res = await fetch(endpoint, { method: "POST", headers, redirect: "error", signal: AbortSignal.timeout(15_000),
      body: JSON.stringify({ jsonrpc: "2.0", id, method, params }) })
    assert.equal(res.status, notification ? 202 : 200, method)
    if (notification) return
    const frame = await res.json()
    assert.equal(frame.id, id)
    return frame
  }
  const init = await request("initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "paprika-hosted-acceptance", version: "1" } })
  assert.equal(init.result.serverInfo.name, "paprika")
  assert.ok(init.result.capabilities.tools)
  headers["MCP-Protocol-Version"] = init.result.protocolVersion
  await request("notifications/initialized", undefined, true)
  return {
    version: init.result.protocolVersion,
    async tools() { return (await request("tools/list", {})).result.tools.map(t => t.name) },
    async call(name, args) { return request("tools/call", { name, arguments: args }) },
  }
}

function success(frame) {
  assert.ok(!frame.error && !frame.result?.isError, "Paprika MCP rejected the call")
  return frame.result.structuredContent
}

export async function exerciseInterfaces(page, origin, address, witness, uiRunName) {
  const { editor, reader } = JSON.parse(await readFile(process.env.PAPRIKA_AGENT_MCP_TOKEN_FILE, "utf8"))
  const unauth = await fetch(new URL("/mcp", origin), { method: "POST", redirect: "error" })
  assert.equal(unauth.status, 401)
  const mcp = await connectMcp(origin, editor)
  const read = await connectMcp(origin, reader)
  const listed = await mcp.tools()
  for (const name of ["list_workloads", "get_workload", "create_workload", "create_workload_run", "terminate_workload"]) assert.ok(listed.includes(name), name)
  const inv = success(await read.call("list_workloads", { namespace: address.namespace })).workloads
  assert.ok(inv.some(w => w.uid === address.uid && w.name === address.name))
  const denied = await read.call("terminate_workload", address)
  assert.ok(denied.error?.code === -32001 || denied.result?.isError === true, "reader must not receive a confirmation token")
  const preview = success(await mcp.call("terminate_workload", address))
  assert.ok(preview.confirmation_token && preview.tool === "terminate_workload")

  const raw = (method, body) => fetch(new URL("/paprika.v1.PaprikaService/" + method, origin),
    { method: "POST", headers: { "Content-Type": "application/json", "Connect-Protocol-Version": "1" },
      body: JSON.stringify(body), redirect: "error", signal: AbortSignal.timeout(15_000) })
  for (const surface of ["mcp", "api"]) {
    const runName = surface + "-" + randomUUID().slice(0, 8)
    const output = surface + "-" + randomUUID()
    const command = ["/bin/echo", output]
    if (surface === "mcp") {
      const args = { ...address, run_name: runName, command, timeout_seconds: 30 }
      const pending = success(await mcp.call("create_workload_run", args))
      assert.equal(pending.tool, "create_workload_run")
      assert.ok(pending.confirmation_token)
      const before = success(await read.call("get_workload", address))
      assert.ok(!(before.runs ?? []).some(r => r.name === runName))
      assert.equal(success(await mcp.call("create_workload_run", { ...args, confirmation_token: pending.confirmation_token })).run.name, runName)
    } else {
      const args = { ...address, runName, command, timeoutSeconds: 30 }
      const res = await raw("CreateWorkloadRun", args)
      assert.equal(res.status, 200)
      assert.equal((await res.json()).run.name, runName)
      const duplicate = await raw("CreateWorkloadRun", args)
      assert.equal(duplicate.status, 409)
      assert.equal((await duplicate.json()).code, "already_exists")
    }
    const deadline = Date.now() + 60_000
    let run
    while (true) {
      const res = await raw("GetWorkload", address)
      assert.equal(res.status, 200)
      const detail = await res.json()
      assert.equal(detail.workload.uid, address.uid)
      run = detail.runs?.find(item => item.name === runName)
      if (run?.phase === "Succeeded") break
      assert.ok(run?.phase !== "Failed" && Date.now() < deadline, "Command did not succeed on " + surface)
      await delay(750)
    }
    assert.equal(run.exitCode, 0)
    assert.equal(run.outcomeMessage, output + "\n")
    const detail = success(await read.call("get_workload", address))
    assert.equal(detail.workload.providerId, witness.proof.podUID)
    assert.equal(detail.runs.find(r => r.name === runName).outcomeMessage, output + "\n")
    assert.ok(detail.runs.some(r => r.name === uiRunName && r.exitCode === 0))
    // The table names the run. What it printed is beside it, once it is picked.
    await page.getByRole("table", { name: "Runs" }).getByRole("button", { name: runName, exact: true }).click({ timeout: 30_000 })
    await page.getByRole("region", { name: "Run details" }).getByText(output, { exact: false }).waitFor()
    witness.checkRun(runName, command, output + "\n", run, surface)
  }
  witness.proof.interfaces = { mcpProtocol: mcp.version, connectProtocol: "1", browser: "Chromium",
    anonymousMcpStatus: unauth.status, readerWriteDenied: true, terminationPreviewVerified: true, duplicateRunStatus: 409 }
}
