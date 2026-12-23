"use client"

import Link from "next/link"
import { useRouter, useSearchParams } from "next/navigation"
import { Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react"

import {
  DataClass,
  DataState,
  PipelineRunOutcome,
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
import { usePublishConsoleScope } from "@/components/layout/console-header"
import { useConnection } from "@/lib/connection-context"
import { FOCUSED_REFRESH_INTERVAL_MS } from "@/lib/fleet-refresh"
import { usePipelineRefresh } from "@/lib/pipeline-refresh"
import { createResilientStream } from "@/lib/resilient-stream"

import { pipelineApi, useDataSources, useNow } from "../pipeline-data"
import {
  applyPipelineEvent,
  availabilityOf,
  classAvailability,
  hasNumerics,
  isRenderable,
  isTerminalPhase,
  narrowAvailability,
  pipelineSentence,
  pipelineStatCells,
  runProvenance,
  runStepByName,
  stepResourceLabel,
  defaultSelectedStep,
  usualDurationMs,
  type Availability,
} from "../pipeline-model"
import { PipelineTime } from "./pipeline-time"
import { LineState } from "@/components/line/line-state"
import { PageHead, PageLoading } from "@/components/line/page-head"
import { Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"

const TAIL_LINES = 200

export default function PipelineDetailPage() {
  return (
    <Suspense
      fallback={<PageLoading title="Pipeline">Reading the pipeline</PageLoading>}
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
  // pipeline is active. Handles keepalive heartbeats, proactive token rotation,
  // and full-jitter exponential backoff; polling remains the authoritative fallback.
  useEffect(() => {
    if (!namespace || !name || !running) return
    const api = pipelineApi()
    if (typeof api.streamPipelineEvents !== "function") return

    const handle = createResilientStream({
      reconnectOnEOF: false,
      heartbeatTimeoutMs: 55_000,
      open: ({ signal }) => api.streamPipelineEvents({ namespace, name }, { signal }),
      isHeartbeat: (event) => Boolean(event.heartbeat),
      onStatusChange: (nextStatus) => {
        setStreamLive(nextStatus === "live")
      },
      onMessage: (event) => {
        setRefreshedAt(Date.now())
        setPipeline((prev) => (prev ? applyPipelineEvent(prev, event) : prev))
        if (
          (event.stepName && isTerminalPhase(event.stepPhase)) ||
          (!event.stepName && isTerminalPhase(event.pipelinePhase))
        ) {
          void fetchPipeline()
        }
      },
    })

    handle.start()
    return () => {
      handle.stop()
      setStreamLive(false)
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
      <>
        <PageHead title="Pipeline" line={false} />
        <LineState
          kind="empty"
          title="This link is missing the pipeline namespace or name."
          className="mt-6"
          action={
            <ConsoleButton onClick={() => router.push("/dashboard/pipelines/")}>
              Back to pipelines
            </ConsoleButton>
          }
        />
      </>
    )
  }

  if (error && !pipeline) {
    return (
      <>
        <PageHead title={name} crumbs={[{ label: name }]} line={false} />
        <LineState
          kind="error"
          title="The pipeline did not load."
          className="mt-6"
          action={
            <ConsoleButton onClick={() => void fetchPipeline()}>Try again</ConsoleButton>
          }
        >
          {error}
        </LineState>
      </>
    )
  }

  if (!pipeline) {
    return (
      <>
        <PageHead title={name} crumbs={[{ label: name }]} line={false} />
        <LineState kind="loading" title={`Reading ${name}`} className="mt-6" />
      </>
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
      ? "A cancelled run cannot be tried again in place. Copy the pipeline and run it instead."
      : pipeline.phase === "Failed" && activeStep && !canOpenRetryReview
        ? "Only a step that failed or was skipped can be tried again."
        : null
  const resourceLabel = stepResourceLabel(
    runStepByName(run, activeStep ?? ""),
    runsAvailability
  )

  const activeStepArtifacts = activeStep
    ? pipeline.artifacts.filter((artifact) => artifact.producingStep === activeStep)
    : []
  const isStreamLive = running && streamLive

  const goodRuns = hasNumerics(runsAvailability)
    ? runHistory.filter((past) => past.outcome === PipelineRunOutcome.SUCCEEDED)
    : []
  const editorHref = `/dashboard/pipelines/editor/?namespace=${encodeURIComponent(pipeline.namespace)}&name=${encodeURIComponent(pipeline.name)}`

  return (
    <div>
      <PageHead
        title={pipeline.name}
        crumbs={[
          {
            label: pipeline.namespace,
            href: `/dashboard/pipelines/?namespace=${encodeURIComponent(pipeline.namespace)}`,
          },
          { label: pipeline.name },
        ]}
        say={pipelineSentence(pipeline, provenance)}
        line={false}
        actions={
          <>
            <Link href={editorHref} className={consoleButtonClass("quiet")}>
              Edit the YAML
            </Link>
            <Link href={`${editorHref}&clone=1`} className={consoleButtonClass()}>
              Copy and run
            </Link>
            {terminal ? null : (
              <ConsoleButton
                tone="destructive"
                disabled={cancelling}
                onClick={() => void handleCancel()}
              >
                {cancelling ? "Cancelling" : "Cancel run"}
              </ConsoleButton>
            )}
          </>
        }
      />

      {pipeline.steps.length > 0 ? (
        <PipelineDAG
          steps={pipeline.steps}
          stepStatuses={pipeline.stepStatuses}
          selectedStep={activeStep}
          onStepSelect={handleSelectStep}
          nowMs={nowMs}
          className="mt-7"
        />
      ) : (
        <LineState kind="empty" title="This pipeline has no steps" className="mt-7" />
      )}

      {error ? (
        <p role="status" aria-live="polite" className="mt-4 text-note text-status-degraded-text">
          This is the last state that loaded. The refresh failed: {error}
        </p>
      ) : null}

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
          className="mt-8"
        />
      ) : null}

      <div className="mt-8 grid items-start gap-x-10 gap-y-8 xl:grid-cols-[minmax(0,9fr)_minmax(0,4fr)]">
        <StepDetailPanel
          step={activeStepObj}
          status={activeStatus}
          logs={logs}
          logsLoading={logsLoading}
          onRetry={handleOpenRetryReview}
          onSkip={handleSkip}
          retryDisabled={!canOpenRetryReview}
          retryHint={retryHint}
          actionError={actionError}
          resourceLabel={resourceLabel}
          onLoadFullLogs={() => setFullLogs(true)}
          showingFullLogs={fullLogs}
          nowMs={nowMs}
          artifacts={activeStepArtifacts}
          artifactDownloadUrls={artifactDownloadUrls}
        />
        <PipelineTime
          pipeline={pipeline}
          run={hasNumerics(runsAvailability) ? run : null}
          usualMs={goodRuns.length > 2 ? usualDurationMs(goodRuns) : null}
          cells={statCells}
          provenance={provenance}
          updates={running ? (isStreamLive ? "Live" : `Every ${FOCUSED_REFRESH_INTERVAL_MS / 1000} seconds`) : undefined}
          nowMs={nowMs}
        />
      </div>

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
          className="mt-8"
        />
      ) : null}

      {pipeline.artifacts.length > 0 ? (
        <Section title="What it made" meta={pipeline.artifacts.length} className="mt-8">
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
        </Section>
      ) : null}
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
  return parts.join(", ")
}
