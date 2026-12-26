"use client"

import { useState } from "react"

import { Fold, Nothing, Row, TextTabs, counted } from "@/components/dashboard/application-parts"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { GuardedButton } from "@/components/ui/guarded-button"
import { StatusPill } from "@/components/ui/status-chip"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import type {
  GetReleaseRollbackPlanResponse,
  RollbackReleaseIdentity,
  RollbackReleaseResponse,
  RollbackResourceDelta,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"

interface ReleaseRollbackPlanPanelProps {
  sourceReleaseName: string
  plan: GetReleaseRollbackPlanResponse | null
  loading: boolean
  loadError: string | null
  submitting: boolean
  actionError: string | null
  receipt: RollbackReleaseResponse | null
  selectedRestoreRelease: string
  onSelectRestoreRelease: (releaseName: string) => void
  onRefresh: () => void
  onExecute: () => void
  onClose: () => void
  className?: string
}

type View = "changes" | "ends" | "covers"

function shortDigest(digest?: string): string {
  if (!digest) return "not reported"
  const stripped = digest.replace(/^sha256:/, "")
  return stripped.length <= 12 ? digest : `sha256:${stripped.slice(0, 12)}`
}

function observedTime(unixMs?: bigint): string {
  if (!unixMs || unixMs === BigInt(0)) return ""
  return new Date(Number(unixMs)).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" })
}

/** What happens to an object on the way back. */
function changeWords(change: RollbackResourceDelta): string {
  switch (change.changeKind) {
    case "modify":
      return change.fieldSummary ? `${change.fieldSummary} changes` : "changes"
    case "add":
      return "is put back"
    case "not-in-restore":
      return "is only in the current one"
    default:
      return "stays the same"
  }
}

function releasePhaseTone(phase: string): StatusTone {
  switch (phase.trim().toLowerCase()) {
    case "complete":
      return "healthy"
    case "failed":
      return "failed"
    case "rolledback":
      return "degraded"
    case "promoting":
    case "canarying":
    case "verifying":
      return "progressing"
    default:
      return "unknown"
  }
}

const changeKey = (change: RollbackResourceDelta) =>
  `${change.apiVersion}/${change.kind}/${change.namespace}/${change.name}`

/** What going back to an earlier release would do, worked out before anything happens. */
export function ReleaseRollbackPlanPanel({
  sourceReleaseName,
  plan,
  loading,
  loadError,
  submitting,
  actionError,
  receipt,
  selectedRestoreRelease,
  onSelectRestoreRelease,
  onRefresh,
  onExecute,
  onClose,
  className,
}: ReleaseRollbackPlanPanelProps) {
  const [view, setView] = useState<View>("changes")
  const canExecute = Boolean(plan?.eligible) && !loading && !submitting && !loadError && !receipt
  const observed = observedTime(plan?.observedAtUnixMs)
  const back = plan?.restoreSnapshot?.name
  const changing = plan?.changes.filter((change) => change.changeKind !== "unchanged") ?? []
  const same = plan?.changes.filter((change) => change.changeKind === "unchanged") ?? []

  return (
    <Section
      title={back ? `Going back to ${back}` : `Going back from ${sourceReleaseName}`}
      className={className}
      actions={
        plan ? (
          <TextTabs
            label="What to see of the way back"
            value={view}
            onValueChange={setView}
            options={[
              { value: "changes", label: "Changes", count: changing.length },
              { value: "ends", label: "From and to" },
              { value: "covers", label: "What it covers" },
            ]}
          />
        ) : null
      }
    >
      {receipt ? (
        <div role="status" aria-live="polite" className="border-b border-rule py-3">
          <p className="font-medium">Paprika is going back (plan {receipt.planVersion || plan?.planVersion}).</p>
          <p className="text-note break-all text-(--text-secondary)">
            Current release: {receipt.currentReleaseName || sourceReleaseName}
            {receipt.currentReleaseUid ? ` (${receipt.currentReleaseUid})` : ""}
          </p>
          <p className="text-note break-all text-(--text-secondary)">
            Goes back to: {receipt.restoreReleaseName || plan?.restoreSnapshot?.name} /{" "}
            {receipt.snapshotName || plan?.restoreSnapshot?.snapshotName} (
            {shortDigest(receipt.snapshotHash || plan?.restoreSnapshot?.snapshotHash)})
          </p>
        </div>
      ) : null}
      {actionError ? (
        <div role="alert" className="border-b border-rule py-3">
          <StatusPill tone="failed" label="It did not start" />
          <p className="pt-1 break-words">{actionError}</p>
        </div>
      ) : null}
      {loadError ? (
        <div role="alert" className="py-3">
          <StatusPill tone="failed" label="The way back could not be worked out" />
          <p className="pt-1 break-words">{loadError}</p>
        </div>
      ) : null}
      {plan && !plan.eligible && plan.blockers.length > 0 ? (
        <div role="alert" className="border-b border-rule py-3">
          <StatusPill tone="degraded" label="Going back is blocked" />
          <ul className="list-none pt-1">
            {plan.blockers.map((blocker, index) => (
              <li key={`${blocker.code}-${index}`} className="break-words">
                {blocker.message}
              </li>
            ))}
          </ul>
        </div>
      ) : null}
      {loading && !plan ? (
        <p role="status" className="py-3 text-(--text-secondary)">
          Working out the way back from {sourceReleaseName}
        </p>
      ) : null}

      {plan && view === "changes" ? <Changes plan={plan} changing={changing} same={same} /> : null}
      {plan && view === "ends" ? (
        <div className="grid gap-x-10 gap-y-6 pt-3 sm:grid-cols-2">
          <End label="Now" release={plan.currentRelease} fallback={sourceReleaseName} />
          <div>
            <End
              label="Then"
              release={plan.restoreSnapshot}
              fallback="nothing to go back to"
              how={plan.selectionMode === "explicit" ? "You picked it" : "Paprika suggests it"}
            />
            {plan.candidates.length > 1 ? (
              <div className="pt-4">
                <label htmlFor="rollback-candidate-select" className="block text-note text-muted-foreground">
                  Go back to another
                </label>
                <select
                  id="rollback-candidate-select"
                  value={selectedRestoreRelease}
                  disabled={loading || submitting || Boolean(receipt)}
                  onChange={(event) => onSelectRestoreRelease(event.target.value)}
                  className="mt-1 h-9 w-full rounded-[4px] border border-input bg-card px-2 pointer-coarse:h-11"
                >
                  <option value="">
                    The one Paprika suggests ({plan.candidates.find((c) => c.controllerSelected)?.name ?? plan.candidates[0]?.name})
                  </option>
                  {plan.candidates.map((candidate) => (
                    <option key={candidate.name} value={candidate.name}>
                      {candidate.name}
                      {candidate.revision ? ` (${candidate.revision})` : ""}, {candidate.phase}
                      {candidate.controllerSelected ? ", suggested" : ""}
                    </option>
                  ))}
                </select>
              </div>
            ) : null}
          </div>
        </div>
      ) : null}
      {plan && view === "covers" ? (
        <div>
          {[plan.scopeNotice, plan.syncBehaviorNotice].filter(Boolean).map((notice) => (
            <p key={notice} className="border-b border-rule py-2.5">
              {notice}
            </p>
          ))}
          <Facts
            className="pt-3"
            items={[
              {
                label: "Goes to",
                value: plan.target
                  ? `${plan.target.stageName || "a stage without a name"} on ${plan.target.clusterName || "this cluster"}`
                  : "not worked out",
              },
              { label: "Setup", value: <Mono title={plan.target?.targetConfigHash}>{shortDigest(plan.target?.targetConfigHash)}</Mono> },
              { label: "Plan", value: <Mono>{plan.planVersion || "not reported"}</Mono> },
            ]}
          />
        </div>
      ) : null}

      <div className="flex flex-wrap items-center gap-2.5 pt-4">
        <GuardedButton needs="releases.rollback" tone="primary" disabled={!canExecute} onClick={onExecute}>
          {submitting ? "Asking" : receipt ? "Asked to go back" : plan && !plan.eligible ? "Cannot go back" : `Go back${back ? ` to ${back}` : ""}`}
        </GuardedButton>
        <ConsoleButton disabled={loading || submitting} onClick={onRefresh}>
          {loading ? "Working it out" : "Work it out again"}
        </ConsoleButton>
        <ConsoleButton tone="quiet" onClick={onClose}>
          Close
        </ConsoleButton>
        <span className="text-note text-muted-foreground">
          {observed ? `Worked out at ${observed}. ` : ""}
          {receipt ? "" : "Nothing has changed yet."}
        </span>
      </div>
    </Section>
  )
}

function Mono(props: React.ComponentProps<"span">) {
  return <span className="font-mono text-note break-all" {...props} />
}

function End({
  label,
  release,
  fallback,
  how,
}: {
  label: string
  release: RollbackReleaseIdentity | undefined
  fallback: string
  how?: string
}) {
  return (
    <div>
      <h3 className="text-note font-medium text-muted-foreground">{label}</h3>
      <p className="font-cond text-[32px] leading-9 font-semibold break-words">{release?.name || fallback}</p>
      {release ? (
        <Facts
          className="pt-3"
          items={[
            { label: "Version", value: <Mono>{release.revision || "not reported"}</Mono> },
            { label: "Is", value: <StatusPill tone={releasePhaseTone(release.phase)} label={release.phase || "Unknown"} /> },
            ...(how ? [{ label: "Picked", value: how }] : []),
            {
              label: "Kept copy",
              value: (
                <>
                  <Mono>{release.snapshotName || "none"}</Mono>
                  {release.snapshotName && !release.snapshotRetained ? ", no longer kept" : ""}
                </>
              ),
            },
            ...(release.snapshotHash ? [{ label: "Hash", value: <Mono title={release.snapshotHash}>{shortDigest(release.snapshotHash)}</Mono> }] : []),
            { label: "Id", value: <Mono>{release.uid || "not reported"}</Mono> },
          ]}
        />
      ) : null}
    </div>
  )
}

function Changes({
  plan,
  changing,
  same,
}: {
  plan: GetReleaseRollbackPlanResponse
  changing: readonly RollbackResourceDelta[]
  same: readonly RollbackResourceDelta[]
}) {
  if (!plan.changes.length) {
    return <Nothing>There is nothing to compare until a release with a kept copy is found.</Nothing>
  }
  const now = plan.currentRelease?.revision || plan.currentRelease?.name
  const then = plan.restoreSnapshot?.revision || plan.restoreSnapshot?.name
  return (
    <>
      {changing.length ? (
        <Table className="text-console max-sm:hidden">
          <caption className="sr-only">What going back changes</caption>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              {["Object", "Kind", `Now${now ? `, ${now}` : ""}`, `Then${then ? `, ${then}` : ""}`].map((label) => (
                <TableHead key={label} scope="col" className="pr-4 pl-0">
                  {label}
                </TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>
            {changing.map((change) => (
              <TableRow key={changeKey(change)}>
                <TableCell className="pr-4 pl-0 font-cond text-[17px] font-semibold whitespace-normal">{change.name}</TableCell>
                <TableCell className="pr-4 pl-0 whitespace-normal text-(--text-secondary)" title={change.changedPaths.join("\n") || undefined}>
                  {change.kind}
                  {change.namespace ? ` in ${change.namespace}` : ""}, {changeWords(change)}
                </TableCell>
                <TableCell className="pr-4 pl-0 font-mono text-note break-all whitespace-normal">
                  {change.beforeSummary || change.summary}
                </TableCell>
                <TableCell className="px-0 font-mono text-note break-all whitespace-normal">{change.afterSummary || "not there"}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      ) : null}
      <div className="sm:hidden">
        {changing.map((change) => (
          <Row
            key={changeKey(change)}
            title={change.name}
            detail={
              <>
                {change.kind}, {changeWords(change)}
                <span className="block font-mono break-all">
                  {change.beforeSummary || change.afterSummary
                    ? `${change.beforeSummary || "nothing"} to ${change.afterSummary || "nothing"}`
                    : change.summary}
                </span>
              </>
            }
          />
        ))}
      </div>
      {same.length ? (
        <Fold title={`${counted(same.length, "object stays", "objects stay")} the same`}>
          <ul className="list-none text-note text-(--text-secondary)">
            {same.map((change) => (
              <li key={changeKey(change)}>
                {change.name}, {change.kind}
              </li>
            ))}
          </ul>
        </Fold>
      ) : null}
    </>
  )
}
