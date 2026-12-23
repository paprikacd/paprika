import { ArrowRight } from "lucide-react"

import { BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import type { ComputePod, ComputeWorker } from "@/gen/paprika/v1/workloads_pb"

import { charge, cpu, memory, timestamp, tone } from "../workloads/workload-model"
import { agentName, providerName } from "./compute-model"

const pendingStates = ["pending", "creating", "starting", "provisioning", "hydrating", "stopping", "resuming", "recovering", "deleting"]
const failedStates = ["stopped", "deleted", "terminated", "error", "failed", "not-found"]
const providerLabels: Record<string, string> = { ok: "Healthy", unknown: "Unknown", "not-found": "Missing" }
const display = (value: string) => providerLabels[value] ?? value.charAt(0).toUpperCase() + value.slice(1)

function recent(stamp?: string, maxAge = 20_000) {
  const age = Date.now() - Date.parse(stamp ?? "")
  return age >= -5_000 && age <= maxAge
}

export function vmNeedsAttention(worker: ComputeWorker) {
  const vm = worker.vm
  return worker.health !== "Ready" || (recent(vm?.providerObservedAt, 90_000) && !!vm &&
    (["degraded", "unhealthy"].includes(vm.providerHealth) || failedStates.includes(vm.providerState)))
}

function capacityUsed(total?: bigint, available?: bigint) {
  return total !== undefined && available !== undefined && available <= total && available >= 0n
    ? total - available : undefined
}

function utilization(used?: bigint, total?: bigint) {
  return used !== undefined && used >= 0n && total && total > 0n ? Math.min(100, Math.round(100 * Number(used) / Number(total))) : undefined
}

function ResourceRail({ label, used, total, format }: {
  label: string; used?: bigint; total?: bigint; format: (value?: bigint) => string
}) {
  const percent = utilization(used, total)
  const reading = used === undefined ? "Awaiting sample" : format(used)
  return <div className="min-w-0 space-y-1.5">
    <div className="flex items-center justify-between gap-1.5 text-note">
      <span className="font-medium">{label}</span>
      {percent !== undefined && <span className="tabular-nums text-muted-foreground">{percent}%</span>}
    </div>
    <div className="h-1.5 overflow-hidden border border-rule bg-inset" aria-hidden>
      {percent !== undefined && <div className={percent >= 90 ? "h-full bg-status-failed-text" : "h-full bg-steel-600"} style={{ width: `${percent}%` }}/>}
    </div>
    <p className="text-note leading-snug tabular-nums text-muted-foreground">{reading}{total !== undefined && ` / ${format(total)}`}</p>
  </div>
}

function GuestResources({ worker }: { worker: ComputeWorker }) {
  const vm = worker.vm
  const fresh = recent(worker.usage?.observedAt)
  return <div className="grid grid-cols-3 gap-3 sm:gap-4">
    <ResourceRail label="CPU" used={fresh ? worker.usage?.cpuMillicores : undefined} total={vm?.cpuCapacityMillicores} format={cpu}/>
    <ResourceRail label="Memory" used={fresh ? capacityUsed(vm?.memoryCapacityBytes, vm?.memoryAvailableBytes) ?? worker.usage?.memoryBytes : undefined} total={vm?.memoryCapacityBytes} format={memory}/>
    <ResourceRail label="Disk" used={fresh ? capacityUsed(vm?.diskCapacityBytes, vm?.diskAvailableBytes) : undefined} total={vm?.diskCapacityBytes} format={memory}/>
  </div>
}

function ProviderStatus({ worker }: { worker: ComputeWorker }) {
  const vm = worker.vm
  if (!vm) return null
  if (vm.providerObservedAt && !recent(vm.providerObservedAt, 90_000)) return <StatusPill tone="unknown" label="Provider sample stale"/>
  if (!vm.providerState && !vm.providerHealth) return null
  const providerTone = failedStates.includes(vm.providerState) || vm.providerHealth === "unhealthy" ? "failed"
    : vm.providerHealth === "degraded" ? "degraded"
      : pendingStates.includes(vm.providerState) ? "pending" : vm.providerHealth === "ok" ? "healthy" : "unknown"
  return <StatusPill tone={providerTone} label={`${providerName(worker.provider)} ${[vm.providerState, vm.providerHealth].filter(Boolean).map(display).join(" · ")}`}/>
}

export function ComputeVMRow({ worker, selected, onSelect }: {worker: ComputeWorker; selected: boolean; onSelect: () => void}) {
  return <li className={`space-y-3 px-3 py-3 sm:px-4 ${selected ? "bg-inset" : ""}`}>
    <div className="flex flex-wrap items-start justify-between gap-2">
      <button type="button" id={`compute-vm-${worker.name}`} aria-label={`Inspect VM ${worker.name}`}
        aria-pressed={selected} aria-controls={selected ? "compute-vm-detail" : undefined} onClick={onSelect}
        className="group inline-flex min-w-0 items-center gap-2 text-left hover:underline focus-visible:outline-2 focus-visible:outline-offset-2">
        <span className="min-w-0"><strong className="block break-all text-sm">{worker.name}</strong>{worker.hourlyRate && <span className="block text-note">{charge(worker.hourlyRate)} / hour</span>}
          {worker.workerAgent && <span className="text-note text-muted-foreground">{agentName(worker.workerAgent)}</span>}
        </span>
        <ArrowRight size={14} className="shrink-0 text-muted-foreground" aria-hidden="true"/>
      </button>
      <div className="flex flex-wrap items-center gap-1.5">
        <StatusPill tone={worker.health === "Not ready" ? "degraded" : tone(worker.health)} label={worker.health}/>
        <ProviderStatus worker={worker}/>
      </div>
    </div>
    <GuestResources worker={worker}/>
    {worker.assignedPods !== undefined && <p className="text-note text-muted-foreground">{worker.assignedPods} of {worker.allocatablePods} Pod slots assigned</p>}
  </li>
}

export function ComputeVMDetail({ worker, pods, onClose, onSelectPod }: {
  worker: ComputeWorker; pods: ComputePod[]; onClose: () => void; onSelectPod: (uid: string) => void
}) {
  const vm = worker.vm
  const fields = [
    ["Instance ID", vm?.instanceId],
    ["Worker agent", worker.workerAgent && agentName(worker.workerAgent)],
    ["Heartbeat", timestamp(worker.heartbeatAt)],
    ["Guest boot", vm?.bootedAt && timestamp(vm.bootedAt)],
    ["Guest sample", timestamp(worker.usage?.observedAt ?? "")],
    ["Provider sample", vm?.providerObservedAt && timestamp(vm.providerObservedAt)],
    ["Build profile", vm?.buildProfile],
    ["Scratch", vm?.scratchEnabled ? "Enabled" : undefined],
  ]
  return <>
    <BoardHeader title={worker.name} className="break-all" actions={<ConsoleButton onClick={onClose}>Close</ConsoleButton>}/>
    <div className="space-y-4 px-4 py-3">
      <div className="flex flex-wrap gap-2">
        <StatusPill label={`Worker ${worker.health.toLowerCase()}`} tone={vmNeedsAttention(worker) ? "degraded" : "healthy"}/>
        <ProviderStatus worker={worker}/>
      </div>
      {worker.health !== "Ready" && worker.reason && <p className="text-sm text-muted-foreground">{worker.reason === "HeartbeatExpired" ? "The bridge heartbeat is overdue." : worker.reason}</p>}
      <GuestResources worker={worker}/>
      <div className="border-y border-rule py-3 text-sm">
        <h3 className="font-semibold">Scheduling capacity</h3>
        <p className="text-muted-foreground">{cpu(worker.allocatableCpuMillicores)} · {memory(worker.allocatableMemoryBytes)} · {worker.assignedPods ?? "—"}/{worker.allocatablePods} Pod slots assigned</p>
      </div>
      <dl className="grid grid-cols-2 gap-x-4 gap-y-3 text-sm">
        {fields.filter(([, value]) => value).map(([key, value]) => <div key={key} className="min-w-0"><dt className="text-note text-muted-foreground">{key}</dt><dd className="break-all">{value}</dd></div>)}
        {worker.agentUsage && <div className="col-span-2"><dt className="text-note text-muted-foreground">Micropod + containerd</dt><dd>{cpu(worker.agentUsage.cpuMillicores)} · {memory(worker.agentUsage.memoryBytes)} RSS</dd></div>}
      </dl>
    </div>
    <section aria-label="Assigned workloads" className="border-t border-rule px-4 py-3">
      <h3 className="text-sm font-semibold">Assigned workloads</h3>
      {pods.length ? <ul className="mt-1 divide-y divide-rule">
        {pods.map(pod => <li key={pod.uid}><button type="button" onClick={() => onSelectPod(pod.uid)}
          className="flex w-full items-center justify-between gap-2 py-2 text-left text-sm hover:underline">
          <span className="min-w-0 break-all">{pod.namespace}/{pod.name}</span>
          <StatusPill label={pod.ready ? "Ready" : pod.phase} tone={tone(pod.ready ? "Ready" : pod.phase)}/>
        </button></li>)}
      </ul> : <p className="mt-1 text-sm text-muted-foreground">No visible Pods on this worker.</p>}
    </section>
  </>
}
