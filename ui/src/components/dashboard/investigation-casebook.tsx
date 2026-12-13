"use client"

import { createPromiseClient, type PromiseClient } from "@connectrpc/connect"
import {
  AlertTriangle,
  BarChart3,
  Camera,
  CheckCircle2,
  CheckSquare,
  Circle,
  Clock,
  Database,
  ExternalLink,
  FileText,
  GitBranch,
  Lightbulb,
  Lock,
  Plus,
  Search,
  Trash2,
} from "lucide-react"
import { useEffect, useMemo, useRef, useState } from "react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { StatusPill } from "@/components/ui/status-chip"
import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import {
  CasebookCaptureState,
  CasebookEvidenceKind,
  CasebookNote,
  CasebookNoteKind,
  CasebookSignalState,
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
import { cn } from "@/lib/utils"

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

function formatHHMM(unixMs: bigint | number | undefined): string {
  const n = Number(unixMs ?? 0)
  if (!Number.isFinite(n) || n <= 0) return "—"
  const d = new Date(n)
  const hh = String(d.getUTCHours()).padStart(2, "0")
  const mm = String(d.getUTCMinutes()).padStart(2, "0")
  return `${hh}:${mm}`
}

function formatWindowUTC(
  startMs: bigint | number | undefined,
  endMs: bigint | number | undefined
): string {
  const s = formatHHMM(startMs)
  const e = formatHHMM(endMs)
  if (s === "—" && e === "—") return "—"
  return `[${s}, ${e}) UTC`
}

function captureStateTone(
  state: CasebookCaptureState | undefined
): "healthy" | "degraded" | "failed" | "unknown" {
  switch (state) {
    case CasebookCaptureState.COMPLETE:
      return "healthy"
    case CasebookCaptureState.PARTIAL:
      return "degraded"
    case CasebookCaptureState.INCOMPATIBLE:
    case CasebookCaptureState.DEGRADED:
      return "failed"
    default:
      return "unknown"
  }
}

function evidenceKindMeta(kind: CasebookEvidenceKind): {
  label: string
  icon: typeof BarChart3
} {
  switch (kind) {
    case CasebookEvidenceKind.METRIC_OBSERVATION:
      return { label: "Metric observation", icon: BarChart3 }
    case CasebookEvidenceKind.TRACE:
      return { label: "Trace", icon: GitBranch }
    case CasebookEvidenceKind.LOG:
      return { label: "Log", icon: FileText }
    case CasebookEvidenceKind.EVENT:
      return { label: "Event", icon: Clock }
    case CasebookEvidenceKind.FINDING:
    default:
      return { label: "Finding", icon: Search }
  }
}

function noteKindMeta(kind: CasebookNoteKind): {
  label: string
  badgeClass: string
  icon: typeof FileText
} {
  switch (kind) {
    case CasebookNoteKind.CANDIDATE_EXPLANATION:
      return {
        label: "Candidate explanation",
        badgeClass:
          "border-status-degraded-line/60 bg-status-degraded-fill text-status-degraded-text",
        icon: Lightbulb,
      }
    case CasebookNoteKind.NEXT_ACTION:
      return {
        label: "Next action",
        badgeClass: "border-rule-strong bg-inset text-neutral-800",
        icon: CheckSquare,
      }
    case CasebookNoteKind.OBSERVATION:
    default:
      return {
        label: "Observation",
        badgeClass: "border-primary/35 bg-primary/10 text-primary",
        icon: FileText,
      }
  }
}

function SchematicServiceContext({
  application,
  nodes,
}: {
  application: string
  nodes: readonly string[]
}) {
  const root = nodes[0] || application || "service"
  const children =
    nodes.length > 1
      ? nodes.slice(1, 3)
      : [`${root}-api`, `${root}-worker`]

  return (
    <div className="border border-rule bg-card">
      <div className="border-b border-rule px-3.5 py-2">
        <span className="font-mono text-kicker font-semibold tracking-[0.14em] text-neutral-800 uppercase">
          Schematic service context
        </span>
      </div>
      <div className="p-3">
        <svg
          viewBox="0 0 320 120"
          role="img"
          aria-label={`Illustrative schematic service context for ${root}`}
          className="block h-auto w-full border border-rule-soft bg-inset/40"
        >
          <text
            x="10"
            y="18"
            fontSize="10"
            fill="#64748B"
            fontFamily="ui-sans-serif, system-ui, sans-serif"
          >
            Schematic
          </text>

          {/* Root service box */}
          <rect
            x="100"
            y="14"
            width="120"
            height="30"
            rx="4"
            fill="#EDF2F7"
            stroke="#94A3B8"
            strokeWidth="1.2"
          />
          <text
            x="160"
            y="33"
            textAnchor="middle"
            fontSize="11"
            fontWeight="600"
            fill="#1E293B"
            fontFamily="ui-monospace, SFMono-Regular, monospace"
          >
            {root.slice(0, 16)}
          </text>

          {/* Connector lines */}
          <line x1="160" y1="44" x2="160" y2="62" stroke="#64748B" strokeWidth="1.2" />
          <line x1="84" y1="62" x2="236" y2="62" stroke="#64748B" strokeWidth="1.2" />
          <line x1="84" y1="62" x2="84" y2="76" stroke="#64748B" strokeWidth="1.2" />
          <line x1="236" y1="62" x2="236" y2="76" stroke="#64748B" strokeWidth="1.2" />

          {/* Child service boxes */}
          {children.map((child, idx) => {
            const x = idx === 0 ? 18 : 170
            return (
              <g key={child}>
                <rect
                  x={x}
                  y="76"
                  width="132"
                  height="30"
                  rx="4"
                  fill="#F8FAFC"
                  stroke="#94A3B8"
                  strokeWidth="1.2"
                />
                <text
                  x={x + 66}
                  y="95"
                  textAnchor="middle"
                  fontSize="10.5"
                  fontWeight="500"
                  fill="#1E293B"
                  fontFamily="ui-monospace, SFMono-Regular, monospace"
                >
                  {child.slice(0, 18)}
                </text>
              </g>
            )
          })}
        </svg>
        <p className="mt-2 text-kicker text-neutral-600">
          Illustrative service context only. Topology is not part of this saved
          capture.
        </p>
      </div>
    </div>
  )
}

export function InvestigationCasebook({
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
    `${application} release investigation`
  )
  const [captureNarrative, setCaptureNarrative] = useState<string>("")
  const [captureWindowMins, setCaptureWindowMins] = useState<string>("12")

  const inspectorRef = useRef<HTMLDivElement | null>(null)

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
            err instanceof Error ? err.message : "Failed to load casebooks"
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
        err instanceof Error ? err.message : "Failed to reopen saved casebook"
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
          title: captureTitle.trim() || `${application} investigation`,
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
        err instanceof Error ? err.message : "Failed to capture snapshot"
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
        err instanceof Error ? err.message : "Failed to save casebook notes"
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
        err instanceof Error ? err.message : "Failed to compare with current"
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

  const isReadOnlySchema = Boolean(detail?.schemaIncompatible)

  return (
    <Blueprint>
      <BoardHeader
        index="CB"
        title="Saved investigation casebook"
        meta={`${namespace}/${application} · immutable captures`}
      />

      <div className="px-3.5 py-3">
        {/* Top bar: status pill, case selector, Compare with current & Open observation */}
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-rule pb-3">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            {capture ? (
              <span className="inline-flex items-center gap-1.5">
                <Database className="size-3.5 text-degraded" />
                <StatusPill
                  tone={captureStateTone(capture.captureState)}
                  label={capture.statusLabel || "Saved snapshot"}
                />
              </span>
            ) : null}
            {summaries.length > 1 ? (
              <label className="inline-flex items-center gap-1.5 font-mono text-kicker text-neutral-600">
                <span>Case</span>
                <select
                  aria-label="Select saved casebook"
                  value={activeCaseId}
                  onChange={(e) => void openCase(e.target.value)}
                  className="border border-rule-strong bg-white px-2 py-1 font-mono text-meta text-foreground"
                >
                  {summaries.map((s) => (
                    <option key={s.caseId} value={s.caseId}>
                      {s.title} (rev {s.revision})
                    </option>
                  ))}
                </select>
              </label>
            ) : null}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {detail ? (
              <>
                <button
                  type="button"
                  onClick={() => void handleCompareWithCurrent()}
                  disabled={comparing}
                  className="inline-flex items-center gap-1.5 border border-primary bg-primary px-3 py-1.5 font-mono text-meta font-medium text-white transition-colors hover:bg-primary/90 disabled:opacity-60"
                >
                  <Search className="size-3.5" />
                  {comparing ? "Comparing…" : "Compare with current"}
                </button>
                <button
                  type="button"
                  onClick={() =>
                    inspectorRef.current?.scrollIntoView({ behavior: "smooth" })
                  }
                  className="inline-flex items-center gap-1.5 border border-rule-strong bg-card px-3 py-1.5 font-mono text-meta font-medium text-neutral-800 transition-colors hover:bg-inset"
                >
                  <ExternalLink className="size-3.5" />
                  Open observation
                </button>
              </>
            ) : null}
            <button
              type="button"
              onClick={() => setShowCaptureForm((v) => !v)}
              aria-expanded={showCaptureForm}
              className="inline-flex items-center gap-1.5 border border-rule-strong bg-card px-3 py-1.5 font-mono text-meta font-medium text-neutral-800 transition-colors hover:bg-inset"
            >
              <Camera className="size-3.5" />
              Capture snapshot
            </button>
          </div>
        </div>

        {/* Capture snapshot form */}
        {showCaptureForm ? (
          <form
            onSubmit={handleCaptureSnapshot}
            aria-label="Capture immutable evidence snapshot"
            className="mt-3 grid grid-cols-1 gap-2.5 border border-rule bg-inset/60 p-3 sm:grid-cols-12"
          >
            <label className="flex flex-col gap-1 font-mono text-kicker text-neutral-700 sm:col-span-5">
              <span>Case title</span>
              <input
                type="text"
                required
                value={captureTitle}
                onChange={(e) => setCaptureTitle(e.target.value)}
                className="border border-rule-strong bg-white px-2 py-1 font-mono text-meta text-foreground"
              />
            </label>
            <label className="flex flex-col gap-1 font-mono text-kicker text-neutral-700 sm:col-span-5">
              <span>Initial narrative (editable)</span>
              <input
                type="text"
                value={captureNarrative}
                onChange={(e) => setCaptureNarrative(e.target.value)}
                placeholder="Context for follow-up analysis…"
                className="border border-rule-strong bg-white px-2 py-1 font-mono text-meta text-foreground"
              />
            </label>
            <div className="flex items-end gap-2 sm:col-span-2">
              <label className="flex min-w-0 flex-1 flex-col gap-1 font-mono text-kicker text-neutral-700">
                <span>Window (m)</span>
                <input
                  type="number"
                  min={1}
                  max={1440}
                  value={captureWindowMins}
                  onChange={(e) => setCaptureWindowMins(e.target.value)}
                  className="border border-rule-strong bg-white px-2 py-1 font-mono text-meta text-foreground"
                />
              </label>
              <button
                type="submit"
                disabled={saving}
                className="border border-primary bg-primary px-2.5 py-1 font-mono text-meta font-medium text-white hover:bg-primary/90 disabled:opacity-60"
              >
                Save
              </button>
            </div>
          </form>
        ) : null}

        {actionError ? (
          <div
            role="alert"
            className="mt-3 flex items-start gap-2 border border-status-failed-line bg-status-failed-fill px-3 py-2 text-note text-status-failed-text"
          >
            <AlertTriangle className="mt-0.5 size-4 shrink-0" />
            <span>{actionError}</span>
          </div>
        ) : null}

        {/* Separate Current Observation Comparison Banner (never alters saved capture) */}
        {comparison ? (
          <section
            aria-label="Current live comparison"
            className="mt-3 border border-primary/40 bg-primary/5 px-3.5 py-3"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <StatusPill tone="progressing" label="Separate current observation" />
                <span className="font-mono text-meta font-semibold text-foreground">
                  Live rev {comparison.liveRevision || "—"} vs saved{" "}
                  {comparison.savedRevision || "—"}
                </span>
              </div>
              <button
                type="button"
                onClick={() => setComparison(null)}
                className="font-mono text-kicker text-neutral-600 underline hover:text-foreground"
              >
                Dismiss comparison
              </button>
            </div>
            <p className="mt-1.5 text-note text-foreground">
              {comparison.liveSummary} ({comparison.liveFindings.length} live{" "}
              {comparison.liveFindings.length === 1 ? "finding" : "findings"})
            </p>
            <p className="mt-1 font-mono text-kicker text-neutral-700">
              {comparison.comparisonNotice}
            </p>
            <p className="mt-0.5 font-mono text-kicker text-neutral-600">
              {comparison.sharingBoundaryNotice}
            </p>
          </section>
        ) : null}

        {loading ? (
          <p role="status" className="py-6 text-reason text-muted-foreground">
            Loading saved investigation casebooks…
          </p>
        ) : error ? (
          <p role="alert" className="py-6 text-reason text-status-failed-text">
            {error}
          </p>
        ) : !detail || !capture ? (
          <div className="mt-3 border border-rule bg-inset/40 px-4 py-6 text-center">
            <p className="text-note font-semibold text-foreground">
              No saved investigation casebook for {application} yet
            </p>
            <p className="mt-1 text-note text-muted-foreground">
              Save an immutable capture of findings and telemetry bounds so this
              investigation can be reopened accurately even after live retention
              expires.
            </p>
          </div>
        ) : (
          <>
            {isReadOnlySchema ? (
              <div
                role="alert"
                className="mt-3 flex items-start gap-2 border border-status-failed-line bg-status-failed-fill px-3.5 py-2.5 text-note text-status-failed-text"
              >
                <AlertTriangle className="mt-0.5 size-4 shrink-0" />
                <span>{detail.schemaNotice}</span>
              </div>
            ) : null}

            {/* Primary 2-column F09 working surface */}
            <div className="mt-3.5 grid grid-cols-1 gap-4 lg:grid-cols-12">
              {/* Left column: Case manifest + Narrative + Editable Notes + Captured Evidence */}
              <div className="flex flex-col gap-3.5 lg:col-span-8">
                {/* CASE MANIFEST CARD */}
                <div className="border border-rule bg-card">
                  <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule px-3.5 py-2">
                    <h3 className="font-mono text-kicker font-semibold tracking-[0.14em] text-neutral-900 uppercase">
                      Case: {detail.title}
                    </h3>
                    <span className="font-mono text-kicker text-neutral-600">
                      rev {detail.revision} · {capture.captureId}
                    </span>
                  </div>

                  <div className="grid grid-cols-1 gap-4 px-3.5 py-3 sm:grid-cols-2">
                    <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1.5 text-note">
                      <dt className="font-medium text-neutral-600">Capture time</dt>
                      <dd className="font-mono tabular-nums text-foreground">
                        {formatHHMM(capture.capturedAtUnixMs)} UTC
                      </dd>

                      <dt className="font-medium text-neutral-600">
                        Observation window
                      </dt>
                      <dd className="font-mono tabular-nums text-foreground">
                        {formatWindowUTC(
                          capture.windowStartUnixMs,
                          capture.windowEndExclusiveUnixMs
                        )}
                      </dd>

                      <dt className="font-medium text-neutral-600">Status</dt>
                      <dd className="inline-flex items-center gap-1.5 font-medium text-foreground">
                        <Clock className="size-3.5 text-degraded" />
                        {capture.statusLabel}
                      </dd>
                    </dl>

                    <div>
                      <p className="font-medium text-note text-neutral-700">
                        Manifest
                      </p>
                      <ul className="mt-1.5 flex list-none flex-col gap-1.5 text-note text-foreground">
                        <li className="flex items-start gap-2">
                          <BarChart3 className="mt-0.5 size-3.5 shrink-0 text-neutral-600" />
                          <span>
                            {manifest?.metricObservations ?? 0} metric
                            observations
                            {manifest &&
                            manifest.metricTimestamps > 0 &&
                            manifest.metricSeries > 0 ? (
                              <span className="text-neutral-600">
                                {" "}
                                ({manifest.metricTimestamps} timestamps ×{" "}
                                {manifest.metricSeries} series ×{" "}
                                {Math.max(1, manifest.metricCohorts)} cohorts)
                              </span>
                            ) : null}
                          </span>
                        </li>
                        <li className="flex items-start gap-2">
                          <GitBranch className="mt-0.5 size-3.5 shrink-0 text-neutral-600" />
                          <span>
                            {manifest?.tracesState ===
                              CasebookSignalState.NOT_CAPTURED ||
                            manifest?.tracesState ===
                              CasebookSignalState.UNAVAILABLE
                              ? `Traces not captured — ${manifest?.tracesReason || "source unavailable"}`
                              : `${manifest?.traceCount ?? 0} traces`}
                          </span>
                        </li>
                        <li className="flex items-start gap-2">
                          <FileText className="mt-0.5 size-3.5 shrink-0 text-neutral-600" />
                          <span>
                            {manifest?.logsState ===
                              CasebookSignalState.CAPTURED ||
                            manifest?.logsState ===
                              CasebookSignalState.TRUNCATED
                              ? `${manifest?.logCount ?? 0} log entries captured`
                              : `Logs not captured — ${manifest?.logsReason || "source unavailable"}`}
                          </span>
                        </li>
                      </ul>
                    </div>
                  </div>
                </div>

                {/* NARRATIVE CARD (EDITABLE) */}
                <div className="border border-rule bg-card">
                  <div className="flex items-center justify-between gap-2 border-b border-rule px-3.5 py-2">
                    <span className="font-mono text-kicker font-semibold tracking-[0.14em] text-neutral-900 uppercase">
                      Narrative
                    </span>
                    {!isReadOnlySchema ? (
                      <button
                        type="button"
                        onClick={() => {
                          setNarrativeDraft(detail.narrative)
                          setEditingNarrative((v) => !v)
                        }}
                        className="font-mono text-kicker text-primary underline hover:text-primary/80"
                      >
                        {editingNarrative ? "Cancel" : "Edit narrative"}
                      </button>
                    ) : null}
                  </div>
                  <div className="px-3.5 py-3">
                    {editingNarrative ? (
                      <form
                        onSubmit={handleSaveNarrative}
                        className="flex flex-col gap-2"
                      >
                        <textarea
                          rows={3}
                          aria-label="Editable investigation narrative"
                          value={narrativeDraft}
                          onChange={(e) => setNarrativeDraft(e.target.value)}
                          className="w-full border border-rule-strong bg-white p-2 text-note text-foreground"
                        />
                        <div className="flex justify-end">
                          <button
                            type="submit"
                            disabled={saving}
                            className="border border-primary bg-primary px-3 py-1 font-mono text-meta font-medium text-white hover:bg-primary/90 disabled:opacity-60"
                          >
                            Save narrative
                          </button>
                        </div>
                      </form>
                    ) : (
                      <p className="text-note leading-relaxed text-neutral-800">
                        {detail.narrative ||
                          "No narrative added yet. Captured evidence below remains immutable regardless of narrative edits."}
                      </p>
                    )}
                  </div>
                </div>

                {/* NOTES (EDITABLE) — strictly separated note types */}
                <div className="border border-rule bg-card">
                  <div className="flex items-center justify-between gap-2 border-b border-rule px-3.5 py-2">
                    <span className="font-mono text-kicker font-semibold tracking-[0.14em] text-neutral-900 uppercase">
                      Notes (editable)
                    </span>
                    {!isReadOnlySchema ? (
                      <button
                        type="button"
                        onClick={() => setShowAddNote((v) => !v)}
                        aria-expanded={showAddNote}
                        className="inline-flex items-center gap-1 border border-rule-strong bg-white px-2.5 py-1 font-mono text-kicker font-medium text-neutral-800 hover:bg-inset"
                      >
                        <Plus className="size-3" />
                        Add note
                      </button>
                    ) : null}
                  </div>

                  {showAddNote && !isReadOnlySchema ? (
                    <form
                      onSubmit={handleAddNote}
                      aria-label="Add editable casebook note"
                      className="flex flex-col gap-2 border-b border-rule bg-inset/50 p-3 sm:flex-row sm:items-end"
                    >
                      <label className="flex flex-col gap-1 font-mono text-kicker text-neutral-700 sm:w-48">
                        <span>Note type</span>
                        <select
                          value={String(newNoteKind)}
                          onChange={(e) =>
                            setNewNoteKind(
                              Number(e.target.value) as CasebookNoteKind
                            )
                          }
                          className="border border-rule-strong bg-white px-2 py-1 font-mono text-meta text-foreground"
                        >
                          <option value={String(CasebookNoteKind.OBSERVATION)}>
                            Observation
                          </option>
                          <option
                            value={String(
                              CasebookNoteKind.CANDIDATE_EXPLANATION
                            )}
                          >
                            Candidate explanation
                          </option>
                          <option value={String(CasebookNoteKind.NEXT_ACTION)}>
                            Next action
                          </option>
                        </select>
                      </label>
                      <label className="flex flex-1 flex-col gap-1 font-mono text-kicker text-neutral-700">
                        <span>Note text</span>
                        <input
                          type="text"
                          required
                          value={newNoteBody}
                          onChange={(e) => setNewNoteBody(e.target.value)}
                          placeholder="Record observation, hypothesis, or follow-up action…"
                          className="border border-rule-strong bg-white px-2 py-1 text-note text-foreground"
                        />
                      </label>
                      <button
                        type="submit"
                        disabled={saving}
                        className="border border-primary bg-primary px-3 py-1 font-mono text-meta font-medium text-white hover:bg-primary/90 disabled:opacity-60"
                      >
                        Save note
                      </button>
                    </form>
                  ) : null}

                  {detail.notes.length === 0 ? (
                    <p className="px-3.5 py-3 text-note text-muted-foreground">
                      No notes recorded yet. Add an Observation, Candidate
                      explanation, or Next action independently of immutable
                      captured evidence.
                    </p>
                  ) : (
                    <ul className="divide-y divide-rule-soft">
                      {detail.notes.map((note) => {
                        const meta = noteKindMeta(note.kind)
                        const Icon = meta.icon
                        return (
                          <li
                            key={note.noteId}
                            className="flex flex-wrap items-start justify-between gap-2.5 px-3.5 py-2.5 sm:flex-nowrap"
                          >
                            <div className="flex min-w-0 flex-1 flex-col gap-1.5 sm:flex-row sm:items-start sm:gap-3">
                              <span
                                className={cn(
                                  "inline-flex w-fit shrink-0 items-center gap-1.5 rounded-[2px] border px-2 py-0.5 font-mono text-kicker font-medium",
                                  meta.badgeClass
                                )}
                              >
                                <Icon className="size-3" />
                                {meta.label}
                              </span>
                              <p className="min-w-0 flex-1 text-note text-neutral-800">
                                {note.body}
                              </p>
                            </div>
                            {!isReadOnlySchema ? (
                              <button
                                type="button"
                                onClick={() => void handleDeleteNote(note.noteId)}
                                aria-label={`Delete ${meta.label} note`}
                                className="shrink-0 p-1 text-neutral-400 hover:text-status-failed-text"
                              >
                                <Trash2 className="size-3.5" />
                              </button>
                            ) : null}
                          </li>
                        )
                      })}
                    </ul>
                  )}
                </div>

                {/* CAPTURED EVIDENCE (SELECTED) — immutable evidence table + mobile cards */}
                <div className="border border-rule bg-card">
                  <div className="flex items-center justify-between gap-2 border-b border-rule px-3.5 py-2">
                    <span className="font-mono text-kicker font-semibold tracking-[0.14em] text-neutral-900 uppercase">
                      Captured evidence (selected)
                    </span>
                    <span className="font-mono text-kicker text-neutral-500">
                      {evidenceItems.length} immutable{" "}
                      {evidenceItems.length === 1 ? "item" : "items"}
                    </span>
                  </div>

                  {/* Desktop table */}
                  <div className="hidden overflow-x-auto sm:block">
                    <table
                      className="w-full border-collapse text-left"
                      aria-label="Captured immutable evidence"
                    >
                      <thead>
                        <tr className="bg-inset">
                          {[
                            "Type",
                            "Source / Query Identity",
                            "Window",
                            "Units",
                            "Revision",
                            "Selection",
                          ].map((heading) => (
                            <th
                              key={heading}
                              scope="col"
                              className="border-b border-rule-strong px-3 py-1.5 font-mono text-kicker font-normal tracking-[0.1em] text-muted-foreground uppercase"
                            >
                              {heading}
                            </th>
                          ))}
                        </tr>
                      </thead>
                      <tbody>
                        {evidenceItems.map((item) => {
                          const isSelected =
                            item.evidenceId === selectedItem?.evidenceId
                          const meta = evidenceKindMeta(item.kind)
                          const Icon = meta.icon
                          return (
                            <tr
                              key={item.evidenceId}
                              onClick={() =>
                                setSelectedEvidenceId(item.evidenceId)
                              }
                              className={cn(
                                "cursor-pointer border-b border-rule-soft last:border-b-0 transition-colors",
                                isSelected
                                  ? "bg-primary/8 shadow-[inset_3px_0_0_0_var(--color-primary)]"
                                  : "hover:bg-inset/50"
                              )}
                            >
                              <th
                                scope="row"
                                className="px-3 py-2.5 text-note font-semibold text-foreground"
                              >
                                <span className="inline-flex items-center gap-1.5">
                                  <Icon className="size-3.5 text-neutral-600" />
                                  {meta.label}
                                </span>
                              </th>
                              <td className="px-3 py-2.5 font-mono text-meta text-foreground">
                                {item.sourceQueryIdentity}
                              </td>
                              <td className="px-3 py-2.5 font-mono text-meta tabular-nums text-neutral-700">
                                {formatWindowUTC(
                                  item.windowStartUnixMs,
                                  item.windowEndExclusiveUnixMs
                                )}
                              </td>
                              <td className="px-3 py-2.5 font-mono text-meta text-neutral-700">
                                {item.units || "—"}
                              </td>
                              <td className="px-3 py-2.5 font-mono text-meta text-neutral-700">
                                {item.revision || "—"}
                              </td>
                              <td className="px-3 py-2.5 font-mono text-meta">
                                {isSelected ? (
                                  <span className="inline-flex items-center gap-1 font-semibold text-primary">
                                    <CheckCircle2 className="size-3.5" />
                                    Selected
                                  </span>
                                ) : (
                                  <span className="inline-flex items-center gap-1 text-neutral-500">
                                    <Circle className="size-3.5" />
                                    Not selected
                                  </span>
                                )}
                              </td>
                            </tr>
                          )
                        })}
                      </tbody>
                    </table>
                  </div>

                  {/* Mobile cards (0 overflow at 390px) */}
                  <div className="flex flex-col divide-y divide-rule-soft sm:hidden">
                    {evidenceItems.map((item) => {
                      const isSelected =
                        item.evidenceId === selectedItem?.evidenceId
                      const meta = evidenceKindMeta(item.kind)
                      const Icon = meta.icon
                      return (
                        <button
                          key={item.evidenceId}
                          type="button"
                          onClick={() => setSelectedEvidenceId(item.evidenceId)}
                          className={cn(
                            "flex w-full flex-col gap-1 px-3 py-2.5 text-left",
                            isSelected &&
                              "bg-primary/8 shadow-[inset_3px_0_0_0_var(--color-primary)]"
                          )}
                        >
                          <div className="flex items-center justify-between gap-2">
                            <span className="inline-flex items-center gap-1.5 text-note font-semibold text-foreground">
                              <Icon className="size-3.5 text-neutral-600" />
                              {meta.label}
                            </span>
                            <span
                              className={cn(
                                "font-mono text-kicker font-medium",
                                isSelected
                                  ? "text-primary"
                                  : "text-neutral-500"
                              )}
                            >
                              {isSelected ? "Selected" : "Not selected"}
                            </span>
                          </div>
                          <p className="break-all font-mono text-kicker text-foreground">
                            {item.sourceQueryIdentity}
                          </p>
                          <div className="flex flex-wrap gap-x-3 gap-y-0.5 font-mono text-kicker text-neutral-600">
                            <span>
                              {formatWindowUTC(
                                item.windowStartUnixMs,
                                item.windowEndExclusiveUnixMs
                              )}
                            </span>
                            <span>Units: {item.units || "—"}</span>
                            <span>Rev: {item.revision || "—"}</span>
                          </div>
                        </button>
                      )
                    })}
                  </div>
                </div>
              </div>

              {/* Right inspector column */}
              <div
                ref={inspectorRef}
                className="flex flex-col gap-3.5 lg:col-span-4"
              >
                {/* SELECTED OBSERVATION INSPECTOR */}
                <div className="border border-rule bg-card">
                  <div className="flex items-start gap-2.5 border-b border-rule px-3.5 py-2.5">
                    <BarChart3 className="mt-0.5 size-4 shrink-0 text-neutral-800" />
                    <div>
                      <h3 className="text-note font-semibold text-foreground">
                        Selected observation
                      </h3>
                      <p className="text-kicker text-neutral-600">
                        {selectedItem
                          ? `${evidenceKindMeta(selectedItem.kind).label} (saved evidence)`
                          : "No evidence item selected"}
                      </p>
                    </div>
                  </div>
                  {selectedItem ? (
                    <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1.5 px-3.5 py-3 text-note">
                      <dt className="font-medium text-neutral-600">
                        Source / Query
                      </dt>
                      <dd className="break-all text-right font-mono text-meta text-foreground">
                        {selectedItem.sourceQueryIdentity}
                      </dd>

                      <dt className="font-medium text-neutral-600">Window</dt>
                      <dd className="text-right font-mono text-meta tabular-nums text-foreground">
                        {formatWindowUTC(
                          selectedItem.windowStartUnixMs,
                          selectedItem.windowEndExclusiveUnixMs
                        )}
                      </dd>

                      <dt className="font-medium text-neutral-600">
                        Captured at
                      </dt>
                      <dd className="text-right font-mono text-meta tabular-nums text-foreground">
                        {formatHHMM(selectedItem.capturedAtUnixMs)} UTC
                      </dd>

                      <dt className="font-medium text-neutral-600">
                        Selected time
                      </dt>
                      <dd className="text-right font-mono text-meta tabular-nums text-foreground">
                        {formatHHMM(
                          selectedItem.selectedTimeUnixMs ||
                            selectedItem.capturedAtUnixMs
                        )}{" "}
                        UTC
                      </dd>

                      <dt className="font-medium text-neutral-600">Units</dt>
                      <dd className="text-right font-mono text-meta text-foreground">
                        {selectedItem.units || "—"}
                      </dd>

                      <dt className="font-medium text-neutral-600">Revision</dt>
                      <dd className="text-right font-mono text-meta text-foreground">
                        {selectedItem.revision || "—"}
                      </dd>

                      <dt className="font-medium text-neutral-600">
                        Selection
                      </dt>
                      <dd className="inline-flex items-center justify-end gap-1 font-mono text-meta font-semibold text-primary">
                        <CheckCircle2 className="size-3.5" />
                        Selected (saved)
                      </dd>
                    </dl>
                  ) : null}
                  {selectedItem?.summary ? (
                    <p className="border-t border-rule bg-inset/40 px-3.5 py-2 text-kicker text-neutral-700">
                      {selectedItem.summary}
                    </p>
                  ) : null}
                </div>

                {/* SCHEMATIC SERVICE CONTEXT */}
                <SchematicServiceContext
                  application={application}
                  nodes={capture.schematicNodes}
                />

                {/* RESULTS / IMMUTABILITY NOTICE */}
                <div className="border border-rule bg-card">
                  <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule px-3.5 py-2">
                    <span className="font-mono text-kicker font-semibold tracking-[0.14em] text-neutral-900 uppercase">
                      Results
                    </span>
                    <span className="inline-flex items-center gap-1 font-mono text-kicker text-neutral-700">
                      <Lock className="size-3" />
                      Immutable (saved snapshot)
                    </span>
                  </div>
                  <div className="space-y-2 px-3.5 py-3 text-note text-neutral-700">
                    <p>{detail.immutabilityNotice}</p>
                    {capture.truncated && capture.truncationNotice ? (
                      <p className="font-mono text-kicker text-degraded">
                        {capture.truncationNotice}
                      </p>
                    ) : null}
                    {capture.redactionNotice ? (
                      <p className="font-mono text-kicker text-neutral-600">
                        {capture.redactionNotice}
                      </p>
                    ) : null}
                    <p className="border-t border-rule-soft pt-2 font-mono text-kicker text-neutral-600">
                      {detail.sharingBoundaryNotice}
                    </p>
                  </div>
                </div>
              </div>
            </div>
          </>
        )}
      </div>
    </Blueprint>
  )
}
