"use client"

import { useEffect, useId, useRef, useState, type FormEvent } from "react"
import { useMutation } from "@tanstack/react-query"
import { X } from "lucide-react"

import { Station } from "@/components/line/station"
import { ConsoleButton } from "@/components/ui/console-button"
import type { Workload } from "@/gen/paprika/v1/workloads_pb"
import type { WorkloadClient } from "./workload-model"

export type WorkloadAction = { kind: "create"; namespace: string; project: string } | { kind: "run" | "terminate"; target: Workload }
const inputClass = "min-h-9 w-full min-w-0 rounded-[4px] border border-rule-strong bg-card px-[11px] py-1.5 text-console font-normal text-foreground focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring pointer-coarse:min-h-11"

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return <label className="grid min-w-0 content-start gap-1.5 text-note font-medium">{label}{children}</label>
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
    className="fixed inset-y-0 right-0 left-auto m-0 h-dvh max-h-none w-[min(560px,100%)] max-w-none overflow-auto border-0 bg-background py-11 pr-5 pl-14 text-foreground backdrop:bg-black/45 sm:pr-9 sm:pl-[76px]">
    {/* The form hangs on its own short piece of line. */}
    <i aria-hidden="true" className="absolute inset-y-0 left-[22px] w-[5px] bg-line sm:left-9"/>
    <Station state="live" className="absolute top-[53px] left-[15.5px] sm:left-[29.5px]"/>
    <div className="flex items-start justify-between gap-4">
      <h2 id={id} className="font-cond text-[38px] leading-[38px] font-semibold tracking-[-0.5px]">{title}</h2>
      <button type="button" aria-label="Close dialog" className="inline-flex size-9 flex-none cursor-pointer items-center justify-center rounded-[4px] hover:bg-inset pointer-coarse:size-11" onClick={onClose} disabled={mutation.isPending}><X size={17}/></button>
    </div>
    <form onSubmit={submit} className="grid gap-[18px] pt-6">
      {action.kind === "create" ? <>
        <div className="grid gap-[18px] sm:grid-cols-2 sm:gap-3">
          <Field label="Namespace"><input className={inputClass} name="namespace" required defaultValue={action.namespace}/></Field>
          <Field label="Project"><input className={inputClass} name="project" required defaultValue={action.project}/></Field>
        </div>
        <Field label="Workload name"><input className={inputClass} name="name" required placeholder="build-session"/></Field>
        <Field label="Container image"><input className={inputClass} name="image" required placeholder="registry/image:tag"/></Field>
        <div className="grid gap-[18px] sm:grid-cols-2 sm:gap-3">
          <Field label="CPU request"><input className={inputClass} name="cpu" required defaultValue="500m"/></Field>
          <Field label="Memory request"><input className={inputClass} name="memory" required defaultValue="256Mi"/></Field>
          <Field label="Lifetime (minutes)"><input className={inputClass} name="lifetime" required type="number" min="1" max="1440" defaultValue="60"/></Field>
          <Field label="Network egress"><select className={inputClass} name="egress" defaultValue="deny"><option value="deny">Deny</option><option value="restricted">Restricted</option></select></Field>
        </div>
        <Field label="Provider labels (optional)"><textarea className={inputClass} name="labels" rows={2} placeholder="key=value, one per line"/></Field>
        <p className="text-note text-muted-foreground">Leave labels empty to use project placement.</p>
      </> : action.kind === "run" ? <>
        <p className="break-all">{action.target.namespace} / <strong>{action.target.name}</strong></p>
        <Field label="Run name"><input className={inputClass} name="runName" required defaultValue={runName}/></Field>
        <Field label="Executable"><input className={inputClass} name="executable" required placeholder="/bin/echo"/></Field>
        <Field label="Arguments (one per line)"><textarea className={inputClass} name="arguments" rows={3}/></Field>
        <Field label="Timeout (seconds)"><input className={inputClass} name="timeout" required type="number" min="1" max="86400" defaultValue="600"/></Field>
      </> : <>
        <p>Request cleanup of the instance bound to <strong className="break-all">{action.target.namespace}/{action.target.name}</strong>.</p>
        <Field label={`Enter ${action.target.name} to confirm`}><input className={inputClass} required value={confirmation} onChange={e => setConfirmation(e.target.value)} autoComplete="off"/></Field>
      </>}
      {mutation.isError && <p role="alert" className="break-words text-status-failed-text">{mutation.error.message}</p>}
      <div className="mt-2 flex flex-row-reverse justify-end gap-2.5"><ConsoleButton disabled={mutation.isPending} onClick={onClose}>Cancel</ConsoleButton>
        <ConsoleButton type="submit" tone={action.kind === "terminate" ? "destructive" : "primary"} disabled={mutation.isPending || (action.kind === "terminate" && confirmation !== action.target.name)}>{mutation.isPending ? "Sending" : title}</ConsoleButton>
      </div>
    </form>
  </dialog>
}
