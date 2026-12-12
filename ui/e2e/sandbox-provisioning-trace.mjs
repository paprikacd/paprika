// Assemble a recording from the browser's CreateWorkload request and the
// Kubernetes objects witnessed by this acceptance run. Kubernetes timestamp
// fields are second-resolution events, not measurements of component latency.
import assert from "node:assert/strict"
import { randomBytes } from "node:crypto"

export function provisioningDashboard({ request, runRequest, sandbox, pod, container, command, verifiedAt, traceId, rpcSpans, measured }) {
  const started = request.startTime
  const spans = []
  function span(service, operation, startTime, durationMs, parentSpanId, extra = {}) {
    assert.ok(Number.isFinite(startTime) && Number.isFinite(durationMs) && durationMs >= 0, operation)
    const spanId = extra.spanId ?? randomBytes(8).toString("hex")
    spans.push({ spanId, ...(parentSpanId && { parentSpanId }), service, operation, startTime, durationMs, status: "ok", ...extra })
    return spanId
  }
  const root = span("Acceptance client", "Create sandbox to verified workload output", started, verifiedAt - started)
  span("Browser", "Submit sandbox", started, request.responseEnd, root, { spanId: rpcSpans.get("CreateWorkload"), httpStatus: 200 })
  span("Browser", "Submit verification command", runRequest.startTime, runRequest.responseEnd, root, { spanId: rpcSpans.get("CreateWorkloadRun"), httpStatus: 200 })
  for (const op of ["sandbox.provider.apply", "sandbox.provider.exec"]) {
    assert.ok(measured.some(s => s.operation === op && s.status === "ok"), "missing successful " + op)
  }
  for (const s of measured) {
    const rest = { ...s }
    delete rest.traceId
    spans.push({ ...rest, service: s.service === "paprika.agentclient" ? "Paprika provider client" : "Paprika Connect API" })
  }
  for (const s of measured) assert.ok(spans.some(p => p.spanId === s.parentSpanId), "missing parent for " + s.operation)
  const event = (service, name, timestamp) => span(service, name, Date.parse(timestamp), 0, root)
  event("Kubernetes API", "Sandbox created", sandbox.metadata.creationTimestamp)
  event("Paprika agent", "Workload Pod created", pod.metadata.creationTimestamp)
  for (const [type, service, label] of [["PodScheduled", "Kubernetes scheduler", "Workload Pod scheduled"], ["Ready", "Kubelet", "Workload Pod ready"]]) {
    const condition = pod.status.conditions.find(c => c.type === type && c.status === "True")
    assert.ok(condition, type)
    event(service, label, condition.lastTransitionTime)
  }
  event("Container runtime", "BusyBox workload container running", container.state.running.startedAt)
  span("Browser", "Prepare verification request", command, Math.max(0, runRequest.startTime - command), root)
  const exec = measured.find(s => s.operation === "sandbox.provider.exec" && s.status === "ok")
  const runAccepted = runRequest.startTime + runRequest.responseEnd
  if (exec.startTime > runAccepted) span("Acceptance client", "Command accepted to provider exec", runAccepted, exec.startTime - runAccepted, root)
  const execEnd = exec.startTime + exec.durationMs
  if (execEnd <= verifiedAt) span("Browser", "Observe and verify completed run", execEnd, verifiedAt - execEnd, root)
  return {
    schemaVersion: 1, id: "sandbox-provision-" + traceId, title: "Sandbox provisioning", timeRange: "1h", refreshInterval: 0, widgets: [],
    traceCapture: { traceId, openOnLoad: true, title: "Create sandbox → verified BusyBox response", source: "Paprika agent on Kubernetes",
      description: "A browser CreateWorkload request, a scheduler-assigned Pod and a nonce echoed by that same container. Kubernetes timestamps are second-resolution milestones. Provider spans time the agent HTTP submission and Kubernetes exec round trip. Browser observation includes UI polling.", spans },
  }
}
