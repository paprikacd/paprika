"use client"

import Link from "next/link"
import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { WorkflowPlatformService } from "@/gen/paprika/workflows/v1/workflows_connect"
import {
  EffectInvocationSummary,
  type EffectInvocationDetail,
  type EvaluateEffectSafetyScenarioResponse,
} from "@/gen/paprika/workflows/v1/workflows_pb"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { createTransport } from "@/lib/transport"

import {
  EFFECT_TESTS,
  EffectBinding,
  EffectDecisions,
  EffectQuestions,
  EffectRetry,
  EffectTests,
  SettleForm,
  type Found,
} from "./effect-facts"
import { effectsSentence, isUnsettled, laneOf, laneOfDetail } from "./effect-model"
import { EffectTracks } from "./effect-tracks"
import { Notice } from "./page-bits"
import { ViewTabs } from "./view-tabs"

interface EffectReconciliationPanelProps {
  namespace: string
  project: string
}

type Tab = "tied" | "decided" | "tests"

/** Lanes drawn before a person asks for the rest. */
const FIRST_LANES = 4

const NOTHING_FOUND: Found = { receipt: false, receiptId: "", asWanted: true, notApplied: false }

/** What Paprika sent out to a cluster, and whether anything proves it happened. */
export function EffectReconciliationPanel({ namespace, project }: EffectReconciliationPanelProps) {
  const client = useMemo(() => createPromiseClient(WorkflowPlatformService, createTransport()), [])

  const [invocations, setInvocations] = useState<EffectInvocationSummary[]>([])
  const [selectedId, setSelectedId] = useState<string>("")
  const [detail, setDetail] = useState<EffectInvocationDetail | null>(null)
  const [example, setExample] = useState<string>("")
  const [results, setResults] = useState<Record<string, EvaluateEffectSafetyScenarioResponse>>({})
  const [tab, setTab] = useState<Tab>("tied")
  const [showAll, setShowAll] = useState(false)
  const [loadFailed, setLoadFailed] = useState(false)
  const [loading, setLoading] = useState(true)
  const [busyAction, setBusyAction] = useState<string | null>(null)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)
  const [statusNote, setStatusNote] = useState<string | null>(null)

  const [notices, setNotices] = useState<string[]>([])
  const [found, setFound] = useState<Found>(NOTHING_FOUND)

  const loadDetail = useCallback(
    async (invocationId: string) => {
      try {
        const res = await client.getEffectInvocation({ namespace, project, invocationId })
        if (res.invocation) {
          setDetail(res.invocation)
          setSelectedId(invocationId)
          setExample("")
          setStatusNote(null)
          setFound(NOTHING_FOUND)
        }
        setErrorBanner(null)
      } catch (err) {
        setErrorBanner(err instanceof Error ? err.message : "Failed to load effect invocation")
      }
    },
    [client, namespace, project]
  )

  const loadInitial = useCallback(
    async (stillWanted: () => boolean = () => true) => {
      try {
        const res = await client.listEffectInvocations({ namespace, project })
        if (!stillWanted()) return
        setInvocations(res.invocations)
        setNotices(
          [
            res.preflightPlannerNotice,
            res.attributionBoundaryNotice,
            res.retryDistinctionNotice,
            res.compensationBoundaryNotice,
            res.namespaceIsolationNotice,
          ].filter(Boolean)
        )
        setLoadFailed(false)
        setLoading(false)
        setDetail(null)
        const first = res.invocations[0]?.invocationId
        if (first) await loadDetail(first)
        else setErrorBanner(null)
      } catch (err) {
        if (!stillWanted()) return
        setLoading(false)
        setLoadFailed(true)
        setErrorBanner(err instanceof Error ? err.message : "Failed to list effect invocations")
      }
    },
    [client, loadDetail, namespace, project]
  )

  useEffect(() => {
    let wanted = true
    void (async () => loadInitial(() => wanted))()
    return () => {
      wanted = false
    }
  }, [loadInitial])

  const handleRunScenario = async (scenario: string) => {
    setBusyAction(scenario)
    setErrorBanner(null)
    setStatusNote(null)
    try {
      const res = await client.evaluateEffectSafetyScenario({ namespace, project, scenario })
      setResults((previous) => ({ ...previous, [scenario]: res }))
      setExample(scenario)
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : "The test did not run")
    } finally {
      setBusyAction(null)
    }
  }

  const handleReconcile = async () => {
    if (!detail) return
    setBusyAction("reconcile")
    setErrorBanner(null)
    try {
      const res = await client.reconcileEffectInvocation({
        namespace,
        project,
        invocationId: detail.invocationId,
        providerReceiptFound: found.receipt,
        providerReceiptId: found.receiptId.trim(),
        providerReceiptOperationKey: found.receipt ? detail.operationKey : "",
        providerConfirmedNotApplied: found.notApplied,
        targetAtDesiredValue: found.asWanted,
      })
      if (res.invocation) {
        const settled = res.invocation
        setDetail(settled)
        setInvocations((previous) =>
          previous.map((item) =>
            item.invocationId === settled.invocationId
              ? new EffectInvocationSummary({
                  ...item,
                  phase: settled.phase,
                  attribution: settled.attribution,
                  actionCompletion: settled.actionCompletion,
                })
              : item
          )
        )
      }
      if (res.decision) {
        setStatusNote(res.decision.summary)
      }
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : "Failed to reconcile uncertain effect")
    } finally {
      setBusyAction(null)
    }
  }

  const result = example ? results[example] : undefined
  const test = EFFECT_TESTS.find((item) => item.id === example)
  const effect = result ? (result.invocation ?? null) : detail
  const lanes = result
    ? [result.invocation, result.compensation].flatMap((item) => (item ? [laneOfDetail(item)] : []))
    : invocations.map(laneOf)
  const shown = showAll || result ? lanes : lanes.slice(0, FIRST_LANES)
  const tests = (
    <EffectTests
      results={results}
      open={example}
      busy={busyAction}
      onRun={(scenario) => void handleRunScenario(scenario)}
    />
  )
  const mustSettle = effect !== null && !result && isUnsettled(effect)

  return (
    <div>
      <PageHead
        title="Did it really happen?"
        say={
          loading || loadFailed
            ? undefined
            : invocations.length > 0
              ? effectsSentence(invocations)
              : "Nothing has left Paprika here."
        }
        line={false}
        actions={
          <>
            <Link href="/dashboard/pipelines/runs/" className={consoleButtonClass("quiet")}>
              Runs
            </Link>
            <Link href="/dashboard/pipelines/actions/" className={consoleButtonClass()}>
              Actions
            </Link>
          </>
        }
      />

      {loading ? (
        <LineState kind="loading" title="Reading the effects" className="mt-6" />
      ) : loadFailed ? (
        <LineState
          kind="error"
          title="The effects did not load."
          className="mt-6"
          action={<ConsoleButton onClick={() => void loadInitial()}>Try again</ConsoleButton>}
        >
          {errorBanner}
        </LineState>
      ) : (
        <>
          {test && result ? (
            <Notice className="flex flex-wrap items-center gap-x-4 gap-y-2 pt-4">
              <span>
                <b className="font-semibold text-foreground">This is an example: {test.label.toLowerCase()}.</b>{" "}
                It is made up, and no cluster was touched.
              </span>
              <ConsoleButton onClick={() => setExample("")}>Close the example</ConsoleButton>
            </Notice>
          ) : null}

          {lanes.length > 0 ? (
            <EffectTracks
              lanes={shown}
              selected={result ? lanes[0].id : selectedId}
              onSelect={result ? undefined : (id) => void loadDetail(id)}
            />
          ) : (
            <LineState kind="empty" title="No effect yet" className="mt-6">
              When a run changes something on a cluster, the way out and the answer that comes back
              are drawn here.
            </LineState>
          )}
          {shown.length < lanes.length ? (
            <ConsoleButton className="mt-3" onClick={() => setShowAll(true)}>
              Show all {lanes.length}
            </ConsoleButton>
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

          {effect ? (
            <div className="mt-6 grid items-start gap-x-10 gap-y-9 lg:grid-cols-2 xl:grid-cols-3">
              <Section title={laneOfDetail(effect).title}>
                <EffectQuestions effect={effect} />
              </Section>
              <Section title={mustSettle ? "Find out before you try again" : "Trying again"}>
                {mustSettle ? (
                  <SettleForm
                    found={found}
                    onChange={setFound}
                    busy={busyAction !== null}
                    working={busyAction === "reconcile"}
                    onSettle={() => void handleReconcile()}
                  />
                ) : null}
                <div className={mustSettle ? "pt-5" : undefined}>
                  <EffectRetry effect={effect} />
                </div>
              </Section>
              <section
                aria-label="About this effect"
                className="min-w-0 border-t-2 border-line pt-1 lg:max-xl:col-span-2"
              >
                <ViewTabs
                  label="About this effect"
                  tabs={[
                    { value: "tied", label: "Tied to" },
                    { value: "decided", label: "Decided", count: effect.reconciliations.length },
                    { value: "tests", label: "Safety tests", count: EFFECT_TESTS.length },
                  ]}
                  value={tab}
                  onValueChange={setTab}
                  className="mb-1 gap-5"
                />
                {tab === "tied" ? <EffectBinding effect={effect} /> : null}
                {tab === "decided" ? <EffectDecisions effect={effect} notices={notices} /> : null}
                {tab === "tests" ? tests : null}
              </section>
            </div>
          ) : invocations.length === 0 ? (
            <Section title="Safety tests" className="mt-10 max-w-2xl">
              {tests}
            </Section>
          ) : null}
        </>
      )}
    </div>
  )
}
