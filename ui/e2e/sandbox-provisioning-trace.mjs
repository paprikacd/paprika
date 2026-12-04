// Assemble a recording from the browser's CreateWorkload request and the
// Kubernetes objects witnessed by this acceptance run. Kubernetes timestamp
// fields are second-resolution events, not measurements of component latency.
import assert from "node:assert/strict"
import { randomBytes } from "node:crypto"

export function provisioningDashboard({ request, sandbox, pod, container, command, verifiedAt }) {
  const started = request.startTime
  const spans = []
  function span(service, operation, startTime, durationMs, parentSpanId, extra = {}) {
    assert.ok(Number.isFinite(startTime) && Number.isFinite(durationMs) && durationMs >= 0, operation)
    const spanId = randomBytes(8).toString("hex")
    spans.push({ spanId, ...(parentSpanId && { parentSpanId }), service, operation, startTime, durationMs, status: "ok", ...extra })
    return spanId
  }
  const root = span("Acceptance client", "Create sandbox to verified workload output", started, verifiedAt - started)
  span("Paprika Connect API", "CreateWorkload", started, request.responseEnd, root, { httpStatus: 200 })
  const event = (service, name, timestamp) => span(service, name, Date.parse(timestamp), 0, root)
  event("Kubernetes API", "Sandbox created", sandbox.metadata.creationTimestamp)
  event("Paprika agent", "Workload Pod created", pod.metadata.creationTimestamp)
  for (const [type, service, label] of [["PodScheduled", "Kubernetes scheduler", "Workload Pod scheduled"], ["Ready", "Kubelet", "Workload Pod ready"]]) {
    const condition = pod.status.conditions.find(c => c.type === type && c.status === "True")
    assert.ok(condition, type)
    event(service, label, condition.lastTransitionTime)
  }
  event("Container runtime", "BusyBox workload container running", container.state.running.startedAt)
  span("Acceptance client", "Run /bin/echo and verify its output", command, verifiedAt - command, root)
  const traceId = randomBytes(16).toString("hex")
  return {
    schemaVersion: 1, id: "sandbox-provision-" + traceId, title: "Sandbox provisioning", timeRange: "1h", refreshInterval: 0, widgets: [],
    traceCapture: { traceId, openOnLoad: true, title: "Create sandbox → verified BusyBox response", source: "Paprika agent on Kubernetes",
      description: "A browser CreateWorkload request, a scheduler-assigned Pod and a nonce echoed by that same container. Kubernetes timestamps are second-resolution milestones. The client intervals include observed wait time.", spans },
  }
}
