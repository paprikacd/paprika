"use client"

import Link from "next/link"
import { useState, type ReactNode } from "react"

import { safeOperationalLink } from "@/components/dashboard/application-operations"
import { ApplicationPlacements } from "@/components/dashboard/application-placements"
import {
  Nothing,
  Row,
  SMALL_BUTTON,
  TEXT_LINK,
  TextTabs,
  counted,
} from "@/components/dashboard/application-parts"
import { objectivesOf, percentage } from "@/components/dashboard/application-slos"
import { OperationalLinkIcon } from "@/components/dashboard/operational-link-icon"
import type { InspectedResource } from "@/components/dashboard/resource-detail-panel"
import type { FlatTreeNode } from "@/components/dashboard/resource-list-table"
import { UptimeStrip } from "@/components/dashboard/uptime-history"
import { useHealthClock } from "@/components/dashboard/use-health-clock"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { CopyField } from "@/components/ui/copy-field"
import { GuardedButton } from "@/components/ui/guarded-button"
import { ResizablePanes } from "@/components/ui/resizable-panes"
import { StatusPill } from "@/components/ui/status-chip"
import type { Application, CommitInfo, LifecyclePhaseStatus, Ownership, Release } from "@/gen/paprika/v1/api_pb"
import { useRefusal } from "@/lib/access"
import type { FleetApplicationSummary } from "@/lib/fleet-client"
import { cn } from "@/lib/utils"

import type { ApplicationTab } from "./application-tabs"
import { formatAge, phaseTone, releaseWords } from "./application-words"
import { commitIsUsable, type SurfaceGate } from "./data-gates"
import { Journey } from "./journey"
import { WhatItRuns } from "./what-it-runs"

const latency = (ms: bigint) => (Number(ms) >= 1000 ? `${(Number(ms) / 1000).toFixed(1)} s` : `${ms} ms`)

export function Overview({
  application,
  observation,
  release,
  releases,
  lifecycle,
  lifecycleGate,
  commit,
  ownership,
  ownershipGate,
  nodes,
  differing,
  busyAction,
  onGateAction,
  onSelectResource,
  onOpenTab,
}: {
  application: Application
  observation: FleetApplicationSummary | undefined
  release: Release | null
  releases: readonly Release[]
  lifecycle: readonly LifecyclePhaseStatus[] | undefined
  lifecycleGate: SurfaceGate
  commit: CommitInfo | undefined
  ownership: Ownership | undefined
  ownershipGate: SurfaceGate
  nodes: readonly FlatTreeNode[]
  differing: number | undefined
  busyAction: string | null
  onGateAction: (gate: string, action: "approve" | "reject") => void
  onSelectResource: (resource: InspectedResource) => void
  onOpenTab: (tab: ApplicationTab) => void
}) {
  return (
    <>
      <Journey gate={lifecycleGate} phases={lifecycle} commit={commit} release={application.releaseRef} />
      <ResizablePanes
        label="Resize the application detail rail"
        defaultRatio={70}
        minRatio={55}
        maxRatio={84}
        storageKey="paprika-application-rail-ratio"
        className="mt-8 max-xl:gap-8 [&>[role=separator]]:mx-3.5 [&>[role=separator]>span]:bg-rule"
        left={
          <div className="grid gap-x-10 gap-y-8 lg:grid-cols-2 xl:grid-cols-[minmax(0,5fr)_minmax(0,4.4fr)]">
            <WhatItRuns nodes={nodes} onSelect={onSelectResource} onOpenAll={() => onOpenTab("resources")} />
            <div className="flex min-w-0 flex-col gap-8">
              <HowItIsDoing application={application} onOpenHealth={() => onOpenTab("health")} />
              {observation ? <ApplicationPlacements application={observation} /> : null}
              <Stages application={application} />
            </div>
          </div>
        }
        right={
          <Side
            application={application}
            release={release}
            releases={releases}
            commit={commit}
            ownership={ownership}
            ownershipGate={ownershipGate}
            differing={differing}
            busyAction={busyAction}
            onGateAction={onGateAction}
            onOpenTab={onOpenTab}
          />
        }
      />
    </>
  )
}

/* ── How it is doing ───────────────────────────────────────────────── */

function HowItIsDoing({ application, onOpenHealth }: { application: Application; onOpenHealth: () => void }) {
  const now = useHealthClock()
  const objectives = objectivesOf(application, now)
  const goals = new Set(objectives.map((objective) => objective.definition.name))
  const checks = (application.healthChecks ?? []).filter((check) => !goals.has(check.name))

  return (
    <Section
      title="How it is doing"
      actions={
        <button type="button" onClick={onOpenHealth} className={cn(TEXT_LINK, "text-note")}>
          Uptime and checks
        </button>
      }
    >
      {objectives.map((objective) => (
        <div key={objective.definition.name} className="border-b border-rule py-3 last:border-b-0">
          <div className="grid items-center gap-x-[18px] gap-y-2 sm:grid-cols-[8.5rem_minmax(0,1fr)]">
            <div className="min-w-0">
              <h3 className="truncate text-note text-(--text-secondary)" title={objective.definition.name}>
                {objective.definition.name}
              </h3>
              {objective.observed ? (
                <p className="font-cond text-[34px] leading-9 font-semibold tracking-[-0.4px] tabular-nums">
                  {percentage(objective.result!.availabilityPercentage).slice(0, -1)}
                  <span className="ml-1 text-[17px] font-medium tracking-normal text-muted-foreground">%</span>
                </p>
              ) : (
                <p className="font-cond text-count leading-9 font-semibold text-muted-foreground">No observations yet</p>
              )}
              <p className="text-note text-muted-foreground">
                {objective.configured.window}, goal {percentage(objective.configured.targetPercentage)}
              </p>
            </div>
            <UptimeStrip result={objective.result} window={objective.configured.window} now={now} />
          </div>
          <p className="pt-1.5 text-note text-(--text-secondary)">
            <StatusPill tone={objective.tone} label={objective.stateLabel} className="mr-2 align-bottom" />
            {objective.explanation}
          </p>
        </div>
      ))}
      {checks.map((check) => (
        <Row
          key={check.name}
          title={check.name}
          detail={check.message || undefined}
          end={
            <>
              {check.checkedAt ? <span className="font-cond text-count font-semibold tabular-nums">{latency(check.durationMillis)}</span> : null}
              <StatusPill tone={phaseTone(check.status)} label={check.status || "Not evaluated"} />
            </>
          }
        />
      ))}
      {objectives.length + checks.length === 0 ? (
        <Nothing>Nothing measures it yet. An HTTP or CEL check would show here whether it answers and how fast.</Nothing>
      ) : null}
    </Section>
  )
}

/* ── Stages ────────────────────────────────────────────────────────── */

function Stages({ application }: { application: Application }) {
  const stages = application.stages ?? []
  if (stages.length === 0) return null
  return (
    <Section title="Its stages" meta={counted(stages.length, "stage")}>
      <ol className="list-none">
        {stages.map((stage) => (
          <li key={`${stage.ring}-${stage.name}`} className="border-b border-rule last:border-b-0">
            <Row
              title={stage.name}
              detail={
                <>
                  Ring {stage.ring}
                  {stage.release ? `, on ${stage.release}` : ""}
                  {stage.revision ? (
                    <>
                      , at <span className="font-mono">{stage.revision}</span>
                    </>
                  ) : null}
                </>
              }
              end={<StatusPill tone={phaseTone(stage.phase)} label={stage.phase || "Unknown"} />}
            />
          </li>
        ))}
      </ol>
    </Section>
  )
}

/* ── What needs a person, and what there is to know ────────────────── */

interface Need {
  key: string
  title: string
  detail: ReactNode
  action: ReactNode
  /** Standing under the words instead of beside them: more than one button. */
  below?: boolean
}

function needsOf({
  application,
  release,
  differing,
  busyAction,
  onGateAction,
  onOpenTab,
  canApprove,
}: Pick<
  React.ComponentProps<typeof Side>,
  "application" | "release" | "differing" | "busyAction" | "onGateAction" | "onOpenTab"
> & { canApprove: boolean }): Need[] {
  const needs: Need[] = []
  const open = (tab: ApplicationTab, label: string) => (
    <ConsoleButton className={SMALL_BUTTON} onClick={() => onOpenTab(tab)}>
      {label}
    </ConsoleButton>
  )

  for (const gate of application.gates ?? []) {
    if (gate.status !== "Pending") continue
    const busy = busyAction === `gate:${gate.name}`
    needs.push({
      key: `gate-${gate.name}`,
      title: canApprove ? `${gate.name} waits for you` : `${gate.name} waits for an approver`,
      detail: [gate.stage, gate.type, gate.message].filter(Boolean).join(", ") || "This gate reported no detail.",
      below: true,
      action: (
        <>
          <GuardedButton needs="gates.approve" tone="primary" className={SMALL_BUTTON} disabled={busy} onClick={() => onGateAction(gate.name, "approve")}>
            {busy ? "Working" : "Approve"}
          </GuardedButton>
          <GuardedButton needs="gates.approve" className={SMALL_BUTTON} disabled={busy} onClick={() => onGateAction(gate.name, "reject")}>
            Reject
          </GuardedButton>
        </>
      ),
    })
  }

  const conditions = application.conditions ?? []
  const promotion = conditions.find((c) => c.type === "PromotionReady" && c.status === "False")
  if (promotion) {
    const reason = promotion.reason || ""
    needs.push({
      key: "promotion",
      title:
        reason.includes("ApprovalRequired") || reason.includes("AwaitingApproval")
          ? "A release waits for approval"
          : reason.includes("Failed")
            ? "A promotion failed"
            : reason.includes("Config")
              ? "A release has to be checked again"
              : "A promotion needs a look",
      detail: promotion.message || "See the release and its checks.",
      action: open("promotion", "Open promotion"),
    })
  }
  const hours = conditions.find((c) => c.type === "SyncWindow" && c.status === "False")
  if (hours) {
    needs.push({
      key: "hours",
      title: hours.reason === "Invalid" ? "Its deploy hours are not valid" : "Deploys are closed right now",
      detail: hours.message || "See the hours and what sets them.",
      action: open("policy", "See deploy hours"),
    })
  }
  if (differing) {
    const query = new URLSearchParams({ namespace: application.namespace, name: application.name })
    needs.push({
      key: "drift",
      title: `${counted(differing, "object differs", "objects differ")} from Git`,
      detail: namesOf(application.resources?.filter((r) => r.status && r.status !== "Synced").map((r) => r.kind) ?? []),
      action: (
        <Link href={`/dashboard/diff/?${query}`} className={cn(consoleButtonClass("secondary"), SMALL_BUTTON)}>
          Compare
        </Link>
      ),
    })
  }
  const failedRules = (release?.policyResults ?? []).filter((result) => !result.passed)
  if (failedRules.length) {
    needs.push({
      key: "rules",
      title: `${release?.name} fails ${counted(failedRules.length, "rule")}`,
      detail: failedRules.map((rule) => rule.message || rule.name).join(". "),
      action: open("policy", "See the rules"),
    })
  }
  const failedAnalysis = (application.analysisResults ?? []).filter((result) => !result.passed)
  if (failedAnalysis.length) {
    needs.push({
      key: "analysis",
      title: `${counted(failedAnalysis.length, "analysis", "analyses")} did not pass`,
      detail: failedAnalysis.map((result) => `${result.name}: ${result.message || result.phase}`).join(". "),
      action: open("health", "Open health"),
    })
  }
  return needs
}

/** "Deployment, Service and 3 more". */
function namesOf(kinds: readonly string[]): string {
  const unique = [...new Set(kinds)]
  if (unique.length <= 3) return unique.join(", ")
  return `${unique.slice(0, 2).join(", ")} and ${unique.length - 2} more kinds`
}

function Side({
  application,
  release,
  releases,
  commit,
  ownership,
  ownershipGate,
  differing,
  busyAction,
  onGateAction,
  onOpenTab,
}: {
  application: Application
  release: Release | null
  releases: readonly Release[]
  commit: CommitInfo | undefined
  ownership: Ownership | undefined
  ownershipGate: SurfaceGate
  differing: number | undefined
  busyAction: string | null
  onGateAction: (gate: string, action: "approve" | "reject") => void
  onOpenTab: (tab: ApplicationTab) => void
}) {
  const [view, setView] = useState<"needs" | "about">("needs")
  const canApprove = !useRefusal("gates.approve")
  const needs = needsOf({ application, release, differing, busyAction, onGateAction, onOpenTab, canApprove })

  return (
    <Section>
      <TextTabs
        label="Beside the application"
        value={view}
        onValueChange={setView}
        className="-mt-1"
        options={[
          { value: "needs", label: "Needs you", count: needs.length },
          { value: "about", label: "About it" },
        ]}
      />
      {view === "needs" ? (
        <>
          {needs.length === 0 ? <Nothing>Nothing waits for a person.</Nothing> : null}
          {needs.map((need) => (
            <Row key={need.key} title={need.title} detail={need.detail} end={need.below ? undefined : need.action}>
              {need.below ? <div className="flex flex-wrap gap-2 pt-2">{need.action}</div> : null}
            </Row>
          ))}
          <Settled application={application} release={release} />
          <Lately releases={releases} onOpenJournal={() => onOpenTab("journal")} />
        </>
      ) : (
        <About application={application} commit={commit} ownership={ownershipGate.visible ? ownership : undefined} />
      )}
      <Links gate={ownershipGate} ownership={ownership} />
    </Section>
  )
}

/** Gates, rules and analysis that already have an answer. */
function Settled({ application, release }: { application: Application; release: Release | null }) {
  const items = [
    ...(application.gates ?? [])
      .filter((gate) => gate.status !== "Pending")
      .map((gate) => ({
        key: `gate-${gate.name}`,
        name: gate.name,
        detail: [gate.stage, gate.type, gate.message].filter(Boolean).join(", "),
        tone: phaseTone(gate.status),
        label: gate.status,
      })),
    ...(application.analysisResults ?? []).filter((result) => result.passed).map((result, index) => ({
      key: `analysis-${result.name}-${index}`,
      name: result.name,
      detail: result.message || result.phase,
      tone: "healthy" as const,
      label: "Passed",
    })),
    ...(release?.policyResults ?? []).filter((result) => result.passed).map((result, index) => ({
      key: `rule-${result.name}-${index}`,
      name: result.name,
      detail: [result.severity, result.message].filter(Boolean).join(", "),
      tone: "healthy" as const,
      label: "Passed",
    })),
  ]
  if (!items.length) return null
  return (
    <div className="pt-4">
      <h3 className="font-cond text-count leading-6 font-semibold">Already answered</h3>
      <ul className="list-none">
        {items.map((item) => (
          <li key={item.key} className="flex items-start gap-3 border-b border-rule py-2 last:border-b-0">
            <span className="min-w-0 flex-1">
              <span className="block font-medium break-words">{item.name}</span>
              {item.detail ? <span className="block text-note break-words text-(--text-secondary)">{item.detail}</span> : null}
            </span>
            <StatusPill tone={item.tone} label={item.label} />
          </li>
        ))}
      </ul>
    </div>
  )
}

function Lately({ releases, onOpenJournal }: { releases: readonly Release[]; onOpenJournal: () => void }) {
  return (
    <div className="pt-4">
      <div className="flex items-baseline justify-between gap-3 pb-1">
        <h3 className="font-cond text-count leading-6 font-semibold">Lately</h3>
        <button type="button" onClick={onOpenJournal} className={cn(TEXT_LINK, "text-note")}>
          Journal
        </button>
      </div>
      {releases.length === 0 ? <p className="text-note text-(--text-secondary)">No releases are recorded.</p> : null}
      <ul className="list-none">
        {releases.slice(0, 7).map((release) => {
          const tone = phaseTone(release.phase)
          const when = formatAge(Number(release.createdAt) * 1000)
          return (
            <li key={release.name} className="flex gap-3 py-1 text-note">
              {when ? <span className="w-14 flex-none text-muted-foreground tabular-nums">{when.replace(" ago", "")}</span> : null}
              <span
                className={cn(
                  "min-w-0 break-words",
                  tone === "failed" && "text-status-failed-text",
                  tone === "degraded" && "text-status-degraded-text",
                )}
              >
                {release.name} {releaseWords(release)}
              </span>
            </li>
          )
        })}
      </ul>
    </div>
  )
}

export function sourceFacts(application: Application, commit: CommitInfo | undefined): { label: string; value: string; copy?: boolean }[] {
  const source = application.source
  const known = commitIsUsable(commit) ? commit : undefined
  return [
    { label: "Repository", value: source?.repoUrl ?? "", copy: true },
    { label: "Bucket", value: source?.bucket ?? "", copy: true },
    { label: "Folder", value: source?.path ?? "", copy: true },
    { label: "Revision", value: known?.shortRevision || source?.revision || application.revision, copy: true },
    { label: "By", value: known?.authorName ?? "" },
    { label: "Template", value: application.templateRef, copy: true },
    { label: "Built with", value: source?.type ?? "" },
    { label: "Syncs", value: application.syncPolicy },
    { label: "Releases as", value: application.strategy },
  ].filter((row) => row.value)
}

function About({
  application,
  commit,
  ownership,
}: {
  application: Application
  commit: CommitInfo | undefined
  ownership: Ownership | undefined
}) {
  const metadata = Object.entries(application.operationalMetadata ?? {}).sort(([a], [b]) => a.localeCompare(b))
  const facts: { label: string; value: ReactNode }[] = [
    { label: "Team", value: ownership?.ownerLabel || ownership?.owner },
    { label: "On call", value: ownership?.onCall },
    { label: "Tier", value: ownership?.tier ? String(ownership.tier) : "" },
    { label: "Project", value: application.project },
    { label: "Lives in", value: application.namespace },
    { label: "Release", value: application.releaseRef },
    { label: "Stage", value: application.currentStage },
    ...sourceFacts(application, commit).map((row) => ({
      label: row.label,
      value: row.copy ? <CopyField value={row.value} label={row.label.toLowerCase()} className="max-w-full" /> : row.value,
    })),
    ...metadata.map(([label, value]) => ({ label, value: <span className="break-all">{value}</span> })),
  ].filter((row) => row.value)
  return <Facts className="pt-2.5" items={facts} />
}

/** Where else to look: the links the application's owners attached, and how to reach whoever is on call. */
function Links({ gate, ownership }: { gate: SurfaceGate; ownership: Ownership | undefined }) {
  if (!gate.visible) return null
  if (gate.degraded) {
    return <p className="border-t border-rule pt-3 text-note text-muted-foreground">Its owner and links cannot be read: {gate.reason}</p>
  }
  const links = (ownership?.links ?? []).filter((link) => safeOperationalLink(link.url)).sort((a, b) => a.kind - b.kind)
  if (!links.length && !ownership?.escalationUrl) return null
  return (
    <div className="mt-4 border-t border-rule pt-3">
      <h3 className="sr-only">Links</h3>
      {gate.stale ? (
        <p className="pb-1 text-note text-status-degraded-text">Last read {formatAge(gate.observedAtMs) || "a while ago"}</p>
      ) : null}
      <ul className="flex list-none flex-wrap gap-x-5 gap-y-1.5">
        {links.map((link) => (
          <li key={`${link.kind}-${link.url}`}>
            <a
              href={link.url}
              target="_blank"
              rel="noreferrer noopener"
              className={cn(TEXT_LINK, "inline-flex items-center gap-2")}
            >
              <OperationalLinkIcon url={link.url} label={link.label} kind={link.kind} />
              {link.label}
              <span className="sr-only"> (opens in a new tab)</span>
            </a>
          </li>
        ))}
        {ownership?.escalationUrl ? (
          <li>
            <a
              href={ownership.escalationUrl}
              target="_blank"
              rel="noreferrer noopener"
              className={cn(TEXT_LINK, "inline-flex min-h-7 items-center")}
            >
              Call whoever is on call
              <span className="sr-only"> (opens in a new tab)</span>
            </a>
          </li>
        ) : null}
      </ul>
    </div>
  )
}
