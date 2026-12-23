"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import {
  WorkflowActionContractSpec,
  type WorkflowActionAdapter,
  type WorkflowActionDetail,
  type WorkflowActionFixtureResult,
  type WorkflowActionSummary,
  type WorkflowActionValidationIssue,
} from "@/gen/paprika/v1/api_pb"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

import { ActionDraftForm, type ActionDraftFields } from "./action-draft-form"
import { ActionDrawing } from "./action-drawing"
import {
  ActionPromises,
  ActionSetup,
  ActionTests,
  ActionUsedBy,
  ActionVersions,
  TryResult,
  TRIES,
  tryWords,
} from "./action-facts"
import { FIELD, Notice } from "./page-bits"
import { ViewTabs } from "./view-tabs"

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

type WorkbenchTab = "promises" | "setup" | "tests" | "versions" | "used"

type Banner = { tone: React.ComponentProps<typeof Notice>["tone"]; text: string }

function defaultClient(): WorkflowActionClient {
  return createPromiseClient(PaprikaService, createTransport()) as unknown as WorkflowActionClient
}

/** The steps a workflow can be built from: what each is given, does and gives back. */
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
    "A try is pretend. Nothing on a cluster is touched."
  )
  const [jobTransportNotice, setJobTransportNotice] = useState(
    "A job reads and writes only at the paths written here."
  )
  const [credNotice, setCredNotice] = useState(
    "Secrets are read from the connection at the moment it runs, and are never kept with the inputs or the receipt."
  )

  const [selectedActionId, setSelectedActionId] = useState<string>("")
  const [detail, setDetail] = useState<WorkflowActionDetail | null>(null)
  const [inspectedVersion, setInspectedVersion] = useState<number | null>(null)
  const [activeTab, setActiveTab] = useState<WorkbenchTab>("promises")
  const [selectedConnection, setSelectedConnection] = useState<string>("")

  // Draft editing state
  const [draftFields, setDraftFields] = useState<ActionDraftFields | null>(null)
  const [publishSummary, setPublishSummary] = useState("")
  const [savingDraft, setSavingDraft] = useState(false)
  const [publishing, setPublishing] = useState(false)
  const [actionBanner, setActionBanner] = useState<Banner | null>(null)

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
        setError(err instanceof Error ? err.message : "The try did not run")
      } finally {
        setRunningFixture(false)
      }
    },
    [api, namespace, project, selectedConnection]
  )

  const init = useCallback(
    async (stillWanted: () => boolean = () => true) => {
      try {
        const list = await loadList()
        if (!stillWanted()) return
        setLoading(false)
        setError(null)
        if (list.length === 0) return
        const initialId = list[0].actionId
        setSelectedActionId(initialId)
        await loadActionDetail(initialId)
        if (!stillWanted()) return
        const resp = await api.testWorkflowActionFixture({
          namespace,
          project,
          actionId: initialId,
          scenario: "valid_change",
        })
        if (stillWanted() && resp.result) {
          setFixtureResult(resp.result)
          setFixtureTargetLabel(resp.evaluatedTargetLabel)
          setSuiteResults({ valid_change: resp.result })
        }
      } catch (err) {
        if (!stillWanted()) return
        setLoading(false)
        setError(err instanceof Error ? err.message : "Failed to load workflow actions")
      }
    },
    [api, loadActionDetail, loadList, namespace, project]
  )

  useEffect(() => {
    let wanted = true
    void (async () => init(() => wanted))()
    return () => {
      wanted = false
    }
  }, [init])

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

  const handleSelectAction = async (actionId: string) => {
    setSelectedActionId(actionId)
    setDraftFields(null)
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
    setDraftFields({
      title: activeSpec.title,
      description: activeSpec.description,
      timeoutSeconds: activeSpec.capabilities?.timeoutSeconds ?? 60,
      maxAttempts: activeSpec.capabilities?.maxAttempts ?? 2,
      onTargetConflict: activeSpec.targetBinding?.onTargetConflict || "refresh_and_replan",
      reconciliation: activeSpec.capabilities?.reconciliation || "reconcile_target_before_retry",
      pinnedImage: activeSpec.jobTransport?.pinnedImage ?? "",
    })
    setActionBanner(null)
  }

  const handleSaveDraft = async () => {
    if (!detail || !activeSpec || !draftFields) return
    setSavingDraft(true)
    setActionBanner(null)
    try {
      const updatedSpec = new WorkflowActionContractSpec({
        ...activeSpec,
        title: draftFields.title,
        description: draftFields.description,
        targetBinding: activeSpec.targetBinding
          ? { ...activeSpec.targetBinding, onTargetConflict: draftFields.onTargetConflict }
          : undefined,
        capabilities: activeSpec.capabilities
          ? {
              ...activeSpec.capabilities,
              timeoutSeconds: draftFields.timeoutSeconds,
              maxAttempts: draftFields.maxAttempts,
              reconciliation: draftFields.reconciliation,
            }
          : undefined,
        jobTransport: activeSpec.jobTransport
          ? { ...activeSpec.jobTransport, pinnedImage: draftFields.pinnedImage }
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
        setDraftFields(null)
        setActionBanner({
          tone: resp.validForPublish ? "good" : "warn",
          text: resp.validForPublish
            ? `Draft ${resp.action.draft?.draftVersion ?? ""} is saved. What is published did not change.`
            : `The draft is saved, with ${resp.validationIssues.length} to fix before you publish it.`,
        })
        await loadList()
        await runFixture(detail.actionId, activeScenario, 0)
      }
    } catch (err) {
      setActionBanner({
        tone: "fail",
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
        setDraftFields(null)
        setActionBanner({
          tone: "good",
          text: `Version ${resp.publishedVersion?.version ?? ""} is published. It cannot be changed any more.`,
        })
        await loadList()
      }
    } catch (err) {
      setActionBanner({
        tone: "fail",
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
      for (const sc of TRIES) {
        const resp = await api.testWorkflowActionFixture({
          namespace,
          project,
          actionId: detail.actionId,
          version: inspectedVersion ?? 0,
          scenario: sc.value,
          connectionId: selectedConnection,
        })
        if (resp.result) {
          nextSuite[sc.value] = resp.result
          if (sc.value === activeScenario) {
            setFixtureResult(resp.result)
            setFixtureTargetLabel(resp.evaluatedTargetLabel)
          }
        }
      }
      setSuiteResults(nextSuite)
    } catch (err) {
      setError(err instanceof Error ? err.message : "The tries did not run")
    } finally {
      setRunningFixture(false)
    }
  }

  if (loading || actions.length === 0) {
    return (
      <>
        <PageHead title="Actions" line={false} />
        {loading ? (
          <LineState kind="loading" title="Reading the actions" className="mt-6" />
        ) : error ? (
          <LineState
            kind="error"
            title="The actions did not load."
            className="mt-6"
            action={<ConsoleButton onClick={() => void init()}>Try again</ConsoleButton>}
          >
            {error}
          </LineState>
        ) : (
          <LineState kind="empty" title="No action here yet" className="mt-6">
            An action is one thing a workflow can do. The ones that come with Paprika show up here
            once the control plane offers them.
          </LineState>
        )}
        {adapters.length > 0 ? <WaysToRun adapters={adapters} className="mt-10 max-w-md" /> : null}
      </>
    )
  }

  const latest = detail?.publishedVersions[detail.publishedVersions.length - 1]
  const draftIssues = detail?.draft?.validationIssues ?? []
  const connections = activeSpec?.targetBinding?.permittedConnections ?? []
  const verdict = fixtureResult ? tryWords(fixtureResult) : null
  const inUse = latest ? `Version ${latest.version} is in use` : "Nothing is published"
  const drafted = detail?.draft ? `, version ${detail.draft.draftVersion} is a draft` : ""
  const say = activeSpec
    ? `${activeSpec.title}. ${inUse}${drafted}. ${activeSpec.effectType === "read" ? "It only looks." : "It changes something."}`
    : `${actions.length} actions.`

  return (
    <div>
      <PageHead
        title="Actions"
        say={say}
        line={false}
        actions={
          detail && activeSpec ? (
            <>
              <ConsoleButton onClick={openDraftEditor}>
                {detail.draft ? `Edit draft ${detail.draft.draftVersion}` : "Make a draft"}
              </ConsoleButton>
              {detail.draft ? (
                <ConsoleButton
                  tone="primary"
                  disabled={!detail.draft.validForPublish || publishing}
                  onClick={() => void handlePublish()}
                >
                  {publishing ? "Publishing" : `Publish version ${detail.draft.draftVersion}`}
                </ConsoleButton>
              ) : null}
            </>
          ) : null
        }
      />

      <div className="mt-6 grid items-start gap-x-9 gap-y-9 xl:grid-cols-[minmax(0,1fr)_230px]">
        {detail && activeSpec ? (
          <div className="min-w-0">
            <ActionDrawing spec={activeSpec} result={fixtureResult} />

            {actionBanner ? (
              <Notice tone={actionBanner.tone} className="pt-3 font-medium">
                {actionBanner.text}
              </Notice>
            ) : null}
            {error ? (
              <Notice tone="fail" className="pt-3">
                {error}
              </Notice>
            ) : null}
            {inspectedVersion !== null ? (
              <Notice className="flex flex-wrap items-center gap-x-4 gap-y-2 pt-3">
                <span>You are looking at version {inspectedVersion}, exactly as it was published.</span>
                <ConsoleButton onClick={() => setInspectedVersion(null)}>
                  Back to the one in use
                </ConsoleButton>
              </Notice>
            ) : null}
            {draftIssues.length > 0 ? (
              <Notice tone="fail" className="pt-3">
                <p className="font-semibold">
                  {draftIssues.length} to fix before the draft can be published
                </p>
                <ul>
                  {draftIssues.map((issue, index) => (
                    <li key={`${issue.code}-${index}`}>
                      {issue.field ? `${issue.field}: ` : ""}
                      {issue.message}
                    </li>
                  ))}
                </ul>
              </Notice>
            ) : null}

            {draftFields ? (
              <ActionDraftForm
                fields={draftFields}
                onChange={setDraftFields}
                publishSummary={publishSummary}
                onPublishSummary={setPublishSummary}
                usesJob={activeSpec.executor === "kubernetes_job"}
                saving={savingDraft}
                onSave={() => void handleSaveDraft()}
                onClose={() => setDraftFields(null)}
              />
            ) : null}

            <div className="flex flex-wrap items-center gap-x-3.5 gap-y-2.5 pt-7">
              <span className="font-medium">Try it with</span>
              <Seg
                label="Try it with"
                options={TRIES.map(({ value, label }) => ({
                  value,
                  label,
                  disabled: runningFixture,
                }))}
                value={activeScenario}
                onValueChange={(scenario) =>
                  void runFixture(detail.actionId, scenario, inspectedVersion)
                }
              />
              {connections.length > 0 ? (
                <select
                  aria-label="Connection to try it on"
                  value={selectedConnection}
                  onChange={(e) => {
                    setSelectedConnection(e.target.value)
                    void runFixture(detail.actionId, activeScenario, inspectedVersion, e.target.value)
                  }}
                  className={cn(FIELD, "h-[30px] w-auto max-w-full text-note")}
                >
                  {connections.map((connection) => (
                    <option key={connection} value={connection}>
                      {connection}
                    </option>
                  ))}
                </select>
              ) : null}
              {verdict ? <StatusPill tone={verdict.tone} label={verdict.label} /> : null}
            </div>

            <div className="mt-6 grid items-start gap-x-9 gap-y-8 lg:grid-cols-[minmax(0,11fr)_minmax(0,9fr)]">
              <section
                aria-label={`About ${activeSpec.title}`}
                className="min-w-0 border-t-2 border-line pt-1"
              >
                <ViewTabs
                  label={`About ${activeSpec.title}`}
                  tabs={[
                    { value: "promises", label: "Promises" },
                    { value: "setup", label: "Setup" },
                    { value: "tests", label: "Tests", count: TRIES.length },
                    {
                      value: "versions",
                      label: "Versions",
                      count: detail.publishedVersions.length,
                    },
                    { value: "used", label: "Used by", count: detail.usedBy.length },
                  ]}
                  value={activeTab}
                  onValueChange={setActiveTab}
                  className="mb-2 gap-5"
                />
                {activeTab === "promises" ? <ActionPromises spec={activeSpec} /> : null}
                {activeTab === "setup" ? (
                  <ActionSetup
                    spec={activeSpec}
                    canonicalJson={detail.canonicalJson}
                    credentialNotice={credNotice}
                    transportNotice={jobTransportNotice}
                  />
                ) : null}
                {activeTab === "tests" ? (
                  <ActionTests
                    results={suiteResults}
                    running={runningFixture}
                    notice={safetyNotice}
                    onRun={(scenario) => void runFixture(detail.actionId, scenario, inspectedVersion)}
                    onRunAll={() => void handleRunAllFixtures()}
                  />
                ) : null}
                {activeTab === "versions" ? (
                  <ActionVersions
                    versions={detail.publishedVersions}
                    onLook={(version) => {
                      setInspectedVersion(version)
                      setActiveTab("promises")
                    }}
                  />
                ) : null}
                {activeTab === "used" ? <ActionUsedBy usedBy={detail.usedBy} /> : null}
              </section>

              <Section title="What the try shows" meta={fixtureTargetLabel || undefined}>
                <TryResult result={fixtureResult} notice={safetyNotice} />
              </Section>
            </div>
          </div>
        ) : (
          <div>
            {error ? <Notice tone="fail">{error}</Notice> : <p>Reading the action.</p>}
          </div>
        )}

        <div className="grid min-w-0 gap-7 sm:grid-cols-2 xl:grid-cols-1">
          <Section title={actions.length === 1 ? "One action" : `${actions.length} actions`}>
            <ul aria-label="Actions">
              {actions.map((item) => {
                const on = item.actionId === selectedActionId
                return (
                  <li
                    key={`${item.namespace}/${item.actionId}`}
                    className="border-b border-rule last:border-b-0"
                  >
                    <button
                      type="button"
                      aria-pressed={on}
                      title={`${item.actionId}, ${item.executor}, ${item.effectType}`}
                      onClick={() => void handleSelectAction(item.actionId)}
                      className="group flex min-h-[38px] w-full cursor-pointer items-baseline gap-3 py-1.5 text-left pointer-coarse:min-h-11"
                    >
                      <b
                        className={cn(
                          "mr-auto min-w-0 font-cond text-[18px] leading-6 font-semibold group-hover:underline",
                          on && "underline decoration-[3px] underline-offset-4",
                        )}
                      >
                        {item.title || item.actionId}
                      </b>
                      <span className="flex-none text-note text-muted-foreground">
                        {item.hasDraft
                          ? `draft ${item.draftVersion}`
                          : `v${item.latestPublishedVersion}`}
                      </span>
                    </button>
                  </li>
                )
              })}
            </ul>
          </Section>
          <WaysToRun adapters={adapters} />
        </div>
      </div>
    </div>
  )
}

function WaysToRun({
  adapters,
  className,
}: {
  adapters: readonly WorkflowActionAdapter[]
  className?: string
}) {
  return (
    <Section title="Ways to run one" className={className}>
      <ul>
        {adapters.map((adapter) => {
          const ready = adapter.status === "supported"
          return (
            <li key={adapter.kind} className="border-b border-rule py-2 last:border-b-0">
              <span className="flex items-center gap-3">
                <span className="mr-auto min-w-0">{adapter.displayName}</span>
                <StatusPill tone={ready ? "healthy" : "pending"} label={ready ? "Ready" : "Not yet"} />
              </span>
              <span className="block text-note text-muted-foreground">
                {ready ? adapter.summary : adapter.unavailableReason || adapter.summary}
                {ready && adapter.requiresPinnedImage ? " Its image has to be pinned by digest." : ""}
              </span>
            </li>
          )
        })}
      </ul>
    </Section>
  )
}
