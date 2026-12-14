"use client"

import { Code, ConnectError, createPromiseClient } from "@connectrpc/connect"
import { AlertTriangle, CheckCircle2, Pause, Play, RefreshCw, X } from "lucide-react"
import { useEffect, useId, useMemo, useRef, useState } from "react"

import { parseUnifiedDiff } from "@/components/dashboard/sync-diff-view"
import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import {
  PatchType,
  type ApplyResourcePatchRequest,
  type ApplyResourcePatchResponse,
} from "@/gen/paprika/v1/api_pb"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

const defaultClient = createPromiseClient(PaprikaService, createTransport())

export type ResourceActionId = "restart" | "scale" | "pause" | "resume"

export interface ResourceActionSpec {
  id: ResourceActionId
  label: string
  description: string
}

export interface ResourceActionsClient {
  applyResourcePatch: (
    request: Partial<ApplyResourcePatchRequest> & {
      namespace: string
      name: string
      group: string
      version: string
      kind: string
      resourceName: string
      resourceNamespace: string
      patchType: PatchType
      patch: string
      confirm: boolean
    },
  ) => Promise<ApplyResourcePatchResponse>
}

export function actionsForResourceKind(kind: string): ResourceActionSpec[] {
  switch (kind) {
    case "Deployment":
      return [
        {
          id: "restart",
          label: "Restart workload",
          description: "Annotate pod template with restartedAt for a rolling restart.",
        },
        {
          id: "scale",
          label: "Scale replicas",
          description: "Patch spec.replicas between 0 and 500.",
        },
        {
          id: "pause",
          label: "Pause rollout",
          description: "Set spec.paused = true to freeze Deployment rollouts.",
        },
        {
          id: "resume",
          label: "Resume rollout",
          description: "Set spec.paused = false to resume Deployment rollouts.",
        },
      ]
    case "StatefulSet":
      return [
        {
          id: "restart",
          label: "Restart workload",
          description: "Annotate pod template with restartedAt for a rolling restart.",
        },
        {
          id: "scale",
          label: "Scale replicas",
          description: "Patch spec.replicas between 0 and 500.",
        },
      ]
    case "DaemonSet":
      return [
        {
          id: "restart",
          label: "Restart workload",
          description: "Annotate pod template with restartedAt for a rolling restart.",
        },
      ]
    default:
      return []
  }
}

export function extractCurrentReplicas(liveManifest?: string): number {
  if (!liveManifest) return 1
  const match = liveManifest.match(/^\s*replicas:\s*(\d+)\s*$/m)
  if (!match) return 1
  const parsed = Number.parseInt(match[1], 10)
  return Number.isFinite(parsed) && parsed >= 0 && parsed <= 500 ? parsed : 1
}

export function buildActionPatch(
  action: ResourceActionId,
  replicas: number,
  nowIso: string = new Date().toISOString(),
): string {
  switch (action) {
    case "restart":
      return JSON.stringify({
        spec: {
          template: {
            metadata: {
              annotations: {
                "kubectl.kubernetes.io/restartedAt": nowIso,
              },
            },
          },
        },
      })
    case "scale":
      return JSON.stringify({ spec: { replicas } })
    case "pause":
      return JSON.stringify({ spec: { paused: true } })
    case "resume":
      return JSON.stringify({ spec: { paused: false } })
  }
}

function formatActionError(error: unknown): string {
  const err = ConnectError.from(error)
  if (err.code === Code.PermissionDenied) {
    return "Action refused: you do not have write permission for this application."
  }
  if (err.code === Code.Unimplemented) {
    return "Resource patching is not enabled on this control plane."
  }
  return err.rawMessage || err.message || "Action failed; no change was applied."
}

export function ResourceActionsMenu({
  applicationNamespace,
  applicationName,
  resourceKind,
  resourceName,
  resourceNamespace,
  liveManifest,
  onApplied,
  client = defaultClient,
}: {
  applicationNamespace: string
  applicationName: string
  resourceKind: string
  resourceName: string
  resourceNamespace: string
  liveManifest?: string
  onApplied?: () => void
  client?: ResourceActionsClient
}) {
  const actions = useMemo(() => actionsForResourceKind(resourceKind), [resourceKind])
  const [menuOpen, setMenuOpen] = useState(false)
  const [activeAction, setActiveAction] = useState<ResourceActionSpec | null>(null)
  const [replicasInput, setReplicasInput] = useState("1")
  const [pendingPatch, setPendingPatch] = useState<string>("")
  const [preview, setPreview] = useState<ApplyResourcePatchResponse | null>(null)
  const [busy, setBusy] = useState<"preview" | "apply" | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [appliedMessage, setAppliedMessage] = useState<string | null>(null)
  const menuRef = useRef<HTMLDivElement | null>(null)
  const replicasFieldId = useId()
  const previewTitleId = useId()

  useEffect(() => {
    if (!menuOpen) return
    const handlePointerDown = (event: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(event.target as Node)) {
        setMenuOpen(false)
      }
    }
    document.addEventListener("mousedown", handlePointerDown)
    return () => document.removeEventListener("mousedown", handlePointerDown)
  }, [menuOpen])

  if (actions.length === 0) return null

  const runDryRun = async (action: ResourceActionSpec, patch: string) => {
    setBusy("preview")
    setError(null)
    setAppliedMessage(null)
    setPreview(null)
    setPendingPatch(patch)
    try {
      const response = await client.applyResourcePatch({
        namespace: applicationNamespace,
        name: applicationName,
        group: "apps",
        version: "v1",
        kind: resourceKind,
        resourceName,
        resourceNamespace,
        patchType: PatchType.MERGE_PATCH,
        patch,
        confirm: false,
      })
      setPreview(response)
    } catch (err) {
      setError(formatActionError(err))
    } finally {
      setBusy(null)
    }
  }

  const selectAction = (action: ResourceActionSpec) => {
    setMenuOpen(false)
    setActiveAction(action)
    setPreview(null)
    setError(null)
    setAppliedMessage(null)
    if (action.id === "scale") {
      setReplicasInput(String(extractCurrentReplicas(liveManifest)))
      setPendingPatch("")
      return
    }
    const patch = buildActionPatch(action.id, 1)
    void runDryRun(action, patch)
  }

  const handleScalePreview = () => {
    if (!activeAction) return
    const parsed = Number(replicasInput)
    if (!Number.isInteger(parsed) || parsed < 0 || parsed > 500) {
      setError("Replicas must be an integer between 0 and 500.")
      return
    }
    const patch = buildActionPatch("scale", parsed)
    void runDryRun(activeAction, patch)
  }

  const handleConfirmApply = async () => {
    if (!activeAction || !pendingPatch) return
    setBusy("apply")
    setError(null)
    try {
      const response = await client.applyResourcePatch({
        namespace: applicationNamespace,
        name: applicationName,
        group: "apps",
        version: "v1",
        kind: resourceKind,
        resourceName,
        resourceNamespace,
        patchType: PatchType.MERGE_PATCH,
        patch: pendingPatch,
        confirm: true,
      })
      setPreview(response)
      setAppliedMessage(`${activeAction.label} applied to ${resourceKind}/${resourceName}.`)
      onApplied?.()
    } catch (err) {
      setError(formatActionError(err))
    } finally {
      setBusy(null)
    }
  }

  const closeModal = () => {
    setActiveAction(null)
    setPreview(null)
    setError(null)
    setPendingPatch("")
  }

  const diffLines = parseUnifiedDiff(preview?.diff)

  return (
    <>
      <div ref={menuRef} className="relative">
        <button
          type="button"
          onClick={() => setMenuOpen((prev) => !prev)}
          aria-haspopup="menu"
          aria-expanded={menuOpen}
          data-testid="resource-actions-trigger"
          className="inline-flex h-[26px] items-center gap-1 border border-rule bg-card px-2.5 font-cond text-note font-semibold hover:bg-inset focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          Actions
        </button>

        {menuOpen ? (
          <div
            role="menu"
            aria-label={`${resourceKind} ${resourceName} actions`}
            className="absolute right-0 z-20 mt-1 w-56 border border-rule-strong bg-card py-1 shadow-dropdown"
          >
            {actions.map((action) => (
              <button
                key={action.id}
                type="button"
                role="menuitem"
                onClick={() => selectAction(action)}
                className="flex w-full items-start gap-2 px-3 py-2 text-left hover:bg-inset focus-visible:bg-inset focus-visible:outline-none"
              >
                <ActionIcon id={action.id} />
                <span className="min-w-0">
                  <span className="block font-cond text-note font-semibold text-foreground">
                    {action.label}
                  </span>
                  <span className="block text-meta text-muted-foreground">
                    {action.description}
                  </span>
                </span>
              </button>
            ))}
          </div>
        ) : null}
      </div>

      {activeAction ? (
        <div
          role="dialog"
          aria-modal="true"
          aria-labelledby={previewTitleId}
          data-testid="resource-action-preview-dialog"
          className="fixed inset-0 z-[70] flex items-center justify-center bg-foreground/40 p-4"
        >
          <div className="flex max-h-[85vh] w-full max-w-2xl flex-col border border-rule-strong bg-card shadow-drawer">
            <div className="flex items-start justify-between gap-3 border-b border-rule px-4 py-3">
              <div>
                <p className="font-mono text-meta tracking-[0.1em] text-muted-foreground uppercase">
                  {resourceKind} · {resourceNamespace}/{resourceName}
                </p>
                <h3 id={previewTitleId} className="mt-0.5 font-cond text-weight font-semibold">
                  {activeAction.label}
                </h3>
              </div>
              <button
                type="button"
                onClick={closeModal}
                aria-label="Close action preview"
                className="inline-flex size-7 items-center justify-center border border-rule bg-card text-muted-foreground hover:bg-inset"
              >
                <X className="size-4" aria-hidden="true" />
              </button>
            </div>

            <div className="flex-1 space-y-3 overflow-auto px-4 py-3.5">
              {activeAction.id === "scale" ? (
                <div className="flex flex-wrap items-end gap-2 border border-rule bg-inset p-3">
                  <div className="flex flex-col gap-1">
                    <label
                      htmlFor={replicasFieldId}
                      className="font-mono text-meta tracking-[0.06em] text-muted-foreground uppercase"
                    >
                      Desired replicas (0–500)
                    </label>
                    <input
                      id={replicasFieldId}
                      type="number"
                      min={0}
                      max={500}
                      step={1}
                      value={replicasInput}
                      onChange={(e) => setReplicasInput(e.target.value)}
                      className="h-8 w-28 border border-rule bg-card px-2 font-mono text-note tabular-nums"
                    />
                  </div>
                  <button
                    type="button"
                    onClick={handleScalePreview}
                    disabled={busy !== null}
                    className="inline-flex h-8 items-center border border-primary bg-primary px-3 font-cond text-note font-semibold text-primary-foreground hover:bg-steel-600 disabled:opacity-50"
                  >
                    {busy === "preview" ? "Previewing…" : "Preview dry-run diff"}
                  </button>
                </div>
              ) : null}

              {busy === "preview" ? (
                <p role="status" className="text-note text-muted-foreground">
                  Running server-side dry-run patch preview…
                </p>
              ) : null}

              {error ? (
                <p
                  role="alert"
                  className="border border-status-failed-line bg-status-failed-fill px-3 py-2 text-note text-status-failed-text"
                >
                  {error}
                </p>
              ) : null}

              <div role="status">
                {appliedMessage ? (
                  <p className="flex items-center gap-2 border border-status-healthy-line bg-status-healthy-fill px-3 py-2 text-note text-status-healthy-text">
                    <CheckCircle2 className="size-4 shrink-0" aria-hidden="true" />
                    <span>{appliedMessage}</span>
                  </p>
                ) : null}
              </div>

              {preview ? (
                <div className="space-y-2.5">
                  {preview.warning ? (
                    <div className="flex items-start gap-2 border border-status-degraded-line bg-status-degraded-fill px-3 py-2 text-note text-status-degraded-text">
                      <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                      <span>{preview.warning}</span>
                    </div>
                  ) : null}

                  <div className="border border-rule bg-card">
                    <div className="flex items-center justify-between border-b border-rule bg-inset px-2.5 py-1.5">
                      <span className="font-mono text-meta text-muted-foreground">
                        {preview.applied ? "Applied patch diff" : "Dry-run patch preview"}
                      </span>
                      <span className="font-mono text-meta text-muted-foreground">
                        {preview.applied ? "Confirmed" : "Not applied yet"}
                      </span>
                    </div>
                    {diffLines.length === 0 ? (
                      <p className="px-3 py-4 text-note text-muted-foreground">
                        Dry-run produced no manifest differences.
                      </p>
                    ) : (
                      <div className="max-h-72 overflow-auto font-mono text-note leading-[1.7]">
                        {diffLines.map((line) => (
                          <div
                            key={line.id}
                            className={cn(
                              "px-2.5 whitespace-pre",
                              line.kind === "add" && "bg-diff-add-bg text-diff-add-text",
                              line.kind === "delete" && "bg-diff-del-bg text-diff-del-text",
                              line.kind === "context" && "text-diff-ctx-text",
                              (line.kind === "file" || line.kind === "hunk") &&
                                "bg-inset text-muted-foreground",
                            )}
                          >
                            {line.raw}
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                </div>
              ) : null}
            </div>

            <div className="flex items-center justify-end gap-2 border-t border-rule bg-inset px-4 py-2.5">
              <button
                type="button"
                onClick={closeModal}
                className="inline-flex h-8 items-center border border-rule bg-card px-3 font-cond text-note font-semibold hover:bg-inset"
              >
                {preview?.applied ? "Done" : "Cancel"}
              </button>
              {preview && !preview.applied ? (
                <button
                  type="button"
                  onClick={handleConfirmApply}
                  disabled={busy !== null}
                  data-testid="confirm-resource-action"
                  className="inline-flex h-8 items-center border border-primary bg-primary px-3 font-cond text-note font-semibold text-primary-foreground hover:bg-steel-600 disabled:opacity-50"
                >
                  {busy === "apply" ? "Applying…" : "Confirm & apply patch"}
                </button>
              ) : null}
            </div>
          </div>
        </div>
      ) : null}
    </>
  )
}

function ActionIcon({ id }: { id: ResourceActionId }) {
  switch (id) {
    case "restart":
      return <RefreshCw className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
    case "pause":
      return <Pause className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
    case "resume":
      return <Play className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
    case "scale":
      return (
        <span
          aria-hidden="true"
          className="mt-0.5 inline-flex size-3.5 shrink-0 items-center justify-center font-mono text-[11px] font-bold text-muted-foreground"
        >
          ±
        </span>
      )
  }
}
