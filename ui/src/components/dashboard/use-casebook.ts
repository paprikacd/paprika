"use client"

import { createPromiseClient, type PromiseClient } from "@connectrpc/connect"
import { useEffect, useMemo, useState } from "react"

import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import {
  CasebookNote,
  CasebookNoteKind,
  CompareCasebookWithCurrentRequest,
  CreateInvestigationCasebookRequest,
  GetInvestigationCasebookRequest,
  ListInvestigationCasebooksRequest,
  SaveInvestigationCasebookNotesRequest,
  type CasebookDetail,
  type CasebookEvidenceItem,
  type CasebookSummary,
  type CompareCasebookWithCurrentResponse,
} from "@/gen/paprika/v1/api_pb"
import { createTransport } from "@/lib/transport"

export type CasebookClient = Pick<
  PromiseClient<typeof PaprikaService>,
  | "listInvestigationCasebooks"
  | "getInvestigationCasebook"
  | "createInvestigationCasebook"
  | "saveInvestigationCasebookNotes"
  | "compareCasebookWithCurrent"
>

export interface InvestigationCasebookProps {
  namespace: string
  application: string
  project?: string
  client?: CasebookClient
}

/** One case at a time: what was captured, and the story and notes that may still change. */
export function useCasebook({
  namespace,
  application,
  project = "default",
  client,
}: InvestigationCasebookProps) {
  const resolved = useMemo(
    () => client ?? createPromiseClient(PaprikaService, createTransport()),
    [client]
  )

  const [summaries, setSummaries] = useState<CasebookSummary[]>([])
  const [activeCaseId, setActiveCaseId] = useState<string>("")
  const [detail, setDetail] = useState<CasebookDetail | null>(null)
  const [selectedEvidenceId, setSelectedEvidenceId] = useState<string>("")
  const [loading, setLoading] = useState<boolean>(true)
  const [error, setError] = useState<string | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)
  const [saving, setSaving] = useState<boolean>(false)

  // Separate live comparison state (never overwrites saved capture)
  const [comparing, setComparing] = useState<boolean>(false)
  const [comparison, setComparison] =
    useState<CompareCasebookWithCurrentResponse | null>(null)

  // Editable narrative + note composer state
  const [editingNarrative, setEditingNarrative] = useState<boolean>(false)
  const [narrativeDraft, setNarrativeDraft] = useState<string>("")
  const [showAddNote, setShowAddNote] = useState<boolean>(false)
  const [newNoteKind, setNewNoteKind] = useState<CasebookNoteKind>(
    CasebookNoteKind.OBSERVATION
  )
  const [newNoteBody, setNewNoteBody] = useState<string>("")

  // New capture drawer state
  const [showCaptureForm, setShowCaptureForm] = useState<boolean>(false)
  const [captureTitle, setCaptureTitle] = useState<string>(
    `What happened to ${application}`
  )
  const [captureNarrative, setCaptureNarrative] = useState<string>("")
  const [captureWindowMins, setCaptureWindowMins] = useState<string>("12")

  useEffect(() => {
    let cancelled = false
    async function hydrate() {
      try {
        const listRes = await resolved.listInvestigationCasebooks(
          new ListInvestigationCasebooksRequest({
            namespace,
            application,
            project,
          })
        )
        if (cancelled) return
        const items = listRes.casebooks ?? []
        setSummaries(items)
        if (items.length === 0) {
          setDetail(null)
          setActiveCaseId("")
          setLoading(false)
          return
        }
        const firstId = items[0].caseId
        setActiveCaseId(firstId)
        const getRes = await resolved.getInvestigationCasebook(
          new GetInvestigationCasebookRequest({
            namespace,
            application,
            project,
            caseId: firstId,
          })
        )
        if (cancelled) return
        const cb = getRes.casebook ?? null
        setDetail(cb)
        setSelectedEvidenceId(
          cb?.selectedEvidenceId || cb?.capture?.items?.[0]?.evidenceId || ""
        )
        setNarrativeDraft(cb?.narrative || "")
        setError(null)
      } catch (err) {
        if (!cancelled) {
          setError(
            err instanceof Error ? err.message : "The casebook could not be read."
          )
        }
      } finally {
        if (!cancelled) setLoading(false)
      }
    }
    void hydrate()
    return () => {
      cancelled = true
    }
  }, [resolved, namespace, application, project])

  const openCase = async (caseId: string) => {
    setActiveCaseId(caseId)
    setComparison(null)
    setActionError(null)
    setEditingNarrative(false)
    try {
      const res = await resolved.getInvestigationCasebook(
        new GetInvestigationCasebookRequest({
          namespace,
          application,
          project,
          caseId,
        })
      )
      const cb = res.casebook ?? null
      setDetail(cb)
      setSelectedEvidenceId(
        cb?.selectedEvidenceId || cb?.capture?.items?.[0]?.evidenceId || ""
      )
      setNarrativeDraft(cb?.narrative || "")
    } catch (err) {
      setActionError(
        err instanceof Error ? err.message : "That case could not be opened."
      )
    }
  }

  const handleCaptureSnapshot = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setActionError(null)
    try {
      const mins = Math.max(1, Number(captureWindowMins) || 12)
      const endMs = Date.now()
      const startMs = endMs - mins * 60 * 1000
      const res = await resolved.createInvestigationCasebook(
        new CreateInvestigationCasebookRequest({
          namespace,
          application,
          project,
          title: captureTitle.trim() || `What happened to ${application}`,
          narrative: captureNarrative.trim(),
          windowStartUnixMs: BigInt(startMs),
          windowEndExclusiveUnixMs: BigInt(endMs),
        })
      )
      const created = res.casebook
      if (created) {
        setDetail(created)
        setActiveCaseId(created.caseId)
        setSelectedEvidenceId(
          created.selectedEvidenceId ||
            created.capture?.items?.[0]?.evidenceId ||
            ""
        )
        setNarrativeDraft(created.narrative)
        setShowCaptureForm(false)
        setComparison(null)
        const listRes = await resolved.listInvestigationCasebooks(
          new ListInvestigationCasebooksRequest({
            namespace,
            application,
            project,
          })
        )
        setSummaries(listRes.casebooks ?? [])
      }
    } catch (err) {
      setActionError(
        err instanceof Error ? err.message : "Nothing was captured."
      )
    } finally {
      setSaving(false)
    }
  }

  const persistMutableNotes = async (
    nextNarrative: string,
    nextNotes: CasebookNote[],
    nextSelectedEvId: string
  ) => {
    if (!detail) return
    setSaving(true)
    setActionError(null)
    try {
      const res = await resolved.saveInvestigationCasebookNotes(
        new SaveInvestigationCasebookNotesRequest({
          namespace: detail.namespace,
          application: detail.application,
          project: detail.project,
          caseId: detail.caseId,
          title: detail.title,
          narrative: nextNarrative,
          selectedEvidenceId: nextSelectedEvId,
          notes: nextNotes,
          expectedRevision: detail.revision,
        })
      )
      if (res.casebook) {
        setDetail(res.casebook)
        setNarrativeDraft(res.casebook.narrative)
      }
    } catch (err) {
      setActionError(
        err instanceof Error ? err.message : "The change was not saved."
      )
    } finally {
      setSaving(false)
    }
  }

  const handleAddNote = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!detail || !newNoteBody.trim()) return
    const nextNotes = [
      ...detail.notes,
      new CasebookNote({
        kind: newNoteKind,
        body: newNoteBody.trim(),
        linkedEvidenceId: selectedEvidenceId,
      }),
    ]
    await persistMutableNotes(detail.narrative, nextNotes, selectedEvidenceId)
    setNewNoteBody("")
    setShowAddNote(false)
  }

  const handleDeleteNote = async (noteId: string) => {
    if (!detail) return
    const nextNotes = detail.notes.filter((n) => n.noteId !== noteId)
    await persistMutableNotes(detail.narrative, nextNotes, selectedEvidenceId)
  }

  const handleSaveNarrative = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!detail) return
    await persistMutableNotes(narrativeDraft, [...detail.notes], selectedEvidenceId)
    setEditingNarrative(false)
  }

  const handleCompareWithCurrent = async () => {
    if (!detail) return
    setComparing(true)
    setActionError(null)
    try {
      const res = await resolved.compareCasebookWithCurrent(
        new CompareCasebookWithCurrentRequest({
          namespace: detail.namespace,
          application: detail.application,
          project: detail.project,
          caseId: detail.caseId,
        })
      )
      setComparison(res)
    } catch (err) {
      setActionError(
        err instanceof Error ? err.message : "It could not be compared with now."
      )
    } finally {
      setComparing(false)
    }
  }

  const capture = detail?.capture
  const manifest = capture?.manifest
  const evidenceItems = capture?.items ?? []
  const selectedItem: CasebookEvidenceItem | undefined =
    evidenceItems.find((it) => it.evidenceId === selectedEvidenceId) ??
    evidenceItems[0]

  return {
    summaries,
    activeCaseId,
    detail,
    capture,
    manifest,
    evidenceItems,
    selectedItem,
    setSelectedEvidenceId,
    loading,
    error,
    actionError,
    saving,
    comparing,
    comparison,
    setComparison,
    editingNarrative,
    setEditingNarrative,
    narrativeDraft,
    setNarrativeDraft,
    showAddNote,
    setShowAddNote,
    newNoteKind,
    setNewNoteKind,
    newNoteBody,
    setNewNoteBody,
    showCaptureForm,
    setShowCaptureForm,
    captureTitle,
    setCaptureTitle,
    captureNarrative,
    setCaptureNarrative,
    captureWindowMins,
    setCaptureWindowMins,
    openCase,
    handleCaptureSnapshot,
    handleAddNote,
    handleDeleteNote,
    handleSaveNarrative,
    handleCompareWithCurrent,
    /** Written by a newer Paprika: it can be read, not changed. */
    readOnly: Boolean(detail?.schemaIncompatible),
  }
}

export type CasebookState = ReturnType<typeof useCasebook>
