"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type {
  IncidentMemoryWorkspace,
  InvestigationTemplateDraft,
  PrecedentCaseRecord,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import type { StatusTone } from "@/lib/status-tone"

interface IncidentMemoryWorkbenchProps {
  namespace: string
  project: string
}

function analogyTone(strength: string): StatusTone {
  switch (strength) {
    case "strong":
      return "healthy"
    case "weakened":
      return "degraded"
    case "invalidated":
      return "failed"
    default:
      return "pending"
  }
}

export function IncidentMemoryWorkbench({ namespace, project }: IncidentMemoryWorkbenchProps) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const [workspace, setWorkspace] = useState<IncidentMemoryWorkspace | null>(null)
  const [selectedId, setSelectedId] = useState<string>("")
  const [draft, setDraft] = useState<InvestigationTemplateDraft | null>(null)
  const [busy, setBusy] = useState(false)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false
    async function load() {
      try {
        const res = await client.getIncidentMemory({
          namespace,
          project,
          incidentCaseId: "",
          selectedPrecedentId: "",
        })
        if (!cancelled && res.workspace) {
          setWorkspace(res.workspace)
          setSelectedId(res.workspace.selectedPrecedentId || res.workspace.retrievedPrecedents[0]?.caseId || "")
        }
      } catch (err) {
        if (!cancelled) setErrorBanner(err instanceof Error ? err.message : "Failed to load incident memory")
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [client, namespace, project])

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
    return <div className="h-48 animate-pulse border border-rule bg-inset" />
  }

  return (
    <div className="space-y-4">
      <Blueprint>
        <BoardHeader
          index="STUDY 13 · INCIDENT MEMORY"
          title={workspace.headline}
          meta={`${workspace.currentCaseId || "Live fleet"} · ${workspace.excludedCount} excluded`}
        />
        <div className="space-y-3 p-4">
          <div className="grid gap-2 border border-rule bg-inset/50 p-3 text-xs text-neutral-700 md:grid-cols-2">
            <p>
              <span className="font-mono font-semibold text-foreground uppercase">Non-prediction boundary: </span>
              {workspace.nonPredictionNotice}
            </p>
            <p>
              <span className="font-mono font-semibold text-foreground uppercase">Authorization filter: </span>
              {workspace.authorizationFilterNote}
            </p>
          </div>

          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            {Object.entries(workspace.clusterCounts).map(([cluster, count]) => (
              <div key={cluster} className="border border-rule bg-card p-2.5 text-xs">
                <span className="block font-semibold text-foreground">{cluster}</span>
                <span className="font-mono text-[11px] text-neutral-600">{count} retained cases</span>
              </div>
            ))}
          </div>

          {errorBanner ? (
            <div role="alert" className="border border-red-300 bg-red-50 px-3 py-2 text-xs text-red-900">
              {errorBanner}
            </div>
          ) : null}
        </div>
      </Blueprint>

      {/* Keyboard-accessible precedent comparison table */}
      <Blueprint>
        <BoardHeader
          index="EXPLAINED PRECEDENT COMPARISON"
          title="Current incident vs authorized retained cases"
          meta={`Contrast: ${workspace.quality?.contrastInc219VsInc187Ok ? "Verified" : "Unverified"} · Leaks: ${workspace.quality?.hindsightLeakageCount ?? 0}`}
        />
        <div className="overflow-x-auto p-4">
          <table className="w-full border-collapse text-left text-xs">
            <thead>
              <tr className="border-b border-rule font-mono text-[11px] text-neutral-600">
                <th className="py-2 pr-3">Case</th>
                <th className="py-2 pr-3">Analogy</th>
                <th className="py-2 pr-3">Change</th>
                <th className="py-2 pr-3">Application wait</th>
                <th className="py-2 pr-3">Database</th>
                <th className="py-2 pr-3">Affected cohort</th>
                <th className="py-2">Recorded outcome (past only)</th>
              </tr>
            </thead>
            <tbody>
              {workspace.currentFingerprint && workspace.currentFingerprint.caseId ? (
                <tr className="border-b border-rule bg-inset/50 font-medium">
                  <td className="py-2 pr-3 font-mono font-semibold text-foreground">
                    {workspace.currentFingerprint.caseId} (CURRENT)
                  </td>
                  <td className="py-2 pr-3">
                    <StatusPill tone="progressing" label="open case" />
                  </td>
                  <td className="py-2 pr-3 font-mono">{workspace.currentFingerprint.changeSummary}</td>
                  <td className="py-2 pr-3 font-mono font-semibold">{workspace.currentFingerprint.applicationWait}</td>
                  <td className="py-2 pr-3 font-mono">{workspace.currentFingerprint.databaseSummary}</td>
                  <td className="py-2 pr-3">{workspace.currentFingerprint.affectedCohort}</td>
                  <td className="py-2 font-mono">{workspace.currentFingerprint.recordedOutcome}</td>
                </tr>
              ) : null}
              {workspace.retrievedPrecedents.length === 0 ? (
                <tr>
                  <td colSpan={7} className="py-4 text-center text-neutral-600">
                    No retained historical incident cases available for comparison in this scope yet.
                  </td>
                </tr>
              ) : null}
              {workspace.retrievedPrecedents.map((p) => {
                const isSelected = selectedPrecedent?.caseId === p.caseId
                return (
                  <tr key={p.caseId} className={`border-b border-rule/60 ${isSelected ? "bg-primary/5" : ""}`}>
                    <td className="py-2 pr-3">
                      <button
                        type="button"
                        aria-pressed={isSelected}
                        onClick={() => {
                          setSelectedId(p.caseId)
                          setDraft(null)
                        }}
                        className="font-mono font-semibold text-foreground underline-offset-2 hover:underline focus:outline-2 focus:outline-primary"
                      >
                        {p.caseId}
                      </button>
                      <span className="block font-mono text-[10px] text-neutral-500">{p.sourceCaptureId}</span>
                    </td>
                    <td className="py-2 pr-3">
                      <StatusPill tone={analogyTone(p.analogyStrength)} label={p.analogyStrength} />
                    </td>
                    <td className="py-2 pr-3 font-mono">{p.changeSummary}</td>
                    <td className="py-2 pr-3 font-mono font-semibold">{p.applicationWait}</td>
                    <td className="py-2 pr-3 font-mono">{p.databaseSummary}</td>
                    <td className="py-2 pr-3">{p.affectedCohort}</td>
                    <td className="py-2 text-neutral-700">{p.recordedOutcome}</td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      </Blueprint>

      {selectedPrecedent ? (
        <Blueprint>
          <BoardHeader
            index={`${selectedPrecedent.caseId} · RETAINED EVIDENCE & ANALOGY BREAKDOWN`}
            title={`Analogy strength: ${selectedPrecedent.analogyStrength} (similarity ${(selectedPrecedent.similarityScore * 100).toFixed(0)}%)`}
            meta={`Evidence: ${selectedPrecedent.evidenceCompleteness}`}
          />
          <div className="space-y-4 p-4 text-xs">
            <div className="grid gap-3 md:grid-cols-3">
              <div className="space-y-1.5 border border-rule bg-card p-3">
                <p className="font-mono text-label font-semibold text-emerald-800 uppercase">Why this case matches</p>
                <ul className="list-disc space-y-1 pl-4 text-neutral-800">
                  {selectedPrecedent.matchReasons.map((r) => (
                    <li key={r}>{r}</li>
                  ))}
                </ul>
              </div>
              <div className="space-y-1.5 border border-red-200 bg-red-50/40 p-3">
                <p className="font-mono text-label font-semibold text-red-900 uppercase">
                  Material differences (weakening / invalidating)
                </p>
                <ul className="list-disc space-y-1 pl-4 text-red-950">
                  {selectedPrecedent.materialDifferences.map((d) => (
                    <li key={d}>{d}</li>
                  ))}
                </ul>
              </div>
              <div className="space-y-1.5 border border-rule bg-inset/40 p-3">
                <p className="font-mono text-label font-semibold text-steel-700 uppercase">Recheck today &amp; provenance</p>
                <ul className="list-disc space-y-1 pl-4 text-neutral-800">
                  {selectedPrecedent.recheckToday.map((item) => (
                    <li key={item}>{item}</li>
                  ))}
                </ul>
                <p className="pt-1 font-mono text-[11px] text-neutral-600">
                  Config diff: {selectedPrecedent.configDiffSummary}
                </p>
                <p className="font-mono text-[11px] text-neutral-600">
                  Receipt: {selectedPrecedent.interventionReceipt}
                </p>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2 border-t border-rule pt-3">
              <ConsoleButton tone="primary" disabled={busy} onClick={() => void handlePromoteTemplate()}>
                {busy ? "Creating draft…" : "Create investigation template draft"}
              </ConsoleButton>
              <span className="font-mono text-[11px] text-neutral-600">
                Creates an editable unpublished draft (published=false, auto_enabled=false) reusing #234 checklist &amp; #266 workflow owners.
              </span>
            </div>

            {draft ? (
              <div role="status" className="space-y-2 border border-emerald-300 bg-emerald-50/60 p-3">
                <p className="font-mono text-xs font-semibold text-emerald-950">
                  Created template draft {draft.templateId} — published={String(draft.published)}, auto_enabled={String(draft.autoEnabled)}
                </p>
                <p className="font-mono text-[11px] text-emerald-900">
                  Owners: {draft.checklistOwnerRef} · {draft.workflowDraftOwner}
                </p>
                <ol className="list-decimal space-y-0.5 pl-4 text-emerald-950">
                  {draft.requiredObservations.map((obs) => (
                    <li key={obs}>{obs}</li>
                  ))}
                </ol>
              </div>
            ) : null}
          </div>
        </Blueprint>
      ) : null}
    </div>
  )
}
