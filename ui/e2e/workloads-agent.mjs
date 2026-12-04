import assert from "node:assert/strict"
import { readFileSync } from "node:fs"
import { provisioningDashboard } from "./sandbox-provisioning-trace.mjs"
import { execFileSync } from "node:child_process"

// An independent, read-only observer of the disposable cluster created by the lab.
export function observeAgent(config, namespace, workload) {
  const get = (ns, ...args) => execFileSync("kubectl", ["--kubeconfig", config, "--namespace", ns, "get", ...args], { encoding: "utf8", timeout: 15_000 })
  const podName = "sb-" + workload.uid
  const pod = () => JSON.parse(get(namespace, "pod", podName, "--show-managed-fields", "-o", "json"))
  const instance = pod()
  const agent = JSON.parse(get("paprika-agent-system", "pod", "paprika-agent", "-o", "json"))
  const container = p => p.status.containerStatuses.find(c => c.name === "workload")
  const running = container(instance)
  assert.equal(workload.adapter, "paprika-agent")
  assert.equal(workload.providerId, instance.metadata.uid)
  assert.ok(instance.metadata.ownerReferences.some(o => o.controller && o.uid === workload.uid && o.kind === "Sandbox"))
  assert.ok(instance.metadata.managedFields.some(m => m.manager === "paprika" && m.operation === "Apply"))
  assert.equal(instance.metadata.labels["app.paprika.io/name"], workload.name)
  assert.equal(instance.spec.automountServiceAccountToken, false)
  assert.ok(instance.spec.securityContext.runAsNonRoot)
  assert.ok(running?.ready && running.state.running)
  assert.match(running.containerID, /^containerd:\/\/[a-f0-9]+$/)
  assert.match(running.imageID, /sha256:[a-f0-9]{64}/)
  assert.equal(running.restartCount, 0)
  assert.ok(agent.status.containerStatuses[0].ready)
  assert.ok(agent.spec.containers[0].args.includes("--mode=agent"))
  const proof = {
    provider: workload.adapter, sandboxUID: workload.uid, agentPodUID: agent.metadata.uid,
    agentImageID: agent.status.containerStatuses[0].imageID, agentMode: "agent", podName, podUID: instance.metadata.uid,
    node: instance.spec.nodeName, image: running.image, imageID: running.imageID,
    containerID: running.containerID, runs: [],
  }
  return {
    podName, proof,
    provisioningTrace(capture) {
      const sandbox = JSON.parse(get(namespace, "sandbox", workload.name, "-o", "json"))
      assert.equal(sandbox.metadata.uid, workload.uid)
      assert.ok(proof.runs.some(run => run.surface === "ui" && run.command[0] === "/bin/echo" && run.exitCode === 0))
      // The lab can still be writing a span from a later reconcile.
      const lines = readFileSync(process.env.PAPRIKA_AGENT_SPAN_FILE, "utf8").split("\n")
      const measured = lines.slice(0, -1).map(line => JSON.parse(line)).filter(s => s.traceId === capture.traceId)
      return provisioningDashboard({ ...capture, measured, sandbox, pod: instance, container: running })
    },
    checkRun(name, command, expectedOutput, run, surface) {
      const cr = JSON.parse(get(namespace, "sandboxrun", name, "-o", "json"))
      assert.equal(cr.spec.sandboxRef.uid, workload.uid)
      assert.deepEqual(cr.spec.command, command)
      assert.equal(cr.status.sandboxUID, workload.uid)
      assert.equal(cr.status.attempt, 1)
      assert.equal(cr.status.phase, run.phase)
      assert.equal(cr.status.exitCode, run.exitCode)
      if (expectedOutput !== null) assert.equal(run.outcomeMessage, expectedOutput)
      const current = pod()
      assert.equal(current.metadata.uid, proof.podUID)
      assert.equal(container(current).containerID, proof.containerID)
      proof.runs.push({ surface, name, uid: cr.metadata.uid, command, stdout: expectedOutput === null ? undefined : run.outcomeMessage, exitCode: run.exitCode, phase: run.phase })
    },
    checkCleanup() {
      assert.equal(get(namespace, "pod", podName, "--ignore-not-found", "-o", "name").trim(), "")
      assert.equal(get(namespace, "sandbox", workload.name, "--ignore-not-found", "-o", "name").trim(), "")
      proof.cleanup = { sandboxAbsent: true, podAbsent: true }
    },
  }
}
