"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"
import {
  CheckCircle2,
  Code2,
  FlaskConical,
  KeyRound,
  Layers,
  Lock,
  Pencil,
  Play,
  ShieldAlert,
  Upload,
  XCircle,
} from "lucide-react"

import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import {
  WorkflowActionContractSpec,
  type WorkflowActionAdapter,
  type WorkflowActionDetail,
  type WorkflowActionFixtureResult,
  type WorkflowActionSummary,
  type WorkflowActionValidationIssue,
} from "@/gen/paprika/v1/api_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import type { StatusTone } from "@/lib/status-tone"

export interface WorkflowActionClient {
  listWorkflowActions: (req: {
    namespace?: string
    project?: string
    executor?: string
  }) => Promise<{
    actions: WorkflowActionSummary[]
    adapters: WorkflowActionAdapter[]
    productionSafetyNotice: string
    jobTransportNotice: string
    credentialIsolationNotice: string
  }>
  getWorkflowAction: (req: {
    namespace?: string
    project?: string
    actionId: string
    version?: number
  }) => Promise<{
    action?: WorkflowActionDetail
    adapters: WorkflowActionAdapter[]
    productionSafetyNotice: string
    jobTransportNotice: string
    credentialIsolationNotice: string
  }>
  saveWorkflowActionDraft: (req: {
    namespace?: string
    project?: string
    actionId: string
    expectedRevision?: string
    spec?: WorkflowActionContractSpec
    specJson?: string
  }) => Promise<{
    action?: WorkflowActionDetail
    validationIssues: WorkflowActionValidationIssue[]
    validForPublish: boolean
  }>
  publishWorkflowActionVersion: (req: {
    namespace?: string
    project?: string
    actionId: string
    expectedRevision?: string
    summary?: string
  }) => Promise<{
    action?: WorkflowActionDetail
    publishedVersion?: { version: number; digest: string }
    validationIssues: WorkflowActionValidationIssue[]
  }>
  testWorkflowActionFixture: (req: {
    namespace?: string
    project?: string
    actionId: string
    version?: number
    useDraft?: boolean
    scenario: string
    connectionId?: string
    inputsJson?: string
  }) => Promise<{
    actionId: string
    evaluatedTargetLabel: string
    result?: WorkflowActionFixtureResult
  }>
}

type WorkbenchTab = "definition" | "test_cases" | "versions" | "used_by"

const FIXTURE_SCENARIOS = [
  { id: "valid_change", label: "Valid change", hint: "Valid inputs, authorized connection, verified output bindings" },
  { id: "incompatible_binding", label: "Incompatible binding", hint: "Unit/type mismatch & invalid output blocked downstream" },
  { id: "unavailable_connection", label: "Unavailable connection", hint: "Unreachable/unauthorized connection blocks dispatch" },
  { id: "stale_target", label: "Stale revision", hint: "Precondition drift triggers declared conflict policy" },
  { id: "lost_response", label: "Lost response", hint: "Dropped response requires reconciliation before retry" },
] as const

function defaultClient(): WorkflowActionClient {
  return createPromiseClient(PaprikaService, createTransport()) as unknown as WorkflowActionClient
}

function outcomeTone(outcome: string): StatusTone {
  if (outcome === "passed") return "healthy"
  if (outcome === "uncertain_reconcile_required" || outcome === "conflict_stale_target") return "degraded"
  return "failed"
}

function formatTimestamp(ms: bigint | number | undefined): string {
  const num = typeof ms === "bigint" ? Number(ms) : ms ?? 0
  if (!num) return "—"
  try {
    return new Date(num).toISOString().replace("T", " ").slice(0, 19) + " UTC"
  } catch {
    return "—"
  }
}

function parseFixtureValues(raw: string): Array<[string, string]> {
  if (!raw.trim()) return []
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>
    return Object.entries(parsed).map(([k, v]) => [k, typeof v === "string" ? v : JSON.stringify(v)])
  } catch {
    return []
  }
}

export function ActionWorkbench({
  namespace = "paprika-system",
  project = "default",
  client: injectedClient,
}: {
  namespace?: string
  project?: string
  client?: WorkflowActionClient
}) {
  const api = useMemo(() => injectedClient ?? defaultClient(), [injectedClient])

  const [actions, setActions] = useState<WorkflowActionSummary[]>([])
  const [adapters, setAdapters] = useState<WorkflowActionAdapter[]>([])
  const [safetyNotice, setSafetyNotice] = useState(
    "Preview fixture · no production call — effects are stubbed and cannot dispatch to live clusters or external endpoints."
  )
  const [jobTransportNotice, setJobTransportNotice] = useState(
    "Dependencies and artifact declarations do not imply data transport; isolated Kubernetes Jobs exchange typed inputs and outputs solely through the declared structured transport paths."
  )
  const [credNotice, setCredNotice] = useState(
    "Credential references are retained separately from saved arguments and receipts and resolved from an authorized connection only at dispatch."
  )

  const [selectedActionId, setSelectedActionId] = useState<string>("")
  const [detail, setDetail] = useState<WorkflowActionDetail | null>(null)
  const [inspectedVersion, setInspectedVersion] = useState<number | null>(null)
  const [activeTab, setActiveTab] = useState<WorkbenchTab>("definition")
  const [selectedConnection, setSelectedConnection] = useState<string>("")
  const [showStructuredJson, setShowStructuredJson] = useState(false)

  // Draft editing state
  const [editingDraft, setEditingDraft] = useState(false)
  const [draftTitle, setDraftTitle] = useState("")
  const [draftDescription, setDraftDescription] = useState("")
  const [draftTimeout, setDraftTimeout] = useState(60)
  const [draftMaxAttempts, setDraftMaxAttempts] = useState(2)
  const [draftConflictPolicy, setDraftConflictPolicy] = useState("refresh_and_replan")
  const [draftReconciliation, setDraftReconciliation] = useState("reconcile_target_before_retry")
  const [draftPinnedImage, setDraftPinnedImage] = useState("")
  const [publishSummary, setPublishSummary] = useState("")
  const [savingDraft, setSavingDraft] = useState(false)
  const [publishing, setPublishing] = useState(false)
  const [actionBanner, setActionBanner] = useState<{ tone: StatusTone; text: string } | null>(null)

  // Fixture runner state
  const [activeScenario, setActiveScenario] = useState<string>("valid_change")
  const [fixtureResult, setFixtureResult] = useState<WorkflowActionFixtureResult | null>(null)
  const [fixtureTargetLabel, setFixtureTargetLabel] = useState<string>("")
  const [suiteResults, setSuiteResults] = useState<Record<string, WorkflowActionFixtureResult>>({})
  const [runningFixture, setRunningFixture] = useState(false)

  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  const loadList = useCallback(async () => {
    const resp = await api.listWorkflowActions({ namespace, project })
    setActions(resp.actions)
    setAdapters(resp.adapters)
    if (resp.productionSafetyNotice) setSafetyNotice(resp.productionSafetyNotice)
    if (resp.jobTransportNotice) setJobTransportNotice(resp.jobTransportNotice)
    if (resp.credentialIsolationNotice) setCredNotice(resp.credentialIsolationNotice)
    return resp.actions
  }, [api, namespace, project])

  const loadActionDetail = useCallback(
    async (actionId: string) => {
      if (!actionId) return
      const resp = await api.getWorkflowAction({ namespace, project, actionId })
      if (resp.adapters.length > 0) setAdapters(resp.adapters)
      if (resp.action) {
        setDetail(resp.action)
        setInspectedVersion(null)
        const activeSpec =
          resp.action.draft?.spec ??
          resp.action.publishedVersions[resp.action.publishedVersions.length - 1]?.spec
        if (activeSpec) {
          setSelectedConnection(
            activeSpec.targetBinding?.defaultConnection ||
              activeSpec.targetBinding?.permittedConnections[0] ||
              ""
          )
        }
      }
    },
    [api, namespace, project]
  )

  const runFixture = useCallback(
    async (actionId: string, scenario: string, versionOverride?: number | null, connectionOverride?: string) => {
      setRunningFixture(true)
      setActiveScenario(scenario)
      try {
        const resp = await api.testWorkflowActionFixture({
          namespace,
          project,
          actionId,
          version: versionOverride ?? 0,
          scenario,
          connectionId: connectionOverride ?? selectedConnection,
        })
        if (resp.result) {
          setFixtureResult(resp.result)
          setFixtureTargetLabel(resp.evaluatedTargetLabel)
          setSuiteResults((prev) => ({ ...prev, [scenario]: resp.result! }))
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : "Fixture test failed")
      } finally {
        setRunningFixture(false)
      }
    },
    [api, namespace, project, selectedConnection]
  )

  useEffect(() => {
    let cancelled = false
    async function init() {
      try {
        const list = await loadList()
        if (cancelled) return
        setLoading(false)
        setError(null)
        if (list.length > 0) {
          const initialId = list[0].actionId
          setSelectedActionId(initialId)
          await loadActionDetail(initialId)
          if (!cancelled) {
            const resp = await api.testWorkflowActionFixture({
              namespace,
              project,
              actionId: initialId,
              scenario: "valid_change",
            })
            if (!cancelled && resp.result) {
              setFixtureResult(resp.result)
              setFixtureTargetLabel(resp.evaluatedTargetLabel)
              setSuiteResults({ valid_change: resp.result })
            }
          }
        }
      } catch (err) {
        if (!cancelled) {
          setLoading(false)
          setError(err instanceof Error ? err.message : "Failed to load workflow actions")
        }
      }
    }
    void init()
    return () => {
      cancelled = true
    }
  }, [api, loadActionDetail, loadList, namespace, project])

  const activeSpec = useMemo(() => {
    if (!detail) return null
    if (inspectedVersion !== null) {
      return detail.publishedVersions.find((v) => v.version === inspectedVersion)?.spec ?? null
    }
    if (detail.draft?.spec) return detail.draft.spec
    if (detail.publishedVersions.length > 0) {
      return detail.publishedVersions[detail.publishedVersions.length - 1].spec ?? null
    }
    return null
  }, [detail, inspectedVersion])

  const versionBadgeLabel = useMemo(() => {
    if (!detail) return ""
    if (inspectedVersion !== null) return `Published v${inspectedVersion} · Immutable`
    if (detail.draft) {
      return detail.draft.basedOnVersion > 0
        ? `Draft v${detail.draft.draftVersion} · based on v${detail.draft.basedOnVersion}`
        : `Draft v${detail.draft.draftVersion} · unpublished`
    }
    const latest = detail.publishedVersions[detail.publishedVersions.length - 1]
    return latest ? `Published v${latest.version} · Immutable` : "Unpublished"
  }, [detail, inspectedVersion])

  const handleSelectAction = async (actionId: string) => {
    setSelectedActionId(actionId)
    setEditingDraft(false)
    setActionBanner(null)
    setSuiteResults({})
    try {
      await loadActionDetail(actionId)
      await runFixture(actionId, "valid_change", null, "")
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load action")
    }
  }

  const openDraftEditor = () => {
    if (!activeSpec) return
    setInspectedVersion(null)
    setDraftTitle(activeSpec.title)
    setDraftDescription(activeSpec.description)
    setDraftTimeout(activeSpec.capabilities?.timeoutSeconds ?? 60)
    setDraftMaxAttempts(activeSpec.capabilities?.maxAttempts ?? 2)
    setDraftConflictPolicy(activeSpec.targetBinding?.onTargetConflict || "refresh_and_replan")
    setDraftReconciliation(activeSpec.capabilities?.reconciliation || "reconcile_target_before_retry")
    setDraftPinnedImage(activeSpec.jobTransport?.pinnedImage ?? "")
    setEditingDraft(true)
    setActionBanner(null)
  }

  const handleSaveDraft = async () => {
    if (!detail || !activeSpec) return
    setSavingDraft(true)
    setActionBanner(null)
    try {
      const updatedSpec = new WorkflowActionContractSpec({
        ...activeSpec,
        title: draftTitle,
        description: draftDescription,
        targetBinding: activeSpec.targetBinding
          ? { ...activeSpec.targetBinding, onTargetConflict: draftConflictPolicy }
          : undefined,
        capabilities: activeSpec.capabilities
          ? {
              ...activeSpec.capabilities,
              timeoutSeconds: Number(draftTimeout) || 0,
              maxAttempts: Number(draftMaxAttempts) || 0,
              reconciliation: draftReconciliation,
            }
          : undefined,
        jobTransport: activeSpec.jobTransport
          ? { ...activeSpec.jobTransport, pinnedImage: draftPinnedImage }
          : undefined,
      })
      const resp = await api.saveWorkflowActionDraft({
        namespace: detail.namespace || namespace,
        project: detail.project || project,
        actionId: detail.actionId,
        expectedRevision: detail.revision,
        spec: updatedSpec,
      })
      if (resp.action) {
        setDetail(resp.action)
        setEditingDraft(false)
        setActionBanner({
          tone: resp.validForPublish ? "healthy" : "degraded",
          text: resp.validForPublish
            ? `Saved Draft v${resp.action.draft?.draftVersion ?? ""} without altering immutable published versions.`
            : `Draft saved with ${resp.validationIssues.length} validation issue(s); fix before publishing.`,
        })
        await loadList()
        await runFixture(detail.actionId, activeScenario, 0)
      }
    } catch (err) {
      setActionBanner({
        tone: "failed",
        text: err instanceof Error ? err.message : "Failed to save draft",
      })
    } finally {
      setSavingDraft(false)
    }
  }

  const handlePublish = async () => {
    if (!detail?.draft) return
    setPublishing(true)
    setActionBanner(null)
    try {
      const resp = await api.publishWorkflowActionVersion({
        namespace: detail.namespace || namespace,
        project: detail.project || project,
        actionId: detail.actionId,
        expectedRevision: detail.revision,
        summary: publishSummary.trim() || `Published v${detail.draft.draftVersion}`,
      })
      if (resp.action) {
        setDetail(resp.action)
        setPublishSummary("")
        setEditingDraft(false)
        setActionBanner({
          tone: "healthy",
          text: `Published immutable v${resp.publishedVersion?.version ?? ""} (${resp.publishedVersion?.digest?.slice(0, 19) ?? ""}).`,
        })
        await loadList()
      }
    } catch (err) {
      setActionBanner({
        tone: "failed",
        text: err instanceof Error ? err.message : "Failed to publish action version",
      })
    } finally {
      setPublishing(false)
    }
  }

  const handleRunAllFixtures = async () => {
    if (!detail) return
    setRunningFixture(true)
    const nextSuite: Record<string, WorkflowActionFixtureResult> = {}
    try {
      for (const sc of FIXTURE_SCENARIOS) {
        const resp = await api.testWorkflowActionFixture({
          namespace,
          project,
          actionId: detail.actionId,
          version: inspectedVersion ?? 0,
          scenario: sc.id,
          connectionId: selectedConnection,
        })
        if (resp.result) {
          nextSuite[sc.id] = resp.result
          if (sc.id === activeScenario) {
            setFixtureResult(resp.result)
            setFixtureTargetLabel(resp.evaluatedTargetLabel)
          }
        }
      }
      setSuiteResults(nextSuite)
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to run fixture suite")
    } finally {
      setRunningFixture(false)
    }
  }

  if (loading) {
    return (
      <div className="space-y-4">
        <p className="sr-only" role="status">Loading workflow actions</p>
        <div className="h-24 animate-pulse border border-rule bg-inset" />
        <div className="h-96 animate-pulse border border-rule bg-inset" />
      </div>
    )
  }

  const fixtureValues = activeSpec ? parseFixtureValues(activeSpec.fixtureValuesJson) : []
  const draftIssues = detail?.draft?.validationIssues ?? []

  return (
    <div className="space-y-4">
      {error ? (
        <div role="alert" className="border border-status-failed-line bg-status-failed-fill px-4 py-3 text-console text-status-failed-text">
          {error}
        </div>
      ) : null}

      {/* 01 · Honest Adapter Capability Discovery */}
      <Blueprint>
        <BoardHeader
          index="01"
          title="Execution adapter discovery"
          meta={`${adapters.filter((a) => a.status === "supported").length} supported · ${adapters.filter((a) => a.status !== "supported").length} unavailable`}
        />
        <div className="grid grid-cols-1 gap-px bg-rule sm:grid-cols-2 xl:grid-cols-4">
          {adapters.map((adapter) => {
            const supported = adapter.status === "supported"
            return (
              <div key={adapter.kind} className="flex flex-col justify-between gap-2 bg-card p-3.5">
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <p className="font-cond text-name font-semibold text-foreground">
                      {adapter.displayName}
                    </p>
                    <p className="font-mono text-meta text-neutral-600">{adapter.kind}</p>
                  </div>
                  <StatusPill
                    tone={supported ? "healthy" : "unknown"}
                    label={supported ? "Supported" : "Unavailable"}
                  />
                </div>
                <p className="text-note text-neutral-700">
                  {supported ? adapter.summary : adapter.unavailableReason || adapter.summary}
                </p>
                {supported && adapter.requiresPinnedImage ? (
                  <p className="font-mono text-meta text-steel-700">
                    Requires @sha256 digest + explicit JSON I/O transport
                  </p>
                ) : null}
              </div>
            )
          })}
        </div>
      </Blueprint>

      {/* 02 · Catalogue + Action Definition Workbench */}
      <div className="flex flex-col gap-4 lg:flex-row lg:items-start">
        {/* Action Catalogue Rail */}
        <Blueprint className="w-full lg:w-72 lg:shrink-0">
          <BoardHeader index="02" title="Action catalogue" meta={`${actions.length} actions`} />
          <ul className="divide-y divide-rule-soft" aria-label="Reusable workflow actions">
            {actions.map((item) => {
              const selected = item.actionId === selectedActionId
              return (
                <li key={`${item.namespace}/${item.actionId}`}>
                  <button
                    type="button"
                    onClick={() => void handleSelectAction(item.actionId)}
                    aria-current={selected ? "true" : undefined}
                    className={`w-full px-3.5 py-3 text-left transition-colors ${
                      selected
                        ? "border-l-2 border-l-primary bg-inset"
                        : "hover:bg-inset/70"
                    }`}
                  >
                    <div className="flex items-start justify-between gap-2">
                      <span className="font-cond text-name font-semibold text-foreground">
                        {item.title || item.actionId}
                      </span>
                      <StatusPill
                        tone={item.hasDraft ? "degraded" : "healthy"}
                        label={item.hasDraft ? `Draft v${item.draftVersion}` : `v${item.latestPublishedVersion}`}
                      />
                    </div>
                    <p className="mt-0.5 truncate font-mono text-meta text-neutral-600">
                      {item.actionId}
                    </p>
                    <div className="mt-1.5 flex flex-wrap items-center gap-1.5 font-mono text-meta text-neutral-700">
                      <span className="border border-rule bg-card px-1.5 py-px">{item.executor}</span>
                      <span className="border border-rule bg-card px-1.5 py-px">{item.effectType}</span>
                    </div>
                  </button>
                </li>
              )
            })}
          </ul>
        </Blueprint>

        {/* Main Workbench */}
        {detail && activeSpec ? (
          <div className="min-w-0 flex-1 space-y-4">
            <Blueprint>
              {/* Action Workbench Header */}
              <div className="border-b border-rule bg-card px-4 py-3.5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <h2 className="font-cond text-title leading-tight font-semibold text-foreground">
                        {activeSpec.title}
                      </h2>
                      <StatusPill
                        tone={detail.draft && inspectedVersion === null ? "degraded" : "healthy"}
                        label={versionBadgeLabel}
                      />
                    </div>
                    <p className="mt-1 font-mono text-meta text-neutral-600">
                      {detail.actionId} · {activeSpec.implementationIdentity}
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <ConsoleButton
                      tone="secondary"
                      onClick={openDraftEditor}
                    >
                      <Pencil className="size-3.5" aria-hidden />
                      {detail.draft ? "Edit draft" : "Create draft"}
                    </ConsoleButton>
                    <ConsoleButton
                      tone="primary"
                      disabled={runningFixture}
                      onClick={() => void runFixture(detail.actionId, activeScenario, inspectedVersion)}
                    >
                      <Play className="size-3.5" aria-hidden />
                      Test fixture
                    </ConsoleButton>
                    <ConsoleButton
                      tone="secondary"
                      disabled={!detail.draft || !detail.draft.validForPublish || publishing}
                      onClick={() => void handlePublish()}
                      title={
                        !detail.draft
                          ? "Create and save a draft before publishing a new immutable version"
                          : !detail.draft.validForPublish
                            ? "Resolve contract validation errors before publishing"
                            : "Publish immutable action version"
                      }
                    >
                      <Upload className="size-3.5" aria-hidden />
                      Publish action version
                    </ConsoleButton>
                  </div>
                </div>

                {/* Executor / Connection / Effect Selector Bar */}
                <div className="mt-3 grid grid-cols-1 gap-2 border-t border-rule-soft pt-3 sm:grid-cols-3">
                  <div className="border border-rule bg-inset px-2.5 py-1.5">
                    <span className="block font-mono text-kicker tracking-[0.12em] text-neutral-600 uppercase">
                      Executor
                    </span>
                    <span className="font-mono text-note font-medium text-foreground">
                      {activeSpec.executor}
                    </span>
                  </div>
                  <label className="block border border-rule bg-inset px-2.5 py-1.5">
                    <span className="block font-mono text-kicker tracking-[0.12em] text-neutral-600 uppercase">
                      Connection
                    </span>
                    <select
                      aria-label="Target connection"
                      value={selectedConnection}
                      onChange={(e) => setSelectedConnection(e.target.value)}
                      className="mt-0.5 w-full bg-transparent font-mono text-note font-medium text-foreground outline-none"
                    >
                      {(activeSpec.targetBinding?.permittedConnections ?? []).map((conn) => (
                        <option key={conn} value={conn}>
                          {conn}
                        </option>
                      ))}
                    </select>
                  </label>
                  <div className="border border-rule bg-inset px-2.5 py-1.5">
                    <span className="block font-mono text-kicker tracking-[0.12em] text-neutral-600 uppercase">
                      Effect
                    </span>
                    <span className="font-mono text-note font-medium text-foreground">
                      {activeSpec.effectSummary || activeSpec.effectType}
                    </span>
                  </div>
                </div>

                {actionBanner ? (
                  <div
                    role="status"
                    className={`mt-3 border px-3 py-2 text-note ${
                      actionBanner.tone === "healthy"
                        ? "border-status-healthy-line bg-status-healthy-fill text-status-healthy-text"
                        : actionBanner.tone === "degraded"
                          ? "border-status-degraded-line bg-status-degraded-fill text-status-degraded-text"
                          : "border-status-failed-line bg-status-failed-fill text-status-failed-text"
                    }`}
                  >
                    {actionBanner.text}
                  </div>
                ) : null}

                {inspectedVersion !== null ? (
                  <div className="mt-3 flex flex-wrap items-center justify-between gap-2 border border-rule bg-inset px-3 py-2 text-note text-neutral-700">
                    <span>
                      Viewing immutable historical snapshot <strong>v{inspectedVersion}</strong> verbatim.
                    </span>
                    <ConsoleButton tone="secondary" onClick={() => setInspectedVersion(null)}>
                      Return to active version
                    </ConsoleButton>
                  </div>
                ) : null}
              </div>

              {/* Workbench Sub-tabs */}
              <div
                role="tablist"
                aria-label="Action workbench sections"
                className="flex flex-wrap gap-1 border-b border-rule bg-inset px-3 pt-2"
              >
                {(
                  [
                    ["definition", "Definition"],
                    ["test_cases", "Test cases"],
                    ["versions", `Versions (${detail.publishedVersions.length})`],
                    ["used_by", `Used by (${detail.usedBy.length})`],
                  ] as const
                ).map(([id, label]) => {
                  const active = activeTab === id
                  return (
                    <button
                      key={id}
                      type="button"
                      role="tab"
                      aria-selected={active}
                      onClick={() => setActiveTab(id)}
                      className={`border-b-2 px-3 py-2 font-mono text-meta tracking-[0.06em] uppercase transition-colors ${
                        active
                          ? "border-primary bg-card font-semibold text-foreground"
                          : "border-transparent text-neutral-600 hover:text-foreground"
                      }`}
                    >
                      {label}
                    </button>
                  )
                })}
              </div>

              {/* TAB 1: DEFINITION */}
              {activeTab === "definition" ? (
                <div className="space-y-4 p-4">
                  {/* Inline Draft Editor */}
                  {editingDraft ? (
                    <div className="space-y-3 border border-primary/50 bg-inset p-3.5">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <p className="font-mono text-meta font-semibold tracking-[0.08em] text-foreground uppercase">
                          Draft editor (edits never modify published versions)
                        </p>
                        <button
                          type="button"
                          onClick={() => setEditingDraft(false)}
                          className="font-mono text-meta text-neutral-600 underline hover:text-foreground"
                        >
                          Cancel
                        </button>
                      </div>
                      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                        <label className="block space-y-1">
                          <span className="block font-mono text-meta text-neutral-700">Title</span>
                          <input
                            type="text"
                            value={draftTitle}
                            onChange={(e) => setDraftTitle(e.target.value)}
                            className="w-full border border-rule bg-card px-2.5 py-1.5 text-console text-foreground"
                          />
                        </label>
                        <label className="block space-y-1">
                          <span className="block font-mono text-meta text-neutral-700">Timeout (seconds)</span>
                          <input
                            type="number"
                            min={1}
                            value={draftTimeout}
                            onChange={(e) => setDraftTimeout(Number(e.target.value))}
                            className="w-full border border-rule bg-card px-2.5 py-1.5 font-mono text-console text-foreground"
                          />
                        </label>
                        <label className="block space-y-1">
                          <span className="block font-mono text-meta text-neutral-700">Max attempts</span>
                          <input
                            type="number"
                            min={1}
                            value={draftMaxAttempts}
                            onChange={(e) => setDraftMaxAttempts(Number(e.target.value))}
                            className="w-full border border-rule bg-card px-2.5 py-1.5 font-mono text-console text-foreground"
                          />
                        </label>
                        <label className="block space-y-1">
                          <span className="block font-mono text-meta text-neutral-700">On target conflict</span>
                          <select
                            value={draftConflictPolicy}
                            onChange={(e) => setDraftConflictPolicy(e.target.value)}
                            className="w-full border border-rule bg-card px-2.5 py-1.5 font-mono text-console text-foreground"
                          >
                            <option value="refresh_and_replan">Refresh and replan</option>
                            <option value="fail">Fail without applying</option>
                            <option value="require_approval">Require operator approval</option>
                          </select>
                        </label>
                        <label className="block space-y-1">
                          <span className="block font-mono text-meta text-neutral-700">Lost-response reconciliation</span>
                          <select
                            value={draftReconciliation}
                            onChange={(e) => setDraftReconciliation(e.target.value)}
                            className="w-full border border-rule bg-card px-2.5 py-1.5 font-mono text-console text-foreground"
                          >
                            <option value="reconcile_target_before_retry">Reconcile target before retry</option>
                            <option value="inspect_operation_receipt">Inspect operation receipt</option>
                            <option value="none">None (read-only)</option>
                          </select>
                        </label>
                        <label className="block space-y-1">
                          <span className="block font-mono text-meta text-neutral-700">Publish summary (optional)</span>
                          <input
                            type="text"
                            placeholder="Describe contract change for immutable release"
                            value={publishSummary}
                            onChange={(e) => setPublishSummary(e.target.value)}
                            className="w-full border border-rule bg-card px-2.5 py-1.5 text-console text-foreground"
                          />
                        </label>
                        {activeSpec.executor === "kubernetes_job" ? (
                          <label className="block space-y-1 sm:col-span-2">
                            <span className="block font-mono text-meta text-neutral-700">
                              Pinned Job image (@sha256 digest required)
                            </span>
                            <input
                              type="text"
                              value={draftPinnedImage}
                              onChange={(e) => setDraftPinnedImage(e.target.value)}
                              className="w-full border border-rule bg-card px-2.5 py-1.5 font-mono text-meta text-foreground"
                            />
                          </label>
                        ) : null}
                      </div>
                      <label className="block space-y-1">
                        <span className="block font-mono text-meta text-neutral-700">Description</span>
                        <textarea
                          rows={2}
                          value={draftDescription}
                          onChange={(e) => setDraftDescription(e.target.value)}
                          className="w-full border border-rule bg-card px-2.5 py-1.5 text-console text-foreground"
                        />
                      </label>
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="font-mono text-meta text-neutral-600">
                          HTTP and MCP executors stay disabled until verified.
                        </span>
                        <ConsoleButton
                          tone="primary"
                          disabled={savingDraft}
                          onClick={() => void handleSaveDraft()}
                        >
                          {savingDraft ? "Saving draft…" : "Save draft"}
                        </ConsoleButton>
                      </div>
                    </div>
                  ) : null}

                  {/* Active draft validation warnings/errors */}
                  {draftIssues.length > 0 ? (
                    <div role="alert" className="border border-status-failed-line bg-status-failed-fill p-3 text-note text-status-failed-text">
                      <p className="font-mono text-meta font-semibold uppercase">
                        Draft validation issues ({draftIssues.length}) — publication blocked until resolved
                      </p>
                      <ul className="mt-1.5 list-disc space-y-1 pl-4">
                        {draftIssues.map((iss, idx) => (
                          <li key={`${iss.code}-${idx}`} className="font-mono text-meta">
                            [{iss.code}] {iss.field ? `${iss.field}: ` : ""}
                            {iss.message}
                          </li>
                        ))}
                      </ul>
                    </div>
                  ) : null}

                  {/* 3-Column Study 15 Contract Grid */}
                  <div className="grid grid-cols-1 gap-3 xl:grid-cols-3">
                    {/* Column 1: INPUT CONTRACT & CREDENTIAL REFS */}
                    <div className="flex flex-col gap-3 border border-rule bg-card p-3.5">
                      <h3 className="font-mono text-kicker font-semibold tracking-[0.14em] text-steel-700 uppercase">
                        Input contract
                      </h3>
                      <ul className="divide-y divide-rule-soft">
                        {activeSpec.inputs.map((field) => (
                          <li key={field.name} className="space-y-1 py-2 first:pt-0 last:pb-0">
                            <div className="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5 font-mono text-meta">
                              <span className="font-medium text-foreground">
                                {field.name}
                                {field.required ? (
                                  <span className="ml-1 text-status-failed-text">*</span>
                                ) : null}
                                {field.nullable ? (
                                  <span className="ml-1 text-neutral-500">?</span>
                                ) : null}
                              </span>
                              <span className="text-neutral-700">
                                {field.type}
                                {field.unit ? ` (${field.unit})` : ""}
                              </span>
                            </div>
                            <div className="flex items-center justify-between gap-2">
                              <span className="inline-block border border-rule-soft bg-inset px-1.5 py-px font-mono text-meta text-steel-700">
                                {field.bindingHint || `{{ ${field.name} }}`}
                              </span>
                            </div>
                          </li>
                        ))}
                      </ul>

                      {fixtureValues.length > 0 ? (
                        <div className="border-t border-rule-soft pt-2.5">
                          <p className="font-mono text-meta font-semibold text-neutral-700">
                            Fixture values
                          </p>
                          <dl className="mt-1.5 space-y-1 font-mono text-meta">
                            {fixtureValues.map(([k, v]) => (
                              <div key={k} className="flex justify-between gap-2">
                                <dt className="text-neutral-600">{k}</dt>
                                <dd className="truncate text-foreground">{v}</dd>
                              </div>
                            ))}
                          </dl>
                        </div>
                      ) : null}

                      {/* Separate Credential Refs */}
                      <div className="mt-auto border border-rule bg-inset p-2.5">
                        <div className="flex items-center gap-1.5 font-mono text-meta font-semibold text-foreground">
                          <KeyRound className="size-3.5 text-steel-700" aria-hidden />
                          <span>Credential references (isolated)</span>
                        </div>
                        {activeSpec.credentials.length === 0 ? (
                          <p className="mt-1 text-meta text-neutral-600">No credentials required.</p>
                        ) : (
                          <ul className="mt-1.5 space-y-1 font-mono text-meta text-neutral-700">
                            {activeSpec.credentials.map((cred) => (
                              <li key={cred.refName} className="break-words">
                                <span className="font-semibold text-foreground">{cred.refName}</span>{" "}
                                → <span className="break-all">{cred.secretRef}</span>{" "}
                                <span className="whitespace-nowrap">({cred.requiredPermission})</span>
                              </li>
                            ))}
                          </ul>
                        )}
                        <p className="mt-1.5 text-meta text-neutral-600">{credNotice}</p>
                      </div>
                    </div>

                    {/* Column 2: OPERATION PREVIEW / JOB TRANSPORT */}
                    <div className="flex flex-col gap-3 border border-rule bg-card p-3.5">
                      <h3 className="font-mono text-kicker font-semibold tracking-[0.14em] text-steel-700 uppercase">
                        Operation preview
                      </h3>
                      <div className="space-y-1.5 font-mono text-meta">
                        <div className="flex flex-wrap items-center justify-between gap-2 border border-rule bg-inset px-2.5 py-1.5">
                          <span className="text-neutral-600">Permitted target kinds</span>
                          <span className="font-semibold text-foreground">
                            {(activeSpec.targetBinding?.permittedTargetKinds ?? []).join(", ") || "—"}
                          </span>
                        </div>
                        <div className="flex flex-wrap items-center justify-between gap-2 border border-rule bg-inset px-2.5 py-1.5">
                          <span className="text-neutral-600">Preconditions</span>
                          <span className="font-semibold text-foreground">
                            {(activeSpec.targetBinding?.preconditionFields ?? []).join(", ") || "None"}
                          </span>
                        </div>
                        {fixtureResult?.preview ? (
                          <div className="border border-rule bg-inset px-2.5 py-2">
                            <p className="text-neutral-600">
                              Target:{" "}
                              <span className="font-semibold text-foreground">
                                {fixtureResult.preview.targetKind} / {fixtureResult.preview.targetRef}
                              </span>
                            </p>
                            {fixtureResult.preview.expectedRevision ? (
                              <p className="mt-0.5 text-neutral-600">
                                Expected revision:{" "}
                                <span className="font-semibold text-foreground">
                                  {fixtureResult.preview.expectedRevision}
                                </span>
                                {fixtureResult.preview.observedRevision &&
                                fixtureResult.preview.observedRevision !== fixtureResult.preview.expectedRevision ? (
                                  <span className="ml-1.5 text-status-failed-text">
                                    (observed: {fixtureResult.preview.observedRevision})
                                  </span>
                                ) : null}
                              </p>
                            ) : null}
                            {fixtureResult.preview.diffLines.length > 0 ? (
                              <div className="mt-2 space-y-0.5 border border-rule bg-card p-2">
                                {fixtureResult.preview.diffLines.map((line, i) => (
                                  <div
                                    key={i}
                                    className={
                                      line.startsWith("-")
                                        ? "bg-status-failed-fill px-1.5 py-0.5 text-status-failed-text"
                                        : "bg-status-healthy-fill px-1.5 py-0.5 text-status-healthy-text"
                                    }
                                  >
                                    {line}
                                  </div>
                                ))}
                              </div>
                            ) : null}
                          </div>
                        ) : null}
                      </div>

                      {/* Job Transport Box for Isolated Kubernetes Jobs */}
                      {activeSpec.jobTransport ? (
                        <div className="border border-rule bg-inset p-2.5 font-mono text-meta">
                          <p className="font-semibold text-foreground">
                            Isolated Job structured I/O transport
                          </p>
                          <p className="mt-1 break-all text-neutral-700">
                            Image: <span className="text-foreground">{activeSpec.jobTransport.pinnedImage}</span>
                          </p>
                          <p className="mt-1 break-all text-neutral-700">
                            Input ({activeSpec.jobTransport.inputMode}): {activeSpec.jobTransport.inputPath}
                          </p>
                          <p className="mt-0.5 break-all text-neutral-700">
                            Output ({activeSpec.jobTransport.outputMode}): {activeSpec.jobTransport.outputPath}
                          </p>
                          <p className="mt-1.5 font-sans text-meta text-neutral-600">
                            {activeSpec.jobTransport.dataTransportNotice || jobTransportNotice}
                          </p>
                        </div>
                      ) : (
                        <p className="mt-auto text-meta text-neutral-600">{activeSpec.description}</p>
                      )}
                    </div>

                    {/* Column 3: RESULT CONTRACT & VERIFICATION */}
                    <div className="flex flex-col gap-3 border border-rule bg-card p-3.5">
                      <h3 className="font-mono text-kicker font-semibold tracking-[0.14em] text-steel-700 uppercase">
                        Result contract
                      </h3>
                      <div className="overflow-x-auto">
                        <table className="w-full border-collapse text-note">
                          <thead>
                            <tr className="border-b border-rule text-left font-mono text-meta text-neutral-600">
                              <th className="py-1 pr-2 font-normal">Field</th>
                              <th className="py-1 font-normal">Type / Unit</th>
                            </tr>
                          </thead>
                          <tbody className="divide-y divide-rule-soft">
                            {activeSpec.outputs.map((field) => (
                              <tr key={field.name}>
                                <td className="py-1.5 pr-2 font-mono text-meta font-medium text-foreground">
                                  {field.name}
                                  {field.required ? <span className="ml-1 text-status-failed-text">*</span> : null}
                                </td>
                                <td className="py-1.5 font-mono text-meta text-neutral-700">
                                  {field.type}
                                  {field.unit ? ` (${field.unit})` : ""}
                                </td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </div>

                      {activeSpec.verificationRules.length > 0 ? (
                        <div className="border border-status-healthy-line bg-status-healthy-fill/50 p-2.5">
                          <p className="flex items-center gap-1.5 font-mono text-meta font-semibold text-status-healthy-text">
                            <CheckCircle2 className="size-3.5" aria-hidden />
                            Verification rule
                          </p>
                          {activeSpec.verificationRules.map((rule) => (
                            <p key={rule.name} className="mt-1 font-mono text-meta text-foreground">
                              Observed <strong>{rule.observedKey}</strong> {rule.operator}{" "}
                              <strong>{rule.expectedRef}</strong>
                            </p>
                          ))}
                        </div>
                      ) : null}

                      <p className="mt-auto border-t border-rule-soft pt-2 text-meta text-neutral-600">
                        {activeSpec.capabilities?.recoveryBoundaryNotice ||
                          "Incident recovery is checked by the workflow."}
                      </p>
                    </div>
                  </div>

                  {/* Execution Behaviour Capabilities Ledger */}
                  <div className="border border-rule bg-card">
                    <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule bg-inset px-3.5 py-2">
                      <span className="font-mono text-kicker font-semibold tracking-[0.14em] text-steel-700 uppercase">
                        Execution behaviour & declared capabilities
                      </span>
                      <span className="font-mono text-meta text-neutral-700">
                        On target conflict →{" "}
                        <strong>{activeSpec.targetBinding?.onTargetConflict || "fail"}</strong>
                      </span>
                    </div>
                    <div className="grid grid-cols-1 gap-px bg-rule sm:grid-cols-2 xl:grid-cols-4">
                      <div className="bg-card p-3">
                        <span className="block font-mono text-meta text-neutral-600">Timeout & async</span>
                        <p className="mt-0.5 font-mono text-console font-semibold text-foreground">
                          {activeSpec.capabilities?.timeoutSeconds ?? 0}s ·{" "}
                          {activeSpec.capabilities?.asyncCompletion}
                        </p>
                        <p className="mt-1 text-meta text-neutral-600">
                          {activeSpec.capabilities?.asyncDetail}
                        </p>
                      </div>
                      <div className="bg-card p-3">
                        <span className="block font-mono text-meta text-neutral-600">Retries & cancellation</span>
                        <p className="mt-0.5 font-mono text-console font-semibold text-foreground">
                          Max {activeSpec.capabilities?.maxAttempts ?? 1} ·{" "}
                          {activeSpec.capabilities?.retryClassification}
                        </p>
                        <p className="mt-1 text-meta text-neutral-600">
                          Cancel: {activeSpec.capabilities?.cancellation}
                        </p>
                      </div>
                      <div className="bg-card p-3">
                        <span className="block font-mono text-meta text-neutral-600">Operation key & lost response</span>
                        <p className="mt-0.5 font-mono text-console font-semibold text-foreground">
                          {activeSpec.capabilities?.operationKeyTemplate}
                        </p>
                        <p className="mt-1 text-meta text-neutral-600">
                          Lost response → {activeSpec.capabilities?.reconciliation}
                        </p>
                      </div>
                      <div className="bg-card p-3">
                        <span className="block font-mono text-meta text-neutral-600">Verification & compensation</span>
                        <p className="mt-0.5 font-mono text-console font-semibold text-foreground">
                          {activeSpec.capabilities?.verification}
                        </p>
                        <p className="mt-1 text-meta text-neutral-600">
                          Compensation:{" "}
                          {activeSpec.capabilities?.compensation?.supported
                            ? activeSpec.capabilities.compensation.compensationActionId
                            : "Not required / unsupported"}
                        </p>
                      </div>
                    </div>
                  </div>

                  {/* Preview Fixture · No Production Call Panel */}
                  <div className="border border-rule bg-card">
                    <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule bg-inset px-3.5 py-2">
                      <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Fixture scenarios">
                        {FIXTURE_SCENARIOS.map((sc) => (
                          <button
                            key={sc.id}
                            type="button"
                            onClick={() => void runFixture(detail.actionId, sc.id, inspectedVersion)}
                            className={`border px-2.5 py-1 font-mono text-meta transition-colors ${
                              activeScenario === sc.id
                                ? "border-primary bg-primary text-primary-foreground font-semibold"
                                : "border-rule bg-card text-neutral-700 hover:bg-inset"
                            }`}
                          >
                            {sc.label}
                          </button>
                        ))}
                      </div>
                      <button
                        type="button"
                        onClick={() => setShowStructuredJson((v) => !v)}
                        className="inline-flex items-center gap-1.5 border border-rule bg-card px-2.5 py-1 font-mono text-meta text-neutral-700 hover:text-foreground"
                      >
                        <Code2 className="size-3.5" aria-hidden />
                        {showStructuredJson ? "Hide structured definition" : "View structured definition"}
                      </button>
                    </div>

                    {showStructuredJson ? (
                      <div className="border-b border-rule bg-inset p-3.5">
                        <pre className="max-h-64 overflow-auto border border-rule bg-card p-3 font-mono text-meta text-foreground">
                          {detail.canonicalJson}
                        </pre>
                      </div>
                    ) : null}

                    {fixtureResult ? (
                      <div className="grid grid-cols-1 gap-4 p-3.5 lg:grid-cols-2">
                        <div className="space-y-2.5">
                          <div className="flex flex-wrap items-center gap-2">
                            <FlaskConical className="size-4 text-steel-700" aria-hidden />
                            <span className="font-mono text-meta font-semibold text-steel-700">
                              Preview fixture · no production call
                            </span>
                            {fixtureTargetLabel ? (
                              <span className="font-mono text-meta text-neutral-600">
                                ({fixtureTargetLabel})
                              </span>
                            ) : null}
                          </div>
                          <p className="text-note text-neutral-700">{fixtureResult.summary}</p>
                          <ol className="space-y-1.5">
                            {fixtureResult.steps.map((st, idx) => (
                              <li key={`${st.name}-${idx}`} className="flex items-start gap-2 text-note">
                                {st.status === "passed" ? (
                                  <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-status-healthy-text" aria-hidden />
                                ) : st.status === "blocked" ? (
                                  <ShieldAlert className="mt-0.5 size-4 shrink-0 text-status-degraded-text" aria-hidden />
                                ) : (
                                  <XCircle className="mt-0.5 size-4 shrink-0 text-status-failed-text" aria-hidden />
                                )}
                                <span className="min-w-0">
                                  <strong className="font-medium text-foreground">{st.name}:</strong>{" "}
                                  <span className="text-neutral-700">{st.detail}</span>
                                </span>
                              </li>
                            ))}
                          </ol>
                          {fixtureResult.validationIssues.length > 0 ? (
                            <ul className="space-y-1 border border-status-failed-line bg-status-failed-fill p-2.5 font-mono text-meta text-status-failed-text">
                              {fixtureResult.validationIssues.map((iss, i) => (
                                <li key={`${iss.code}-${i}`}>
                                  [{iss.code}] {iss.field ? `${iss.field}: ` : ""}
                                  {iss.message}
                                </li>
                              ))}
                            </ul>
                          ) : null}
                        </div>

                        <div className="space-y-2.5">
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <StatusPill
                              tone={outcomeTone(fixtureResult.outcome)}
                              label={fixtureResult.valid ? "Preview valid" : fixtureResult.outcome.replaceAll("_", " ")}
                            />
                            <span className="font-mono text-meta text-neutral-600">
                              Example result · synthetic · credentials redacted
                            </span>
                          </div>
                          {fixtureResult.syntheticResultJson ? (
                            <pre className="max-h-56 overflow-auto border border-rule bg-inset p-3 font-mono text-meta text-foreground">
                              {fixtureResult.syntheticResultJson}
                            </pre>
                          ) : fixtureResult.sanitizedReceiptJson ? (
                            <pre className="max-h-56 overflow-auto border border-rule bg-inset p-3 font-mono text-meta text-foreground">
                              {fixtureResult.sanitizedReceiptJson}
                            </pre>
                          ) : (
                            <p className="border border-rule bg-inset p-3 font-mono text-meta text-neutral-600">
                              No downstream result emitted — contract or connection gate blocked execution.
                            </p>
                          )}
                          {fixtureResult.downstreamBindings.length > 0 ? (
                            <div className="flex flex-wrap gap-1.5">
                              {fixtureResult.downstreamBindings.map((b) => (
                                <span
                                  key={b.fieldName}
                                  className={`border px-2 py-0.5 font-mono text-meta ${
                                    b.bound
                                      ? "border-status-healthy-line bg-status-healthy-fill text-status-healthy-text"
                                      : "border-status-failed-line bg-status-failed-fill text-status-failed-text"
                                  }`}
                                >
                                  {b.fieldName}: {b.bound ? "bound" : "blocked"}
                                </span>
                              ))}
                            </div>
                          ) : null}
                        </div>
                      </div>
                    ) : null}
                  </div>
                </div>
              ) : null}

              {/* TAB 2: TEST CASES */}
              {activeTab === "test_cases" ? (
                <div className="space-y-3 p-4">
                  <div className="flex flex-wrap items-center justify-between gap-2 border border-rule bg-inset px-3.5 py-2.5">
                    <p className="text-note text-neutral-700">{safetyNotice}</p>
                    <ConsoleButton
                      tone="primary"
                      disabled={runningFixture}
                      onClick={() => void handleRunAllFixtures()}
                    >
                      <Play className="size-3.5" aria-hidden />
                      Run all 5 fixture tests
                    </ConsoleButton>
                  </div>
                  <div className="divide-y divide-rule border border-rule">
                    {FIXTURE_SCENARIOS.map((sc) => {
                      const res = suiteResults[sc.id]
                      return (
                        <div key={sc.id} className="flex flex-col gap-2 bg-card p-3.5 sm:flex-row sm:items-center sm:justify-between">
                          <div className="min-w-0">
                            <p className="font-cond text-name font-semibold text-foreground">{sc.label}</p>
                            <p className="text-note text-neutral-600">{sc.hint}</p>
                            {res ? (
                              <p className="mt-1 font-mono text-meta text-neutral-700">
                                {res.summary}
                              </p>
                            ) : null}
                          </div>
                          <div className="flex shrink-0 items-center gap-2">
                            {res ? (
                              <StatusPill
                                tone={outcomeTone(res.outcome)}
                                label={res.outcome.replaceAll("_", " ")}
                              />
                            ) : (
                              <StatusPill tone="unknown" label="Not run" />
                            )}
                            <ConsoleButton
                              tone="secondary"
                              disabled={runningFixture}
                              onClick={() => void runFixture(detail.actionId, sc.id, inspectedVersion)}
                            >
                              Run
                            </ConsoleButton>
                          </div>
                        </div>
                      )
                    })}
                  </div>
                </div>
              ) : null}

              {/* TAB 3: VERSIONS */}
              {activeTab === "versions" ? (
                <div className="space-y-3 p-4">
                  <p className="text-note text-neutral-700">
                    Published action versions are immutable and digest-pinned. Editing an action creates a separate draft without mutating historical versions.
                  </p>
                  <div className="overflow-x-auto border border-rule">
                    <table className="w-full border-collapse text-console">
                      <thead>
                        <tr className="border-b border-rule bg-inset text-left font-mono text-kicker tracking-[0.12em] text-neutral-600 uppercase">
                          <th className="px-3 py-2 font-normal">Version</th>
                          <th className="px-3 py-2 font-normal">Digest</th>
                          <th className="px-3 py-2 font-normal">Published</th>
                          <th className="px-3 py-2 font-normal">Summary</th>
                          <th className="px-3 py-2 font-normal">Inspect</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-rule-soft">
                        {[...detail.publishedVersions].reverse().map((ver) => (
                          <tr key={ver.version} className="hover:bg-inset/50">
                            <td className="px-3 py-2 font-mono text-note font-semibold text-foreground">
                              <span className="inline-flex items-center gap-1">
                                <Lock className="size-3 text-steel-700" aria-hidden />
                                v{ver.version}
                              </span>
                            </td>
                            <td className="px-3 py-2 font-mono text-meta text-neutral-700">
                              {ver.digest.slice(0, 22)}…
                            </td>
                            <td className="px-3 py-2 font-mono text-meta text-neutral-700">
                              {formatTimestamp(ver.publishedAtUnixMs)} · {ver.publishedBy}
                            </td>
                            <td className="px-3 py-2 text-note text-neutral-700">
                              {ver.summary || "—"}
                            </td>
                            <td className="px-3 py-2">
                              <ConsoleButton
                                tone="secondary"
                                onClick={() => {
                                  setInspectedVersion(ver.version)
                                  setActiveTab("definition")
                                }}
                              >
                                Inspect v{ver.version}
                              </ConsoleButton>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>
              ) : null}

              {/* TAB 4: USED BY */}
              {activeTab === "used_by" ? (
                <div className="p-4">
                  {detail.usedBy.length === 0 ? (
                    <div className="border border-rule bg-inset p-4 text-center">
                      <Layers className="mx-auto size-5 text-neutral-500" aria-hidden />
                      <p className="mt-2 font-cond text-name font-semibold text-foreground">
                        No workflow references recorded yet
                      </p>
                      <p className="mt-1 text-note text-neutral-600">
                        Workflows and pipelines pinning this action version will appear here once authored.
                      </p>
                    </div>
                  ) : (
                    <ul className="divide-y divide-rule border border-rule">
                      {detail.usedBy.map((u) => (
                        <li key={`${u.namespace}/${u.name}/${u.stepName}`} className="flex items-center justify-between px-3.5 py-2.5 text-note">
                          <span className="font-mono text-foreground">
                            {u.kind} {u.namespace}/{u.name} ({u.stepName})
                          </span>
                          <StatusPill tone="healthy" label={`Pinned v${u.pinnedVersion}`} />
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              ) : null}
            </Blueprint>
          </div>
        ) : null}
      </div>
    </div>
  )
}
