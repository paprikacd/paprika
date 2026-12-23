"use client"

import { createPromiseClient } from "@connectrpc/connect"
import Link from "next/link"
import {
  AlertTriangle,
  CheckCircle2,
  Circle,
  Clock,
  ExternalLink,
  Info,
  ListChecks,
  Loader2,
  Paperclip,
  Plus,
  Search,
  ShieldCheck,
  XCircle,
} from "lucide-react"
import { useEffect, useMemo, useState } from "react"

import { CopyField } from "@/components/ui/copy-field"
import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import {
  RunbookChecklistStep,
  RunbookStepActionState,
  RunbookStepAttestationState,
  RunbookStepEvidence,
  RunbookStepVerificationState,
  type RunbookChecklistDetail,
  type RunbookChecklistSummary,
} from "@/gen/paprika/v1/api_pb"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

export interface RunbookChecklistClient {
  listRunbookChecklists: (req: {
    namespace: string
    application: string
    project?: string
  }) => Promise<{ checklists: RunbookChecklistSummary[]; scopeNotice: string }>
  getRunbookChecklist: (req: {
    namespace: string
    application: string
    checklistId: string
    project?: string
  }) => Promise<{ checklist?: RunbookChecklistDetail }>
  saveRunbookChecklist: (req: {
    namespace: string
    application: string
    project: string
    checklistId: string
    title: string
    findingId: string
    findingTitle: string
    owner: string
    steps: RunbookChecklistStep[]
    expectedRevision: number
  }) => Promise<{ checklist?: RunbookChecklistDetail; definitionVersionBumped: boolean }>
  runChecklistDiagnosticRead: (req: {
    namespace: string
    application: string
    checklistId: string
    stepId: string
    resourceKind?: string
    resourceName?: string
    resourceNamespace?: string
  }) => Promise<{
    checklistId: string
    stepId: string
    observedRevision: string
    capturedAtUnixMs: bigint
    summary: string
    candidateEvidence: RunbookStepEvidence[]
    scopeNotice: string
  }>
}

let cachedRunbookClient: RunbookChecklistClient | null = null
function defaultRunbookClient(): RunbookChecklistClient {
  if (!cachedRunbookClient) {
    cachedRunbookClient = createPromiseClient(PaprikaService, createTransport())
  }
  return cachedRunbookClient
}

interface RunbookEvidenceChecklistProps {
  namespace: string
  application: string
  project?: string
  liveRevision?: string
  client?: RunbookChecklistClient
}

function BlueprintMark({ className }: { className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={cn("pointer-events-none absolute size-2.5 text-steel-400/70 select-none", className)}
    >
      <svg viewBox="0 0 10 10" className="size-full" fill="none">
        <path d="M5 0V10M0 5H10" stroke="currentColor" strokeWidth="1" />
      </svg>
    </span>
  )
}

function formatUtcTimeHM(unixMs: bigint | number | undefined): string {
  const num = Number(unixMs ?? 0)
  if (!Number.isFinite(num) || num <= 0) return ""
  const d = new Date(num)
  const hh = String(d.getUTCHours()).padStart(2, "0")
  const mm = String(d.getUTCMinutes()).padStart(2, "0")
  return `${hh}:${mm} UTC`
}

function formatUtcFull(unixMs: bigint | number | undefined): string {
  const num = Number(unixMs ?? 0)
  if (!Number.isFinite(num) || num <= 0) return "—"
  return new Date(num).toISOString().replace("T", " ").slice(0, 16) + " UTC"
}

function VerificationIcon({ state }: { state: RunbookStepVerificationState }) {
  switch (state) {
    case RunbookStepVerificationState.VERIFIED:
      return <CheckCircle2 className="size-4 shrink-0 text-status-healthy-text" aria-hidden="true" />
    case RunbookStepVerificationState.IN_PROGRESS:
      return (
        <svg viewBox="0 0 16 16" className="size-4 shrink-0 text-primary" fill="none" aria-hidden="true">
          <circle cx="8" cy="8" r="6" stroke="currentColor" strokeWidth="2" strokeDasharray="2.5 2.5" />
        </svg>
      )
    case RunbookStepVerificationState.BLOCKED:
    case RunbookStepVerificationState.FAILED:
      return <XCircle className="size-4 shrink-0 text-status-failed-text" aria-hidden="true" />
    case RunbookStepVerificationState.PENDING:
    default:
      return <Clock className="size-4 shrink-0 text-status-degraded-text" aria-hidden="true" />
  }
}

function verificationLabel(step: RunbookChecklistStep): string {
  switch (step.verificationState) {
    case RunbookStepVerificationState.VERIFIED: {
      const hm = formatUtcTimeHM(step.verificationTimeUnixMs)
      return hm ? `Verified at ${hm}` : "Verified"
    }
    case RunbookStepVerificationState.IN_PROGRESS:
      return "In progress"
    case RunbookStepVerificationState.BLOCKED:
      return "Blocked"
    case RunbookStepVerificationState.FAILED:
      return "Failed"
    case RunbookStepVerificationState.PENDING:
    default:
      return "Pending"
  }
}

function AttestationBadge({ step }: { step: RunbookChecklistStep }) {
  switch (step.attestationState) {
    case RunbookStepAttestationState.ATTESTED:
      return (
        <span className="inline-flex items-center gap-1.5 font-medium text-status-healthy-text">
          <ShieldCheck className="size-4 shrink-0 text-status-healthy-text" aria-hidden="true" />
          <span>{step.attestedBy ? `Attested (${step.attestedBy})` : "Attested"}</span>
        </span>
      )
    case RunbookStepAttestationState.REJECTED:
      return (
        <span className="inline-flex items-center gap-1.5 font-medium text-status-failed-text">
          <XCircle className="size-4 shrink-0 text-status-failed-text" aria-hidden="true" />
          <span>Rejected</span>
        </span>
      )
    case RunbookStepAttestationState.NOT_ATTESTED:
    default:
      return (
        <span className="inline-flex items-center gap-1.5 text-neutral-600">
          <Circle className="size-4 shrink-0 text-neutral-400" strokeWidth={1.75} aria-hidden="true" />
          <span>Not attested</span>
        </span>
      )
  }
}

function actionStateLabel(state: RunbookStepActionState): string {
  switch (state) {
    case RunbookStepActionState.LINKED_WORKFLOW:
      return "Linked workflow (external)"
    case RunbookStepActionState.EXTERNAL_COMPLETED:
      return "Executed externally"
    case RunbookStepActionState.NONE:
    default:
      return "No action executed"
  }
}

function formatNumber(n: bigint | number): string {
  return Number(n).toLocaleString("en-US")
}

export function RunbookEvidenceChecklist({
  namespace,
  application,
  project = "default",
  liveRevision = "",
  client,
}: RunbookEvidenceChecklistProps) {
  const api = useMemo(() => client ?? defaultRunbookClient(), [client])

  const [summaries, setSummaries] = useState<RunbookChecklistSummary[]>([])
  const [checklist, setChecklist] = useState<RunbookChecklistDetail | null>(null)
  const [selectedStepId, setSelectedStepId] = useState<string>("")
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [diagnosing, setDiagnosing] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)

  // Evidence attachment drawer/form
  const [attachOpen, setAttachOpen] = useState(false)
  const [evSource, setEvSource] = useState("")
  const [evWindow, setEvWindow] = useState("current")
  const [evSummary, setEvSummary] = useState("")
  const [evDetail, setEvDetail] = useState("")

  // Attestation note
  const [attestNote, setAttestNote] = useState("")

  // Diagnostic read candidates
  const [diagnosticResult, setDiagnosticResult] = useState<{
    summary: string
    observedRevision: string
    candidates: RunbookStepEvidence[]
  } | null>(null)

  // New checklist composer
  const [createOpen, setCreateOpen] = useState(false)
  const [newTitle, setNewTitle] = useState("Runbook evidence checklist")
  const [newStepsText, setNewStepsText] = useState(
    "Confirm impact\nIdentify release\nCompare cohorts\nEvaluate rollback\nVerify recovery"
  )

  useEffect(() => {
    let cancelled = false
    async function hydrate() {
      try {
        const listRes = await api.listRunbookChecklists({
          namespace,
          application,
          project: project || undefined,
        })
        if (cancelled) return
        setSummaries(listRes.checklists ?? [])
        const first = listRes.checklists?.[0]
        if (first) {
          const got = await api.getRunbookChecklist({
            namespace: first.namespace || namespace,
            application: first.application || application,
            checklistId: first.checklistId,
            project: first.project || project,
          })
          if (cancelled) return
          if (got.checklist) {
            setChecklist(got.checklist)
            const inProgress = got.checklist.steps.find(
              (s) => s.verificationState === RunbookStepVerificationState.IN_PROGRESS
            )
            setSelectedStepId((inProgress ?? got.checklist.steps[0])?.stepId ?? "")
          }
        } else {
          setChecklist(null)
        }
      } catch (err) {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : "Failed to load runbook checklists.")
        }
      } finally {
        if (!cancelled) setLoading(false)
      }
    }
    void hydrate()
    return () => {
      cancelled = true
    }
  }, [api, application, namespace, project])

  const selectedStep = useMemo(() => {
    if (!checklist || checklist.steps.length === 0) return null
    return checklist.steps.find((s) => s.stepId === selectedStepId) ?? checklist.steps[0]
  }, [checklist, selectedStepId])

  const primaryEvidence = selectedStep?.evidence?.[0] ?? null

  const loadChecklistById = async (chkId: string, chkProject?: string) => {
    setLoading(true)
    setError(null)
    setNotice(null)
    setDiagnosticResult(null)
    try {
      const got = await api.getRunbookChecklist({
        namespace,
        application,
        checklistId: chkId,
        project: chkProject || project,
      })
      if (got.checklist) {
        setChecklist(got.checklist)
        const inProgress = got.checklist.steps.find(
          (s) => s.verificationState === RunbookStepVerificationState.IN_PROGRESS
        )
        setSelectedStepId((inProgress ?? got.checklist.steps[0])?.stepId ?? "")
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load checklist.")
    } finally {
      setLoading(false)
    }
  }

  const persistChecklistSteps = async (
    nextSteps: RunbookChecklistStep[],
    successText: string
  ) => {
    if (!checklist) return
    setSaving(true)
    setError(null)
    setNotice(null)
    try {
      const res = await api.saveRunbookChecklist({
        namespace: checklist.namespace || namespace,
        application: checklist.application || application,
        project: checklist.project || project,
        checklistId: checklist.checklistId,
        title: checklist.title,
        findingId: checklist.findingId,
        findingTitle: checklist.findingTitle,
        owner: checklist.owner,
        steps: nextSteps,
        expectedRevision: checklist.revision,
      })
      if (res.checklist) {
        setChecklist(res.checklist)
        setNotice(successText)
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save checklist update.")
    } finally {
      setSaving(false)
    }
  }

  const handleCreateChecklist = async () => {
    const lines = newStepsText
      .split("\n")
      .map((l) => l.trim())
      .filter(Boolean)
    if (!newTitle.trim() || lines.length === 0) return
    setSaving(true)
    setError(null)
    setNotice(null)
    try {
      const steps = lines.map((line, i) => {
        const needsApproval = /rollback|approve/i.test(line)
        return new RunbookChecklistStep({
          stepId: `step-${String(i + 1).padStart(2, "0")}`,
          order: i + 1,
          title: line,
          instruction: line,
          requiresApproval: needsApproval,
          verificationState: needsApproval
            ? RunbookStepVerificationState.BLOCKED
            : RunbookStepVerificationState.PENDING,
          blockedReason: needsApproval ? "Owner approval required" : "",
          attestationState: RunbookStepAttestationState.NOT_ATTESTED,
          actionState: RunbookStepActionState.NONE,
        })
      })
      const res = await api.saveRunbookChecklist({
        namespace,
        application,
        project: project || "default",
        checklistId: "",
        title: newTitle.trim(),
        findingId: "",
        findingTitle: "",
        owner: "",
        steps,
        expectedRevision: 0,
      })
      if (res.checklist) {
        setChecklist(res.checklist)
        setSelectedStepId(res.checklist.steps[0]?.stepId ?? "")
        setCreateOpen(false)
        setNotice(`Created durable runbook checklist ${res.checklist.checklistId} (def v1, rev 1).`)
        const listRes = await api
          .listRunbookChecklists({ namespace, application, project })
          .catch(() => null)
        if (listRes?.checklists) setSummaries(listRes.checklists)
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create checklist.")
    } finally {
      setSaving(false)
    }
  }

  const handleAttachManualEvidence = async () => {
    if (!checklist || !selectedStep || !evSummary.trim()) return
    const nextEvidence = new RunbookStepEvidence({
      source: evSource.trim() || `svc-${application}`,
      window: evWindow.trim() || "current",
      revision: checklist.liveRevision || liveRevision,
      capturedAtUnixMs: BigInt(Date.now()),
      summary: evSummary.trim(),
      detail: evDetail.trim(),
    })
    const nextSteps = checklist.steps.map((s) => {
      if (s.stepId !== selectedStep.stepId) return s
      const clone = s.clone()
      clone.evidence = [...clone.evidence, nextEvidence]
      if (!clone.observedCondition) {
        clone.observedCondition = nextEvidence.summary
      }
      return clone
    })
    await persistChecklistSteps(nextSteps, `Attached immutable evidence to "${selectedStep.title}".`)
    setAttachOpen(false)
    setEvSummary("")
    setEvDetail("")
  }

  const handleAttachCandidateEvidence = async (candidate: RunbookStepEvidence) => {
    if (!checklist || !selectedStep) return
    const nextSteps = checklist.steps.map((s) => {
      if (s.stepId !== selectedStep.stepId) return s
      const clone = s.clone()
      if (!clone.evidence.some((e) => e.evidenceId === candidate.evidenceId)) {
        clone.evidence = [...clone.evidence, candidate.clone()]
      }
      if (!clone.observedCondition) {
        clone.observedCondition = candidate.summary
      }
      return clone
    })
    await persistChecklistSteps(nextSteps, `Pinned diagnostic proof (${candidate.source}) to "${selectedStep.title}".`)
  }

  const handleUpdateVerification = async (nextState: RunbookStepVerificationState) => {
    if (!checklist || !selectedStep) return
    const nextSteps = checklist.steps.map((s) => {
      if (s.stepId !== selectedStep.stepId) return s
      const clone = s.clone()
      clone.verificationState = nextState
      if (nextState === RunbookStepVerificationState.VERIFIED) {
        clone.verificationTimeUnixMs = BigInt(Date.now())
      }
      return clone
    })
    await persistChecklistSteps(nextSteps, `Updated observed verification state for "${selectedStep.title}".`)
  }

  const handleRecordAttestation = async () => {
    if (!checklist || !selectedStep) return
    const nextSteps = checklist.steps.map((s) => {
      if (s.stepId !== selectedStep.stepId) return s
      const clone = s.clone()
      clone.attestationState = RunbookStepAttestationState.ATTESTED
      clone.attestationNote = attestNote.trim()
      clone.attestedAtUnixMs = BigInt(Date.now())
      return clone
    })
    await persistChecklistSteps(
      nextSteps,
      `Recorded operator attestation for "${selectedStep.title}" (kept separate from observed proof).`
    )
    setAttestNote("")
  }

  const handleDiagnosticRead = async () => {
    if (!checklist || !selectedStep) return
    setDiagnosing(true)
    setError(null)
    setNotice(null)
    try {
      const res = await api.runChecklistDiagnosticRead({
        namespace: checklist.namespace || namespace,
        application: checklist.application || application,
        checklistId: checklist.checklistId,
        stepId: selectedStep.stepId,
        resourceKind: selectedStep.resourceKind || undefined,
        resourceName: selectedStep.resourceName || undefined,
        resourceNamespace: selectedStep.resourceNamespace || namespace,
      })
      setDiagnosticResult({
        summary: res.summary,
        observedRevision: res.observedRevision,
        candidates: res.candidateEvidence ?? [],
      })
    } catch (err) {
      setError(err instanceof Error ? err.message : "Diagnostic read failed.")
    } finally {
      setDiagnosing(false)
    }
  }

  const existingResourceHref =
    selectedStep?.actionResourceUrl ||
    primaryEvidence?.resourceUrl ||
    `/dashboard/application/?namespace=${encodeURIComponent(namespace)}&name=${encodeURIComponent(application)}&tab=resources`

  return (
    <div className="flex min-w-0 flex-col gap-4">
      {/* Checklist Selector & New Checklist Toggle */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2 text-note text-neutral-600">
          {summaries.length > 0 ? (
            <label className="flex items-center gap-1.5">
              <span className="sr-only">Select runbook checklist</span>
              <select
                aria-label="Runbook checklists"
                value={checklist?.checklistId ?? ""}
                onChange={(e) => {
                  const chosen = summaries.find((c) => c.checklistId === e.target.value)
                  if (chosen) void loadChecklistById(chosen.checklistId, chosen.project)
                }}
                className="h-8 rounded-[4px] border border-rule bg-card px-2.5 font-mono text-note text-neutral-900"
              >
                {summaries.map((c) => (
                  <option key={c.checklistId} value={c.checklistId}>
                    {`${c.title} · def v${c.definitionVersion} · rev ${c.revision}`}
                  </option>
                ))}
              </select>
            </label>
          ) : (
            <span className="font-mono text-meta text-neutral-500">
              Evidence-linked investigation runbooks
            </span>
          )}
        </div>
        <button
          type="button"
          onClick={() => setCreateOpen((v) => !v)}
          className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-[4px] border border-rule bg-card px-3 text-note font-medium text-neutral-800 hover:bg-neutral-50"
        >
          <Plus className="size-3.5" aria-hidden="true" />
          {createOpen ? "Close builder" : "New runbook checklist"}
        </button>
      </div>

      {/* New Checklist Builder */}
      {createOpen ? (
        <section
          aria-label="Create runbook checklist"
          className="relative rounded-[4px] border border-rule bg-card p-4"
        >
          <BlueprintMark className="-top-1.5 -left-1.5" />
          <BlueprintMark className="-right-1.5 -bottom-1.5" />
          <h3 className="font-cond text-sm font-bold text-neutral-900">
            Create versioned runbook checklist
          </h3>
          <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="flex flex-col gap-1 text-note">
              <span className="font-medium text-neutral-700">Checklist title</span>
              <input
                type="text"
                value={newTitle}
                onChange={(e) => setNewTitle(e.target.value)}
                className="h-8 rounded-[4px] border border-rule bg-card px-2.5 text-note text-neutral-900"
              />
            </label>
            <label className="flex flex-col gap-1 text-note sm:col-span-2">
              <span className="font-medium text-neutral-700">Ordered steps (one per line)</span>
              <textarea
                rows={4}
                value={newStepsText}
                onChange={(e) => setNewStepsText(e.target.value)}
                className="rounded-[4px] border border-rule bg-card p-2.5 font-mono text-note text-neutral-900"
              />
            </label>
          </div>
          <div className="mt-3 flex justify-end">
            <button
              type="button"
              disabled={saving}
              onClick={() => void handleCreateChecklist()}
              className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-[4px] bg-primary px-3 text-note font-medium text-primary-foreground hover:bg-primary/90 disabled:opacity-50"
            >
              <ListChecks className="size-3.5" aria-hidden="true" />
              Create checklist
            </button>
          </div>
        </section>
      ) : null}

      {error ? (
        <div role="alert" className="rounded-[4px] border border-status-failed-line bg-status-failed-fill px-3.5 py-2.5 text-note text-status-failed-text">
          {error}
        </div>
      ) : null}
      {notice ? (
        <div role="status" className="rounded-[4px] border border-steel-300 bg-steel-50 px-3.5 py-2 text-note text-steel-900">
          {notice}
        </div>
      ) : null}

      {loading && !checklist ? (
        <div className="rounded-[4px] border border-rule bg-card p-8 text-center text-sm text-neutral-500">
          Loading runbook evidence checklists…
        </div>
      ) : !checklist ? (
        <div className="relative rounded-[4px] border border-rule bg-card p-8 text-center">
          <BlueprintMark className="-top-1.5 -left-1.5" />
          <BlueprintMark className="-right-1.5 -bottom-1.5" />
          <ListChecks className="mx-auto size-8 text-steel-400" aria-hidden="true" />
          <h2 className="mt-3 font-cond text-lg font-semibold text-neutral-900">
            No runbook evidence checklists yet
          </h2>
          <p className="mx-auto mt-1 max-w-md text-note text-neutral-600">
            Turn investigator finding playbooks into versioned, evidence-linked checklists with distinct observed verification, operator attestation, and linked workflow state.
          </p>
          <button
            type="button"
            onClick={() => setCreateOpen(true)}
            className="mt-4 inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-[4px] bg-primary px-3.5 text-note font-medium text-primary-foreground hover:bg-primary/90"
          >
            <Plus className="size-3.5" aria-hidden="true" />
            Create runbook checklist
          </button>
        </div>
      ) : (
        <>
          {/* Ruled Header matching F19U */}
          <section
            aria-label="Runbook checklist header"
            className="relative rounded-[4px] border border-rule bg-card px-4 py-4 sm:px-5"
          >
            <BlueprintMark className="-top-1.5 -left-1.5" />
            <BlueprintMark className="-top-1.5 -right-1.5" />
            <BlueprintMark className="-bottom-1.5 -left-1.5" />
            <BlueprintMark className="-right-1.5 -bottom-1.5" />

            <div className="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
              <div className="min-w-0 space-y-1.5">
                <h2 className="font-cond text-2xl leading-tight font-bold text-neutral-950">
                  {checklist.title}
                </h2>
                <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-note text-neutral-700">
                  <span className="font-mono text-neutral-500">
                    Checklist <strong className="text-neutral-900">{checklist.checklistId}</strong> · def v
                    {checklist.definitionVersion} · rev {checklist.revision}
                  </span>
                  <span className="inline-flex items-center gap-1 font-medium">
                    <CheckCircle2 className="size-3.5 text-status-healthy-text" aria-hidden="true" />
                    {checklist.counts?.verified ?? 0} verified
                  </span>
                  <span className="inline-flex items-center gap-1 font-medium">
                    <VerificationIcon state={RunbookStepVerificationState.IN_PROGRESS} />
                    {checklist.counts?.inProgress ?? 0} in progress
                  </span>
                  <span className="inline-flex items-center gap-1 font-medium">
                    <XCircle className="size-3.5 text-status-failed-text" aria-hidden="true" />
                    {checklist.counts?.blocked ?? 0} blocked
                  </span>
                  <span className="inline-flex items-center gap-1 font-medium">
                    <Clock className="size-3.5 text-status-degraded-text" aria-hidden="true" />
                    {checklist.counts?.pending ?? 0} pending
                  </span>
                  {(checklist.counts?.staleEvidence ?? 0) > 0 ? (
                    <span className="inline-flex items-center gap-1 rounded-[4px] border border-status-degraded-line bg-status-degraded-fill px-2 py-0.5 font-mono text-meta text-status-degraded-text">
                      <AlertTriangle className="size-3 text-status-degraded-text" aria-hidden="true" />
                      {checklist.counts?.staleEvidence} stale proof
                    </span>
                  ) : null}
                </div>
              </div>

              {/* Actions matching F19U: Attach evidence | Inspect evidence | Open existing resource */}
              <div className="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  onClick={() => setAttachOpen((v) => !v)}
                  className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-[4px] bg-primary px-3 text-note font-medium text-primary-foreground hover:bg-primary/90"
                >
                  <Paperclip className="size-3.5" aria-hidden="true" />
                  Attach evidence
                </button>
                <button
                  type="button"
                  disabled={diagnosing || !selectedStep}
                  onClick={() => void handleDiagnosticRead()}
                  className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-[4px] border border-rule bg-card px-3 text-note font-medium text-neutral-800 hover:bg-neutral-50 disabled:opacity-50"
                >
                  {diagnosing ? (
                    <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
                  ) : (
                    <Search className="size-3.5" aria-hidden="true" />
                  )}
                  Inspect evidence
                </button>
                <Link
                  href={existingResourceHref}
                  className="inline-flex h-8 items-center gap-1.5 rounded-[4px] border border-rule bg-card px-3 text-note font-medium text-neutral-800 hover:bg-neutral-50"
                >
                  <ExternalLink className="size-3.5" aria-hidden="true" />
                  Open existing resource
                </Link>
              </div>
            </div>
          </section>

          {/* Inline Attach Evidence Form */}
          {attachOpen && selectedStep ? (
            <section
              aria-label="Attach step evidence"
              className="rounded-[4px] border border-steel-300 bg-steel-50/40 p-4"
            >
              <p className="text-meta font-semibold text-steel-800">
                Attach immutable evidence to step {selectedStep.order}: {selectedStep.title}
              </p>
              <div className="mt-2.5 grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                <input
                  type="text"
                  aria-label="Evidence source"
                  value={evSource}
                  onChange={(e) => setEvSource(e.target.value)}
                  placeholder={`svc-${application}`}
                  className="h-8 rounded-[4px] border border-rule bg-card px-2.5 font-mono text-note"
                />
                <input
                  type="text"
                  aria-label="Evidence window"
                  value={evWindow}
                  onChange={(e) => setEvWindow(e.target.value)}
                  placeholder="current"
                  className="h-8 rounded-[4px] border border-rule bg-card px-2.5 font-mono text-note"
                />
                <input
                  type="text"
                  aria-label="Evidence summary"
                  value={evSummary}
                  onChange={(e) => setEvSummary(e.target.value)}
                  placeholder="Observed error rate or condition summary"
                  className="h-8 rounded-[4px] border border-rule bg-card px-2.5 text-note"
                />
              </div>
              <div className="mt-2 flex flex-wrap items-center justify-between gap-2">
                <span className="font-mono text-meta text-neutral-600">
                  Revision pinned: <strong>{checklist.liveRevision || liveRevision || "unpinned"}</strong>
                </span>
                <div className="flex gap-2">
                  <button
                    type="button"
                    onClick={() => setAttachOpen(false)}
                    className="h-7 cursor-pointer rounded-[4px] border border-rule bg-card px-2.5 text-note text-neutral-700"
                  >
                    Cancel
                  </button>
                  <button
                    type="button"
                    disabled={saving || !evSummary.trim()}
                    onClick={() => void handleAttachManualEvidence()}
                    className="h-7 cursor-pointer rounded-[4px] bg-primary px-3 text-note font-medium text-primary-foreground disabled:opacity-50"
                  >
                    Pin evidence
                  </button>
                </div>
              </div>
            </section>
          ) : null}

          {/* Main Split Surface: Ordered Checklist Table (Left) | Selected Step Evidence Rail (Right) */}
          <div className="grid grid-cols-1 items-start gap-4 lg:grid-cols-[minmax(0,1fr)_370px]">
            <div className="min-w-0 space-y-4">
              <section
                aria-label="Runbook checklist steps"
                className="relative rounded-[4px] border border-rule bg-card"
              >
                <BlueprintMark className="-top-1.5 -left-1.5" />
                <BlueprintMark className="-top-1.5 -right-1.5" />
                <BlueprintMark className="-bottom-1.5 -left-1.5" />
                <BlueprintMark className="-right-1.5 -bottom-1.5" />

                <div className="flex items-center justify-between border-b border-rule px-4 py-3">
                  <h3 className="font-cond text-sm font-bold text-neutral-950">
                    Runbook checklist ({checklist.steps.length})
                  </h3>
                  <span className="font-mono text-meta text-neutral-500">
                    Verification ≠ Attestation
                  </span>
                </div>

                {/* Desktop Table */}
                <div className="hidden overflow-x-auto sm:block">
                  <table className="w-full border-collapse text-left text-note">
                    <thead>
                      <tr className="border-b border-rule bg-neutral-50/70 font-mono text-meta font-medium text-neutral-500">
                        <th className="w-10 px-4 py-2.5">#</th>
                        <th className="px-3 py-2.5">Step</th>
                        <th className="px-3 py-2.5">Verification</th>
                        <th className="px-4 py-2.5">Attestation</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-rule">
                      {checklist.steps.map((step) => {
                        const isSelected = selectedStep?.stepId === step.stepId
                        return (
                          <tr
                            key={step.stepId}
                            onClick={() => setSelectedStepId(step.stepId)}
                            className={cn(
                              "cursor-pointer transition-colors",
                              isSelected
                                ? "bg-primary/[0.08] shadow-[inset_3px_0_0_0_var(--color-primary)]"
                                : "hover:bg-neutral-50"
                            )}
                          >
                            <td className="px-4 py-3 font-mono font-semibold text-neutral-700">
                              {step.order}
                            </td>
                            <td className="px-3 py-3">
                              <div className="flex items-center gap-2">
                                <span className="font-semibold text-neutral-950">{step.title}</span>
                                {step.hasStaleEvidence ? (
                                  <span className="rounded-[4px] border border-status-degraded-line bg-status-degraded-fill px-1.5 py-0.5 font-mono text-meta text-status-degraded-text">
                                    Stale proof
                                  </span>
                                ) : null}
                              </div>
                            </td>
                            <td className="px-3 py-3">
                              <div className="flex items-start gap-2">
                                <VerificationIcon state={step.verificationState} />
                                <div className="min-w-0">
                                  <p className="font-medium text-neutral-900">{verificationLabel(step)}</p>
                                  {step.blockedReason ? (
                                    <p className="text-meta text-neutral-600">{step.blockedReason}</p>
                                  ) : null}
                                </div>
                              </div>
                            </td>
                            <td className="px-4 py-3">
                              <AttestationBadge step={step} />
                            </td>
                          </tr>
                        )
                      })}
                    </tbody>
                  </table>
                </div>

                {/* Mobile 390px Stacked Cards */}
                <div className="divide-y divide-rule sm:hidden">
                  {checklist.steps.map((step) => {
                    const isSelected = selectedStep?.stepId === step.stepId
                    return (
                      <button
                        key={step.stepId}
                        type="button"
                        onClick={() => setSelectedStepId(step.stepId)}
                        className={cn(
                          "flex w-full cursor-pointer flex-col gap-1.5 px-4 py-3 text-left transition-colors",
                          isSelected
                            ? "bg-primary/[0.08] shadow-[inset_3px_0_0_0_var(--color-primary)]"
                            : "hover:bg-neutral-50"
                        )}
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-sm font-semibold text-neutral-950">
                            <span className="mr-1.5 font-mono text-note text-neutral-500">#{step.order}</span>
                            {step.title}
                          </span>
                          {step.hasStaleEvidence ? (
                            <span className="rounded-[4px] border border-status-degraded-line bg-status-degraded-fill px-1.5 py-0.5 font-mono text-meta text-status-degraded-text">
                              Stale
                            </span>
                          ) : null}
                        </div>
                        <div className="flex flex-wrap items-center justify-between gap-2 text-note">
                          <span className="inline-flex items-center gap-1.5 font-medium text-neutral-900">
                            <VerificationIcon state={step.verificationState} />
                            {verificationLabel(step)}
                          </span>
                          <AttestationBadge step={step} />
                        </div>
                        {step.blockedReason ? (
                          <p className="text-meta text-status-failed-text">{step.blockedReason}</p>
                        ) : null}
                      </button>
                    )
                  })}
                </div>
              </section>

              {/* Bounded Diagnostic Read Output */}
              {diagnosticResult ? (
                <section
                  aria-label="Bounded diagnostic read results"
                  className="rounded-[4px] border border-steel-300 bg-card p-4"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <h3 className="font-cond text-note font-bold text-steel-900">
                      Bounded diagnostic read (rev {diagnosticResult.observedRevision || "—"})
                    </h3>
                    <span className="font-mono text-meta text-neutral-500">
                      Read-only host query · explicitly attach to record
                    </span>
                  </div>
                  <p className="mt-1 text-note text-neutral-700">{diagnosticResult.summary}</p>
                  {diagnosticResult.candidates.length === 0 ? (
                    <p className="mt-2 text-note text-neutral-500">
                      No active investigator findings emitted for the target resource.
                    </p>
                  ) : (
                    <ul className="mt-2.5 divide-y divide-rule border-t border-rule">
                      {diagnosticResult.candidates.map((cand) => (
                        <li
                          key={cand.evidenceId}
                          className="flex flex-col gap-2 py-2 text-note sm:flex-row sm:items-center sm:justify-between"
                        >
                          <div className="min-w-0">
                            <span className="font-mono text-meta font-semibold text-steel-700">
                              {cand.source}
                            </span>
                            <p className="text-neutral-900">{cand.summary}</p>
                          </div>
                          <button
                            type="button"
                            disabled={saving}
                            onClick={() => void handleAttachCandidateEvidence(cand)}
                            className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 rounded-[4px] border border-rule bg-neutral-50 px-2.5 text-meta font-medium text-neutral-800 hover:bg-neutral-100"
                          >
                            <Paperclip className="size-3" aria-hidden="true" />
                            Attach to step
                          </button>
                        </li>
                      ))}
                    </ul>
                  )}
                </section>
              ) : null}

              {/* Scope Honesty Footnote */}
              <p className="flex items-start gap-2 text-note text-neutral-500">
                <Info className="mt-0.5 size-3.5 shrink-0 text-neutral-400" aria-hidden="true" />
                <span>{checklist.scopeNotice}</span>
              </p>
            </div>

            {/* Right Column: Selected-Step Evidence Rail matching F19U */}
            {selectedStep ? (
              <aside
                aria-label="Selected step evidence rail"
                className="relative rounded-[4px] border border-rule bg-card p-4"
              >
                <BlueprintMark className="-top-1.5 -left-1.5" />
                <BlueprintMark className="-top-1.5 -right-1.5" />
                <BlueprintMark className="-bottom-1.5 -left-1.5" />
                <BlueprintMark className="-right-1.5 -bottom-1.5" />

                <div className="flex items-start gap-2.5 border-b border-rule pb-3">
                  <ListChecks className="mt-0.5 size-5 shrink-0 text-steel-600" aria-hidden="true" />
                  <div className="min-w-0">
                    <h3 className="font-cond text-lg leading-tight font-bold text-neutral-950">
                      {selectedStep.title}
                    </h3>
                    <p className="text-note text-neutral-500">
                      Step {selectedStep.order} of {checklist.steps.length} · Evidence
                    </p>
                  </div>
                </div>

                {/* Primary Attached Evidence Metadata */}
                {primaryEvidence ? (
                  <div className="mt-3 space-y-3">
                    <dl className="space-y-1.5 text-note">
                      <div className="grid grid-cols-[88px_minmax(0,1fr)] gap-2">
                        <dt className="text-neutral-500">Source</dt>
                        <dd className="font-mono text-neutral-950">{primaryEvidence.source}</dd>
                      </div>
                      <div className="grid grid-cols-[88px_minmax(0,1fr)] gap-2">
                        <dt className="text-neutral-500">Window</dt>
                        <dd className="font-mono text-neutral-900">{primaryEvidence.window || "current"}</dd>
                      </div>
                      <div className="grid grid-cols-[88px_minmax(0,1fr)] gap-2">
                        <dt className="text-neutral-500">Revision</dt>
                        <dd className="font-mono text-neutral-900">{primaryEvidence.revision || "—"}</dd>
                      </div>
                      <div className="grid grid-cols-[88px_minmax(0,1fr)] gap-2">
                        <dt className="text-neutral-500">Captured</dt>
                        <dd className="font-mono text-meta text-neutral-700">
                          {formatUtcFull(primaryEvidence.capturedAtUnixMs)}
                        </dd>
                      </div>
                      {primaryEvidence.evidenceId ? (
                        <div className="grid grid-cols-[88px_minmax(0,1fr)] items-center gap-2">
                          <dt className="text-neutral-500">Proof ID</dt>
                          <dd className="min-w-0">
                            <CopyField value={primaryEvidence.evidenceId} label="Evidence ID" />
                          </dd>
                        </div>
                      ) : null}
                    </dl>

                    {primaryEvidence.stale ? (
                      <div className="rounded-[4px] border border-status-degraded-line bg-status-degraded-fill p-2.5 text-meta text-status-degraded-text">
                        <p className="font-semibold">Recorded proof is stale</p>
                        <p className="mt-0.5">{primaryEvidence.staleReason}</p>
                      </div>
                    ) : null}

                    {/* COHORT COMPARISON cards matching F19U */}
                    {primaryEvidence.cohortMetrics.length > 0 ? (
                      <div className="border-t border-rule pt-3">
                        <h4 className="text-meta font-semibold text-neutral-600">
                          Cohort comparison
                        </h4>
                        <div className="mt-2 rounded-[4px] border border-rule bg-neutral-50/70 p-2.5">
                          <p className="mb-2 font-mono text-meta text-neutral-500">Schematic</p>
                          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                            {primaryEvidence.cohortMetrics.map((m, idx) => (
                              <div
                                key={idx}
                                className="rounded-[4px] border border-steel-300 bg-card px-2.5 py-2 text-center"
                              >
                                <p className="text-meta leading-snug text-neutral-700">
                                  {formatNumber(m.failures)} failures / {formatNumber(m.requests)} requests =
                                </p>
                                <p className="mt-1 font-mono text-base font-bold text-neutral-950">
                                  {m.errorPercent.toFixed(1)}%
                                </p>
                              </div>
                            ))}
                          </div>
                        </div>
                      </div>
                    ) : (
                      <div className="rounded-[4px] border border-rule bg-neutral-50 p-2.5 text-note text-neutral-800">
                        {primaryEvidence.summary}
                      </div>
                    )}
                  </div>
                ) : (
                  <p className="mt-3 rounded-[4px] border border-dashed border-rule bg-neutral-50/60 px-3 py-3 text-note text-neutral-500">
                    No evidence attached to this step yet. Use <strong>Attach evidence</strong> or{" "}
                    <strong>Inspect evidence</strong> to record observed proof.
                  </p>
                )}

                {/* VERIFICATION (Observed Condition — Separate State 1) */}
                <div className="mt-4 border-t border-rule pt-3">
                  <h4 className="text-meta font-semibold text-neutral-600">
                    Verification
                  </h4>
                  <div className="mt-2 flex items-center gap-2 text-note font-medium text-neutral-950">
                    <VerificationIcon state={selectedStep.verificationState} />
                    <span>{verificationLabel(selectedStep)}</span>
                  </div>
                  {selectedStep.observedCondition ? (
                    <p className="mt-1 text-meta text-neutral-600">{selectedStep.observedCondition}</p>
                  ) : null}
                  {selectedStep.verificationBlocked ? (
                    <p className="mt-2 rounded-[4px] border border-status-failed-line bg-status-failed-fill px-2.5 py-1.5 text-meta text-status-failed-text">
                      Blocked: {selectedStep.blockedReason || "Owner approval required"}. Approval cannot be bypassed from the checklist.
                    </p>
                  ) : (
                    <div className="mt-2 flex flex-wrap gap-1.5">
                      <button
                        type="button"
                        disabled={saving || selectedStep.verificationState === RunbookStepVerificationState.IN_PROGRESS}
                        onClick={() => void handleUpdateVerification(RunbookStepVerificationState.IN_PROGRESS)}
                        className="h-7 cursor-pointer rounded-[4px] border border-rule bg-neutral-50 px-2 text-meta font-medium text-neutral-800 hover:bg-neutral-100 disabled:opacity-50"
                      >
                        Mark in progress
                      </button>
                      <button
                        type="button"
                        disabled={saving || selectedStep.verificationState === RunbookStepVerificationState.VERIFIED}
                        onClick={() => void handleUpdateVerification(RunbookStepVerificationState.VERIFIED)}
                        className="h-7 cursor-pointer rounded-[4px] border border-status-healthy-line bg-status-healthy-fill px-2 text-meta font-medium text-status-healthy-text hover:bg-status-healthy-fill disabled:opacity-50"
                      >
                        Mark verified
                      </button>
                    </div>
                  )}
                </div>

                {/* OPERATOR ATTESTATION (Distinct Human State 2) */}
                <div className="mt-4 border-t border-rule pt-3">
                  <h4 className="text-meta font-semibold text-neutral-600">
                    Operator attestation
                  </h4>
                  <div className="mt-2 text-note">
                    <AttestationBadge step={selectedStep} />
                  </div>
                  {selectedStep.attestationNote ? (
                    <p className="mt-1 text-meta text-neutral-600">{selectedStep.attestationNote}</p>
                  ) : null}
                  {selectedStep.attestationState !== RunbookStepAttestationState.ATTESTED ? (
                    <div className="mt-2 flex gap-1.5">
                      <input
                        type="text"
                        aria-label="Attestation note"
                        value={attestNote}
                        onChange={(e) => setAttestNote(e.target.value)}
                        placeholder="Optional verification note"
                        className="h-7 min-w-0 flex-1 rounded-[4px] border border-rule bg-card px-2 text-meta"
                      />
                      <button
                        type="button"
                        disabled={saving}
                        onClick={() => void handleRecordAttestation()}
                        className="h-7 shrink-0 cursor-pointer rounded-[4px] border border-rule bg-neutral-50 px-2.5 text-meta font-medium text-neutral-800 hover:bg-neutral-100 disabled:opacity-50"
                      >
                        Attest
                      </button>
                    </div>
                  ) : null}
                </div>

                {/* EXECUTED ACTION (Distinct Third State 3 — Links Only) */}
                <div className="mt-4 border-t border-rule pt-3">
                  <h4 className="text-meta font-semibold text-neutral-600">
                    Operational action
                  </h4>
                  <p className="mt-1.5 text-note text-neutral-700">
                    {actionStateLabel(selectedStep.actionState)}
                  </p>
                  {selectedStep.actionSummary ? (
                    <p className="mt-0.5 text-meta text-neutral-500">{selectedStep.actionSummary}</p>
                  ) : null}
                </div>
              </aside>
            ) : null}
          </div>
        </>
      )}
    </div>
  )
}
