"use client"

import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  Info,
  Loader2,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  X,
} from "lucide-react"

import type {
  GetReleaseRollbackPlanResponse,
  RollbackReleaseResponse,
  RollbackResourceDelta,
} from "@/gen/paprika/v1/api_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { Button } from "@/components/ui/button"
import { StatusPill } from "@/components/ui/status-chip"
import type { StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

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

function shortDigest(digest?: string): string {
  if (!digest) return "—"
  const stripped = digest.replace(/^sha256:/, "")
  if (stripped.length <= 12) return digest
  return `sha256:${stripped.slice(0, 12)}`
}

function formatObservedTime(unixMs?: bigint): string {
  if (!unixMs || unixMs === BigInt(0)) return ""
  return new Date(Number(unixMs)).toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  })
}

function changeKindBadge(kind: string): { label: string; className: string } {
  switch (kind) {
    case "modify":
      return {
        label: "Changes",
        className:
          "border-status-progressing-line bg-status-progressing-fill text-status-progressing-text",
      }
    case "add":
      return {
        label: "Re-apply",
        className:
          "border-status-healthy-line bg-status-healthy-fill text-status-healthy-text",
      }
    case "not-in-restore":
      return {
        label: "Current only",
        className:
          "border-status-degraded-line bg-status-degraded-fill text-status-degraded-text",
      }
    default:
      return {
        label: "Unchanged",
        className: "border-rule bg-inset text-neutral-700",
      }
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

function selectionModeLabel(mode?: string): string {
  return mode === "explicit" ? "Selected snapshot" : "Controller-selected"
}

function ResourceChangeSummary({ change }: { change: RollbackResourceDelta }) {
  if (change.beforeSummary || change.afterSummary) {
    return (
      <span className="font-mono text-meta text-neutral-700 break-all">
        {change.beforeSummary || "—"} → {change.afterSummary || "—"}
      </span>
    )
  }
  return <span className="text-meta text-neutral-600">{change.summary}</span>
}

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
  const canExecute =
    Boolean(plan?.eligible) &&
    !loading &&
    !submitting &&
    !loadError &&
    !receipt
  const targetLabel = plan?.target
    ? `${plan.target.clusterName || "in-cluster"} / ${plan.target.stageName || "—"}`
    : "Resolving target…"
  const observed = formatObservedTime(plan?.observedAtUnixMs)

  return (
    <Blueprint className={cn("overflow-hidden", className)}>
      <BoardHeader
        title={`Review rollback · ${plan?.applicationName || sourceReleaseName}`}
        meta={targetLabel}
        actions={
          <Button
            type="button"
            variant="ghost"
            size="sm"
            aria-label="Close rollback review"
            className="h-7 px-1.5 text-neutral-600"
            onClick={onClose}
          >
            <X aria-hidden className="size-3.5" />
          </Button>
        }
      />

      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule bg-inset/40 px-3.5 py-2 sm:px-4">
        <div className="flex flex-wrap items-center gap-2 font-mono text-meta text-neutral-600">
          <span>Plan {plan?.planVersion || "—"}</span>
          {observed ? <span>· observed {observed}</span> : null}
          {plan ? (
            <StatusPill
              tone={plan.eligible ? "degraded" : "failed"}
              label={receipt ? "Requested" : plan.eligible ? "Awaiting review" : "Blocked"}
            />
          ) : null}
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="h-7 gap-1 px-2 text-note"
            disabled={loading || submitting}
            onClick={onRefresh}
          >
            <RefreshCw
              aria-hidden
              className={cn("size-3", loading && "animate-spin")}
            />
            Refresh plan
          </Button>
          <Button
            type="button"
            variant="default"
            size="sm"
            className="gap-1.5 text-primary-foreground"
            disabled={!canExecute}
            onClick={onExecute}
          >
            {submitting ? (
              <Loader2 aria-hidden className="size-3 animate-spin" />
            ) : (
              <RotateCcw aria-hidden className="size-3" />
            )}
            {submitting
              ? "Requesting rollback…"
              : receipt
                ? "Rollback requested"
                : plan?.eligible
                  ? "Execute rollback"
                  : "Rollback blocked"}
          </Button>
        </div>
      </div>

      <div className="space-y-4 p-3.5 sm:p-4">
        {receipt ? (
          <div
            role="status"
            aria-live="polite"
            className="flex items-start gap-2.5 border border-status-healthy-line bg-status-healthy-fill px-3 py-2.5 text-note text-status-healthy-text"
          >
            <CheckCircle2 aria-hidden className="mt-0.5 size-4 flex-none" />
            <div className="min-w-0 space-y-0.5">
              <p className="font-semibold">
                Bound rollback requested (plan {receipt.planVersion || plan?.planVersion})
              </p>
              <p className="font-mono text-meta break-all">
                Current release: {receipt.currentReleaseName || sourceReleaseName}
                {receipt.currentReleaseUid ? ` (${receipt.currentReleaseUid})` : ""}
              </p>
              <p className="font-mono text-meta break-all">
                Restore snapshot: {receipt.restoreReleaseName || plan?.restoreSnapshot?.name} /{" "}
                {receipt.snapshotName || plan?.restoreSnapshot?.snapshotName} (
                {shortDigest(receipt.snapshotHash || plan?.restoreSnapshot?.snapshotHash)})
              </p>
            </div>
          </div>
        ) : null}

        {actionError ? (
          <div
            role="alert"
            className="flex flex-wrap items-start justify-between gap-2 border border-status-failed-line bg-status-failed-fill px-3 py-2.5 text-note text-status-failed-text"
          >
            <div className="flex min-w-0 items-start gap-2">
              <AlertTriangle aria-hidden className="mt-0.5 size-4 flex-none" />
              <div className="min-w-0">
                <p className="font-semibold">Rollback not started</p>
                <p className="mt-0.5 break-words">{actionError}</p>
              </div>
            </div>
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="h-7 flex-none border-status-failed-line bg-card text-note text-status-failed-text hover:bg-card/80"
              disabled={loading || submitting}
              onClick={onRefresh}
            >
              Refresh plan
            </Button>
          </div>
        ) : null}

        {loadError ? (
          <div
            role="alert"
            className="flex flex-wrap items-center justify-between gap-2 border border-status-failed-line bg-status-failed-fill px-3 py-2.5 text-note text-status-failed-text"
          >
            <span className="min-w-0 break-words">
              Failed to load rollback plan: {loadError}
            </span>
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="h-7 flex-none text-note"
              onClick={onRefresh}
            >
              Try again
            </Button>
          </div>
        ) : null}

        {loading && !plan ? (
          <div className="space-y-2.5" role="status">
            <p className="sr-only">
              Loading rollback plan for {sourceReleaseName}
            </p>
            <div className="h-24 animate-pulse bg-inset" />
            <div className="h-36 animate-pulse bg-inset" />
          </div>
        ) : plan ? (
          <>
            <div className="flex items-start gap-2 border border-rule bg-inset/50 px-3 py-2 text-meta text-neutral-700">
              <Info aria-hidden className="mt-0.5 size-3.5 flex-none text-primary" />
              <div className="min-w-0 space-y-1">
                <p>{plan.scopeNotice}</p>
                {plan.syncBehaviorNotice ? (
                  <p className="text-neutral-600">{plan.syncBehaviorNotice}</p>
                ) : null}
              </div>
            </div>

            {!plan.eligible && plan.blockers.length > 0 ? (
              <div
                role="alert"
                className="border border-status-degraded-line bg-status-degraded-fill px-3 py-2.5 text-note text-status-degraded-text"
              >
                <div className="flex items-start gap-2">
                  <ShieldAlert aria-hidden className="mt-0.5 size-4 flex-none" />
                  <div className="min-w-0 flex-1 space-y-1">
                    <p className="font-semibold">Rollback is currently blocked</p>
                    <ul className="space-y-1">
                      {plan.blockers.map((b, idx) => (
                        <li key={`${b.code}-${idx}`} className="break-words">
                          {b.message}
                        </li>
                      ))}
                    </ul>
                  </div>
                </div>
              </div>
            ) : null}

            <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_280px]">
              <div className="min-w-0 space-y-4">
                <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] sm:items-stretch">
                  <section
                    aria-labelledby="current-release-heading"
                    className="min-w-0 border border-rule bg-card"
                  >
                    <div className="flex items-center justify-between gap-2 border-b border-rule bg-inset/60 px-3 py-1.5">
                      <h3
                        id="current-release-heading"
                        className="font-cond text-meta font-semibold tracking-[0.06em] text-neutral-700 uppercase"
                      >
                        Current release
                      </h3>
                      {plan.currentRelease ? (
                        <StatusPill
                          tone={releasePhaseTone(plan.currentRelease.phase)}
                          label={plan.currentRelease.phase || "Unknown"}
                        />
                      ) : null}
                    </div>
                    <div className="space-y-2 px-3 py-2.5">
                      <p className="truncate font-mono text-note font-semibold text-neutral-900">
                        {plan.currentRelease?.revision
                          ? `${plan.currentRelease.revision} · `
                          : ""}
                        {plan.currentRelease?.name || sourceReleaseName}
                      </p>
                      <dl className="space-y-1 text-meta">
                        <div className="flex justify-between gap-2">
                          <dt className="text-neutral-500">Role</dt>
                          <dd className="font-medium text-neutral-800">
                            Source release
                          </dd>
                        </div>
                        <div className="flex justify-between gap-2">
                          <dt className="text-neutral-500">UID</dt>
                          <dd className="truncate font-mono text-neutral-700">
                            {plan.currentRelease?.uid || "—"}
                          </dd>
                        </div>
                        <div className="flex justify-between gap-2">
                          <dt className="text-neutral-500">Snapshot</dt>
                          <dd className="truncate font-mono text-neutral-700">
                            {plan.currentRelease?.snapshotName || "—"}
                          </dd>
                        </div>
                      </dl>
                    </div>
                  </section>

                  <div
                    aria-hidden
                    className="hidden items-center justify-center text-neutral-400 sm:flex"
                  >
                    <ArrowRight className="size-4" />
                  </div>

                  <section
                    aria-labelledby="restore-snapshot-heading"
                    className="min-w-0 border border-primary/70 bg-status-progressing-fill/35"
                  >
                    <div className="flex items-center justify-between gap-2 border-b border-primary/40 bg-status-progressing-fill/70 px-3 py-1.5">
                      <h3
                        id="restore-snapshot-heading"
                        className="font-cond text-meta font-semibold tracking-[0.06em] text-status-progressing-text uppercase"
                      >
                        Restore snapshot
                      </h3>
                      {plan.restoreSnapshot ? (
                        <StatusPill
                          tone={
                            plan.restoreSnapshot.snapshotRetained
                              ? "healthy"
                              : "failed"
                          }
                          label={
                            plan.restoreSnapshot.snapshotRetained
                              ? "Retained"
                              : "Missing"
                          }
                        />
                      ) : null}
                    </div>
                    <div className="space-y-2 px-3 py-2.5">
                      {plan.restoreSnapshot ? (
                        <>
                          <p className="truncate font-mono text-note font-semibold text-neutral-900">
                            {plan.restoreSnapshot.revision
                              ? `${plan.restoreSnapshot.revision} · `
                              : ""}
                            {plan.restoreSnapshot.name} ·{" "}
                            {plan.restoreSnapshot.snapshotName || "no snapshot"}
                          </p>
                          <dl className="space-y-1 text-meta">
                            <div className="flex justify-between gap-2">
                              <dt className="text-neutral-500">Selection</dt>
                              <dd className="font-medium text-neutral-900">
                                {selectionModeLabel(plan.selectionMode)}
                              </dd>
                            </div>
                            <div className="flex justify-between gap-2">
                              <dt className="text-neutral-500">UID</dt>
                              <dd className="truncate font-mono text-neutral-700">
                                {plan.restoreSnapshot.uid || "—"}
                              </dd>
                            </div>
                            <div className="flex justify-between gap-2">
                              <dt className="text-neutral-500">Digest</dt>
                              <dd
                                className="truncate font-mono text-neutral-700"
                                title={plan.restoreSnapshot.snapshotHash}
                              >
                                {shortDigest(plan.restoreSnapshot.snapshotHash)}
                              </dd>
                            </div>
                          </dl>
                        </>
                      ) : (
                        <p className="text-note text-neutral-600">
                          No eligible restore snapshot available.
                        </p>
                      )}

                      {plan.candidates.length > 1 ? (
                        <div className="border-t border-primary/25 pt-2">
                          <label
                            htmlFor="rollback-candidate-select"
                            className="block text-meta font-medium text-neutral-600"
                          >
                            Restore target
                          </label>
                          <select
                            id="rollback-candidate-select"
                            value={selectedRestoreRelease}
                            disabled={loading || submitting || Boolean(receipt)}
                            onChange={(e) => onSelectRestoreRelease(e.target.value)}
                            className="mt-1 w-full rounded-[2px] border border-rule bg-card px-2 py-1 font-mono text-meta text-neutral-900"
                          >
                            <option value="">
                              Controller-selected default (
                              {plan.candidates.find((c) => c.controllerSelected)
                                ?.name ?? plan.candidates[0]?.name}
                              )
                            </option>
                            {plan.candidates.map((c) => (
                              <option key={c.name} value={c.name}>
                                {c.name}
                                {c.revision ? ` (${c.revision})` : ""} · {c.phase}
                                {c.controllerSelected ? " · default" : ""}
                              </option>
                            ))}
                          </select>
                        </div>
                      ) : null}
                    </div>
                  </section>
                </div>

                <section
                  aria-labelledby="resource-change-ledger-heading"
                  className="border border-rule bg-card"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule bg-inset/60 px-3 py-1.5">
                    <h3
                      id="resource-change-ledger-heading"
                      className="font-cond text-meta font-semibold tracking-[0.06em] text-neutral-700 uppercase"
                    >
                      Resource change ledger ({plan.changes.length})
                    </h3>
                    <span className="font-mono text-meta text-neutral-600">
                      {
                        plan.changes.filter((c) => c.changeKind !== "unchanged")
                          .length
                      }{" "}
                      changing ·{" "}
                      {
                        plan.changes.filter((c) => c.changeKind === "unchanged")
                          .length
                      }{" "}
                      unchanged
                    </span>
                  </div>

                  {plan.changes.length === 0 ? (
                    <p className="px-3 py-4 text-note text-neutral-600">
                      No resource manifest comparison is available until a retained restore snapshot is resolved.
                    </p>
                  ) : (
                    <>
                      <div className="hidden overflow-x-auto sm:block">
                        <table className="w-full border-collapse text-left text-note">
                          <thead>
                            <tr className="border-b border-rule bg-inset/30 text-meta font-medium text-neutral-600">
                              <th scope="col" className="px-3 py-1.5">
                                Resource
                              </th>
                              <th scope="col" className="px-3 py-1.5">
                                Change
                              </th>
                              <th scope="col" className="px-3 py-1.5">
                                Current ({plan.currentRelease?.revision || plan.currentRelease?.name || "source"})
                              </th>
                              <th scope="col" className="px-3 py-1.5">
                                Restore ({plan.restoreSnapshot?.revision || plan.restoreSnapshot?.name || "target"})
                              </th>
                            </tr>
                          </thead>
                          <tbody className="divide-y divide-rule/70">
                            {plan.changes.map((ch) => {
                              const badge = changeKindBadge(ch.changeKind)
                              return (
                                <tr
                                  key={`${ch.apiVersion}/${ch.kind}/${ch.namespace}/${ch.name}`}
                                >
                                  <td className="px-3 py-2">
                                    <p className="font-medium text-neutral-900">
                                      {ch.name}
                                    </p>
                                    <p className="font-mono text-meta text-neutral-500">
                                      {ch.kind}
                                      {ch.namespace ? ` · ${ch.namespace}` : ""}
                                    </p>
                                  </td>
                                  <td className="px-3 py-2 whitespace-nowrap">
                                    <span
                                      className={cn(
                                        "inline-flex items-center rounded-[2px] border px-1.5 py-px font-mono text-meta font-semibold",
                                        badge.className
                                      )}
                                    >
                                      {ch.fieldSummary && ch.changeKind === "modify"
                                        ? `${ch.fieldSummary} changes`
                                        : badge.label}
                                    </span>
                                  </td>
                                  <td className="px-3 py-2 font-mono text-meta text-neutral-700 break-all">
                                    {ch.beforeSummary || (ch.changeKind === "unchanged" ? "—" : ch.summary)}
                                  </td>
                                  <td className="px-3 py-2 font-mono text-meta text-neutral-900 break-all">
                                    {ch.afterSummary || "—"}
                                  </td>
                                </tr>
                              )
                            })}
                          </tbody>
                        </table>
                      </div>

                      <ul className="divide-y divide-rule/70 sm:hidden">
                        {plan.changes.map((ch) => {
                          const badge = changeKindBadge(ch.changeKind)
                          return (
                            <li
                              key={`${ch.apiVersion}/${ch.kind}/${ch.namespace}/${ch.name}`}
                              className="space-y-1 px-3 py-2.5"
                            >
                              <div className="flex flex-wrap items-center justify-between gap-2">
                                <span className="text-note font-semibold text-neutral-900">
                                  {ch.kind} {ch.name}
                                </span>
                                <span
                                  className={cn(
                                    "inline-flex items-center rounded-[2px] border px-1.5 py-px font-mono text-meta font-semibold",
                                    badge.className
                                  )}
                                >
                                  {ch.fieldSummary && ch.changeKind === "modify"
                                    ? `${ch.fieldSummary} changes`
                                    : badge.label}
                                </span>
                              </div>
                              <ResourceChangeSummary change={ch} />
                            </li>
                          )
                        })}
                      </ul>
                    </>
                  )}
                </section>
              </div>

              <div className="min-w-0 space-y-4">
                <section
                  aria-labelledby="snapshot-binding-heading"
                  className="border border-rule bg-card"
                >
                  <div className="border-b border-rule bg-inset/60 px-3 py-1.5">
                    <h3
                      id="snapshot-binding-heading"
                      className="font-cond text-meta font-semibold tracking-[0.06em] text-neutral-700 uppercase"
                    >
                      Target binding
                    </h3>
                  </div>
                  <dl className="divide-y divide-rule/70 text-note">
                    <div className="flex items-center justify-between gap-2 px-3 py-2">
                      <dt className="text-neutral-600">Type</dt>
                      <dd className="font-mono text-meta text-neutral-900">
                        Snapshot
                      </dd>
                    </div>
                    <div className="flex items-center justify-between gap-2 px-3 py-2">
                      <dt className="text-neutral-600">Selection</dt>
                      <dd className="font-mono text-meta text-neutral-900">
                        {selectionModeLabel(plan.selectionMode)}
                      </dd>
                    </div>
                    <div className="flex items-center justify-between gap-2 px-3 py-2">
                      <dt className="text-neutral-600">Retention</dt>
                      <dd className="font-mono text-meta font-medium text-neutral-900">
                        {plan.restoreSnapshot?.snapshotRetained
                          ? "Retained"
                          : "Unavailable"}
                      </dd>
                    </div>
                    <div className="flex items-center justify-between gap-2 px-3 py-2">
                      <dt className="text-neutral-600">Target</dt>
                      <dd className="truncate font-mono text-meta text-neutral-900">
                        {targetLabel}
                      </dd>
                    </div>
                    <div className="flex items-center justify-between gap-2 px-3 py-2">
                      <dt className="text-neutral-600">Config hash</dt>
                      <dd
                        className="truncate font-mono text-meta text-neutral-700"
                        title={plan.target?.targetConfigHash}
                      >
                        {shortDigest(plan.target?.targetConfigHash)}
                      </dd>
                    </div>
                    <div className="flex items-center justify-between gap-2 px-3 py-2">
                      <dt className="text-neutral-600">Scope</dt>
                      <dd className="text-right text-meta font-medium text-neutral-900">
                        Resource rollback only
                      </dd>
                    </div>
                  </dl>
                </section>

                {plan.changes.length > 0 ? (
                  <section
                    aria-labelledby="release-schematic-heading"
                    className="border border-rule bg-card"
                  >
                    <div className="border-b border-rule bg-inset/60 px-3 py-1.5">
                      <h3
                        id="release-schematic-heading"
                        className="font-cond text-meta font-semibold tracking-[0.06em] text-neutral-700 uppercase"
                      >
                        Release schematic
                      </h3>
                    </div>
                    <div className="space-y-2.5 p-3">
                      <div className="border border-primary/50 bg-status-progressing-fill/40 px-2.5 py-1.5 text-center font-mono text-meta font-semibold text-neutral-900">
                        {plan.applicationName || "release"}{" "}
                        {plan.restoreSnapshot?.revision ||
                          plan.restoreSnapshot?.name ||
                          ""}
                      </div>
                      <div className="grid grid-cols-2 gap-1.5">
                        {plan.changes.slice(0, 6).map((ch) => (
                          <div
                            key={`${ch.kind}/${ch.name}`}
                            className={cn(
                              "border px-2 py-1.5 text-center",
                              ch.changeKind === "unchanged"
                                ? "border-rule bg-inset/40"
                                : "border-primary/40 bg-card"
                            )}
                          >
                            <p className="truncate font-mono text-[11px] font-medium text-neutral-900">
                              {ch.name}
                            </p>
                            <p className="truncate text-[10px] text-neutral-500">
                              {ch.kind}
                            </p>
                          </div>
                        ))}
                      </div>
                    </div>
                  </section>
                ) : null}
              </div>
            </div>
          </>
        ) : null}
      </div>
    </Blueprint>
  )
}
