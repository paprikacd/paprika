"use client"

import { Code, ConnectError, createPromiseClient } from "@connectrpc/connect"
import { Pause, Play, RefreshCw } from "lucide-react"
import { useEffect, useId, useMemo, useRef, useState } from "react"

import { DiffLines, SMALL_BUTTON, Sheet, SheetTitle } from "@/components/dashboard/application-parts"
import { parseUnifiedDiff } from "@/components/dashboard/sync-diff-view"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusGlyph } from "@/components/ui/status-chip"
import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import {
  AccessRefusal,
  PatchType,
  type ApplyResourcePatchRequest,
  type ApplyResourcePatchResponse,
} from "@/gen/paprika/v1/api_pb"
import { useRefusal } from "@/lib/access"
import { createTransport } from "@/lib/transport"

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
    return err.findDetails(AccessRefusal).length > 0
      ? err.rawMessage
      : "Action refused: you do not have write permission for this application."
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
  const restartRefusal = useRefusal("applications.restart")
  const patchRefusal = useRefusal("applications.patch")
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
        <ConsoleButton
          onClick={() => setMenuOpen((prev) => !prev)}
          aria-haspopup="menu"
          aria-expanded={menuOpen}
          data-testid="resource-actions-trigger"
          className={SMALL_BUTTON}
        >
          Actions
        </ConsoleButton>

        {menuOpen ? (
          <div
            role="menu"
            aria-label={`${resourceKind} ${resourceName} actions`}
            className="absolute left-0 z-20 mt-1 w-64 max-w-[calc(100vw-6rem)] rounded-[6px] border border-rule bg-popover p-2 shadow-popover"
          >
            {actions.map((action) => {
              const refusal = action.id === "restart" || action.id === "scale" ? restartRefusal : patchRefusal
              return (
                <button
                  key={action.id}
                  type="button"
                  role="menuitem"
                  aria-disabled={refusal ? true : undefined}
                  onClick={refusal ? undefined : () => selectAction(action)}
                  className="flex w-full cursor-pointer items-start gap-2.5 rounded-[4px] px-2.5 py-[7px] text-left hover:bg-inset focus-visible:bg-inset focus-visible:outline-none aria-disabled:cursor-not-allowed"
                >
                  <ActionIcon id={action.id} />
                  <span className="min-w-0">
                    <span className={refusal ? "block font-medium text-muted-foreground" : "block font-medium"}>
                      {action.label}
                    </span>
                    <span className="block text-note text-muted-foreground">
                      {refusal ?? action.description}
                    </span>
                  </span>
                </button>
              )
            })}
          </div>
        ) : null}
      </div>

      {activeAction ? (
        <Sheet
          above
          onClose={closeModal}
          closeLabel="Close action preview"
          aria-labelledby={previewTitleId}
          data-testid="resource-action-preview-dialog"
          className="w-[640px]"
        >
          <SheetTitle id={previewTitleId}>{activeAction.label}</SheetTitle>
          <p className="pt-1.5 text-(--text-secondary)">
            {resourceKind} {resourceName} in {resourceNamespace}
          </p>

          {activeAction.id === "scale" ? (
            <div className="flex flex-wrap items-end gap-2.5 pt-5">
              <div className="flex flex-col gap-1.5">
                <label htmlFor={replicasFieldId} className="text-note font-medium">
                  Desired replicas, 0 to 500
                </label>
                <input
                  id={replicasFieldId}
                  type="number"
                  min={0}
                  max={500}
                  step={1}
                  value={replicasInput}
                  onChange={(e) => setReplicasInput(e.target.value)}
                  className="h-9 w-28 rounded-[4px] border border-input bg-card px-[11px] tabular-nums pointer-coarse:h-11"
                />
              </div>
              <ConsoleButton onClick={handleScalePreview} disabled={busy !== null}>
                {busy === "preview" ? "Working it out" : "See what changes"}
              </ConsoleButton>
            </div>
          ) : null}

          {busy === "preview" ? (
            <p role="status" className="pt-4 text-(--text-secondary)">
              Asking the server what this would change.
            </p>
          ) : null}
          {error ? (
            <p role="alert" className="pt-4 break-words text-status-failed-text">
              {error}
            </p>
          ) : null}
          <div role="status">{appliedMessage ? <p className="pt-4 font-medium">{appliedMessage}</p> : null}</div>

          {preview ? (
            <div className="pt-4">
              {preview.warning ? (
                <p className="flex items-start gap-2 pb-3 text-status-degraded-text">
                  <StatusGlyph tone="degraded" label="Warning" className="mt-0.5" />
                  <span>{preview.warning}</span>
                </p>
              ) : null}
              <p className="pb-2 text-note text-muted-foreground">
                {preview.applied ? "This was applied." : "This is what would change. Nothing has happened yet."}
              </p>
              {diffLines.length === 0 ? (
                <p className="text-(--text-secondary)">Nothing in the manifest would change.</p>
              ) : (
                <DiffLines lines={diffLines} className="max-h-[50vh]" />
              )}
            </div>
          ) : null}

          <div className="flex flex-wrap items-center gap-2.5 pt-5">
            {preview && !preview.applied ? (
              <ConsoleButton
                tone="primary"
                onClick={handleConfirmApply}
                disabled={busy !== null}
                data-testid="confirm-resource-action"
              >
                {busy === "apply" ? "Applying" : "Apply it"}
              </ConsoleButton>
            ) : null}
            <ConsoleButton tone="quiet" onClick={closeModal}>
              {preview?.applied ? "Done" : "Not now"}
            </ConsoleButton>
          </div>
        </Sheet>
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
          className="mt-0.5 inline-flex size-3.5 shrink-0 items-center justify-center font-mono text-meta font-bold text-muted-foreground"
        >
          ±
        </span>
      )
  }
}
