"use client"

import Link from "next/link"
import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type {
  EvidenceCanvasNode,
  Hypothesis,
  HypothesisRevision,
  IncidentCaseDetail,
  IncidentCaseSummary,
  IncidentEvidenceRef,
  IncidentQualityMetrics,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import type { StatusTone } from "@/lib/status-tone"

interface IncidentIntelligenceWorkbenchProps {
  namespace: string
  project: string
}

function epistemicTone(state: string): StatusTone {
  switch (state) {
    case "observed":
    case "completed":
      return "healthy"
    case "inferred":
    case "leading":
    case "weak_support":
      return "degraded"
    case "disproved":
    case "failed":
      return "failed"
    case "missing":
      return "missing"
    default:
      return "pending"
  }
}

function formatUtcTime(unixMs: bigint | number): string {
  const num = typeof unixMs === "bigint" ? Number(unixMs) : unixMs
  if (!num) return "—"
  const d = new Date(num)
  return `${String(d.getUTCHours()).padStart(2, "0")}:${String(d.getUTCMinutes()).padStart(2, "0")} UTC`
}

export function IncidentIntelligenceWorkbench({
  namespace,
  project,
}: IncidentIntelligenceWorkbenchProps) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])

  const [cases, setCases] = useState<IncidentCaseSummary[]>([])
  const [activeCase, setActiveCase] = useState<IncidentCaseDetail | null>(null)
  const [isFixturePreview, setIsFixturePreview] = useState(false)
  const [qualityMetrics, setQualityMetrics] = useState<IncidentQualityMetrics | null>(null)
  const [qualityPassed, setQualityPassed] = useState<boolean | null>(null)
  const [selectedRevisionNum, setSelectedRevisionNum] = useState<number | null>(null)
  const [selectedHypothesisId, setSelectedHypothesisId] = useState<string>("")
  const [selectedEvidenceId, setSelectedEvidenceId] = useState<string | null>(null)
  const [viewMode, setViewMode] = useState<"canvas" | "ledger">(() =>
    typeof window !== "undefined" && window.innerWidth < 768 ? "ledger" : "canvas"
  )
  const [loading, setLoading] = useState(true)
  const [busyAction, setBusyAction] = useState<string | null>(null)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)
  const [statusNote, setStatusNote] = useState<string | null>(null)
  const [notices, setNotices] = useState({
    hypothesis:
      "Working theories and inferred mechanisms remain strictly distinct from observed telemetry; pending hypothesis tests cannot appear as completed supporting evidence.",
    operational:
      "Incident intelligence gathers and tests evidence and prepares recovery plans; operational mutations remain owned by target-bound workflow dispatch (#267).",
  })

  // Persistent focus return when opening/closing the exact evidence inspector.
  const triggerRef = useRef<HTMLElement | null>(null)
  const inspectorHeadingRef = useRef<HTMLHeadingElement | null>(null)

  const selectCaseDetail = useCallback((detail: IncidentCaseDetail, fixture: boolean) => {
    setActiveCase(detail)
    setIsFixturePreview(fixture)
    setSelectedRevisionNum(detail.currentRevision || null)
    setSelectedHypothesisId(detail.leadingHypothesisId || detail.hypotheses[0]?.hypothesisId || "")
    setSelectedEvidenceId(null)
  }, [])

  const openEvidence = useCallback((evidenceId: string, triggerEl: HTMLElement | null) => {
    triggerRef.current = triggerEl
    setSelectedEvidenceId(evidenceId)
  }, [])

  const closeEvidence = useCallback(() => {
    setSelectedEvidenceId(null)
    requestAnimationFrame(() => {
      triggerRef.current?.focus()
    })
  }, [])

  useEffect(() => {
    if (!selectedEvidenceId) return
    inspectorHeadingRef.current?.focus()
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault()
        closeEvidence()
      }
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [selectedEvidenceId, closeEvidence])

  useEffect(() => {
    let cancelled = false
    async function loadInitial() {
      try {
        const res = await client.listIncidentCases({ namespace, project })
        if (cancelled) return
        setCases(res.cases)
        setNotices((prev) => ({
          hypothesis: res.hypothesisBoundaryNote || prev.hypothesis,
          operational: res.operationalBoundaryNote || prev.operational,
        }))
        if (res.cases.length > 0) {
          const first = res.cases[0]
          const det = await client.getIncidentCase({
            namespace: first.scope?.namespace || namespace,
            project: first.scope?.project || project,
            caseId: first.caseId,
          })
          if (!cancelled && det.incidentCase) {
            selectCaseDetail(det.incidentCase, false)
          }
        }
        setErrorBanner(null)
      } catch (err) {
        if (!cancelled) {
          setErrorBanner(err instanceof Error ? err.message : "Failed to load incident cases")
        }
      } finally {
        if (!cancelled) setLoading(false)
      }
    }
    void loadInitial()
    return () => {
      cancelled = true
    }
  }, [client, namespace, project, selectCaseDetail])

  const handleLoadCase = useCallback(
    async (summary: IncidentCaseSummary) => {
      setBusyAction(`load-${summary.caseId}`)
      try {
        const res = await client.getIncidentCase({
          namespace: summary.scope?.namespace || namespace,
          project: summary.scope?.project || project,
          caseId: summary.caseId,
        })
        if (res.incidentCase) {
          selectCaseDetail(res.incidentCase, false)
          setQualityMetrics(null)
          setQualityPassed(null)
          setStatusNote(`Loaded persisted case ${res.incidentCase.caseId} (rev v${res.incidentCase.currentRevision}).`)
        }
        setErrorBanner(null)
      } catch (err) {
        setErrorBanner(err instanceof Error ? err.message : "Failed to load incident case")
      } finally {
        setBusyAction(null)
      }
    },
    [client, namespace, project, selectCaseDetail]
  )

  const handleEvaluateFixture = useCallback(async () => {
    setBusyAction("eval-fixture")
    try {
      const res = await client.evaluateIncidentIntelligenceFixture({ fixtureId: "INC-284" })
      if (res.fixtureCase) {
        selectCaseDetail(res.fixtureCase, true)
      }
      setQualityMetrics(res.metrics ?? null)
      setQualityPassed(res.passed)
      setStatusNote(res.notice || "Evaluated synthetic INC-284 case without mutating live state.")
      setErrorBanner(null)
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : "Failed to evaluate INC-284 fixture")
    } finally {
      setBusyAction(null)
    }
  }, [client, selectCaseDetail])

  const handleDispatchTest = useCallback(
    async (hyp: Hypothesis) => {
      if (!activeCase) return
      if (isFixturePreview) {
        setStatusNote(
          `Synthetic INC-284 preview is read-only; persist a case first to dispatch scoped action ${hyp.nextDiscriminatingTest?.actionId ?? "registered diagnostic"}.`
        )
        return
      }
      setBusyAction(`test-${hyp.hypothesisId}`)
      try {
        const res = await client.dispatchHypothesisTest({
          namespace: activeCase.scope?.namespace || namespace,
          project: activeCase.scope?.project || project,
          caseId: activeCase.caseId,
          hypothesisId: hyp.hypothesisId,
          testId: hyp.nextDiscriminatingTest?.testId || "",
          actionId: hyp.nextDiscriminatingTest?.actionId || "",
          actionVersion: hyp.nextDiscriminatingTest?.actionVersion || "",
          targetScope: activeCase.scope,
        })
        if (res.incidentCase) {
          selectCaseDetail(res.incidentCase, false)
        }
        const ex = res.execution
        setStatusNote(
          `Dispatched scoped diagnostic action ${ex?.actionId ?? ""}@${ex?.actionVersion ?? ""} (${ex?.executionId ?? ""}) — status: pending (excluded from completed supporting evidence).`
        )
        setErrorBanner(null)
      } catch (err) {
        setErrorBanner(err instanceof Error ? err.message : "Failed to dispatch hypothesis test")
      } finally {
        setBusyAction(null)
      }
    },
    [activeCase, client, isFixturePreview, namespace, project, selectCaseDetail]
  )

  const evidenceMap = useMemo(() => {
    const map = new Map<string, IncidentEvidenceRef>()
    for (const ev of activeCase?.evidence ?? []) {
      map.set(ev.evidenceId, ev)
    }
    return map
  }, [activeCase])

  const activeRevision: HypothesisRevision | null = useMemo(() => {
    if (!activeCase || activeCase.revisions.length === 0) return null
    if (selectedRevisionNum !== null) {
      const found = activeCase.revisions.find((r) => r.revision === selectedRevisionNum)
      if (found) return found
    }
    return activeCase.revisions[activeCase.revisions.length - 1]
  }, [activeCase, selectedRevisionNum])

  const knownAtRevision = useMemo(
    () => new Set(activeRevision?.knownEvidenceIds ?? []),
    [activeRevision]
  )

  const selectedEvidence = selectedEvidenceId ? evidenceMap.get(selectedEvidenceId) ?? null : null

  return (
    <div className="space-y-4">
      <Blueprint>
        <BoardHeader
          title="Versioned hypotheses & exact evidence"
          meta={
            activeCase
              ? `${activeCase.caseId} · ${activeCase.scope?.application ?? "—"} · ${activeCase.scope?.environment ?? "—"}`
              : `${namespace} / ${project}`
          }
        />
        <div className="space-y-3 p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-1.5">
              {cases.map((c) => {
                const isSelected = !isFixturePreview && activeCase?.caseId === c.caseId
                return (
                  <button
                    key={c.caseId}
                    type="button"
                    onClick={() => void handleLoadCase(c)}
                    className={`border px-2.5 py-1.5 font-mono text-meta transition-colors ${
                      isSelected
                        ? "border-primary bg-primary/10 font-semibold text-foreground"
                        : "border-rule bg-card text-neutral-700 hover:bg-inset"
                    }`}
                  >
                    {c.caseId} · v{c.currentRevision}
                  </button>
                )
              })}
              <ConsoleButton
                tone="secondary"
                disabled={busyAction === "eval-fixture"}
                onClick={() => void handleEvaluateFixture()}
              >
                {busyAction === "eval-fixture" ? "Evaluating…" : "Evaluate INC-284 fixture"}
              </ConsoleButton>
            </div>
            {activeCase ? (
              <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Evidence view mode">
                <button
                  type="button"
                  aria-pressed={viewMode === "canvas"}
                  onClick={() => setViewMode("canvas")}
                  className={`border px-2.5 py-1.5 font-mono text-label ${
                    viewMode === "canvas"
                      ? "border-primary bg-primary/10 font-semibold text-foreground"
                      : "border-rule bg-card text-neutral-600 hover:text-foreground"
                  }`}
                >
                  Evidence canvas
                </button>
                <button
                  type="button"
                  aria-pressed={viewMode === "ledger"}
                  onClick={() => setViewMode("ledger")}
                  className={`border px-2.5 py-1.5 font-mono text-label ${
                    viewMode === "ledger"
                      ? "border-primary bg-primary/10 font-semibold text-foreground"
                      : "border-rule bg-card text-neutral-600 hover:text-foreground"
                  }`}
                >
                  Ordered ledger
                </button>
              </div>
            ) : null}
          </div>

          <div className="grid gap-2 border border-rule bg-inset/60 p-3 text-note text-neutral-700 md:grid-cols-2">
            <p>
              <span className="font-semibold text-foreground">Evidence boundary: </span>
              {notices.hypothesis}
            </p>
            <p>
              <span className="font-semibold text-foreground">Effect boundary: </span>
              {notices.operational}
            </p>
          </div>

          {errorBanner ? (
            <div role="alert" className="border border-status-failed-line bg-status-failed-fill px-3 py-2 text-note text-status-failed-text">
              {errorBanner}
            </div>
          ) : null}

          {statusNote ? (
            <p role="status" aria-live="polite" className="border border-rule bg-card px-3 py-2 font-mono text-note text-neutral-700">
              {statusNote}
            </p>
          ) : null}
        </div>
      </Blueprint>

      {loading ? (
        <div className="h-48 animate-pulse border border-rule bg-inset" />
      ) : !activeCase ? (
        <Blueprint>
          <div className="space-y-2 p-6 text-sm text-neutral-700">
            <p className="font-semibold text-foreground">No persisted incident cases in {namespace} / {project}.</p>
            <p>
              Live incident lists stay empty until cases are created from real captures or incidents. Run{" "}
              <span className="font-mono text-foreground">Evaluate INC-284 fixture</span> above to verify the
              synthetic checkout-api case (competing pool contention, database overload, and network regression hypotheses)
              without mutating live state.
            </p>
          </div>
        </Blueprint>
      ) : (
        <>
          {qualityMetrics ? (
            <Blueprint>
              <BoardHeader
                title={qualityPassed ? "Retained case checks passed" : "Quality findings detected"}
                meta={`${qualityMetrics.evaluatedCases} case · ${qualityMetrics.totalClaims} claims`}
              />
              <div className="grid grid-cols-2 gap-2 p-3 sm:grid-cols-3 lg:grid-cols-6">
                <MetricCell label="Unsupported claims" value={String(qualityMetrics.unsupportedClaimsCount)} ok={qualityMetrics.unsupportedClaimsCount === 0} />
                <MetricCell label="Missed contradictions" value={String(qualityMetrics.missedContradictionsCount)} ok={qualityMetrics.missedContradictionsCount === 0} />
                <MetricCell label="Pending as support" value={String(qualityMetrics.pendingPromotedAsSupportCount)} ok={qualityMetrics.pendingPromotedAsSupportCount === 0} />
                <MetricCell label="Unit violations" value={String(qualityMetrics.unitPreservationViolations)} ok={qualityMetrics.unitPreservationViolations === 0} />
                <MetricCell label="Population mixes" value={String(qualityMetrics.populationMixViolations)} ok={qualityMetrics.populationMixViolations === 0} />
                <MetricCell label="Revision integrity" value={qualityMetrics.revisionIntegrityValid ? "Valid" : "Invalid"} ok={qualityMetrics.revisionIntegrityValid} />
              </div>
            </Blueprint>
          ) : null}

          <Blueprint>
            <BoardHeader
              title={activeCase.title}
              meta={[
                activeCase.caseId,
                activeCase.scope?.application,
                activeCase.scope?.environment,
                isFixturePreview ? "Synthetic fixture, read-only" : `Rev v${activeCase.currentRevision}`,
              ].filter(Boolean).join(" · ")}
            />
            <div className="space-y-4 p-4">
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule pb-3">
                <div className="flex flex-wrap items-center gap-2">
                  <StatusPill tone="degraded" label={activeCase.workingTheoryLabel || "Working theory"} />
                  <span className="font-mono text-note text-neutral-600">
                    Window: {formatUtcTime(activeCase.windowStartUnixMs)} – {formatUtcTime(activeCase.windowEndExclusiveUnixMs)}
                  </span>
                  {activeCase.scope?.cluster ? (
                    <span className="font-mono text-note text-neutral-600">
                      Cluster: {activeCase.scope.cluster}
                    </span>
                  ) : null}
                  {activeCase.linkedCasebookId ? (
                    <span className="font-mono text-note text-steel-700">
                      Capture: {activeCase.linkedCasebookId}
                    </span>
                  ) : null}
                </div>
                <p className="font-mono text-note text-neutral-700">
                  {activeCase.comparisonsComplete} comparisons complete · {activeCase.openQuestionsCount} question open
                </p>
              </div>

              {/* Revision history scrubber preserving evidence known at each revision */}
              {activeCase.revisions.length > 0 ? (
                <section aria-label="Hypothesis revisions" className="space-y-2 border border-rule bg-inset/50 p-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <p className="text-label font-semibold text-steel-700">
                      Revision history &amp; leading hypothesis shifts
                    </p>
                    <div className="flex flex-wrap gap-1.5" role="tablist" aria-label="Incident revisions">
                      {activeCase.revisions.map((rev) => {
                        const isSelected = activeRevision?.revision === rev.revision
                        return (
                          <button
                            key={rev.revision}
                            type="button"
                            role="tab"
                            aria-selected={isSelected}
                            onClick={() => setSelectedRevisionNum(rev.revision)}
                            className={`border px-2.5 py-1 font-mono text-label ${
                              isSelected
                                ? "border-primary bg-card font-semibold text-foreground"
                                : "border-rule bg-transparent text-neutral-600 hover:bg-card"
                            }`}
                          >
                            Rev v{rev.revision} · {formatUtcTime(rev.recordedAtUnixMs)}
                            {rev.leadingChanged ? " (shift)" : ""}
                          </button>
                        )
                      })}
                    </div>
                  </div>
                  {activeRevision ? (
                    <div className="space-y-1 text-note text-neutral-700">
                      <p>
                        <span className="font-semibold text-foreground">
                          {activeRevision.leadingChanged ? "Material shift explained: " : "Revision note: "}
                        </span>
                        {activeRevision.materialChangeReason}
                      </p>
                      <p className="font-mono text-meta text-neutral-600">
                        Known evidence at v{activeRevision.revision}:{" "}
                        {activeRevision.knownEvidenceIds.length > 0
                          ? activeRevision.knownEvidenceIds.join(", ")
                          : "none"}
                        {activeRevision.previousLeadingHypothesisId && activeRevision.leadingChanged
                          ? ` · Leading: ${activeRevision.previousLeadingHypothesisId} → ${activeRevision.leadingHypothesisId}`
                          : ` · Leading: ${activeRevision.leadingHypothesisId || "—"}`}
                      </p>
                    </div>
                  ) : null}
                </section>
              ) : null}

              {/* Main Study 09 composition: Timeline rail + Canvas/Ordered Ledger + Hypothesis Ledger */}
              <div className="grid gap-4 lg:grid-cols-[180px_minmax(0,1fr)_360px]">
                {/* Left timeline rail */}
                <aside aria-label="Incident timeline" className="border border-rule bg-card p-3">
                  <h2 className="text-label font-semibold text-steel-700">
                    Timeline
                  </h2>
                  <ol className="mt-3 space-y-3 border-l-2 border-rule pl-3">
                    {activeCase.timeline.map((ev) => {
                      const known = !ev.evidenceId || knownAtRevision.has(ev.evidenceId)
                      return (
                        <li key={ev.eventId} className={known ? "" : "opacity-50"}>
                          <button
                            type="button"
                            onClick={(e) => {
                              if (ev.evidenceId) openEvidence(ev.evidenceId, e.currentTarget)
                            }}
                            className="w-full text-left focus:outline-2 focus:outline-primary"
                          >
                            <span className="block font-mono text-label font-semibold text-steel-700">
                              {ev.timeLabel}
                            </span>
                            <span className="block text-note font-semibold text-foreground">{ev.title}</span>
                            <span className="block text-meta text-neutral-600">{ev.detail}</span>
                          </button>
                        </li>
                      )
                    })}
                  </ol>
                </aside>

                {/* Center: Evidence Canvas OR Keyboard-First Ordered Evidence Ledger */}
                <section aria-label="Evidence surface" className="min-w-0 border border-rule bg-card p-3">
                  <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule pb-2">
                    <h2 className="text-label font-semibold text-steel-700">
                      {viewMode === "canvas" ? "Evidence canvas" : "Ordered evidence ledger"}
                    </h2>
                    <span className="font-mono text-meta text-neutral-600">
                      Select any claim to inspect exact trace, diff, cohort, or receipt
                    </span>
                  </div>

                  {viewMode === "canvas" && activeCase.canvasNodes.length > 0 ? (
                    <div className="mt-3 overflow-x-auto">
                      <EvidenceCanvasSVG
                        nodes={activeCase.canvasNodes}
                        edges={activeCase.canvasEdges}
                        knownEvidence={knownAtRevision}
                        selectedEvidenceId={selectedEvidenceId}
                        onSelectEvidence={openEvidence}
                      />
                    </div>
                  ) : null}

                  {/* Always-accessible linear ordered evidence list (default on narrow 390px or ledger mode) */}
                  <ul
                    aria-label="Ordered evidence items"
                    className={viewMode === "canvas" ? "mt-3 grid gap-2 sm:grid-cols-2" : "mt-3 space-y-2"}
                  >
                    {activeCase.evidence.map((ev) => {
                      const known = knownAtRevision.has(ev.evidenceId)
                      const isSelected = selectedEvidenceId === ev.evidenceId
                      return (
                        <li key={ev.evidenceId}>
                          <button
                            type="button"
                            aria-pressed={isSelected}
                            onClick={(e) => openEvidence(ev.evidenceId, e.currentTarget)}
                            className={`flex w-full flex-col gap-1 border p-2.5 text-left transition-colors focus:outline-2 focus:outline-primary ${
                              isSelected
                                ? "border-primary bg-primary/5"
                                : "border-rule bg-card hover:bg-inset/60"
                            } ${known ? "" : "opacity-60"}`}
                          >
                            <div className="flex flex-wrap items-center justify-between gap-1.5">
                              <span className="font-mono text-label font-semibold text-foreground">
                                {ev.evidenceId} · {ev.title}
                              </span>
                              <div className="flex items-center gap-1">
                                {!known ? (
                                  <span className="border border-rule bg-inset px-1.5 py-0.5 font-mono text-meta text-neutral-600">
                                    After Rev v{activeRevision?.revision}
                                  </span>
                                ) : null}
                                <StatusPill tone={epistemicTone(ev.state)} label={ev.state} />
                              </div>
                            </div>
                            {ev.displayValue ? (
                              <span className="font-mono text-note font-semibold text-steel-800">
                                {ev.displayValue}
                              </span>
                            ) : null}
                            <span className="text-note text-neutral-600">{ev.summary}</span>
                            {ev.population ? (
                              <span className="font-mono text-meta text-neutral-500">
                                Population: {ev.population}
                                {ev.revision ? ` · ${ev.revision}` : ""}
                              </span>
                            ) : null}
                          </button>
                        </li>
                      )
                    })}
                  </ul>
                </section>

                {/* Right: Versioned Hypothesis Ledger */}
                <section aria-label="Hypothesis ledger" className="min-w-0 space-y-2.5 border border-rule bg-card p-3">
                  <div className="flex items-center justify-between border-b border-rule pb-2">
                    <h2 className="text-label font-semibold text-steel-700">
                      Hypothesis ledger
                    </h2>
                    <span className="font-mono text-meta text-neutral-600">
                      {activeCase.hypotheses.length} competing
                    </span>
                  </div>

                  <div className="space-y-2.5">
                    {activeCase.hypotheses.map((hyp) => {
                      const expanded = selectedHypothesisId === hyp.hypothesisId
                      const revSnap = activeRevision?.hypothesisStates.find(
                        (s) => s.hypothesisId === hyp.hypothesisId
                      )
                      const displaySupport = revSnap?.supportLevel || hyp.supportLevel
                      const displayState = revSnap?.state || hyp.state
                      return (
                        <article
                          key={hyp.hypothesisId}
                          className={`border ${
                            expanded ? "border-primary bg-primary/[0.03]" : "border-rule bg-card"
                          }`}
                        >
                          <button
                            type="button"
                            aria-expanded={expanded}
                            onClick={() =>
                              setSelectedHypothesisId(expanded ? "" : hyp.hypothesisId)
                            }
                            className="flex w-full flex-wrap items-center justify-between gap-2 p-3 text-left focus:outline-2 focus:outline-primary"
                          >
                            <span className="font-mono text-note font-semibold text-foreground">
                              {String(hyp.rank).padStart(2, "0")} {hyp.title}
                            </span>
                            <div className="flex flex-wrap items-center gap-1">
                              <StatusPill tone={epistemicTone(displaySupport)} label={displaySupport.replace("_", " ")} />
                              <StatusPill tone={epistemicTone(displayState)} label={displayState} />
                            </div>
                          </button>

                          {expanded ? (
                            <div className="space-y-3 border-t border-rule px-3 py-3 text-note">
                              <p className="text-neutral-700">{hyp.mechanismSummary}</p>

                              {/* Supporting observations */}
                              <div>
                                <p className="text-meta font-semibold text-foreground">
                                  Supporting observations ({hyp.supportingEvidenceIds.length})
                                </p>
                                {hyp.supportingEvidenceIds.length === 0 ? (
                                  <p className="mt-1 text-neutral-500">No completed supporting observations yet.</p>
                                ) : (
                                  <ul className="mt-1 space-y-1">
                                    {hyp.supportingEvidenceIds.map((evId) => {
                                      const ev = evidenceMap.get(evId)
                                      return (
                                        <li key={evId}>
                                          <button
                                            type="button"
                                            onClick={(e) => openEvidence(evId, e.currentTarget)}
                                            className="w-full border border-rule bg-card px-2 py-1.5 text-left hover:bg-inset focus:outline-2 focus:outline-primary"
                                          >
                                            <span className="font-mono font-semibold text-foreground">
                                              {evId}
                                            </span>{" "}
                                            <span className="text-neutral-700">
                                              {ev ? `${ev.title} (${ev.displayValue || ev.state})` : evId}
                                            </span>
                                          </button>
                                        </li>
                                      )
                                    })}
                                  </ul>
                                )}
                              </div>

                              {/* Contradictions */}
                              <div>
                                <p className="text-meta font-semibold text-status-failed-text">
                                  Contradictions ({hyp.contradictingEvidenceIds.length})
                                </p>
                                {hyp.contradictingEvidenceIds.length === 0 ? (
                                  <p className="mt-1 text-neutral-500">No recorded contradictions.</p>
                                ) : (
                                  <ul className="mt-1 space-y-1">
                                    {hyp.contradictingEvidenceIds.map((evId) => {
                                      const ev = evidenceMap.get(evId)
                                      return (
                                        <li key={evId}>
                                          <button
                                            type="button"
                                            onClick={(e) => openEvidence(evId, e.currentTarget)}
                                            className="w-full border border-status-failed-line bg-status-failed-fill px-2 py-1.5 text-left text-status-failed-text hover:bg-status-failed-fill focus:outline-2 focus:outline-primary"
                                          >
                                            <span className="font-mono font-semibold">{evId}</span>{" "}
                                            {ev ? `${ev.title} (${ev.displayValue || ev.summary})` : evId}
                                          </button>
                                        </li>
                                      )
                                    })}
                                  </ul>
                                )}
                              </div>

                              {/* Missing evidence */}
                              {hyp.missingEvidence.length > 0 ? (
                                <div>
                                  <p className="text-meta font-semibold text-status-degraded-text">
                                    Missing evidence ({hyp.missingEvidence.length})
                                  </p>
                                  <ul className="mt-1 space-y-1">
                                    {hyp.missingEvidence.map((m) => (
                                      <li key={m.itemId} className="border border-status-degraded-line bg-status-degraded-fill px-2 py-1.5 text-status-degraded-text">
                                        <span className="font-semibold">{m.description}</span>
                                        <span className="block text-meta text-status-degraded-text">{m.reason}</span>
                                      </li>
                                    ))}
                                  </ul>
                                </div>
                              ) : null}

                              {/* Next discriminating test & actions */}
                              {hyp.nextDiscriminatingTest ? (
                                <div className="space-y-2 border border-rule bg-inset/60 p-2.5">
                                  <p className="text-meta font-semibold text-steel-700">
                                    Next discriminating test
                                  </p>
                                  <p className="font-semibold text-foreground">
                                    {hyp.nextDiscriminatingTest.question}
                                  </p>
                                  <p className="font-mono text-meta text-neutral-600">
                                    Action: {hyp.nextDiscriminatingTest.actionId}@{hyp.nextDiscriminatingTest.actionVersion}
                                  </p>
                                  <p className="text-meta text-neutral-700">
                                    Expected signal: {hyp.nextDiscriminatingTest.expectedSignal}
                                  </p>
                                  <div className="flex flex-wrap gap-1.5 pt-1">
                                    <ConsoleButton
                                      tone="primary"
                                      disabled={busyAction === `test-${hyp.hypothesisId}`}
                                      onClick={() => void handleDispatchTest(hyp)}
                                    >
                                      {busyAction === `test-${hyp.hypothesisId}` ? "Dispatching…" : "Test hypothesis"}
                                    </ConsoleButton>
                                    <Link
                                      href="/dashboard/pipelines/effects/"
                                      className="inline-flex min-h-9 items-center border border-rule bg-card px-3 font-mono text-meta text-foreground hover:bg-inset"
                                    >
                                      Prepare recovery plan
                                    </Link>
                                  </div>
                                </div>
                              ) : null}

                              {/* Test executions (pending tests NEVER appear as completed support) */}
                              {hyp.testExecutions.length > 0 ? (
                                <div>
                                  <p className="text-meta font-semibold text-foreground">
                                    Dispatched tests ({hyp.testExecutions.length})
                                  </p>
                                  <ul className="mt-1 space-y-1">
                                    {hyp.testExecutions.map((ex) => (
                                      <li key={ex.executionId} className="border border-rule bg-card p-2">
                                        <div className="flex flex-wrap items-center justify-between gap-1">
                                          <span className="font-mono font-semibold text-foreground">
                                            {ex.actionId}@{ex.actionVersion}
                                          </span>
                                          <StatusPill tone={epistemicTone(ex.status)} label={ex.status} />
                                        </div>
                                        <p className="mt-0.5 text-meta text-neutral-700">{ex.resultSummary}</p>
                                        <p className="mt-0.5 font-mono text-meta text-neutral-600">
                                          {ex.countsAsSupport
                                            ? `Completed support (${ex.producedEvidenceId})`
                                            : "Excluded from completed supporting evidence"}
                                        </p>
                                      </li>
                                    ))}
                                  </ul>
                                </div>
                              ) : null}
                            </div>
                          ) : null}
                        </article>
                      )
                    })}
                  </div>
                </section>
              </div>
            </div>
          </Blueprint>

          {/* Exact Evidence Inspector Drawer */}
          {selectedEvidence ? (
            <Blueprint>
              <div
                role="region"
                aria-label={`Evidence detail ${selectedEvidence.evidenceId}`}
                className="p-4"
              >
                <div className="flex flex-wrap items-start justify-between gap-2 border-b border-rule pb-3">
                  <div>
                    <p className="text-label text-steel-700">
                      Exact evidence · {selectedEvidence.evidenceId} · {selectedEvidence.kind.replace("_", " ")}
                    </p>
                    <h3
                      ref={inspectorHeadingRef}
                      tabIndex={-1}
                      className="mt-0.5 font-cond text-lg font-semibold text-foreground outline-none"
                    >
                      {selectedEvidence.title}
                    </h3>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <StatusPill tone={epistemicTone(selectedEvidence.state)} label={selectedEvidence.state} />
                    <ConsoleButton tone="secondary" onClick={closeEvidence}>
                      Close evidence
                    </ConsoleButton>
                  </div>
                </div>

                <div className="mt-3 space-y-3 text-note">
                  <p className="text-neutral-800">{selectedEvidence.summary}</p>
                  <div className="flex flex-wrap gap-3 font-mono text-meta text-neutral-600">
                    <span>Observed: {formatUtcTime(selectedEvidence.observedAtUnixMs)}</span>
                    {selectedEvidence.population ? <span>Population: {selectedEvidence.population}</span> : null}
                    {selectedEvidence.revision ? <span>Revision: {selectedEvidence.revision}</span> : null}
                    {selectedEvidence.sourceQueryIdentity ? (
                      <span>Provenance: {selectedEvidence.sourceQueryIdentity}</span>
                    ) : null}
                    {selectedEvidence.casebookId ? (
                      <span>Casebook: {selectedEvidence.casebookId}</span>
                    ) : null}
                  </div>

                  {/* Trace detail */}
                  {selectedEvidence.trace ? (
                    <div className="space-y-2 border border-rule bg-inset/40 p-3">
                      <div className="flex flex-wrap items-center justify-between gap-2 font-mono text-note">
                        <span className="font-semibold text-foreground">
                          Trace {selectedEvidence.trace.traceId} · {selectedEvidence.trace.operation}
                        </span>
                        <span className="text-steel-800">
                          {selectedEvidence.trace.highlightLabel}: {selectedEvidence.trace.highlightValue}{" "}
                          {selectedEvidence.trace.highlightUnit} / Total {selectedEvidence.trace.totalDuration}{" "}
                          {selectedEvidence.trace.totalUnit}
                        </span>
                      </div>
                      <div className="flex h-4 w-full overflow-hidden border border-rule bg-card" aria-label="Trace segment proportion bar">
                        {selectedEvidence.trace.segments.map((seg) => (
                          <div
                            key={seg.segmentId}
                            style={{ width: `${Math.max(4, seg.sharePct)}%` }}
                            title={`${seg.label}: ${seg.durationMs} ${seg.unit}`}
                            className={
                              seg.category === "wait"
                                ? "bg-status-progressing-text"
                                : seg.category === "query"
                                  ? "bg-status-healthy-text"
                                  : "bg-neutral-300"
                            }
                          />
                        ))}
                      </div>
                      <div className="overflow-x-auto">
                        <table className="w-full border-collapse font-mono text-meta">
                          <thead>
                            <tr className="border-b border-rule text-left text-neutral-600">
                              <th className="py-1 pr-3">Segment</th>
                              <th className="py-1 pr-3">Duration</th>
                              <th className="py-1">Share</th>
                            </tr>
                          </thead>
                          <tbody>
                            {selectedEvidence.trace.segments.map((seg) => (
                              <tr key={seg.segmentId} className="border-b border-rule/50">
                                <td className="py-1 pr-3 text-foreground">{seg.label}</td>
                                <td className="py-1 pr-3 font-semibold">
                                  {seg.durationMs} {seg.unit}
                                </td>
                                <td className="py-1">{seg.sharePct.toFixed(1)}%</td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </div>
                    </div>
                  ) : null}

                  {/* Config diff detail */}
                  {selectedEvidence.configDiff ? (
                    <div className="space-y-2 border border-rule bg-inset/40 p-3 font-mono text-note">
                      <p className="font-semibold text-foreground">
                        {selectedEvidence.configDiff.targetResource} ({selectedEvidence.configDiff.baseRevision} →{" "}
                        {selectedEvidence.configDiff.revision})
                      </p>
                      {selectedEvidence.configDiff.entries.map((entry) => (
                        <div key={entry.key} className="space-y-1 border border-rule bg-card p-2">
                          <div className="bg-status-failed-fill px-2 py-0.5 text-status-failed-text">
                            - {entry.key} = {entry.beforeValue}
                          </div>
                          <div className="bg-status-healthy-fill px-2 py-0.5 text-status-healthy-text">
                            + {entry.key} = {entry.afterValue}
                          </div>
                          {entry.source ? (
                            <p className="text-meta text-neutral-600">Source: {entry.source}</p>
                          ) : null}
                        </div>
                      ))}
                    </div>
                  ) : null}

                  {/* Cohort comparison detail */}
                  {selectedEvidence.cohortComparison ? (
                    <div className="space-y-2 border border-rule bg-inset/40 p-3">
                      <p className="font-mono text-note font-semibold text-foreground">
                        {selectedEvidence.cohortComparison.metricName}
                      </p>
                      <div className="overflow-x-auto">
                        <table className="w-full border-collapse font-mono text-note">
                          <thead>
                            <tr className="border-b border-rule text-left text-neutral-600">
                              <th className="py-1.5 pr-3">Population</th>
                              <th className="py-1.5 pr-3">Revision</th>
                              <th className="py-1.5 pr-3">Traffic</th>
                              <th className="py-1.5 pr-3">Latency p95</th>
                              <th className="py-1.5">5xx rate</th>
                            </tr>
                          </thead>
                          <tbody>
                            {selectedEvidence.cohortComparison.cohorts.map((ch) => (
                              <tr key={`${ch.population}-${ch.revision}`} className="border-b border-rule/50">
                                <td className="py-1.5 pr-3 font-semibold text-foreground">{ch.population}</td>
                                <td className="py-1.5 pr-3">{ch.revision}</td>
                                <td className="py-1.5 pr-3">{ch.trafficPct}%</td>
                                <td className="py-1.5 pr-3 font-semibold text-steel-900">
                                  {ch.latencyP95} {ch.latencyUnit}
                                </td>
                                <td className="py-1.5">
                                  {ch.errorRate5xx}
                                  {ch.errorRateUnit}
                                </td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </div>
                      {selectedEvidence.cohortComparison.comparisonNote ? (
                        <p className="text-meta text-neutral-600">
                          {selectedEvidence.cohortComparison.comparisonNote}
                        </p>
                      ) : null}
                    </div>
                  ) : null}

                  {/* Query receipt detail */}
                  {selectedEvidence.queryReceipt ? (
                    <div className="space-y-1.5 border border-rule bg-inset/40 p-3 font-mono text-note">
                      <p className="font-semibold text-foreground">
                        Receipt {selectedEvidence.queryReceipt.receiptId} · {selectedEvidence.queryReceipt.provider}
                      </p>
                      <pre className="overflow-x-auto border border-rule bg-card p-2 text-meta whitespace-pre-wrap text-neutral-800">
                        {selectedEvidence.queryReceipt.query}
                      </pre>
                      <p className="text-meta text-neutral-700">
                        Result: {selectedEvidence.queryReceipt.resultSummary}
                      </p>
                      <p className="text-meta text-neutral-600">
                        Coverage: {selectedEvidence.queryReceipt.coverageSummary} · Query time:{" "}
                        {String(selectedEvidence.queryReceipt.durationMs)} ms
                      </p>
                    </div>
                  ) : null}
                </div>
              </div>
            </Blueprint>
          ) : null}
        </>
      )}
    </div>
  )
}

function MetricCell({ label, value, ok }: { label: string; value: string; ok: boolean }) {
  return (
    <div className="border border-rule bg-card p-2.5">
      <p className="text-meta text-neutral-600">{label}</p>
      <p className={`mt-1 font-mono text-sm font-semibold ${ok ? "text-emerald-800" : "text-red-800"}`}>
        {value}
      </p>
    </div>
  )
}

function EvidenceCanvasSVG({
  nodes,
  edges,
  knownEvidence,
  selectedEvidenceId,
  onSelectEvidence,
}: {
  nodes: EvidenceCanvasNode[]
  edges: IncidentCaseDetail["canvasEdges"]
  knownEvidence: Set<string>
  selectedEvidenceId: string | null
  onSelectEvidence: (evidenceId: string, triggerEl: HTMLElement | null) => void
}) {
  const nodeMap = useMemo(() => {
    const m = new Map<string, EvidenceCanvasNode>()
    for (const n of nodes) m.set(n.nodeId, n)
    return m
  }, [nodes])

  const cardWidth = 186
  const cardHeight = 84

  const edgeGeometry = (from: EvidenceCanvasNode, to: EvidenceCanvasNode) => {
    const fCx = from.x + cardWidth / 2
    const fCy = from.y + cardHeight / 2
    const tCx = to.x + cardWidth / 2
    const tCy = to.y + cardHeight / 2
    const dx = tCx - fCx
    const dy = tCy - fCy
    if (Math.abs(dx) >= Math.abs(dy)) {
      const sign = dx >= 0 ? 1 : -1
      return {
        x1: fCx + sign * (cardWidth / 2),
        y1: fCy,
        x2: tCx - sign * (cardWidth / 2 + 4),
        y2: tCy,
      }
    }
    const sign = dy >= 0 ? 1 : -1
    return {
      x1: fCx,
      y1: fCy + sign * (cardHeight / 2),
      x2: tCx,
      y2: tCy - sign * (cardHeight / 2 + 4),
    }
  }

  return (
    <svg
      viewBox="0 0 820 470"
      role="img"
      aria-label="Incident evidence relationship diagram"
      className="h-auto w-full min-w-[600px] border border-rule bg-inset/30"
    >
      <defs>
        <marker id="inc-arrow-solid" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--foreground)" />
        </marker>
        <marker id="inc-arrow-inferred" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--status-missing-text)" />
        </marker>
        <marker id="inc-arrow-contra" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--status-failed-text)" />
        </marker>
      </defs>

      {edges.map((edge) => {
        const from = nodeMap.get(edge.fromNodeId)
        const to = nodeMap.get(edge.toNodeId)
        if (!from || !to) return null
        const { x1, y1, x2, y2 } = edgeGeometry(from, to)
        const isInferred = edge.relationKind === "inferred_mechanism"
        const isContra = edge.relationKind === "contradiction"
        const stroke = isContra ? "var(--status-failed-text)" : isInferred ? "var(--status-missing-text)" : "var(--muted-foreground)"
        const marker = isContra
          ? "url(#inc-arrow-contra)"
          : isInferred
            ? "url(#inc-arrow-inferred)"
            : "url(#inc-arrow-solid)"
        return (
          <line
            key={edge.edgeId}
            x1={x1}
            y1={y1}
            x2={x2}
            y2={y2}
            stroke={stroke}
            strokeWidth={1.5}
            strokeDasharray={isInferred || isContra ? "5 4" : undefined}
            markerEnd={marker}
          />
        )
      })}

      {nodes.map((node) => {
        const isSelected = selectedEvidenceId === node.evidenceId
        const isKnown = knownEvidence.has(node.evidenceId)
        const strokeColor = isSelected ? "var(--status-progressing-text)" : "var(--ahead)"
        return (
          <g
            key={node.nodeId}
            transform={`translate(${node.x}, ${node.y})`}
            role="button"
            tabIndex={0}
            aria-label={`${node.title}: ${node.primaryReading} ${node.secondaryReading}`}
            aria-pressed={isSelected}
            opacity={isKnown ? 1 : 0.45}
            className="cursor-pointer focus:outline-none"
            onClick={(e) => onSelectEvidence(node.evidenceId, e.currentTarget as unknown as HTMLElement)}
            onKeyDown={(e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault()
                onSelectEvidence(node.evidenceId, e.currentTarget as unknown as HTMLElement)
              }
            }}
          >
            <rect
              width={cardWidth}
              height={cardHeight}
              rx={3}
              fill={isSelected ? "var(--status-progressing-fill)" : "var(--card)"}
              stroke={strokeColor}
              strokeWidth={isSelected ? 2 : 1.2}
            />
            <text x={10} y={20} fontSize={11} fontWeight="700" fill="var(--foreground)">
              {node.title}
            </text>
            <text x={10} y={35} fontSize={9.5} fontFamily="var(--font-mono)" fill="var(--foreground)">
              {node.subtitle}
            </text>
            <text x={10} y={58} fontSize={15} fontWeight="700" fontFamily="var(--font-mono)" fill="var(--status-progressing-text)">
              {node.primaryReading}
            </text>
            <text x={10} y={74} fontSize={9.5} fontFamily="var(--font-mono)" fill="var(--foreground)">
              {node.secondaryReading}
            </text>
          </g>
        )
      })}

      {edges.map((edge) => {
        const from = nodeMap.get(edge.fromNodeId)
        const to = nodeMap.get(edge.toNodeId)
        if (!from || !to) return null
        const { x1, y1, x2, y2 } = edgeGeometry(from, to)
        const isInferred = edge.relationKind === "inferred_mechanism"
        const isContra = edge.relationKind === "contradiction"
        const stroke = isContra ? "var(--status-failed-text)" : isInferred ? "var(--status-missing-text)" : "var(--muted-foreground)"
        const midX = (x1 + x2) / 2
        const midY = (y1 + y2) / 2
        const label = edge.label.length > 19 ? `${edge.label.slice(0, 18)}…` : edge.label
        return (
          <g key={`${edge.edgeId}-label`} pointerEvents="none">
            <rect
              x={midX - 58}
              y={midY - 9}
              width={116}
              height={17}
              rx={2}
              fill="var(--card)"
              stroke={stroke}
              strokeWidth={0.7}
            />
            <text
              x={midX}
              y={midY + 2.5}
              textAnchor="middle"
              fontSize={9}
              fontFamily="var(--font-mono)"
              fill={stroke}
            >
              {label}
            </text>
          </g>
        )
      })}
    </svg>
  )
}
