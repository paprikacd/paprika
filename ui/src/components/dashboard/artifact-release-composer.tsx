"use client"

import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useMemo, useState } from "react"

import { CodeBlock, DiffLines, Nothing, useApplicationSay } from "@/components/dashboard/application-parts"
import {
  artifactSay,
  bindingWords,
  buildSharedDraftFromServer,
  extractDigestFromImage,
  publicationWords,
  shortRepoLabel,
  targetKey,
  type SharedDraft,
  type TargetDraft,
} from "@/components/dashboard/artifact-draft"
import { ArtifactDraftEditor } from "@/components/dashboard/artifact-draft-editor"
import { ArtifactLine } from "@/components/dashboard/artifact-line"
import { ArtifactPublication } from "@/components/dashboard/artifact-publication"
import { parseUnifiedDiff } from "@/components/dashboard/sync-diff-view"
import { LineState } from "@/components/line/line-state"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { CopyField } from "@/components/ui/copy-field"
import { StatusPill } from "@/components/ui/status-chip"
import {
  ArtifactComponentBindingState,
  ArtifactPublicationState,
  DataState,
  type ArtifactComponentImage,
  type ArtifactTargetManifestSummary,
  type PublishVersionedArtifactResponse,
  type ReviewArtifactPublicationResponse,
} from "@/gen/paprika/v1/api_pb"
import { applicationClient } from "@/lib/use-application-data"
import { cn } from "@/lib/utils"

interface ArtifactReleaseComposerProps {
  namespace: string
  name: string
  className?: string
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

  useApplicationSay(
    data && data.state !== DataState.NOT_CONFIGURED ? artifactSay(data, data.artifact?.version ?? "") : null,
  )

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
      setReviewError(err instanceof Error ? err.message : "It could not be checked.")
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
      setPublishError(err instanceof Error ? err.message : "It was not published.")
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
      `# Status: ${publicationWords(selectedTarget.publicationState).label}`,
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
    setExportNotice(`Saved the manifest for ${selectedTarget.targetName} as YAML.`)
  }

  if (composerQuery.isPending) {
    return <LineState kind="loading" title="Reading what the artifact is made of" className={cn("mt-6", className)} />
  }

  if (composerQuery.isError || !data) {
    return (
      <LineState
        kind="error"
        title="The artifact could not be read"
        className={cn("mt-6", className)}
        action={<ConsoleButton onClick={() => void composerQuery.refetch()}>Try again</ConsoleButton>}
      >
        {composerQuery.error instanceof Error ? composerQuery.error.message : "Check that you may read this application."}
      </LineState>
    )
  }

  if (data.state === DataState.NOT_CONFIGURED) {
    return (
      <LineState kind="empty" title="Artifacts are not available here" className={cn("mt-6", className)}>
        {data.unavailableReason || "Paprika has no Kubernetes access of its own on this installation."}
      </LineState>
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
          bindingDetail: "Review it to check this image against the target.",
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

  const binding = bindingWords(overallBindingState)
  const publication = publicationWords(activePublicationState)
  const diff = reviewResult?.unifiedDiff ? parseUnifiedDiff(reviewResult.unifiedDiff) : []

  return (
    <div className={className} data-testid="artifact-release-composer">
      <ArtifactLine
        revision={sharedDraft.revision}
        name={name}
        version={displayVersion}
        components={effectiveComponents}
        targets={data.targets}
        selectedTarget={activeTargetKey}
        onSelectTarget={handleSelectTarget}
        actions={
          <>
            <ConsoleButton className="h-[30px] px-[11px] text-note" aria-pressed={editorOpen} onClick={() => setEditorOpen((v) => !v)}>
              {editorOpen ? "Close the draft" : "Edit draft"}
            </ConsoleButton>
            <ConsoleButton className="h-[30px] px-[11px] text-note" disabled={!selectedTarget} onClick={handleExportManifest}>
              Export
            </ConsoleButton>
          </>
        }
      />
      {exportNotice ? (
        <p role="status" className="pt-2 text-note text-(--text-secondary)">
          {exportNotice}
        </p>
      ) : null}

      {editorOpen ? (
        <ArtifactDraftEditor
          shared={sharedDraft}
          onSharedChange={updateSharedDraft}
          target={selectedTarget}
          targetDraft={activeTargetDraft}
          onTargetChange={updateActiveTargetDraft}
        />
      ) : null}

      <div className="mt-10 grid gap-x-10 gap-y-8 lg:grid-cols-2 xl:grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)_minmax(0,0.9fr)]">
        {selectedTarget ? (
          <Section
            title={selectedTarget.targetName}
            data-testid="artifact-target-inspector"
            meta={<StatusPill data-testid="artifact-publication-status-badge" tone={publication.tone} label={publication.label} />}
          >
            {selectedTarget.description ? <p className="py-2 text-name leading-6">{selectedTarget.description}</p> : null}
            <Facts
              items={[
                {
                  label: "Manifest",
                  value: (
                    <Mono>{reviewResult?.configMapName || selectedTarget.configMapName || "none kept yet"}</Mono>
                  ),
                },
                { label: "Setup", value: <Mono>{selectedTarget.configId}</Mono> },
                {
                  label: "Holds",
                  value: (
                    <span className="flex flex-wrap items-baseline gap-x-3">
                      {effectiveComponents.length} {effectiveComponents.length === 1 ? "image" : "images"}
                      <StatusPill tone={binding.tone} label={binding.label} />
                    </span>
                  ),
                },
                {
                  label: "Made from",
                  value: sharedDraft.revision ? (
                    <CopyField value={sharedDraft.revision} label="commit" className="max-w-full" />
                  ) : (
                    "no commit named"
                  ),
                },
                { label: "In", value: <span title={sharedDraft.repository}>{shortRepoLabel(sharedDraft.repository)}</span> },
                {
                  label: "For",
                  value: `${selectedTarget.applicationName}, in the namespace ${selectedTarget.targetNamespace || selectedTarget.applicationNamespace}`,
                },
                ...(selectedTarget.upstreamName
                  ? [{ label: "Follows", value: `${selectedTarget.upstreamName} in ${selectedTarget.upstreamNamespace}` }]
                  : []),
              ]}
            />
            {selectedTarget.validationIssues.length > 0 && !reviewResult ? (
              <ul className="pt-3">
                {selectedTarget.validationIssues.map((issue, idx) => (
                  <li key={`${issue.code}-${idx}`} className="text-status-failed-text">
                    {issue.message} <Mono>{issue.field}</Mono>
                  </li>
                ))}
              </ul>
            ) : null}
            <p className="pt-3 text-note text-muted-foreground">{data.bindingNotice}</p>
          </Section>
        ) : (
          <Section title="Targets">
            <Nothing>No application takes this artifact yet.</Nothing>
          </Section>
        )}

        <Section
          title={diff.length || reviewResult ? "What it changes" : "What it holds now"}
          meta={
            reviewResult?.expectedCurrentConfigMap ? (
              <span className="break-all">Against {reviewResult.expectedCurrentConfigMap}</span>
            ) : undefined
          }
        >
          {diff.length ? (
            <DiffLines lines={diff} className="mt-1 max-h-[340px]" />
          ) : reviewResult ? (
            <Nothing>
              {reviewResult.idempotentNoop ? "Nothing. It is the same as what is published." : "The review did not say what would change."}
            </Nothing>
          ) : activeTargetDraft.manifestsYaml ? (
            <CodeBlock tabIndex={0} aria-label="Manifest" className="mt-1 max-h-[340px]">
              {activeTargetDraft.manifestsYaml}
            </CodeBlock>
          ) : (
            <Nothing>No manifests yet. Add them in the draft.</Nothing>
          )}
        </Section>

        <ArtifactPublication
          review={reviewResult}
          reviewError={reviewError}
          reviewing={reviewing}
          canReview={Boolean(selectedTarget)}
          onReview={() => void handleReviewPublication()}
          publishError={publishError}
          publishing={publishing}
          receipt={publishReceipt}
          published={activePublicationState === ArtifactPublicationState.PUBLISHED}
          onPublish={() => void handleConfirmPublish()}
          idempotencyKey={idempotencyKey}
          onIdempotencyKeyChange={setIdempotencyKey}
          notice={data.publicationNotice}
        />
      </div>
    </div>
  )
}

function Mono(props: React.ComponentProps<"span">) {
  return <span className="font-mono text-note break-all" {...props} />
}
