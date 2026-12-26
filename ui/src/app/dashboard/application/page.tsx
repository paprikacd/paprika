"use client"

import { ConnectError } from "@connectrpc/connect"
import Link from "next/link"
import { useSearchParams } from "next/navigation"
import { Suspense, useCallback, useEffect, useMemo, useState } from "react"

import {
  ApplicationAlertsLink,
  ApplicationAlertsSection,
  ApplicationDashboards,
  ApplicationMetricsLink,
} from "@/components/dashboard/application-insights"
import { ApplicationHealth } from "@/components/dashboard/application-health"
import { ApplicationSayProvider, counted } from "@/components/dashboard/application-parts"
import { ObservedApplicationDetail } from "@/components/dashboard/application-placements"
import { ApplicationPromotionWorkbench } from "@/components/dashboard/application-promotion-workbench"
import { ApplicationReleaseHistory } from "@/components/dashboard/application-release-history"
import { ArtifactReleaseComposer } from "@/components/dashboard/artifact-release-composer"
import { DeploymentExecutionJournal } from "@/components/dashboard/deployment-execution-journal"
import { DeploymentPreflightWorkbench } from "@/components/dashboard/deployment-preflight-workbench"
import { IncidentReplay } from "@/components/dashboard/incident-replay"
import { InvestigationCasebook } from "@/components/dashboard/investigation-casebook"
import { ReleaseRollbackPlanPanel } from "@/components/dashboard/release-rollback-plan"
import { ResourceDetailPanel, type InspectedResource } from "@/components/dashboard/resource-detail-panel"
import { mergeResourcesFromApplication, resourceKey, type FlatTreeNode } from "@/components/dashboard/resource-list-table"
import { RunbookEvidenceChecklist } from "@/components/dashboard/runbook-evidence-checklist"
import { usePublishConsoleScope } from "@/components/layout/console-header"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { ActionMenu } from "@/components/ui/action-menu"
import { consoleButtonClass } from "@/components/ui/console-button"
import { GuardedButton } from "@/components/ui/guarded-button"
import { MorphTabPanel, type MorphTabDirection } from "@/components/ui/morph-tabs"
import { AccessRefusal, DataClass, DataState } from "@/gen/paprika/v1/api_pb"
import { ApplicationAccessProvider } from "@/lib/access"
import { useConnection } from "@/lib/connection-context"
import { FOCUSED_REFRESH_INTERVAL_MS, useFocusedRefresh } from "@/lib/fleet-refresh"
import { applicationClient as client, isApplicationNotFound, useApplicationData } from "@/lib/use-application-data"

import {
  APPLICATION_PANEL_ID,
  APPLICATION_TABS,
  ApplicationTabs,
  applicationTabId,
  isApplicationTab,
  type ApplicationTab,
} from "./application-tabs"
import { applicationSay, phaseTone, syncState } from "./application-words"
import { HIDDEN_GATE, gateFor } from "./data-gates"
import { ManifestTab } from "./manifest-tab"
import { Overview } from "./overview"
import { PipelinesTab } from "./pipelines-tab"
import { PolicyTab } from "./policy-tab"
import { ResourcesTab } from "./resources-tab"
import { useRollbackReview } from "./use-rollback-review"

/** The sections that read the live objects. */
const RESOURCE_TABS: readonly ApplicationTab[] = ["overview", "resources", "health"]

function ApplicationDetail() {
  const searchParams = useSearchParams()
  const namespace = searchParams.get("namespace") ?? ""
  const name = searchParams.get("name") ?? ""

  const tabParam = searchParams.get("tab")
  const [appliedTabParam, setAppliedTabParam] = useState<string | null>(null)
  const [notice, setNotice] = useState("")
  const [busyAction, setBusyAction] = useState<string | null>(null)
  const [tab, setTab] = useState<ApplicationTab>(() => (isApplicationTab(tabParam) ? tabParam : "overview"))
  if (tabParam && appliedTabParam !== tabParam) {
    setAppliedTabParam(tabParam)
    if (isApplicationTab(tabParam)) setTab(tabParam)
  }
  const [selected, setSelected] = useState<InspectedResource | null>(null)
  const { reportRequestOutcome } = useConnection()
  const [tabDirection, setTabDirection] = useState<MorphTabDirection>("right")
  const [sectionSay, setSectionSay] = useState<string | null>(null)

  const queries = useApplicationData(namespace, name, RESOURCE_TABS.includes(tab))
  const application = queries.application.data?.application ?? null
  const observation = queries.observation.data?.summary
  const observationOnly = !application && isApplicationNotFound(queries.application.error)
  const releases = queries.releases.data?.releases
  const tree = queries.tree.data?.nodes
  const sources = queries.sources.data?.sources
  const ownership = application?.operations ?? queries.ownership.data?.ownership
  const lifecycle = queries.lifecycle.data?.lifecycle?.phases
  const loading = queries.application.isPending || (observationOnly && queries.observation.isPending)
  const error = queries.application.isError
    ? application
      ? "Could not refresh this application. Showing the last available observation."
      : "Could not load this application. Check your access and connection, then retry."
    : null
  const refreshedAt = (observationOnly ? queries.observation.dataUpdatedAt : queries.application.dataUpdatedAt) || undefined
  const fetchData = queries.refresh

  useFocusedRefresh(fetchData, {
    enabled: Boolean(namespace && name), refreshOnMount: false,
    onRequestOutcome: reportRequestOutcome,
  })
  useEffect(() => {
    if (!loading) reportRequestOutcome(!queries.application.isError || (observationOnly && Boolean(observation) && !queries.observation.isError))
  }, [loading, queries.application.isError, queries.observation.isError, observationOnly, observation, reportRequestOutcome])

  usePublishConsoleScope({
    indexGeneration: queries.observation.data?.indexGeneration ?? queries.sources.data?.indexGeneration,
    refreshedAt, isRefreshing: queries.application.isFetching || queries.observation.isFetching,
    intervalMs: FOCUSED_REFRESH_INTERVAL_MS,
  })

  const ownershipGate = useMemo(
    () => application?.operations ? { ...HIDDEN_GATE, visible: application.operations.state === DataState.OK } : gateFor(sources, DataClass.OWNERSHIP),
    [application, sources]
  )
  const lifecycleGate = useMemo(() => gateFor(sources, DataClass.LIFECYCLE), [sources])

  const appReleases = useMemo(
    () =>
      (releases ?? [])
        .filter((r) => r.application === name && r.namespace === namespace)
        .sort((a, b) => Number(b.createdAt) - Number(a.createdAt)),
    [releases, namespace, name]
  )

  const currentRelease = useMemo(() => {
    if (!application?.releaseRef) return null
    return (
      appReleases.find(
        (r) => r.name === application.releaseRef && r.namespace === application.namespace
      ) ?? null
    )
  }, [application, appReleases])

  // The tree RPC is the authority. Only when it returns nothing do we fall
  // back to the flat resource list carried on the Application itself.
  const treeNodes = useMemo<FlatTreeNode[]>(() => {
    if (tree && tree.length > 0) return tree as unknown as FlatTreeNode[]
    if (!application) return []
    return mergeResourcesFromApplication(application).map((r) => ({
      ...r,
      parentKind: "",
      parentName: "",
      managed: true,
    }))
  }, [tree, application])

  // A `?resource=Kind/name` link lands directly on that resource's sheet: a
  // link about "deployment/web" should open web, not just the application that
  // owns it. The param is honoured once, then the sheet belongs to the reader.
  const resourceParam = searchParams.get("resource")
  const [appliedResourceParam, setAppliedResourceParam] = useState<string | null>(null)
  if (resourceParam && appliedResourceParam !== resourceParam && treeNodes.length > 0) {
    const node = treeNodes.find((n) => resourceKey(n) === resourceParam)
    if (node) {
      setAppliedResourceParam(resourceParam)
      setSelected({
        kind: node.kind,
        name: node.name,
        namespace: node.namespace,
        syncStatus: node.syncStatus ?? "",
        health: node.health ?? "",
        healthMessage: node.healthMessage ?? "",
      })
    }
  }

  const runAction = useCallback(
    async (key: string, label: string, run: () => Promise<unknown>) => {
      setBusyAction(key)
      setNotice("")
      try {
        await run()
        setNotice(`${label} accepted.`)
      } catch (err) {
        console.error(err)
        const refused = err instanceof ConnectError && err.findDetails(AccessRefusal).length > 0
        setNotice(refused ? err.rawMessage : `${label} failed.`)
        setBusyAction(null)
        return
      }
      // A refresh that fails is a refresh problem, not an action problem.
      // The poll's own backoff will report it.
      await fetchData().catch(() => {})
      setBusyAction(null)
    },
    [fetchData]
  )
  const sync = () => runAction("sync", "Sync", () => client.syncApplication({ namespace, name }))
  const rollback = useRollbackReview(namespace, fetchData)

  const changeTab = (next: ApplicationTab) => {
    const at = (id: ApplicationTab) => APPLICATION_TABS.findIndex((item) => item.id === id)
    setTabDirection(at(next) >= at(tab) ? "right" : "left")
    setTab(next)
  }

  if (!namespace || !name) {
    return (
      <>
        <PageHead title="Application" line={false} />
        <LineState kind="empty" title="This page needs a namespace and a name in the address." className="mt-6" />
      </>
    )
  }

  if (loading && !application) {
    return (
      <div aria-busy="true">
        <PageHead title={name} crumbs={[{ label: name }]} line={false} />
        <LineState kind="loading" title={`Loading ${namespace}/${name}`} className="mt-6" />
      </div>
    )
  }

  if (observationOnly && observation) return <ObservedApplicationDetail application={observation} refreshError={queries.observation.isError} />

  if (!application) {
    return (
      <>
        <PageHead title={name} crumbs={[{ label: name }]} line={false} />
        <LineState
          kind={error ? "error" : "empty"}
          title={error ? "Application unavailable" : "Application not found"}
          className="mt-6"
        >
          {error ?? `No application named ${name} in ${namespace}.`}
        </LineState>
      </>
    )
  }

  const healthTone = phaseTone(observation?.health || application.health || application.phase)
  const { differing } = syncState(application, observation)
  const projectScope = application.project.includes("/")
    ? application.project
    : `${application.namespace}/${application.project}`
  const section = APPLICATION_TABS.find((item) => item.id === tab)

  return (
    <ApplicationSayProvider value={setSectionSay}>
      <PageHead
        title={application.name}
        line={false}
        crumbs={[
          ...(application.project
            ? [
                {
                  label: application.project,
                  href: `/dashboard/applications/?project=${encodeURIComponent(projectScope)}`,
                },
              ]
            : []),
          { label: application.name },
          ...(section && tab !== "overview" ? [{ label: section.label }] : []),
        ]}
        say={
          sectionSay ??
          applicationSay({
            application,
            observation,
            health: healthTone,
            phases: lifecycle,
            ownership: ownershipGate.visible ? ownership : undefined,
          })
        }
        actions={
          <>
            <ApplicationMetricsLink namespace={namespace} name={name} />
            <ApplicationAlertsLink namespace={namespace} name={name} />
            <Link
              href={`/dashboard/diff/?${new URLSearchParams({ namespace, name })}`}
              className={consoleButtonClass("quiet")}
            >
              {differing ? `${counted(differing, "differs", "differ")} from Git` : "Compare with Git"}
            </Link>
            <GuardedButton needs="applications.sync" onClick={() => void sync()} disabled={busyAction === "sync"}>
              {busyAction === "sync" ? "Working" : "Sync now"}
            </GuardedButton>
            <ActionMenu
              label="More actions"
              align="end"
              groups={[
                {
                  id: "more",
                  items: [
                    {
                      id: "rollback",
                      label: "Go back to an earlier release",
                      description: "See what would change first",
                      disabled: !currentRelease || rollback.submitting,
                    },
                    { id: "runbook", label: "Open the runbook" },
                    { id: "journal", label: "Open the journal" },
                  ],
                },
              ]}
              onSelect={(item) => {
                if (item.id === "runbook" || item.id === "journal") changeTab(item.id)
                if (item.id === "rollback" && currentRelease) {
                  changeTab("releases")
                  rollback.open(currentRelease)
                }
              }}
            />
          </>
        }
      />
      <ApplicationTabs value={tab} onValueChange={changeTab} className="mt-2.5" />

      {notice ? <p role="status" className="pt-3">{notice}</p> : null}
      {error ? <p role="alert" className="pt-3 text-status-failed-text">{error}</p> : null}
      {RESOURCE_TABS.includes(tab) && (queries.tree.isPending || queries.tree.isError) ? (
        <p role="status" className="pt-3 text-note text-muted-foreground">
          {queries.tree.isError ? "Live resource details are unavailable. Showing the application's recorded resources." : "Loading live resource details…"}
        </p>
      ) : null}
      {queries.releases.isError ? <p role="status" className="pt-3 text-note">Release details could not be refreshed.</p> : null}

      <MorphTabPanel
        key={tab}
        id={APPLICATION_PANEL_ID}
        labelledBy={applicationTabId(tab)}
        direction={tabDirection}
        className="min-w-0 pt-3"
      >
        {tab === "overview" ? (
          <Overview
            application={application}
            observation={observation}
            release={currentRelease}
            releases={appReleases}
            lifecycle={lifecycle}
            lifecycleGate={lifecycleGate}
            commit={queries.commit.data?.commit}
            ownership={ownership}
            ownershipGate={ownershipGate}
            nodes={treeNodes}
            differing={differing}
            busyAction={busyAction}
            onGateAction={(gate, action) =>
              void runAction(`gate:${gate}`, action === "approve" ? "Approval" : "Rejection", () =>
                action === "approve"
                  ? client.approveGate({ namespace, name, gate })
                  : client.rejectGate({ namespace, name, gate })
              )
            }
            onSelectResource={setSelected}
            onOpenTab={changeTab}
          />
        ) : null}

        {tab === "resources" ? (
          <ResourcesTab
            application={application}
            nodes={treeNodes}
            differing={differing}
            selected={selected}
            onSelect={setSelected}
          />
        ) : null}

        {tab === "health" ? (
          <ApplicationHealth
            application={application}
            release={currentRelease}
            resources={treeNodes}
            observedAt={refreshedAt}
            releaseLoading={queries.releases.isPending}
            onSelectResource={setSelected}
          >
            <ApplicationAlertsSection namespace={namespace} name={name} />
            <ApplicationDashboards namespace={namespace} name={name} unhealthy={healthTone !== "healthy"} />
          </ApplicationHealth>
        ) : null}

        {tab === "manifest" ? <ManifestTab application={application} /> : null}

        {tab === "releases" ? (
          <ApplicationReleaseHistory
            releases={appReleases}
            applicationName={name}
            currentReleaseName={application.releaseRef}
            rollingBack={rollback.submitting ? rollback.release?.name ?? null : null}
            selectedReleaseName={rollback.release?.name ?? null}
            onRollback={rollback.open}
          >
            {rollback.release ? (
              <ReleaseRollbackPlanPanel
                className="mt-8"
                sourceReleaseName={rollback.release.name}
                onClose={rollback.close}
                {...rollback.panel}
              />
            ) : null}
          </ApplicationReleaseHistory>
        ) : null}

        {tab === "promotion" ? (
          <ApplicationPromotionWorkbench
            namespace={namespace}
            name={name}
            onMutated={() => void fetchData().catch(() => {})}
          />
        ) : null}

        {tab === "preflight" ? (
          <DeploymentPreflightWorkbench
            namespace={namespace}
            name={name}
            stages={application.stages.map((s) => s.name)}
            defaultStage={application.currentStage}
          />
        ) : null}

        {tab === "pipelines" ? <PipelinesTab application={application} /> : null}

        {tab === "journal" ? (
          <DeploymentExecutionJournal
            namespace={namespace}
            name={name}
            defaultReleaseName={application.releaseRef}
          />
        ) : null}

        {tab === "runbook" ? (
          <RunbookEvidenceChecklist
            namespace={namespace}
            application={name}
            project={application.project || "default"}
            liveRevision={application.sourceRevision || application.revision}
          />
        ) : null}

        {tab === "casebook" ? (
          <InvestigationCasebook
            namespace={namespace}
            application={name}
            project={application.project || "default"}
          />
        ) : null}

        {tab === "replay" ? (
          <IncidentReplay
            namespace={namespace}
            application={name}
            project={application.project || "default"}
            initialCaseId={searchParams.get("caseId") ?? ""}
          />
        ) : null}

        {tab === "artifact" ? <ArtifactReleaseComposer namespace={namespace} name={name} /> : null}

        {tab === "policy" ? (
          <PolicyTab
            application={application}
            release={currentRelease}
            manualSyncBusy={busyAction === "sync"}
            onManualSync={() => void sync()}
          />
        ) : null}
      </MorphTabPanel>

      {selected ? (
        <ResourceDetailPanel
          applicationNamespace={application.namespace}
          applicationName={application.name}
          resource={selected}
          onClose={() => setSelected(null)}
        />
      ) : null}
    </ApplicationSayProvider>
  )
}

function ApplicationWithAccess() {
  const searchParams = useSearchParams()
  return (
    <ApplicationAccessProvider namespace={searchParams.get("namespace") ?? ""} name={searchParams.get("name") ?? ""}>
      <ApplicationDetail />
    </ApplicationAccessProvider>
  )
}

export default function ApplicationDetailPage() {
  return (
    <Suspense
      fallback={
        <p role="status" className="py-12 text-(--text-secondary)">
          Loading application…
        </p>
      }
    >
      <ApplicationWithAccess />
    </Suspense>
  )
}
