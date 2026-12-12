"use client"

import { useEffect, useId, useRef, useState, type FormEvent } from "react"
import { useMutation } from "@tanstack/react-query"
import { X } from "lucide-react"

import { ConsoleButton } from "@/components/ui/console-button"
import type { Workload } from "@/gen/paprika/v1/workloads_pb"
import type { WorkloadClient } from "./workload-model"

export type WorkloadAction = { kind: "create"; namespace: string; project: string } | { kind: "run" | "terminate"; target: Workload }
const inputClass = "min-h-10 w-full min-w-0 border border-rule bg-card px-3 py-2 text-sm text-foreground focus-visible:outline-primary"

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return <label className="grid min-w-0 gap-1 font-medium text-sm">{label}{children}</label>
}

function providerLabels(raw: string) {
  const labels: Record<string, string> = Object.create(null)
  for (const line of raw.split("\n").map(x => x.trim()).filter(Boolean)) {
    const parts = line.split("=")
    if (parts.length !== 2 || !parts[0].trim()) throw new Error("Enter one provider label per line as key=value.")
    const key = parts[0].trim()
    if (Object.hasOwn(labels, key)) throw new Error(`Duplicate provider label ${key}.`)
    labels[key] = parts[1].trim()
  }
  return labels
}

export function WorkloadForm({ action, client, onClose, onSuccess }: {
  action: WorkloadAction; client: WorkloadClient; onClose: () => void; onSuccess: (message: string, uid?: string, runName?: string) => void
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const id = useId()
  const [confirmation, setConfirmation] = useState("")
  const [runName] = useState(() => action.kind === "run" ? `run-${crypto.randomUUID()}` : "")
  const title = action.kind === "create" ? "Create workload" : action.kind === "run" ? "Submit a run" : "Terminate workload"
  useEffect(() => {
    const dialog = ref.current
    dialog?.showModal()
    return () => dialog?.close()
  }, [])
  const mutation = useMutation({
    retry: false,
    mutationFn: async (data: FormData) => {
      const get = (key: string) => String(data.get(key) ?? "").trim()
      if (action.kind === "create") {
        const result = await client.createWorkload({
          namespace: get("namespace"), project: get("project"), name: get("name"), image: get("image"),
          cpu: get("cpu"), memory: get("memory"), maxLifetimeSeconds: Number(get("lifetime")) * 60,
          providerLabels: providerLabels(get("labels")), egressPolicy: get("egress"),
        })
        return { message: `Creation requested for ${get("name")}.`, uid: result.workload?.uid }
      }
      const { namespace, name, uid } = action.target
      if (action.kind === "terminate") {
        if (confirmation !== name) throw new Error("Enter the workload name to confirm.")
        await client.terminateWorkload({ namespace, name, uid })
        return { message: `Cleanup requested for ${name}.` }
      }
      const rawArgs = String(data.get("arguments") ?? "").replace(/\r\n/g, "\n")
      const command = [get("executable"), ...(rawArgs === "" ? [] : rawArgs.split("\n"))]
      const runName = get("runName")
      await client.createWorkloadRun({ namespace, name, uid, runName, command, timeoutSeconds: Number(get("timeout")) })
      return { message: `Run ${runName} submitted.`, uid, runName }
    },
    onSuccess: result => onSuccess(result.message, result.uid, result.runName),
  })
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!mutation.isPending) mutation.mutate(new FormData(event.currentTarget))
  }
  return <dialog ref={ref} aria-labelledby={id} onCancel={e => { e.preventDefault(); if (!mutation.isPending) onClose() }}
    className="m-auto max-h-[90dvh] w-[min(31rem,calc(100%-2rem))] overflow-auto border border-rule bg-card p-0 text-foreground shadow-xl backdrop:bg-black/35">
    <div className="flex items-center justify-between border-b border-rule px-5 py-3">
      <h2 id={id} className="font-cond text-2xl font-semibold">{title}</h2>
      <button type="button" aria-label="Close dialog" className="p-2" onClick={onClose} disabled={mutation.isPending}><X size={17}/></button>
    </div>
    <form onSubmit={submit} className="grid gap-3 p-5">
      {action.kind === "create" ? <>
        <div className="grid grid-cols-2 gap-3">
          <Field label="Namespace"><input className={inputClass} name="namespace" required defaultValue={action.namespace}/></Field>
          <Field label="Project"><input className={inputClass} name="project" required defaultValue={action.project}/></Field>
        </div>
        <Field label="Workload name"><input className={inputClass} name="name" required placeholder="build-session"/></Field>
        <Field label="Container image"><input className={inputClass} name="image" required placeholder="registry/image:tag"/></Field>
        <div className="grid grid-cols-2 gap-3">
          <Field label="CPU request"><input className={inputClass} name="cpu" required defaultValue="500m"/></Field>
          <Field label="Memory request"><input className={inputClass} name="memory" required defaultValue="256Mi"/></Field>
          <Field label="Lifetime (minutes)"><input className={inputClass} name="lifetime" required type="number" min="1" max="1440" defaultValue="60"/></Field>
          <Field label="Network egress"><select className={inputClass} name="egress" defaultValue="deny"><option value="deny">Deny</option><option value="restricted">Restricted</option></select></Field>
        </div>
        <Field label="Provider labels (optional)"><textarea className={inputClass} name="labels" rows={2} placeholder="key=value, one per line"/></Field>
        <p className="text-sm text-muted-foreground">Leave labels empty to use project placement.</p>
      </> : action.kind === "run" ? <>
        <p className="break-all text-sm">{action.target.namespace} / <strong>{action.target.name}</strong></p>
        <Field label="Run name"><input className={inputClass} name="runName" required defaultValue={runName}/></Field>
        <Field label="Executable"><input className={inputClass} name="executable" required placeholder="/bin/echo"/></Field>
        <Field label="Arguments (one per line)"><textarea className={inputClass} name="arguments" rows={3}/></Field>
        <Field label="Timeout (seconds)"><input className={inputClass} name="timeout" required type="number" min="1" max="86400" defaultValue="600"/></Field>
      </> : <>
        <p className="text-sm">Request cleanup of the instance bound to <strong className="break-all">{action.target.namespace}/{action.target.name}</strong>.</p>
        <Field label={`Enter ${action.target.name} to confirm`}><input className={inputClass} required value={confirmation} onChange={e => setConfirmation(e.target.value)} autoComplete="off"/></Field>
      </>}
      {mutation.isError && <p role="alert" className="break-words text-sm text-status-failed-text">{mutation.error.message}</p>}
      <div className="mt-2 flex justify-end gap-2"><ConsoleButton disabled={mutation.isPending} onClick={onClose}>Cancel</ConsoleButton>
        <ConsoleButton type="submit" tone={action.kind === "terminate" ? "destructive" : "primary"} disabled={mutation.isPending || (action.kind === "terminate" && confirmation !== action.target.name)}>{mutation.isPending ? "Submitting…" : title}</ConsoleButton>
      </div>
    </form>
  </dialog>
}
