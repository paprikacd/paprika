"use client"

import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useMemo, useState } from "react"
import {
  AlertTriangle,
  Box,
  CheckCircle2,
  Circle,
  Download,
  FileCode2,
  Fingerprint,
  Info,
  Layers,
  Loader2,
  PencilLine,
  Plus,
  RefreshCw,
  Search,
  ShieldAlert,
  Trash2,
  Upload,
  XCircle,
} from "lucide-react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { Button } from "@/components/ui/button"
import { CopyField } from "@/components/ui/copy-field"
import { StatusPill } from "@/components/ui/status-chip"
import {
  ArtifactComponentBindingState,
  ArtifactPublicationState,
  DataState,
  type ArtifactComponentImage,
  type ArtifactTargetManifestSummary,
  type GetArtifactComposerResponse,
  type PublishVersionedArtifactResponse,
  type ReviewArtifactPublicationResponse,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"
import { applicationClient } from "@/lib/use-application-data"
import { cn } from "@/lib/utils"

interface ArtifactReleaseComposerProps {
  namespace: string
  name: string
  className?: string
}

interface DraftComponent {
  id: string
  name: string
  image: string
}

interface TargetDraft {
  configMapName: string
  manifestsYaml: string
}

interface SharedDraft {
  repository: string
  revision: string
  version: string
  components: DraftComponent[]
}

function targetKey(t: ArtifactTargetManifestSummary): string {
  return `${t.applicationNamespace}/${t.applicationName}`
}

function shortRev(rev?: string): string {
  if (!rev) return "—"
  return rev.length > 7 ? rev.slice(0, 7) : rev
}

function shortDigest(digest?: string): string {
  if (!digest) return "—"
  const raw = digest.replace(/^sha256:/, "")
  if (raw.length <= 12) return digest
  return `sha256:${raw.slice(0, 4)}…${raw.slice(-4)}`
}

function shortRepoLabel(repo?: string): string {
  if (!repo) return "—"
  return repo.replace(/^https?:\/\/[^/]+\//, "").replace(/\.git$/, "")
}

function extractDigestFromImage(image: string): string {
  const idx = image.indexOf("@sha256:")
  return idx >= 0 ? image.slice(idx + 1) : ""
}

function bindingLabel(state: ArtifactComponentBindingState): string {
  switch (state) {
    case ArtifactComponentBindingState.MATCH:
      return "Match"
    case ArtifactComponentBindingState.MISMATCH:
      return "Mismatch"
    case ArtifactComponentBindingState.MISSING:
      return "Missing"
    default:
      return "Unvalidated"
  }
}

function publicationLabel(state: ArtifactPublicationState): string {
  switch (state) {
    case ArtifactPublicationState.PUBLISHED:
      return "Published"
    case ArtifactPublicationState.NOT_PUBLISHED:
      return "Not published"
    case ArtifactPublicationState.DRIFTED:
      return "Drifted"
    case ArtifactPublicationState.UNAVAILABLE:
      return "Unavailable"
    default:
      return "Not published"
  }
}

function publicationTone(state: ArtifactPublicationState): StatusTone {
  switch (state) {
    case ArtifactPublicationState.PUBLISHED:
      return "healthy"
    case ArtifactPublicationState.DRIFTED:
      return "failed"
    case ArtifactPublicationState.UNAVAILABLE:
      return "degraded"
    default:
      return "unknown"
  }
}

function BindingIcon({ state }: { state: ArtifactComponentBindingState }) {
  switch (state) {
    case ArtifactComponentBindingState.MATCH:
      return <CheckCircle2 className="h-4 w-4 shrink-0 text-status-healthy-text" aria-hidden="true" />
    case ArtifactComponentBindingState.MISMATCH:
      return <XCircle className="h-4 w-4 shrink-0 text-status-failed-text" aria-hidden="true" />
    case ArtifactComponentBindingState.MISSING:
      return <AlertTriangle className="h-4 w-4 shrink-0 text-status-degraded-text" aria-hidden="true" />
    default:
      return <Circle className="h-3.5 w-3.5 shrink-0 text-neutral-400" aria-hidden="true" />
  }
}

function PublicationIcon({ state }: { state: ArtifactPublicationState }) {
  switch (state) {
    case ArtifactPublicationState.PUBLISHED:
      return <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-status-healthy-text" aria-hidden="true" />
    case ArtifactPublicationState.DRIFTED:
      return <XCircle className="h-3.5 w-3.5 shrink-0 text-status-failed-text" aria-hidden="true" />
    case ArtifactPublicationState.UNAVAILABLE:
      return <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-status-degraded-text" aria-hidden="true" />
    default:
      return <Circle className="h-3.5 w-3.5 shrink-0 text-neutral-400" aria-hidden="true" />
  }
}

function ManifestCompositionSchematic({
  appName,
  version,
  components,
}: {
  appName: string
  version: string
  components: Array<{ name: string; digest: string; state: ArtifactComponentBindingState }>
}) {
  const shown = components.slice(0, 2)
  const overflowCount = Math.max(0, components.length - 2)
  const title = `${appName} ${version || "draft"}`

  return (
    <div className="rounded-[4px] border border-border bg-muted/30 p-3">
      <div className="mb-1 text-meta font-medium text-muted-foreground">Schematic</div>
      <svg
        viewBox="0 0 320 142"
        className="mx-auto h-auto w-full max-w-[320px]"
        role="img"
        aria-label={`Manifest composition for ${title} with ${components.length} component(s)`}
      >
        <rect
          x="76"
          y="8"
          width="168"
          height="38"
          rx="6"
          fill="var(--card)"
          stroke="var(--muted-foreground)"
          strokeWidth="1.25"
        />
        <text x="160" y="31" textAnchor="middle" fontSize="12" fontWeight="600" fill="var(--foreground)">
          {title.length > 24 ? `${title.slice(0, 23)}…` : title}
        </text>

        {shown.length === 0 ? (
          <>
            <line x1="160" y1="46" x2="160" y2="78" stroke="var(--muted-foreground)" strokeWidth="1.25" />
            <rect
              x="64"
              y="78"
              width="192"
              height="46"
              rx="6"
              fill="var(--surface-inset)"
              stroke="var(--ahead)"
              strokeWidth="1.25"
              strokeDasharray="4 3"
            />
            <text x="160" y="105" textAnchor="middle" fontSize="11.5" fill="var(--muted-foreground)">
              No components declared
            </text>
          </>
        ) : shown.length === 1 ? (
          <>
            <line x1="160" y1="46" x2="160" y2="76" stroke="var(--muted-foreground)" strokeWidth="1.25" />
            <rect
              x="64"
              y="76"
              width="192"
              height="50"
              rx="6"
              fill="var(--card)"
              stroke={
                shown[0].state === ArtifactComponentBindingState.MISMATCH ? "var(--status-failed-text)" : "var(--muted-foreground)"
              }
              strokeWidth="1.25"
            />
            <text x="160" y="96" textAnchor="middle" fontSize="11.5" fontWeight="600" fill="var(--foreground)">
              {shown[0].name}
            </text>
            <text
              x="160"
              y="113"
              textAnchor="middle"
              fontSize="10.5"
              fontFamily="ui-monospace, SFMono-Regular, Menlo, monospace"
              fill="var(--foreground)"
            >
              {shortDigest(shown[0].digest)}
            </text>
          </>
        ) : (
          <>
            <line x1="160" y1="46" x2="160" y2="62" stroke="var(--muted-foreground)" strokeWidth="1.25" />
            <line x1="80" y1="62" x2="240" y2="62" stroke="var(--muted-foreground)" strokeWidth="1.25" />
            <line x1="80" y1="62" x2="80" y2="76" stroke="var(--muted-foreground)" strokeWidth="1.25" />
            <line x1="240" y1="62" x2="240" y2="76" stroke="var(--muted-foreground)" strokeWidth="1.25" />
            {shown.map((comp, idx) => {
              const x = idx === 0 ? 10 : 170
              const cx = x + 70
              const stroke =
                comp.state === ArtifactComponentBindingState.MISMATCH ? "var(--status-failed-text)" : "var(--muted-foreground)"
              return (
                <g key={comp.name}>
                  <rect
                    x={x}
                    y="76"
                    width="140"
                    height="50"
                    rx="6"
                    fill="var(--card)"
                    stroke={stroke}
                    strokeWidth="1.25"
                  />
                  <text
                    x={cx}
                    y="96"
                    textAnchor="middle"
                    fontSize="11"
                    fontWeight="600"
                    fill="var(--foreground)"
                  >
                    {comp.name.length > 18 ? `${comp.name.slice(0, 17)}…` : comp.name}
                  </text>
                  <text
                    x={cx}
                    y="113"
                    textAnchor="middle"
                    fontSize="10"
                    fontFamily="ui-monospace, SFMono-Regular, Menlo, monospace"
                    fill="var(--foreground)"
                  >
                    {shortDigest(comp.digest)}
                  </text>
                </g>
              )
            })}
          </>
        )}
      </svg>
      {overflowCount > 0 ? (
        <div className="mt-1 text-center text-meta text-muted-foreground">
          + {overflowCount} more component{overflowCount === 1 ? "" : "s"}
        </div>
      ) : null}
    </div>
  )
}

function buildSharedDraftFromServer(data: GetArtifactComposerResponse | undefined): SharedDraft {
  const art = data?.artifact
  return {
    repository: art?.repository ?? "",
    revision: art?.revision ?? "",
    version: art?.version ?? "",
    components: (art?.components ?? []).map((c, idx) => ({
      id: `srv-${idx}-${c.name}`,
      name: c.name,
      image: c.image,
    })),
  }
}

export function ArtifactReleaseComposer({
  namespace,
  name,
  className,
}: ArtifactReleaseComposerProps) {
  const queryClient = useQueryClient()
  const [selectedTargetKey, setSelectedTargetKey] = useState<string | null>(null)
  const [sharedDraftOverride, setSharedDraftOverride] = useState<SharedDraft | null>(null)
  const [targetDrafts, setTargetDrafts] = useState<Record<string, TargetDraft>>({})
  const [editorOpen, setEditorOpen] = useState(false)
  const [idempotencyKey, setIdempotencyKey] = useState("")
  const [reviewing, setReviewing] = useState(false)
  const [reviewError, setReviewError] = useState<string | null>(null)
  const [reviewResult, setReviewResult] = useState<ReviewArtifactPublicationResponse | null>(null)
  const [publishing, setPublishing] = useState(false)
  const [publishError, setPublishError] = useState<string | null>(null)
  const [publishReceipt, setPublishReceipt] = useState<PublishVersionedArtifactResponse | null>(null)
  const [exportNotice, setExportNotice] = useState<string | null>(null)

  const composerQuery = useQuery({
    queryKey: ["artifact-composer", namespace, name],
    queryFn: () => applicationClient.getArtifactComposer({ namespace, name }),
    enabled: Boolean(namespace && name),
    retry: false,
  })

  const data = composerQuery.data

  const sharedDraft = useMemo(
    () => sharedDraftOverride ?? buildSharedDraftFromServer(data),
    [sharedDraftOverride, data]
  )

  const defaultSelectedTarget = useMemo(() => {
    const targets = data?.targets ?? []
    if (targets.length === 0) return null
    return (
      targets.find((t) => t.applicationNamespace === namespace && t.applicationName === name) ??
      targets[targets.length - 1]
    )
  }, [data, namespace, name])

  const selectedTarget = useMemo(() => {
    const targets = data?.targets ?? []
    if (selectedTargetKey) {
      const found = targets.find((t) => targetKey(t) === selectedTargetKey)
      if (found) return found
    }
    return defaultSelectedTarget
  }, [data, selectedTargetKey, defaultSelectedTarget])

  const activeTargetKey = selectedTarget ? targetKey(selectedTarget) : ""

  const activeTargetDraft: TargetDraft = useMemo(() => {
    if (!selectedTarget) return { configMapName: "", manifestsYaml: "" }
    const existing = targetDrafts[activeTargetKey]
    if (existing) return existing
    return {
      configMapName: selectedTarget.configMapName,
      manifestsYaml: selectedTarget.currentManifestYaml,
    }
  }, [selectedTarget, targetDrafts, activeTargetKey])

  const updateSharedDraft = (updater: (prev: SharedDraft) => SharedDraft) => {
    setSharedDraftOverride((prev) => updater(prev ?? buildSharedDraftFromServer(data)))
    setReviewResult(null)
    setPublishReceipt(null)
  }

  const updateActiveTargetDraft = (patch: Partial<TargetDraft>) => {
    if (!activeTargetKey) return
    setTargetDrafts((prev) => {
      const base = prev[activeTargetKey] ?? {
        configMapName: selectedTarget?.configMapName ?? "",
        manifestsYaml: selectedTarget?.currentManifestYaml ?? "",
      }
      return {
        ...prev,
        [activeTargetKey]: { ...base, ...patch },
      }
    })
    setReviewResult(null)
    setPublishReceipt(null)
  }

  const handleSelectTarget = (t: ArtifactTargetManifestSummary) => {
    setSelectedTargetKey(targetKey(t))
    setReviewResult(null)
    setReviewError(null)
    setPublishError(null)
    setPublishReceipt(null)
  }

  const handleReviewPublication = async () => {
    if (!selectedTarget) return
    setReviewing(true)
    setReviewError(null)
    setPublishError(null)
    setPublishReceipt(null)
    try {
      const res = await applicationClient.reviewArtifactPublication({
        applicationNamespace: selectedTarget.applicationNamespace,
        applicationName: selectedTarget.applicationName,
        artifact: {
          repository: sharedDraft.repository,
          revision: sharedDraft.revision,
          version: sharedDraft.version,
          components: sharedDraft.components.map((c) => ({
            name: c.name,
            image: c.image,
          })),
        },
        configMapName: activeTargetDraft.configMapName,
        manifestsYaml: activeTargetDraft.manifestsYaml,
        upstreamNamespace: selectedTarget.upstreamNamespace,
        upstreamName: selectedTarget.upstreamName,
      })
      setReviewResult(res)
    } catch (err) {
      setReviewError(err instanceof Error ? err.message : "Failed to review publication.")
    } finally {
      setReviewing(false)
    }
  }

  const handleConfirmPublish = async () => {
    if (!selectedTarget || !reviewResult || !reviewResult.readyToPublish) return
    setPublishing(true)
    setPublishError(null)
    try {
      const res = await applicationClient.publishVersionedArtifact({
        applicationNamespace: reviewResult.applicationNamespace,
        applicationName: reviewResult.applicationName,
        artifact: {
          repository: sharedDraft.repository,
          revision: sharedDraft.revision,
          version: sharedDraft.version,
          components: sharedDraft.components.map((c) => ({
            name: c.name,
            image: c.image,
          })),
        },
        configMapName: reviewResult.configMapName,
        manifestsYaml: activeTargetDraft.manifestsYaml,
        upstreamNamespace: selectedTarget.upstreamNamespace,
        upstreamName: selectedTarget.upstreamName,
        reviewToken: reviewResult.reviewToken,
        expectedApplicationUid: reviewResult.expectedApplicationUid,
        expectedResourceVersion: reviewResult.expectedResourceVersion,
        expectedCurrentManifestHash: reviewResult.expectedCurrentManifestHash,
        expectedCurrentConfigMap: reviewResult.expectedCurrentConfigMap,
        idempotencyKey: idempotencyKey.trim() || `pub-${reviewResult.reviewToken.slice(0, 16)}`,
      })
      setPublishReceipt(res)
      await queryClient.invalidateQueries({ queryKey: ["artifact-composer", namespace, name] })
    } catch (err) {
      // Draft is intentionally retained on failure so the operator can inspect & retry safely.
      setPublishError(err instanceof Error ? err.message : "Publication failed; draft retained.")
    } finally {
      setPublishing(false)
    }
  }

  const handleExportManifest = () => {
    if (!selectedTarget) return
    const header = [
      `# Paprika versioned artifact export`,
      `# Application: ${selectedTarget.applicationNamespace}/${selectedTarget.applicationName}`,
      `# Target: ${selectedTarget.targetName} (config ${selectedTarget.configId})`,
      `# Repository: ${sharedDraft.repository}`,
      `# Revision: ${sharedDraft.revision}`,
      `# Version: ${sharedDraft.version || "draft"}`,
      `# Status: ${publicationLabel(selectedTarget.publicationState)}`,
      "",
    ].join("\n")
    const body = activeTargetDraft.manifestsYaml || "# No manifests authored yet.\n"
    if (
      typeof window !== "undefined" &&
      typeof URL !== "undefined" &&
      typeof URL.createObjectURL === "function"
    ) {
      const blob = new Blob([header + body], { type: "text/yaml" })
      const url = URL.createObjectURL(blob)
      const anchor = document.createElement("a")
      anchor.href = url
      anchor.download = `${selectedTarget.applicationName}-${selectedTarget.targetName}-manifest.yaml`
      anchor.click()
      URL.revokeObjectURL(url)
    }
    setExportNotice(
      `Exported ${selectedTarget.targetName} manifest YAML (no changes published or deployed).`
    )
  }

  if (composerQuery.isPending) {
    return (
      <Blueprint className={cn("p-6", className)}>
        <div className="flex items-center gap-2 text-sm text-muted-foreground">
          <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
          Loading versioned artifact composer…
        </div>
      </Blueprint>
    )
  }

  if (composerQuery.isError || !data) {
    return (
      <Blueprint className={cn("p-6", className)}>
        <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex items-start gap-2.5 text-sm text-status-failed-text">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-status-failed-text" aria-hidden="true" />
            <div>
              <div className="font-semibold">Unable to load artifact composer</div>
              <p className="mt-0.5 text-note text-muted-foreground">
                {composerQuery.error instanceof Error
                  ? composerQuery.error.message
                  : "Check read permissions and control-plane connectivity, then retry."}
              </p>
            </div>
          </div>
          <Button variant="outline" size="sm" onClick={() => void composerQuery.refetch()}>
            <RefreshCw className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
            Retry
          </Button>
        </div>
      </Blueprint>
    )
  }

  if (data.state === DataState.NOT_CONFIGURED) {
    return (
      <Blueprint className={cn("p-6", className)}>
        <div className="flex items-start gap-2.5 text-sm text-foreground">
          <Info className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <div>
            <div className="font-semibold">Versioned artifact composer unavailable</div>
            <p className="mt-1 text-note text-muted-foreground">
              {data.unavailableReason || "Control-plane Kubernetes client is not configured."}
            </p>
          </div>
        </div>
      </Blueprint>
    )
  }

  const effectiveComponents: ArtifactComponentImage[] = (() => {
    if (reviewResult && reviewResult.componentBindings.length > 0) {
      return reviewResult.componentBindings
    }
    if (selectedTarget && selectedTarget.componentBindings.length > 0 && !sharedDraftOverride) {
      return selectedTarget.componentBindings
    }
    return sharedDraft.components.map(
      (c) =>
        ({
          name: c.name,
          image: c.image,
          digest: extractDigestFromImage(c.image),
          bindingState: ArtifactComponentBindingState.UNVALIDATED,
          bindingDetail: "Run Review publication to validate target binding.",
        }) as ArtifactComponentImage
    )
  })()

  const activePublicationState = publishReceipt
    ? publishReceipt.publicationState
    : (selectedTarget?.publicationState ?? ArtifactPublicationState.NOT_PUBLISHED)

  const overallBindingState = (() => {
    if (reviewResult) {
      if (
        reviewResult.componentBindings.some(
          (c) => c.bindingState === ArtifactComponentBindingState.MISMATCH
        )
      ) {
        return ArtifactComponentBindingState.MISMATCH
      }
      if (
        reviewResult.componentBindings.some(
          (c) => c.bindingState === ArtifactComponentBindingState.MISSING
        )
      ) {
        return ArtifactComponentBindingState.MISSING
      }
      if (reviewResult.componentBindings.length > 0) {
        return ArtifactComponentBindingState.MATCH
      }
    }
    return selectedTarget?.bindingState ?? ArtifactComponentBindingState.UNVALIDATED
  })()

  const displayVersion = sharedDraft.version || "draft"

  return (
    <div className={cn("space-y-4", className)} data-testid="artifact-release-composer">
      {/* Top identity & action bar — NEVER shows a Deployed badge or rollout progress */}
      <Blueprint className="p-4">
        <div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
          <div className="min-w-0 space-y-1">
            <h2 className="truncate text-lg font-semibold tracking-tight text-foreground">
              Compose artifact: {name} {displayVersion}
            </h2>
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-note text-muted-foreground">
              <span>
                Repository:{" "}
                <span className="font-mono font-medium text-foreground">
                  {shortRepoLabel(sharedDraft.repository)}
                </span>
              </span>
              <span>
                Revision:{" "}
                <span className="font-mono font-medium text-foreground">
                  {shortRev(sharedDraft.revision)}
                </span>
              </span>
              <span>
                Targets:{" "}
                <span className="font-medium text-foreground">{data.targets.length}</span>
              </span>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <span
              className="inline-flex items-center gap-1.5 rounded-[4px] border border-border bg-card px-2.5 py-1.5 text-note font-medium text-foreground"
              data-testid="artifact-publication-status-badge"
            >
              <PublicationIcon state={activePublicationState} />
              {publicationLabel(activePublicationState)}
            </span>
            <Button
              size="sm"
              variant="default"
              disabled={!selectedTarget || reviewing}
              onClick={() => void handleReviewPublication()}
            >
              {reviewing ? (
                <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" aria-hidden="true" />
              ) : (
                <Search className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
              )}
              Review publication
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={!selectedTarget}
              onClick={handleExportManifest}
            >
              <Download className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
              Export manifest
            </Button>
            <button
              type="button"
              onClick={() => setEditorOpen((v) => !v)}
              aria-pressed={editorOpen}
              className={cn(
                "inline-flex items-center gap-1.5 rounded-[4px] border px-2.5 py-1.5 text-note transition-colors",
                editorOpen
                  ? "border-status-progressing-line bg-status-progressing-fill font-semibold text-status-progressing-text"
                  : "border-border bg-card font-medium text-muted-foreground hover:text-foreground"
              )}
            >
              <PencilLine className="h-3.5 w-3.5" aria-hidden="true" />
              {editorOpen ? "Hide draft" : "Edit draft"}
            </button>
          </div>
        </div>

        {exportNotice ? (
          <div className="mt-2.5 rounded-[4px] border border-status-progressing-line bg-status-progressing-fill px-3 py-1.5 text-note text-status-progressing-text">
            {exportNotice}
          </div>
        ) : null}
      </Blueprint>

      {/* Main two-column assembly sheet */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
        {/* Left column: Shared Artifact Identity + Component Ledger + Target Schedule + Draft Editor */}
        <div className="min-w-0 space-y-4 lg:col-span-7">
          {/* ARTIFACT IDENTITY */}
          <Blueprint>
            <BoardHeader title="Artifact identity" meta="Shared provenance" />
            <div className="grid grid-cols-2 gap-3 p-4 sm:grid-cols-4">
              <div className="min-w-0">
                <div className="text-meta text-muted-foreground">Artifact</div>
                <div className="mt-0.5 truncate font-mono text-note font-semibold text-foreground">
                  {name}
                </div>
              </div>
              <div className="min-w-0">
                <div className="text-meta text-muted-foreground">Version</div>
                <div className="mt-0.5 truncate font-mono text-note font-semibold text-foreground">
                  {displayVersion}
                </div>
              </div>
              <div className="min-w-0">
                <div className="text-meta text-muted-foreground">Repository</div>
                <div
                  className="mt-0.5 truncate font-mono text-note text-foreground"
                  title={sharedDraft.repository}
                >
                  {shortRepoLabel(sharedDraft.repository)}
                </div>
              </div>
              <div className="min-w-0">
                <div className="text-meta text-muted-foreground">Revision</div>
                <div className="mt-0.5 flex items-center gap-1">
                  {sharedDraft.revision ? (
                    <CopyField
                      value={sharedDraft.revision}
                      label="source commit revision"
                      className="max-w-full"
                    />
                  ) : (
                    <span className="font-mono text-note text-muted-foreground">—</span>
                  )}
                </div>
              </div>
            </div>
          </Blueprint>

          {/* COMPONENTS (N) */}
          <Blueprint>
            <BoardHeader
              title={`Components (${effectiveComponents.length})`}
              meta="Digest-pinned images"
            />
            {effectiveComponents.length === 0 ? (
              <div className="px-4 py-3 text-note text-muted-foreground">
                No digest-pinned component images declared yet. Open{" "}
                <span className="font-medium text-foreground">Edit draft</span> to add components.
              </div>
            ) : (
              <>
                <div className="hidden overflow-x-auto sm:block">
                  <table className="w-full border-collapse text-left text-note">
                    <thead>
                      <tr className="border-b border-border bg-muted/30 text-meta font-medium text-muted-foreground">
                        <th className="px-4 py-2.5">Component</th>
                        <th className="px-3 py-2.5">Digest (sha256)</th>
                        <th className="px-4 py-2.5">Binding</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-border">
                      {effectiveComponents.map((c) => (
                        <tr
                          key={c.name}
                          className={cn(
                            c.bindingState === ArtifactComponentBindingState.MISMATCH &&
                              "bg-status-failed-fill"
                          )}
                          data-testid={`artifact-component-${c.name}`}
                        >
                          <td className="px-4 py-2.5 font-semibold text-foreground">
                            <div className="flex items-center gap-2">
                              <Box className="h-4 w-4 shrink-0 text-neutral-600" aria-hidden="true" />
                              <span>{c.name}</span>
                            </div>
                          </td>
                          <td className="px-3 py-2.5 font-mono text-foreground">
                            <CopyField
                              value={c.image || c.digest}
                              label={`${c.name} digest`}
                              className="max-w-[220px]"
                            />
                          </td>
                          <td className="px-4 py-2.5">
                            <div className="flex items-center gap-1.5 font-medium text-foreground">
                              <BindingIcon state={c.bindingState} />
                              <span>{bindingLabel(c.bindingState)}</span>
                            </div>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>

                <div className="divide-y divide-border sm:hidden">
                  {effectiveComponents.map((c) => (
                    <div key={c.name} className="space-y-1.5 px-3.5 py-3">
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-mono text-note font-semibold text-foreground">
                          {c.name}
                        </span>
                        <span className="inline-flex items-center gap-1 text-meta font-medium text-foreground">
                          <BindingIcon state={c.bindingState} />
                          {bindingLabel(c.bindingState)}
                        </span>
                      </div>
                      <CopyField
                        value={c.image || c.digest}
                        label={`${c.name} digest`}
                        className="max-w-full"
                      />
                    </div>
                  ))}
                </div>
              </>
            )}
            <div className="border-t border-border bg-muted/20 px-4 py-2 text-meta text-muted-foreground">
              {data.bindingNotice}
            </div>
          </Blueprint>

          {/* TARGET MANIFESTS (N) */}
          <Blueprint>
            <BoardHeader
              title={`Target manifests (${data.targets.length})`}
              meta="Distinct per target"
            />
            <div className="hidden overflow-x-auto sm:block">
              <table className="w-full border-collapse text-left text-note">
                <thead>
                  <tr className="border-b border-border bg-muted/30 text-meta font-medium text-muted-foreground">
                    <th className="px-4 py-2.5">Target</th>
                    <th className="px-3 py-2.5">Config</th>
                    <th className="px-3 py-2.5">Manifest</th>
                    <th className="px-4 py-2.5">Status</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {data.targets.map((t) => {
                    const key = targetKey(t)
                    const isSelected = key === activeTargetKey
                    return (
                      <tr
                        key={key}
                        onClick={() => handleSelectTarget(t)}
                        className={cn(
                          "cursor-pointer transition-colors hover:bg-muted/40",
                          isSelected && "bg-status-progressing-fill shadow-[inset_3px_0_0_0_var(--route-line)]"
                        )}
                        data-testid={`artifact-target-${t.targetName}`}
                      >
                        <td className="px-4 py-2.5 font-semibold capitalize text-foreground">
                          <div className="flex items-center gap-2">
                            <Layers className="h-4 w-4 shrink-0 text-neutral-600" aria-hidden="true" />
                            <span>{t.targetName}</span>
                          </div>
                        </td>
                        <td className="px-3 py-2.5 font-mono text-foreground">{t.configId}</td>
                        <td className="px-3 py-2.5 font-mono text-foreground">
                          {t.configMapName || "—"}
                        </td>
                        <td className="px-4 py-2.5">
                          <div className="flex items-center gap-1.5 font-medium text-foreground">
                            <PublicationIcon state={t.publicationState} />
                            <span>{publicationLabel(t.publicationState)}</span>
                          </div>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>

            <div className="divide-y divide-border sm:hidden">
              {data.targets.map((t) => {
                const key = targetKey(t)
                const isSelected = key === activeTargetKey
                return (
                  <button
                    key={key}
                    type="button"
                    onClick={() => handleSelectTarget(t)}
                    className={cn(
                      "flex w-full items-start justify-between gap-2 px-3.5 py-3 text-left transition-colors",
                      isSelected
                        ? "bg-status-progressing-fill shadow-[inset_3px_0_0_0_var(--route-line)]"
                        : "bg-card hover:bg-muted/40"
                    )}
                  >
                    <div className="min-w-0 space-y-0.5">
                      <div className="text-note font-semibold capitalize text-foreground">
                        {t.targetName}
                      </div>
                      <div className="truncate font-mono text-meta text-muted-foreground">
                        {t.configId} · {t.configMapName || "no snapshot"}
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-1 text-meta font-medium text-foreground">
                      <PublicationIcon state={t.publicationState} />
                      <span>{publicationLabel(t.publicationState)}</span>
                    </div>
                  </button>
                )
              })}
            </div>
          </Blueprint>

          {/* Draft Editor (retained across validation & publication failures) */}
          {editorOpen ? (
            <Blueprint data-testid="artifact-draft-editor">
              <BoardHeader
                title="Draft composer"
                meta={selectedTarget ? selectedTarget.targetName : "draft"}
              />
              <div className="space-y-4 p-4 text-note">
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <label className="space-y-1">
                    <span className="font-medium text-foreground">Repository URL (HTTP/S)</span>
                    <input
                      type="text"
                      value={sharedDraft.repository}
                      onChange={(e) =>
                        updateSharedDraft((prev) => ({ ...prev, repository: e.target.value }))
                      }
                      placeholder="https://github.com/example/checkout"
                      className="w-full rounded-[4px] border border-border bg-card px-2.5 py-1.5 font-mono text-note text-foreground"
                    />
                  </label>
                  <label className="space-y-1">
                    <span className="font-medium text-foreground">Version label</span>
                    <input
                      type="text"
                      value={sharedDraft.version}
                      onChange={(e) =>
                        updateSharedDraft((prev) => ({ ...prev, version: e.target.value }))
                      }
                      placeholder="v2.8.1"
                      className="w-full rounded-[4px] border border-border bg-card px-2.5 py-1.5 font-mono text-note text-foreground"
                    />
                  </label>
                </div>

                <label className="block space-y-1">
                  <span className="font-medium text-foreground">
                    Full 40-hex commit SHA (distinct from image digests)
                  </span>
                  <input
                    type="text"
                    value={sharedDraft.revision}
                    onChange={(e) =>
                      updateSharedDraft((prev) => ({ ...prev, revision: e.target.value }))
                    }
                    placeholder="f7b4d6a0123456789abcdef0123456789abcdef0"
                    className="w-full rounded-[4px] border border-border bg-card px-2.5 py-1.5 font-mono text-note text-foreground"
                  />
                </label>

                <div className="space-y-2">
                  <div className="flex items-center justify-between">
                    <span className="font-medium text-foreground">Component image digests</span>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() =>
                        updateSharedDraft((prev) => ({
                          ...prev,
                          components: [
                            ...prev.components,
                            { id: `new-${prev.components.length}`, name: "", image: "" },
                          ],
                        }))
                      }
                    >
                      <Plus className="mr-1 h-3 w-3" aria-hidden="true" />
                      Add component
                    </Button>
                  </div>
                  {sharedDraft.components.map((comp) => (
                    <div key={comp.id} className="grid grid-cols-1 gap-2 sm:grid-cols-12">
                      <input
                        type="text"
                        value={comp.name}
                        aria-label="Component name"
                        onChange={(e) =>
                          updateSharedDraft((prev) => ({
                            ...prev,
                            components: prev.components.map((c) =>
                              c.id === comp.id ? { ...c, name: e.target.value } : c
                            ),
                          }))
                        }
                        placeholder="checkout-api"
                        className="rounded-[4px] border border-border bg-card px-2 py-1.5 font-mono text-note sm:col-span-4"
                      />
                      <input
                        type="text"
                        value={comp.image}
                        aria-label="Component image digest"
                        onChange={(e) =>
                          updateSharedDraft((prev) => ({
                            ...prev,
                            components: prev.components.map((c) =>
                              c.id === comp.id ? { ...c, image: e.target.value } : c
                            ),
                          }))
                        }
                        placeholder="ghcr.io/example/checkout-api@sha256:..."
                        className="rounded-[4px] border border-border bg-card px-2 py-1.5 font-mono text-note sm:col-span-7"
                      />
                      <button
                        type="button"
                        aria-label={`Remove ${comp.name || "component"}`}
                        onClick={() =>
                          updateSharedDraft((prev) => ({
                            ...prev,
                            components: prev.components.filter((c) => c.id !== comp.id),
                          }))
                        }
                        className="inline-flex items-center justify-center rounded-[4px] border border-border bg-card p-1.5 text-muted-foreground hover:text-status-failed-text sm:col-span-1"
                      >
                        <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                      </button>
                    </div>
                  ))}
                </div>

                {selectedTarget ? (
                  <div className="space-y-3 border-t border-border pt-3">
                    <label className="block space-y-1">
                      <span className="font-medium text-foreground">
                        Target snapshot ConfigMap name (optional; defaults to hash-derived immutable
                        name)
                      </span>
                      <input
                        type="text"
                        value={activeTargetDraft.configMapName}
                        onChange={(e) =>
                          updateActiveTargetDraft({ configMapName: e.target.value })
                        }
                        placeholder={`${selectedTarget.applicationName}-artifact-...`}
                        className="w-full rounded-[4px] border border-border bg-card px-2.5 py-1.5 font-mono text-note text-foreground"
                      />
                    </label>
                    <label className="block space-y-1">
                      <span className="font-medium text-foreground">
                        Target manifests YAML ({selectedTarget.targetName} · namespace{" "}
                        {selectedTarget.targetNamespace})
                      </span>
                      <textarea
                        rows={8}
                        value={activeTargetDraft.manifestsYaml}
                        onChange={(e) =>
                          updateActiveTargetDraft({ manifestsYaml: e.target.value })
                        }
                        placeholder="Paste target-specific rendered YAML manifests…"
                        className="w-full rounded-[4px] border border-border bg-card p-2.5 font-mono text-meta leading-relaxed text-foreground"
                      />
                    </label>
                  </div>
                ) : null}
              </div>
            </Blueprint>
          ) : null}
        </div>

        {/* Right column: Selected Target Manifest Inspector + Publication Review Rail */}
        <div className="min-w-0 space-y-4 lg:col-span-5">
          {selectedTarget ? (
            <Blueprint className="p-4" data-testid="artifact-target-inspector">
              <div className="flex items-start gap-2.5 border-b border-border pb-3">
                <div className="mt-0.5 rounded-[4px] border border-border bg-muted/40 p-1.5">
                  <Layers className="h-4 w-4 text-neutral-700" aria-hidden="true" />
                </div>
                <div className="min-w-0">
                  <h3 className="text-base font-semibold capitalize text-foreground">
                    {selectedTarget.targetName} manifest
                  </h3>
                  <p className="truncate font-mono text-note text-muted-foreground">
                    Target: {selectedTarget.targetName} ({selectedTarget.applicationNamespace}/
                    {selectedTarget.applicationName})
                  </p>
                </div>
              </div>

              <dl className="mt-3 space-y-2 text-note">
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Config</dt>
                  <dd className="col-span-2 font-mono font-medium text-foreground">
                    {selectedTarget.configId}
                  </dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Manifest</dt>
                  <dd className="col-span-2 break-all font-mono text-foreground">
                    {reviewResult?.configMapName || selectedTarget.configMapName || "(not published)"}
                  </dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Artifact</dt>
                  <dd className="col-span-2 font-mono text-foreground">
                    {name} {displayVersion}
                  </dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Components</dt>
                  <dd className="col-span-2 font-mono text-foreground">
                    {effectiveComponents.length}
                  </dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Binding</dt>
                  <dd className="col-span-2 flex items-center gap-1.5 font-medium text-foreground">
                    <BindingIcon state={overallBindingState} />
                    <span>{bindingLabel(overallBindingState)}</span>
                  </dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Status</dt>
                  <dd className="col-span-2 flex items-center gap-1.5 font-medium text-foreground">
                    <PublicationIcon state={activePublicationState} />
                    <span>{publicationLabel(activePublicationState)}</span>
                  </dd>
                </div>
              </dl>

              <div className="mt-4 border-t border-border pt-3">
                <div className="mb-2 text-meta font-semibold text-muted-foreground">
                  Manifest composition
                </div>
                <ManifestCompositionSchematic
                  appName={name}
                  version={displayVersion}
                  components={effectiveComponents.map((c) => ({
                    name: c.name,
                    digest: c.digest || extractDigestFromImage(c.image),
                    state: c.bindingState,
                  }))}
                />
              </div>

              <div className="mt-4 border-t border-border pt-3">
                <div className="mb-1 text-meta font-semibold text-muted-foreground">
                  Description
                </div>
                <p className="text-note leading-relaxed text-muted-foreground">
                  {selectedTarget.description}
                </p>
              </div>

              {selectedTarget.validationIssues.length > 0 && !reviewResult ? (
                <div className="mt-3 rounded-[4px] border border-status-failed-line bg-status-failed-fill p-2.5 text-note text-status-failed-text">
                  <div className="font-semibold">Current snapshot issues</div>
                  <ul className="mt-1 list-disc space-y-0.5 pl-4 text-meta">
                    {selectedTarget.validationIssues.map((issue, idx) => (
                      <li key={`${issue.code}-${idx}`}>
                        <span className="font-mono font-semibold">{issue.field}</span>:{" "}
                        {issue.message}
                      </li>
                    ))}
                  </ul>
                </div>
              ) : null}
            </Blueprint>
          ) : null}

          {/* Explicit Publication Review Rail */}
          <Blueprint data-testid="artifact-publication-review-rail">
            <BoardHeader
              title="Publication review"
              meta={
                publishReceipt
                  ? "Published"
                  : reviewResult
                    ? reviewResult.readyToPublish
                      ? "Ready"
                      : "Blocked"
                    : "Not reviewed"
              }
            />
            <div className="space-y-3 p-4 text-note">
              {reviewError ? (
                <div
                  className="rounded-[4px] border border-status-failed-line bg-status-failed-fill px-3 py-2 text-status-failed-text"
                  role="alert"
                >
                  <div className="font-semibold">Validation unavailable</div>
                  <p className="mt-0.5 text-meta">{reviewError}</p>
                </div>
              ) : null}

              {publishError ? (
                <div
                  className="rounded-[4px] border border-status-failed-line bg-status-failed-fill px-3 py-2 text-status-failed-text"
                  role="alert"
                >
                  <div className="font-semibold">Publication rejected (draft retained)</div>
                  <p className="mt-0.5 text-meta">{publishError}</p>
                </div>
              ) : null}

              {publishReceipt ? (
                <div
                  className="rounded-[4px] border border-status-healthy-line bg-status-healthy-fill p-3 text-status-healthy-text"
                  data-testid="artifact-publish-receipt"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-semibold">
                      {publishReceipt.idempotentReplay
                        ? "Publication already recorded (idempotent replay)"
                        : "Immutable snapshot published"}
                    </span>
                    <StatusPill
                      tone={publicationTone(publishReceipt.publicationState)}
                      label={publicationLabel(publishReceipt.publicationState)}
                    />
                  </div>
                  <div className="mt-2 space-y-1 font-mono text-meta">
                    <div>ConfigMap: {publishReceipt.configMapName}</div>
                    <div className="break-all">Hash: {publishReceipt.manifestHash}</div>
                  </div>
                  <p className="mt-2 text-meta text-status-healthy-text">
                    {publishReceipt.publicationNotice}
                  </p>
                </div>
              ) : null}

              {reviewResult ? (
                <div className="space-y-3">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-semibold text-foreground">
                      {reviewResult.readyToPublish
                        ? reviewResult.idempotentNoop
                          ? "Matches published snapshot"
                          : "Ready for explicit publication"
                        : "Publication blocked"}
                    </span>
                    <StatusPill
                      tone={reviewResult.readyToPublish ? "healthy" : "failed"}
                      label={reviewResult.readyToPublish ? "Valid" : "Blocked"}
                    />
                  </div>

                  {reviewResult.validationIssues.length > 0 ? (
                    <div
                      className="rounded-[4px] border border-status-failed-line bg-status-failed-fill p-2.5 text-status-failed-text"
                      role="alert"
                    >
                      <div className="flex items-center gap-1.5 font-semibold">
                        <ShieldAlert className="h-3.5 w-3.5 shrink-0 text-status-failed-text" aria-hidden="true" />
                        <span>Validation findings ({reviewResult.validationIssues.length})</span>
                      </div>
                      <ul className="mt-1 list-disc space-y-0.5 pl-4 text-meta">
                        {reviewResult.validationIssues.map((issue, idx) => (
                          <li key={`${issue.code}-${idx}`}>
                            <span className="font-mono font-semibold">[{issue.code}]</span>{" "}
                            {issue.message}
                          </li>
                        ))}
                      </ul>
                    </div>
                  ) : null}

                  <div className="space-y-1.5 rounded-[4px] border border-border bg-muted/20 p-2.5 text-meta">
                    <div className="flex items-center justify-between gap-2">
                      <span className="shrink-0 text-muted-foreground">Review token</span>
                      <CopyField
                        value={reviewResult.reviewToken}
                        label="publication review token"
                        className="max-w-[190px]"
                      />
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <span className="shrink-0 text-muted-foreground">Manifest hash</span>
                      <CopyField
                        value={reviewResult.manifestHash}
                        label="manifest hash"
                        className="max-w-[190px]"
                      />
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <span className="shrink-0 text-muted-foreground">Snapshot</span>
                      <span className="truncate font-mono text-foreground">
                        {reviewResult.configMapName} (immutable)
                      </span>
                    </div>
                  </div>

                  {reviewResult.unifiedDiff ? (
                    <div className="space-y-1">
                      <div className="flex items-center gap-1.5 text-meta font-medium text-muted-foreground">
                        <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                        <span>Target manifest diff</span>
                      </div>
                      <pre className="max-h-44 overflow-auto rounded-[4px] border border-border bg-neutral-950 p-2.5 font-mono text-meta leading-relaxed text-neutral-100">
                        {reviewResult.unifiedDiff}
                      </pre>
                    </div>
                  ) : null}

                  <label className="block space-y-1">
                    <span className="text-meta font-medium text-muted-foreground">
                      Idempotency key (optional)
                    </span>
                    <input
                      type="text"
                      value={idempotencyKey}
                      onChange={(e) => setIdempotencyKey(e.target.value)}
                      placeholder={`pub-${reviewResult.reviewToken.slice(0, 16)}`}
                      className="w-full rounded-[4px] border border-border bg-card px-2.5 py-1.5 font-mono text-meta text-foreground"
                    />
                  </label>

                  <Button
                    size="sm"
                    variant="default"
                    className="w-full"
                    disabled={!reviewResult.readyToPublish || publishing}
                    onClick={() => void handleConfirmPublish()}
                  >
                    {publishing ? (
                      <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                    ) : (
                      <Upload className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
                    )}
                    Confirm &amp; publish snapshot
                  </Button>
                </div>
              ) : (
                <div className="flex items-start gap-2 text-meta leading-relaxed text-muted-foreground">
                  <Fingerprint className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                  <span>
                    Click <span className="font-medium text-foreground">Review publication</span> to
                    validate component digest correspondence, immutable snapshot identity, and bind a
                    single-target publication token before writing.
                  </span>
                </div>
              )}

              <p className="border-t border-border pt-2.5 text-meta leading-relaxed text-muted-foreground">
                {data.publicationNotice}
              </p>
            </div>
          </Blueprint>
        </div>
      </div>
    </div>
  )
}
