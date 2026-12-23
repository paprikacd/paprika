"use client"

import { createPromiseClient } from "@connectrpc/connect"
import { useEffect, useMemo, useState } from "react"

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

export interface RunbookEvidenceChecklistProps {
  namespace: string
  application: string
  project?: string
  liveRevision?: string
  client?: RunbookChecklistClient
}

/** A checklist, the step you are on, and everything that can be written into it. */
export function useRunbookChecklist({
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
  const [newTitle, setNewTitle] = useState("When a deploy goes wrong")
  const [newStepsText, setNewStepsText] = useState(
    "Confirm impact\nFind the release\nCompare releases\nEvaluate rollback\nConfirm recovery"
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
          setError(err instanceof Error ? err.message : "The checklists could not be read.")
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
      setError(err instanceof Error ? err.message : "That checklist could not be read.")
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
      setError(err instanceof Error ? err.message : "The change was not saved.")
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
        setNotice(`${res.checklist.title} is ready.`)
        const listRes = await api
          .listRunbookChecklists({ namespace, application, project })
          .catch(() => null)
        if (listRes?.checklists) setSummaries(listRes.checklists)
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "The checklist was not made.")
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
    await persistChecklistSteps(nextSteps, `Evidence added to step ${selectedStep.order}.`)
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
    await persistChecklistSteps(nextSteps, `Evidence from ${candidate.source} added to step ${selectedStep.order}.`)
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
    await persistChecklistSteps(nextSteps, `Step ${selectedStep.order} is saved.`)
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
      `You signed step ${selectedStep.order}. Its check stays as it was.`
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
      setError(err instanceof Error ? err.message : "What is running could not be looked at.")
    } finally {
      setDiagnosing(false)
    }
  }

  const existingResourceHref =
    selectedStep?.actionResourceUrl ||
    selectedStep?.evidence?.[0]?.resourceUrl ||
    `/dashboard/application/?namespace=${encodeURIComponent(namespace)}&name=${encodeURIComponent(application)}&tab=resources`

  return {
    summaries,
    checklist,
    selectedStep,
    setSelectedStepId,
    loading,
    saving,
    diagnosing,
    error,
    notice,
    attachOpen,
    setAttachOpen,
    evidenceDraft: { source: evSource, window: evWindow, summary: evSummary, detail: evDetail },
    setEvidenceDraft: { source: setEvSource, window: setEvWindow, summary: setEvSummary, detail: setEvDetail },
    attestNote,
    setAttestNote,
    diagnosticResult,
    createOpen,
    setCreateOpen,
    newTitle,
    setNewTitle,
    newStepsText,
    setNewStepsText,
    loadChecklistById,
    handleCreateChecklist,
    handleAttachManualEvidence,
    handleAttachCandidateEvidence,
    handleUpdateVerification,
    handleRecordAttestation,
    handleDiagnosticRead,
    existingResourceHref,
  }
}

export type RunbookChecklistState = ReturnType<typeof useRunbookChecklist>
