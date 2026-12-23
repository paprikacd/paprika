"use client"

import { useCallback, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type {
  InvestigationTemplateDraft,
  PrecedentCaseRecord,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

import { likeWords, MemoryLikeness, percent } from "./memory-likeness"
import { Id, More, Notice, plainFacts, TABLE_CELL, TABLE_HEAD } from "./page-bits"
import { ReadState, useRead } from "./use-read"
import { ViewTabs } from "./view-tabs"

interface IncidentMemoryWorkbenchProps {
  namespace: string
  project: string
}

type Tab = "again" | "why" | "left"

/** Past incidents that look like this one, and what was different about each. */
export function IncidentMemoryWorkbench({ namespace, project }: IncidentMemoryWorkbenchProps) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const read = useCallback(
    async () =>
      (await client.getIncidentMemory({ namespace, project, incidentCaseId: "", selectedPrecedentId: "" }))
        .workspace,
    [client, namespace, project]
  )
  const { value: workspace, loading, error, reload } = useRead(read, "Failed to load incident memory")
  const [chosenId, setSelectedId] = useState<string>("")
  const [tab, setTab] = useState<Tab>("again")
  const [draft, setDraft] = useState<InvestigationTemplateDraft | null>(null)
  const [busy, setBusy] = useState(false)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)
  const selectedId = chosenId || workspace?.selectedPrecedentId || ""

  const selectedPrecedent: PrecedentCaseRecord | null = useMemo(
    () => workspace?.retrievedPrecedents.find((p) => p.caseId === selectedId) ?? workspace?.retrievedPrecedents[0] ?? null,
    [workspace, selectedId]
  )

  const handlePromoteTemplate = useCallback(async () => {
    if (!selectedPrecedent) return
    setBusy(true)
    try {
      const res = await client.promotePrecedentTemplateDraft({
        namespace,
        project,
        incidentCaseId: workspace?.currentCaseId ?? "",
        precedentId: selectedPrecedent.caseId,
      })
      if (res.draft) setDraft(res.draft)
      setErrorBanner(null)
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : "Failed to promote template draft")
    } finally {
      setBusy(false)
    }
  }, [client, namespace, project, selectedPrecedent, workspace])

  if (!workspace) {
    return (
      <>
        <PageHead title="Memory" line={false} />
        <ReadState
          what="past incidents"
          loading={loading}
          error={error}
          onRetry={() => void reload()}
        />
      </>
    )
  }

  const patterns = Object.entries(workspace.clusterCounts)
  const leftOut = (
    <>
      <p>
        {workspace.excludedCount === 0
          ? "Nothing was left out."
          : `${workspace.excludedCount} ${workspace.excludedCount === 1 ? "was" : "were"} left out, because you may not see ${workspace.excludedCount === 1 ? "it" : "them"} or ${workspace.excludedCount === 1 ? "it has" : "they have"} expired.`}
      </p>
      <p className="pt-2 text-note text-muted-foreground">{workspace.authorizationFilterNote}</p>
    </>
  )

  if (!selectedPrecedent) {
    return (
      <>
        <PageHead
          title="Memory"
          say={
            workspace.currentCaseId
              ? `Nothing to hold ${workspace.currentCaseId} against yet.`
              : "No incident is kept here yet."
          }
          line={false}
        />
        <LineState kind="empty" title="Nothing to look back on" className="mt-6">
          Every incident Paprika keeps is remembered here: what changed, who felt it and how it
          ended. When something like it happens again, the two are laid side by side.
        </LineState>
        {workspace.excludedCount > 0 ? <div className="pt-8">{leftOut}</div> : null}
      </>
    )
  }

  const now = workspace.currentFingerprint
  const words = likeWords(selectedPrecedent.analogyStrength)
  const rows = [
    ["Application", now?.application, selectedPrecedent.application],
    ["What changed", now?.changeSummary, selectedPrecedent.changeSummary],
    ["Waiting", now?.applicationWait, selectedPrecedent.applicationWait],
    ["Database", now?.databaseSummary, selectedPrecedent.databaseSummary],
    ["Who felt it", now?.affectedCohort, selectedPrecedent.affectedCohort],
    ["How it ended", now?.recordedOutcome, selectedPrecedent.recordedOutcome],
  ] as const
  const said = (value: string | undefined) => (value ? plainFacts(value) : "Not recorded")

  return (
    <div>
      <PageHead
        title="This has happened before"
        say={`${selectedPrecedent.caseId} is ${percent(selectedPrecedent.similarityScore)}% like ${workspace.currentCaseId || "this one"}. It ended with: ${plainFacts(selectedPrecedent.recordedOutcome)}. That is a record, not a promise.`}
        line={false}
        actions={
          <ConsoleButton tone="primary" disabled={busy} onClick={() => void handlePromoteTemplate()}>
            {busy ? "Making a draft" : "Investigate from this one"}
          </ConsoleButton>
        }
      />

      <MemoryLikeness
        current={workspace.currentCaseId || "This one"}
        cases={workspace.retrievedPrecedents}
        selected={selectedPrecedent.caseId}
        onSelect={(caseId) => {
          setSelectedId(caseId)
          setDraft(null)
        }}
      />

      {errorBanner ? (
        <Notice tone="fail" className="pt-4">
          {errorBanner}
        </Notice>
      ) : null}
      {draft ? (
        <Notice tone="good" className="pt-4">
          <p className="font-semibold">
            The draft {draft.templateId} is made. It is not published and does not start by itself.
          </p>
          <ol className="list-decimal pt-1 pl-5 text-(--text-secondary)">
            {draft.requiredObservations.map((item) => (
              <li key={item}>{item.replace(/^\d+\.\s*/, "")}</li>
            ))}
          </ol>
          <p className="pt-1 text-note text-muted-foreground">
            Kept as <Id>{draft.checklistOwnerRef}</Id> and <Id>{draft.workflowDraftOwner}</Id>
          </p>
        </Notice>
      ) : null}

      <div className="mt-6 grid items-start gap-x-10 gap-y-9 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <Section
          title={`${workspace.currentCaseId || "This one"} beside ${selectedPrecedent.caseId}`}
          actions={<StatusPill tone={words.mark} label={words.label} />}
        >
          <table className="w-full table-fixed">
            <thead>
              <tr className="border-b border-rule-strong">
                <th scope="col" className={cn(TABLE_HEAD, "w-[24%]")}>
                  <span className="sr-only">What is compared</span>
                </th>
                <th scope="col" className={TABLE_HEAD}>Now</th>
                <th scope="col" className={TABLE_HEAD}>Then</th>
              </tr>
            </thead>
            <tbody>
              {rows.map(([label, current, then]) => (
                <tr key={label} className="border-b border-rule last:border-b-0">
                  <th scope="row" className={cn(TABLE_CELL, "text-left font-normal text-muted-foreground")}>
                    {label}
                  </th>
                  <td className={cn(TABLE_CELL, "break-words text-foreground")}>{said(current)}</td>
                  <td className={cn(TABLE_CELL, "break-words text-foreground")}>{said(then)}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {workspace.retrievedPrecedents.length > 1 ? (
            <More label={`All ${workspace.retrievedPrecedents.length} past incidents`} className="pt-2">
              <div className="relative overflow-x-auto">
                <table className="w-full">
                  <thead>
                    <tr className="border-b border-rule-strong">
                      {["Incident", "What changed", "Waiting", "Database", "Who felt it", "How it ended"].map((head) => (
                        <th key={head} scope="col" className={TABLE_HEAD}>
                          {head}
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {workspace.retrievedPrecedents.map((item) => (
                      <tr key={item.caseId} className="border-b border-rule text-note last:border-b-0">
                        <th scope="row" className={cn(TABLE_CELL, "text-left font-medium text-foreground")}>
                          {item.caseId}
                        </th>
                        <td className={TABLE_CELL}>{said(item.changeSummary)}</td>
                        <td className={TABLE_CELL}>{said(item.applicationWait)}</td>
                        <td className={TABLE_CELL}>{said(item.databaseSummary)}</td>
                        <td className={TABLE_CELL}>{said(item.affectedCohort)}</td>
                        <td className={TABLE_CELL}>{said(item.recordedOutcome)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </More>
          ) : null}
          <p className="pt-3 text-note text-muted-foreground">{workspace.nonPredictionNotice}</p>
        </Section>

        <section aria-label="Before you do the same" className="min-w-0 border-t-2 border-line pt-1">
          <ViewTabs
            label="Before you do the same"
            tabs={[
              { value: "again" as const, label: "Check again today", count: selectedPrecedent.recheckToday.length },
              { value: "why" as const, label: "Alike or not" },
              { value: "left" as const, label: "Left out", count: workspace.excludedCount },
            ]}
            value={tab}
            onValueChange={setTab}
            className="mb-1 gap-5"
          />
          {tab === "again" ? (
            <>
              <Points items={selectedPrecedent.recheckToday} none="Nothing in particular." />
              <Facts
                className="pt-4 text-note"
                items={[
                  { label: "Setting", value: plainFacts(selectedPrecedent.configDiffSummary) },
                  { label: "Receipt", value: selectedPrecedent.interventionReceipt ? <Id>{selectedPrecedent.interventionReceipt}</Id> : "" },
                  { label: "Capture", value: selectedPrecedent.sourceCaptureId ? <Id>{selectedPrecedent.sourceCaptureId}</Id> : "" },
                  { label: "Evidence", value: selectedPrecedent.evidenceCompleteness === "complete" ? "All of it was kept" : `Kept: ${selectedPrecedent.evidenceCompleteness || "not known"}` },
                ].filter((item) => item.value)}
              />
            </>
          ) : null}
          {tab === "why" ? (
            <>
              <h3 className="pt-1 font-cond text-count leading-6 font-semibold">Why they are alike</h3>
              <Points items={selectedPrecedent.matchReasons} none="Nothing was written down." />
              <h3 className="pt-4 font-cond text-count leading-6 font-semibold">What is different</h3>
              <Points items={selectedPrecedent.materialDifferences} none="Nothing was found." />
            </>
          ) : null}
          {tab === "left" ? (
            <div className="pt-1">
              {leftOut}
              {patterns.length > 0 ? (
                <>
                  <h3 className="pt-4 pb-1 font-cond text-count leading-6 font-semibold">Kept so far</h3>
                  <Facts items={patterns.map(([label, count]) => ({ label, value: String(count) }))} />
                </>
              ) : null}
            </div>
          ) : null}
        </section>
      </div>
    </div>
  )
}

function Points({ items, none }: { items: readonly string[]; none: string }) {
  if (items.length === 0) return <p className="pt-1 text-(--text-secondary)">{none}</p>
  return (
    <ul>
      {items.map((item) => (
        <li key={item} className="border-b border-rule py-2 last:border-b-0">
          {plainFacts(item)}
        </li>
      ))}
    </ul>
  )
}
