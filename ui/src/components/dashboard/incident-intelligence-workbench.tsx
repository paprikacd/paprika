"use client"

import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type {
  Hypothesis,
  HypothesisRevision,
  IncidentCaseDetail,
  IncidentCaseSummary,
  IncidentQualityMetrics,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

import { FlowTrack } from "./flow-track"
import { IncidentCaseTable } from "./incident-case-table"
import { IncidentEvidence } from "./incident-evidence"
import { IncidentIdea, IncidentQuality } from "./incident-idea"
import {
  claimStops,
  claimTies,
  EVENT,
  IDEA,
  ideaStanding,
  storyStops,
  utcTime,
} from "./incident-model"
import { Id, More, Notice, plainFacts } from "./page-bits"
import { ReadState } from "./use-read"
import { ViewTabs } from "./view-tabs"

type View = "story" | "claims" | "all"

interface IncidentIntelligenceWorkbenchProps {
  namespace: string
  project: string
}

/** What is going wrong now, what Paprika makes of it, and how sure it is. */
export function IncidentIntelligenceWorkbench({
  namespace,
  project,
}: IncidentIntelligenceWorkbenchProps) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])

  const [cases, setCases] = useState<IncidentCaseSummary[]>([])
  const [activeCase, setActiveCase] = useState<IncidentCaseDetail | null>(null)
  const [isFixturePreview, setIsFixturePreview] = useState(false)
  const [qualityMetrics, setQualityMetrics] = useState<IncidentQualityMetrics | null>(null)
  const [qualityPassed, setQualityPassed] = useState(false)
  const [selectedRevisionNum, setSelectedRevisionNum] = useState<number | null>(null)
  const [selectedHypothesisId, setSelectedHypothesisId] = useState<string>("")
  const [selectedEvidenceId, setSelectedEvidenceId] = useState<string | null>(null)
  const [view, setView] = useState<View>("story")
  const [loading, setLoading] = useState(true)
  const [busyAction, setBusyAction] = useState<string | null>(null)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)
  const [statusNote, setStatusNote] = useState<string | null>(null)
  const [loadFailed, setLoadFailed] = useState(false)
  const [notices, setNotices] = useState<string[]>([])

  // Closing a piece of evidence puts the focus back where it was opened.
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

  const readCase = useCallback(
    async (summary: IncidentCaseSummary) => {
      const res = await client.getIncidentCase({
        namespace: summary.scope?.namespace || namespace,
        project: summary.scope?.project || project,
        caseId: summary.caseId,
      })
      return res.incidentCase
    },
    [client, namespace, project]
  )

  const loadInitial = useCallback(
    async (stillWanted: () => boolean = () => true) => {
      let first: IncidentCaseSummary | undefined
      try {
        const res = await client.listIncidentCases({ namespace, project })
        if (!stillWanted()) return
        setCases(res.cases)
        setNotices([res.hypothesisBoundaryNote, res.operationalBoundaryNote].filter(Boolean))
        setLoadFailed(false)
        setErrorBanner(null)
        first = res.cases[0]
        if (first) {
          const detail = await readCase(first)
          if (stillWanted() && detail) selectCaseDetail(detail, false)
        }
      } catch (err) {
        if (!stillWanted()) return
        if (!first) setLoadFailed(true)
        setErrorBanner(err instanceof Error ? err.message : "Failed to load incident cases")
      } finally {
        if (stillWanted()) setLoading(false)
      }
    },
    [client, namespace, project, readCase, selectCaseDetail]
  )

  useEffect(() => {
    let wanted = true
    void (async () => loadInitial(() => wanted))()
    return () => {
      wanted = false
    }
  }, [loadInitial])

  const handleLoadCase = useCallback(
    async (summary: IncidentCaseSummary) => {
      setBusyAction(`load-${summary.caseId}`)
      try {
        const detail = await readCase(summary)
        if (detail) {
          selectCaseDetail(detail, false)
          setQualityMetrics(null)
          setStatusNote(null)
          setView("story")
        }
        setErrorBanner(null)
      } catch (err) {
        setErrorBanner(err instanceof Error ? err.message : "Failed to load incident case")
      } finally {
        setBusyAction(null)
      }
    },
    [readCase, selectCaseDetail]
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
      setStatusNote(null)
      setView("story")
      setErrorBanner(null)
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : "The practice case did not open")
    } finally {
      setBusyAction(null)
    }
  }, [client, selectCaseDetail])

  const handleDispatchTest = useCallback(
    async (hyp: Hypothesis) => {
      if (!activeCase) return
      if (isFixturePreview) {
        setStatusNote("This is the practice case, so no test was started.")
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
        setStatusNote(
          `The test ${res.execution?.actionId ?? ""} is started. Until its answer is back it does not count for the idea.`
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

  const evidenceMap = useMemo(
    () => new Map((activeCase?.evidence ?? []).map((item) => [item.evidenceId, item])),
    [activeCase]
  )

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

  const practice = (
    <ConsoleButton
      disabled={busyAction === "eval-fixture"}
      onClick={() => void handleEvaluateFixture()}
    >
      {busyAction === "eval-fixture" ? "Opening it" : "Open the practice case"}
    </ConsoleButton>
  )

  if (!activeCase) {
    return (
      <>
        <PageHead
          title="Now"
          say={loading || loadFailed ? undefined : "No incident is open."}
          line={false}
        />
        {loading || loadFailed ? (
          <ReadState
            what="the incidents"
            loading={loading}
            error={errorBanner}
            onRetry={() => void loadInitial()}
          />
        ) : (
          <LineState kind="empty" title="No open incidents" className="mt-6" action={practice}>
            When something goes wrong, its story starts here: what happened, what may have caused
            it, and what speaks for and against each idea. You can try it on a made-up case,
            INC-284, that touches nothing.
          </LineState>
        )}
        {errorBanner && !loadFailed ? (
          <Notice tone="fail" className="pt-6">
            {errorBanner}
          </Notice>
        ) : null}
      </>
    )
  }

  const idea = activeCase.hypotheses.find((item) => item.hypothesisId === selectedHypothesisId)
  const latest = activeCase.revisions.at(-1)?.revision
  const standing = idea
    ? ideaStanding(idea, activeRevision, activeRevision?.revision === latest)
    : null
  const began = utcTime(activeCase.windowStartUnixMs)
  const claims = claimStops(activeCase, activeRevision)
  const ties = claimTies(activeCase)
  const focused = () => document.activeElement as HTMLElement | null
  const press = (id: string) => {
    if (id.startsWith(IDEA)) {
      setSelectedHypothesisId(id.slice(IDEA.length))
      setSelectedEvidenceId(null)
      return
    }
    const event = activeCase.timeline.find((item) => EVENT + item.eventId === id)
    if (event?.evidenceId) openEvidence(event.evidenceId, focused())
  }

  return (
    <div>
      <PageHead
        title={activeCase.title}
        say={
          <>
            {activeCase.caseId}
            {activeCase.scope?.application ? ` on ${activeCase.scope.application}` : ""}
            {began ? `, since ${began} UTC` : ""}. {activeCase.summary}
          </>
        }
        line={false}
        actions={
          isFixturePreview ? (
            <ConsoleButton
              onClick={() => {
                setActiveCase(null)
                setIsFixturePreview(false)
                setQualityMetrics(null)
                setStatusNote(null)
                if (cases.length > 0) void handleLoadCase(cases[0])
              }}
            >
              Close the practice case
            </ConsoleButton>
          ) : (
            practice
          )
        }
      />
      {isFixturePreview ? (
        <Notice className="pt-4">
          <b className="font-semibold text-foreground">This is the practice case.</b> It is made up,
          and nothing on it is live.
        </Notice>
      ) : null}

      <ViewTabs
        label="What to look at"
        tabs={[
          { value: "story" as const, label: "The story so far" },
          ...(activeCase.canvasNodes.length > 0
            ? [{ value: "claims" as const, label: "How it fits together" }]
            : []),
          ...(cases.length > 0
            ? [{ value: "all" as const, label: "All incidents", count: cases.length }]
            : []),
        ]}
        value={view}
        onValueChange={setView}
        className="mt-3"
      />

      {view === "all" ? (
        <IncidentCaseTable
          cases={cases}
          open={isFixturePreview ? "" : activeCase.caseId}
          busy={busyAction !== null}
          onOpen={(item) => void handleLoadCase(item)}
        />
      ) : (
        <>
          {view === "claims" ? (
            <>
              <FlowTrack
                stops={claims.stops}
                tieOf={claims.tieOf}
                selected={
                  activeCase.canvasNodes.find((node) => node.evidenceId === selectedEvidenceId)
                    ?.nodeId ?? null
                }
                onSelect={(id) => {
                  const node = activeCase.canvasNodes.find((item) => item.nodeId === id)
                  if (node?.evidenceId) openEvidence(node.evidenceId, focused())
                }}
                label="How the evidence fits together"
                className="mt-3"
              />
              {ties.length > 0 ? (
                <More label="The ties in words" className="pt-2">
                  <ul className="grid gap-1 text-(--text-secondary)">
                    {ties.map((tie) => (
                      <li key={tie.id}>
                        {tie.from} to {tie.to}: {tie.label} ({tie.kind})
                      </li>
                    ))}
                  </ul>
                </More>
              ) : null}
            </>
          ) : (
            <FlowTrack
              stops={storyStops(activeCase, activeRevision)}
              selected={idea && !selectedEvidenceId ? IDEA + idea.hypothesisId : null}
              onSelect={press}
              label="The story so far"
              className="mt-3"
            />
          )}

          {activeRevision ? (
            <div className="flex flex-wrap items-center gap-x-3.5 gap-y-2 pt-4 text-note text-(--text-secondary)">
              <span>As we knew it at</span>
              <Seg
                label="As we knew it at"
                options={activeCase.revisions.map((item) => ({
                  value: String(item.revision),
                  label: `${utcTime(item.recordedAtUnixMs) || `version ${item.revision}`}${item.revision === latest ? ", latest" : ""}`,
                }))}
                value={String(activeRevision.revision)}
                onValueChange={(value) => setSelectedRevisionNum(Number(value))}
              />
              <span className="min-w-0 flex-1 basis-60">
                {plainFacts(activeRevision.materialChangeReason)}
                {activeRevision.leadingChanged ? " This changed our mind." : ""}
              </span>
            </div>
          ) : null}

          {statusNote ? (
            <Notice tone="good" className="pt-3 font-medium">
              {statusNote}
            </Notice>
          ) : null}
          {errorBanner ? (
            <Notice tone="fail" className="pt-3">
              {errorBanner}
            </Notice>
          ) : null}

          <div className="mt-6 grid items-start gap-x-10 gap-y-9 lg:grid-cols-2 xl:grid-cols-[minmax(0,25fr)_minmax(0,20fr)_minmax(0,18fr)]">
            <Section
              title={idea?.title ?? "No idea chosen"}
              actions={standing ? <StatusPill tone={standing.mark} label={standing.label} /> : null}
            >
              {idea ? (
                <IncidentIdea
                  idea={idea}
                  evidence={evidenceMap}
                  busy={busyAction === `test-${idea.hypothesisId}`}
                  onEvidence={openEvidence}
                  onTest={() => void handleDispatchTest(idea)}
                />
              ) : (
                <p className="text-(--text-secondary)">Press an idea on the line to read it.</p>
              )}
            </Section>

            <Section
              title="The evidence"
              meta={
                activeRevision
                  ? `${activeCase.evidence.filter((item) => knownAtRevision.has(item.evidenceId)).length} of ${activeCase.evidence.length} known then`
                  : `${activeCase.evidence.length} pieces`
              }
            >
              <ul aria-label="Evidence">
                {activeCase.evidence.map((item) => {
                  const known = !activeRevision || knownAtRevision.has(item.evidenceId)
                  const on = selectedEvidenceId === item.evidenceId
                  return (
                    <li key={item.evidenceId} className="border-b border-rule last:border-b-0">
                      <button
                        type="button"
                        aria-pressed={on}
                        onClick={(event) => openEvidence(item.evidenceId, event.currentTarget)}
                        className="group block min-h-11 w-full cursor-pointer py-2 text-left"
                      >
                        <span className="flex items-baseline gap-3">
                          <b
                            className={cn(
                              "mr-auto min-w-0 font-cond text-count leading-6 font-semibold underline-offset-4 group-hover:underline",
                              on && "underline decoration-[3px]",
                              !known && "text-muted-foreground",
                            )}
                          >
                            {item.title}
                          </b>
                          <Id className="text-muted-foreground">{item.evidenceId}</Id>
                        </span>
                        <span className="block text-note text-(--text-secondary)">
                          {known ? plainFacts(item.displayValue || item.summary) : "Not known yet at that time"}
                        </span>
                      </button>
                    </li>
                  )
                })}
              </ul>
            </Section>

            <div className="min-w-0 lg:max-xl:col-span-2">
              {selectedEvidence ? (
                <IncidentEvidence
                  evidence={selectedEvidence}
                  headingRef={inspectorHeadingRef}
                  onClose={closeEvidence}
                />
              ) : qualityMetrics ? (
                <Section
                  title="How well it was read"
                  actions={
                    <StatusPill
                      tone={qualityPassed ? "healthy" : "failed"}
                      label={qualityPassed ? "Passed" : "Did not pass"}
                    />
                  }
                >
                  <IncidentQuality metrics={qualityMetrics} />
                </Section>
              ) : (
                <Section title="About this case">
                  <Facts
                    className="pt-1"
                    items={[
                      {
                        label: "Window",
                        value: began ? `${began} to ${utcTime(activeCase.windowEndExclusiveUnixMs)} UTC` : "",
                      },
                      { label: "Where", value: [activeCase.scope?.environment, activeCase.scope?.cluster].filter(Boolean).join(" on ") },
                      { label: "Kept in", value: activeCase.linkedCasebookId ? <Id>{activeCase.linkedCasebookId}</Id> : "" },
                      { label: "Compared", value: `${activeCase.comparisonsComplete} times` },
                      { label: "Still open", value: `${activeCase.openQuestionsCount} ${activeCase.openQuestionsCount === 1 ? "question" : "questions"}` },
                    ].filter((item) => item.value)}
                  />
                  {notices.map((notice) => (
                    <p key={notice} className="pt-3 text-note text-muted-foreground">
                      {notice}
                    </p>
                  ))}
                </Section>
              )}
            </div>
          </div>
        </>
      )}
    </div>
  )
}
