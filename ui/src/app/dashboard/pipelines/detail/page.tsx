"use client"

import Link from "next/link"
import { useRouter, useSearchParams } from "next/navigation"
import { Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react"
import { CopyPlus, FileCode2, Loader2 } from "lucide-react"

import {
  DataClass,
  DataState,
  type ArtifactRef,
  type GetPipelineRetryPreviewResponse,
  type Pipeline,
  type PipelineRunSummary,
} from "@/gen/paprika/v1/api_pb"
import { ArtifactCard } from "@/components/dashboard/artifact-card"
import { PipelineDAG } from "@/components/dashboard/pipeline-dag"
import { PipelineRetryPreviewPanel } from "@/components/dashboard/pipeline-retry-preview"
import { PipelineRunHistoryBoard } from "@/components/dashboard/pipeline-run-history"
import { StepDetailPanel } from "@/components/dashboard/step-detail-panel"
import { BreadcrumbTrail } from "@/components/ui/breadcrumb-trail"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { Button } from "@/components/ui/button"
import { StatusPill } from "@/components/ui/status-chip"
import { usePublishConsoleScope } from "@/components/layout/console-header"
import { useConnection } from "@/lib/connection-context"
import { FOCUSED_REFRESH_INTERVAL_MS } from "@/lib/fleet-refresh"
import { usePipelineRefresh } from "@/lib/pipeline-refresh"

import { pipelineApi, useDataSources, useNow } from "../pipeline-data"
import {
  applyPipelineEvent,
  availabilityOf,
  classAvailability,
  hasNumerics,
  isRenderable,
  isTerminalPhase,
  narrowAvailability,
  phaseLabel,
  phaseTone,
  pipelineStatCells,
  runProvenance,
  runStepByName,
  stepResourceLabel,
  defaultSelectedStep,
  type Availability,
} from "../pipeline-model"
import { PipelineStatStrip } from "../pipeline-stats"

const TAIL_LINES = 200

export default function PipelineDetailPage() {
  return (
    <Suspense
      fallback={
        <div className="px-[22px] py-[18px]">
          <div className="h-96 animate-pulse bg-inset" />
        </div>
      }
    >
      <PipelineDetail />
    </Suspense>
  )
}

function PipelineDetail() {
  const searchParams = useSearchParams()
  const router = useRouter()
  const namespace = searchParams.get("namespace") ?? ""
  const name = searchParams.get("name") ?? ""

  const [pipeline, setPipeline] = useState<Pipeline | null>(null)
  const [run, setRun] = useState<PipelineRunSummary | null>(null)
  const [runHistory, setRunHistory] = useState<readonly PipelineRunSummary[]>([])
  const [runState, setRunState] = useState<DataState | null>(null)
  const [runsReachable, setRunsReachable] = useState(true)
  const [selectedStep, setSelectedStep] = useState<string | null>(null)
  const [logState, setLogState] = useState<{ key: string; text: string | null } | null>(
    null
  )
  const [fullLogs, setFullLogs] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)
  const [cancelling, setCancelling] = useState(false)
  const [refreshedAt, setRefreshedAt] = useState<number | undefined>(undefined)
  const [retryReviewOpen, setRetryReviewOpen] = useState(false)
  const [appliedReviewParam, setAppliedReviewParam] = useState(false)
  const [previewNonce, setPreviewNonce] = useState(0)
  const [retryPreviewState, setRetryPreviewState] = useState<{
    key: string
    preview: GetPipelineRetryPreviewResponse | null
    error: string | null
  } | null>(null)
  const [retrying, setRetrying] = useState(false)
  const [retryActionError, setRetryActionError] = useState<string | null>(null)
  const [confirmedExecutionId, setConfirmedExecutionId] = useState<string | null>(null)
  const [streamLive, setStreamLive] = useState(false)
  const [artifactDownloadUrls, setArtifactDownloadUrls] = useState<ReadonlyMap<string, string>>(
    () => new Map()
  )
  const requestedArtifactsRef = useRef<Set<string>>(new Set())
  const { reportRequestOutcome } = useConnection()

  const reviewParam = searchParams.get("review")
  const stepParam = searchParams.get("step")
  if (!appliedReviewParam && (reviewParam === "retry" || stepParam)) {
    setAppliedReviewParam(true)
    if (stepParam) setSelectedStep(stepParam)
    if (reviewParam === "retry") setRetryReviewOpen(true)
  }

  const dataSources = useDataSources()
  const runsClass = classAvailability(dataSources, DataClass.PIPELINE_RUNS)
  const commitClass = classAvailability(dataSources, DataClass.COMMIT_METADATA)
  const running = pipeline !== null && !isTerminalPhase(pipeline.phase)
  const nowMs = useNow(running)

  const fetchRuns = useCallback(async () => {
    if (!namespace || !name) return
    try {
      const response = await pipelineApi().listPipelineRuns({
        pipeline: { namespace, name },
        pageSize: 20,
      })
      setRunsReachable(true)
      setRunState(response.state)
      setRunHistory(response.runs)
      setRun(response.runs[0] ?? null)
    } catch {
      // A control plane that cannot answer at all is treated as if the class
      // were never configured: the run-derived surfaces disappear rather than
      // showing a number nobody stands behind.
      setRunsReachable(false)
      setRunHistory([])
      setRun(null)
      setRunState(null)
    }
  }, [namespace, name])

  const fetchPipeline = useCallback(async () => {
    if (!namespace || !name) return
    try {
      const response = await pipelineApi().getPipeline({ namespace, name })
      setPipeline(response.pipeline ?? null)
      setError(null)
      setRefreshedAt(Date.now())
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load pipeline")
      throw err
    }
  }, [namespace, name])

  usePipelineRefresh(namespace, name, fetchPipeline, {
    onRequestOutcome: reportRequestOutcome,
  })

  // Authorized live execution stream via Connect server-streaming RPC while the
  // pipeline is active. Falls back cleanly to usePipelineRefresh polling if the
  // server does not support streaming or disconnects.
  useEffect(() => {
    if (!namespace || !name || !running) return
    const api = pipelineApi()
    if (typeof api.streamPipelineEvents !== "function") return

    const controller = new AbortController()
    let active = true

    async function consumeStream() {
      try {
        const iterable = api.streamPipelineEvents(
          { namespace, name },
          { signal: controller.signal }
        )
        for await (const event of iterable) {
          if (!active) break
          setStreamLive(true)
          setRefreshedAt(Date.now())
          setPipeline((prev) => (prev ? applyPipelineEvent(prev, event) : prev))
          if (
            (event.stepName && isTerminalPhase(event.stepPhase)) ||
            (!event.stepName && isTerminalPhase(event.pipelinePhase))
          ) {
            void fetchPipeline()
          }
        }
      } catch {
        // Polling remains active as the authoritative fallback.
      } finally {
        if (active) setStreamLive(false)
      }
    }

    void consumeStream()
    return () => {
      active = false
      controller.abort()
    }
  }, [namespace, name, running, fetchPipeline])

  // Lazily resolve ConfigMap artifact download URLs via GetArtifact so both
  // StepDetailPanel and the Artifacts board expose direct download links.
  useEffect(() => {
    if (!pipeline || !namespace) return
    const api = pipelineApi()
    if (typeof api.getArtifact !== "function") return

    const candidates = pipeline.artifacts.filter(
      (artifact) =>
        artifact.kind.toLowerCase() === "configmap" &&
        artifact.name &&
        !requestedArtifactsRef.current.has(artifact.name)
    )
    if (candidates.length === 0) return

    let active = true
    for (const artifact of candidates) {
      requestedArtifactsRef.current.add(artifact.name)
      void api
        .getArtifact({ namespace, name: artifact.name })
        .then((res) => {
          if (!active || !res.downloadUrl) return
          setArtifactDownloadUrls((prev) => {
            const next = new Map(prev)
            next.set(artifact.name, res.downloadUrl)
            return next
          })
        })
        .catch(() => {
          // Leave copy-reference fallback when GetArtifact cannot provide a download URL.
        })
    }
    return () => {
      active = false
    }
  }, [pipeline, namespace])

  // Run history is a separately-gated request on the same cadence. It only
  // becomes enabled once the capability probe says PIPELINE_RUNS can answer
  // with real numbers, so a control plane without run history never issues it.
  usePipelineRefresh(namespace, name, fetchRuns, {
    enabled: hasNumerics(runsClass),
  })

  usePublishConsoleScope({
    refreshedAt,
    isRefreshing: pipeline === null && error === null,
    intervalMs: FOCUSED_REFRESH_INTERVAL_MS,
  })

  const activeStep =
    selectedStep ?? (pipeline ? defaultSelectedStep(pipeline) : null)

  // Keyed on the request rather than mirrored into a loading flag, so the
  // effect never writes state synchronously and a late response for a step
  // the reader has already moved off cannot overwrite the current one.
  const logKey = `${namespace}/${name}/${activeStep ?? ""}/${fullLogs}`

  useEffect(() => {
    if (!activeStep || !namespace || !name) return
    let active = true
    pipelineApi()
      .getStepLogs({
        pipelineName: name,
        pipelineNamespace: namespace,
        stepName: activeStep,
        tailLines: fullLogs ? 0 : TAIL_LINES,
      })
      .then((res) => {
        if (active) setLogState({ key: logKey, text: res.logs })
      })
      .catch(() => {
        if (active) setLogState({ key: logKey, text: null })
      })
    return () => {
      active = false
    }
  }, [activeStep, namespace, name, fullLogs, logKey])

  const logsSettled = logState?.key === logKey
  const logs = logsSettled ? logState.text : null
  const logsLoading = Boolean(activeStep) && !logsSettled

  const handleSelectStep = useCallback((stepName: string) => {
    setSelectedStep(stepName)
    setFullLogs(false)
    setActionError(null)
    setRetryActionError(null)
    setConfirmedExecutionId(null)
  }, [])

  const retryPreviewKey = `${namespace}/${name}/${activeStep ?? ""}/${previewNonce}`

  useEffect(() => {
    if (!retryReviewOpen || !activeStep || !namespace || !name) return
    let active = true
    pipelineApi()
      .getPipelineRetryPreview({
        pipelineNamespace: namespace,
        pipelineName: name,
        stepName: activeStep,
      })
      .then((res) => {
        if (active) {
          setRetryPreviewState({ key: retryPreviewKey, preview: res, error: null })
        }
      })
      .catch((err) => {
        if (active) {
          setRetryPreviewState({
            key: retryPreviewKey,
            preview: null,
            error: err instanceof Error ? err.message : "Failed to load retry preview",
          })
        }
      })
    return () => {
      active = false
    }
  }, [retryReviewOpen, activeStep, namespace, name, retryPreviewKey])

  const retryPreviewSettled = retryPreviewState?.key === retryPreviewKey
  const retryPreview = retryPreviewSettled ? retryPreviewState.preview : null
  const retryPreviewError = retryPreviewSettled ? retryPreviewState.error : null
  const retryPreviewLoading = retryReviewOpen && Boolean(activeStep) && !retryPreviewSettled

  const runMutation = useCallback(
    async (mutate: () => Promise<unknown>, fallbackMessage: string) => {
      setActionError(null)
      try {
        await mutate()
        await fetchPipeline()
      } catch (err) {
        setActionError(err instanceof Error ? err.message : fallbackMessage)
      }
    },
    [fetchPipeline]
  )

  const handleOpenRetryReview = useCallback(() => {
    if (!activeStep) return
    setActionError(null)
    setRetryActionError(null)
    setConfirmedExecutionId(null)
    setRetryReviewOpen(true)
    setPreviewNonce((n) => n + 1)
  }, [activeStep])

  const handleRefreshRetryPreview = useCallback(() => {
    setRetryActionError(null)
    setConfirmedExecutionId(null)
    setPreviewNonce((n) => n + 1)
  }, [])

  const handleConfirmRetry = useCallback(async () => {
    if (!retryPreview || !retryPreview.eligible || !activeStep) return
    setRetrying(true)
    setRetryActionError(null)
    setConfirmedExecutionId(null)
    try {
      const response = await pipelineApi().retryStep({
        pipelineName: retryPreview.pipelineName || name,
        pipelineNamespace: retryPreview.pipelineNamespace || namespace,
        stepName: retryPreview.selectedStep || activeStep,
        expectedPipelineUid: retryPreview.pipelineUid,
        expectedObservedGeneration: retryPreview.observedGeneration,
        expectedResourceVersion: retryPreview.resourceVersion,
        expectedExecutionId: retryPreview.currentExecutionId,
      })
      setConfirmedExecutionId(response.executionId || "accepted")
      await fetchPipeline()
    } catch (err) {
      setRetryActionError(
        err instanceof Error ? err.message : "Failed to start scoped retry"
      )
    } finally {
      setRetrying(false)
    }
  }, [retryPreview, activeStep, name, namespace, fetchPipeline])

  const handleSkip = useCallback(() => {
    if (!activeStep) return
    void runMutation(
      () =>
        pipelineApi().skipStep({
          pipelineName: name,
          pipelineNamespace: namespace,
          stepName: activeStep,
        }),
      `Failed to skip step ${activeStep}`
    )
  }, [activeStep, name, namespace, runMutation])

  const handleCancel = useCallback(async () => {
    setCancelling(true)
    try {
      await runMutation(
        () => pipelineApi().cancelPipeline({ name, namespace }),
        "Failed to cancel pipeline"
      )
    } finally {
      setCancelling(false)
    }
  }, [name, namespace, runMutation])

  /**
   * The class-level probe and the response's own state are both binding, and
   * the narrower wins. An RPC that cannot be reached at all falls back to
   * absent — never to a zero.
   */
  const runsAvailability = useMemo<Availability>(() => {
    if (!isRenderable(runsClass)) return runsClass
    if (!runsReachable) return { kind: "absent" }
    if (runsClass.kind === "unavailable") return runsClass
    if (runState === null) return { kind: "absent" }
    return narrowAvailability(runsClass, availabilityOf(runState))
  }, [runsClass, runsReachable, runState])

  const runContext = useMemo(
    () => ({ availability: runsAvailability, run }),
    [runsAvailability, run]
  )

  const statCells = useMemo(
    () =>
      pipeline
        ? pipelineStatCells({ pipeline, nowMs: nowMs, runs: runContext })
        : [],
    [pipeline, nowMs, runContext]
  )

  const provenance = useMemo(
    () =>
      pipeline
        ? runProvenance({
            pipeline,
            nowMs: nowMs,
            runs: runContext,
            commit: commitClass,
          })
        : {},
    [pipeline, nowMs, runContext, commitClass]
  )

  if (!namespace || !name) {
    return (
      <div className="px-[22px] py-8">
        <p className="text-console text-muted-foreground">
          This link is missing the pipeline namespace or name.
        </p>
        <Button
          variant="outline"
          size="sm"
          className="mt-3"
          onClick={() => router.push("/dashboard/pipelines/")}
        >
          Back to pipelines
        </Button>
      </div>
    )
  }

  if (error && !pipeline) {
    return (
      <div className="px-[22px] py-8">
        <div
          role="alert"
          className="border border-status-failed-line bg-status-failed-fill px-4 py-3 text-console text-status-failed-text"
        >
          {error}
        </div>
        <Button
          variant="outline"
          size="sm"
          className="mt-3"
          onClick={() => void fetchPipeline()}
        >
          Try again
        </Button>
      </div>
    )
  }

  if (!pipeline) {
    return (
      <div className="px-[22px] py-8">
        <p className="sr-only" role="status">
          Loading pipeline {name}
        </p>
        <div className="h-8 w-48 animate-pulse bg-inset" />
        <div className="mt-4 h-96 animate-pulse bg-inset" />
      </div>
    )
  }

  const terminal = isTerminalPhase(pipeline.phase)
  const activeStepObj =
    pipeline.steps.find((step) => step.name === activeStep) ?? null
  const activeStatus =
    pipeline.stepStatuses.find((status) => status.name === activeStep) ?? null
  const activeStepPhase = activeStatus?.phase ?? ""
  const canOpenRetryReview =
    pipeline.phase === "Failed" &&
    (activeStepPhase === "Failed" || activeStepPhase === "Skipped")
  const retryHint =
    pipeline.phase === "Cancelled"
      ? "Cancelled executions cannot be retried in place; start a new Pipeline instead."
      : pipeline.phase === "Failed" && activeStep && !canOpenRetryReview
        ? "Only Failed or Skipped steps are eligible for scoped retry."
        : null
  const resourceLabel = stepResourceLabel(
    runStepByName(run, activeStep ?? ""),
    runsAvailability
  )

  const activeStepArtifacts = activeStep
    ? pipeline.artifacts.filter((artifact) => artifact.producingStep === activeStep)
    : []
  const isStreamLive = running && streamLive

  const subline = [
    provenance.runNumber,
    provenance.triggeredBy ? `by ${provenance.triggeredBy}` : undefined,
    provenance.commitShort
      ? `${provenance.commitShort}${provenance.commitMessage ? ` “${provenance.commitMessage}”` : ""}`
      : undefined,
    provenance.startedAgo ? `started ${provenance.startedAgo}` : undefined,
  ].filter(Boolean)

  return (
    <div>
      <div className="border-b border-rule bg-card px-[22px] py-4">
        <div className="flex flex-wrap items-start justify-between gap-5">
          <div className="min-w-0">
            <BreadcrumbTrail
              items={[
                { label: "Pipelines", href: "/dashboard/pipelines/" },
                {
                  label: pipeline.namespace,
                  href: `/dashboard/pipelines/?namespace=${encodeURIComponent(pipeline.namespace)}`,
                },
                { label: pipeline.name },
              ]}
            />
            <div className="mt-1 flex flex-wrap items-center gap-3">
              <h1 className="font-cond text-title leading-none font-semibold tracking-[0.01em]">
                {pipeline.name}
              </h1>
              <StatusPill
                tone={phaseTone(pipeline.phase)}
                label={phaseLabel(pipeline.phase)}
              />
            </div>
            {subline.length > 0 ? (
              <p className="mt-1.5 font-mono text-note text-neutral-700">
                {subline.join(" · ")}
              </p>
            ) : null}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Link
              href={`/dashboard/pipelines/editor/?namespace=${encodeURIComponent(pipeline.namespace)}&name=${encodeURIComponent(pipeline.name)}`}
              className="inline-flex h-8 items-center gap-1.5 border border-rule bg-card px-2.5 font-mono text-meta text-foreground hover:bg-inset"
            >
              <FileCode2 aria-hidden className="size-3.5" />
              Edit YAML
            </Link>
            <Link
              href={`/dashboard/pipelines/editor/?namespace=${encodeURIComponent(pipeline.namespace)}&name=${encodeURIComponent(pipeline.name)}&clone=1`}
              className="inline-flex h-8 items-center gap-1.5 border border-rule bg-card px-2.5 font-mono text-meta text-foreground hover:bg-inset"
            >
              <CopyPlus aria-hidden className="size-3.5" />
              Clone &amp; re-run
            </Link>
            {terminal ? null : (
              <Button
                variant="outline"
                size="sm"
                className="flex-none text-destructive"
                disabled={cancelling}
                onClick={() => void handleCancel()}
              >
                {cancelling ? (
                  <Loader2 aria-hidden className="size-3 animate-spin" />
                ) : null}
                Cancel run
              </Button>
            )}
          </div>
        </div>
      </div>

      {error ? (
        <div
          role="status"
          aria-live="polite"
          className="border-b border-status-degraded-line bg-status-degraded-fill px-[22px] py-2 text-note text-status-degraded-text"
        >
          Showing the last loaded pipeline state. Refresh failed: {error}
        </div>
      ) : null}

      <div className="grid items-start gap-4 px-[22px] pt-[18px] pb-8 xl:grid-cols-[minmax(0,1fr)_380px]">
        <div className="flex min-w-0 flex-col gap-4">
          <Blueprint>
            <BoardHeader
              title="Step graph"
              meta={`${pipeline.steps.length} steps · max parallel ${pipeline.maxParallel || 1}${running ? (isStreamLive ? " · live stream" : " · polling") : ""}`}
            />
            <div className="overflow-x-auto">
              <PipelineDAG
                steps={pipeline.steps}
                stepStatuses={pipeline.stepStatuses}
                selectedStep={activeStep}
                onStepSelect={handleSelectStep}
                nowMs={nowMs}
                className="min-w-[640px]"
              />
            </div>
            <PipelineStatStrip cells={statCells} nowMs={nowMs} />
          </Blueprint>

          {retryReviewOpen && activeStep ? (
            <PipelineRetryPreviewPanel
              pipelineName={pipeline.name}
              selectedStep={activeStep}
              preview={retryPreview}
              loading={retryPreviewLoading}
              loadError={retryPreviewError}
              submitting={retrying}
              actionError={retryActionError}
              confirmedExecutionId={confirmedExecutionId}
              onRefresh={handleRefreshRetryPreview}
              onConfirmRetry={() => void handleConfirmRetry()}
              onClose={() => setRetryReviewOpen(false)}
              onSelectStep={handleSelectStep}
            />
          ) : null}

          {hasNumerics(runsAvailability) ? (
            <PipelineRunHistoryBoard
              pipelineNamespace={pipeline.namespace}
              pipelineName={pipeline.name}
              runs={runHistory}
              canRetryInPlace={pipeline.phase === "Failed"}
              onSelectStep={handleSelectStep}
              onOpenRetryStep={(stepName) => {
                setSelectedStep(stepName)
                setActionError(null)
                setRetryActionError(null)
                setConfirmedExecutionId(null)
                setRetryReviewOpen(true)
                setPreviewNonce((n) => n + 1)
              }}
            />
          ) : null}
        </div>

        <div className="flex min-w-0 flex-col gap-3.5">
          <Blueprint>
            <StepDetailPanel
              step={activeStepObj}
              status={activeStatus}
              logs={logs}
              logsLoading={logsLoading}
              onRetry={handleOpenRetryReview}
              onSkip={handleSkip}
              retryDisabled={!canOpenRetryReview}
              retryLabel="Review retry"
              retryHint={retryHint}
              actionError={actionError}
              resourceLabel={resourceLabel}
              onLoadFullLogs={() => setFullLogs(true)}
              showingFullLogs={fullLogs}
              nowMs={nowMs}
              artifacts={activeStepArtifacts}
              artifactDownloadUrls={artifactDownloadUrls}
            />
          </Blueprint>

          {pipeline.artifacts.length > 0 ? (
            <Blueprint>
              <BoardHeader title="Artifacts" meta={`${pipeline.artifacts.length}`} />
              <ul>
                {pipeline.artifacts.map((artifact) => (
                  <ArtifactCard
                    key={`${artifact.producingStep}/${artifact.name}`}
                    artifact={artifact}
                    downloadUrl={artifactDownloadUrls.get(artifact.name)}
                    extraMeta={testMeta(artifact, run, runsAvailability)}
                  />
                ))}
              </ul>
            </Blueprint>
          ) : null}
        </div>
      </div>
    </div>
  )
}

/**
 * Test counts live in the PIPELINE_RUNS record, not on the artifact. They are
 * only attached to the report artifact when that class says they are real.
 */
function testMeta(
  artifact: ArtifactRef,
  run: PipelineRunSummary | null,
  runs: Availability
): string | undefined {
  if (!hasNumerics(runs) || !run?.tests) return undefined
  if (!hasNumerics(availabilityOf(run.tests.state))) return undefined
  if (!/junit|test|report/i.test(artifact.name)) return undefined
  const tests = run.tests
  const parts = [`${tests.total} tests`]
  if (tests.failed > 0) parts.push(`${tests.failed} failed`)
  if (tests.flaked > 0) parts.push(`${tests.flaked} flaked`)
  return parts.join(" · ")
}
