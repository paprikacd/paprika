"use client"

import { useQuery } from "@tanstack/react-query"
import Link from "next/link"
import { useState } from "react"

import { SMALL_BUTTON, TEXT_LINK, useApplicationSay } from "@/components/dashboard/application-parts"
import { PromotionGates, checkStatusLabel, checkStatusTone } from "@/components/dashboard/promotion-gates"
import { LineState } from "@/components/line/line-state"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { CopyField } from "@/components/ui/copy-field"
import { GuardedButton } from "@/components/ui/guarded-button"
import { StatusPill } from "@/components/ui/status-chip"
import {
  PromotionReviewState,
  type ApproveApplicationPromotionResponse,
  type GetApplicationPromotionResponse,
  type PromotionCandidateDetail,
  type PromotionCheckItem,
  type PromotionDeploymentSnapshot,
  type RetryApplicationPromotionVerificationResponse,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"
import { applicationClient } from "@/lib/use-application-data"
import { cn } from "@/lib/utils"

interface ApplicationPromotionWorkbenchProps {
  namespace: string
  name: string
  onMutated?: () => void
  className?: string
}

type ConfirmActionMode = "approve" | "retry" | null

type PromotionReceipt =
  | { kind: "approve"; data: ApproveApplicationPromotionResponse }
  | { kind: "retry"; data: RetryApplicationPromotionVerificationResponse }

/** A full commit is cut to what people say aloud. A tag stays whole. */
const shortCommit = (value: string) => (/^[0-9a-f]{40}$/.test(value) ? value.slice(0, 7) : value)

function shortHash(value?: string, length = 12): string {
  if (!value) return "not reported"
  const stripped = value.replace(/^sha256:/, "")
  if (stripped.length <= length) return value
  return value.startsWith("sha256:")
    ? `sha256:${stripped.slice(0, length)}`
    : stripped.slice(0, length)
}

function shortComponentDigest(value?: string): string {
  if (!value) return "not reported"
  const entries = value.split(",").map((part) => part.trim()).filter(Boolean)
  const formatted = entries.map((entry) => {
    const eqIdx = entry.indexOf("=")
    const atIdx = entry.indexOf("@sha256:")
    if (eqIdx > 0 && atIdx > eqIdx) {
      const comp = entry.slice(0, eqIdx)
      const sha = entry.slice(atIdx + 1)
      return `${comp} ${shortHash(sha, 12)}`
    }
    return shortHash(entry, 16)
  })
  return formatted.join(", ")
}

function shortUid(value?: string): string {
  if (!value) return "not reported"
  if (value.length <= 14) return value
  return `${value.slice(0, 14)}…`
}

function formatObservedTimestamp(unixMs?: bigint): string {
  if (!unixMs || unixMs === BigInt(0)) return "not reported"
  return new Date(Number(unixMs)).toLocaleString([], {
    month: "short",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  })
}

function reviewStateTone(state: PromotionReviewState): StatusTone {
  switch (state) {
    case PromotionReviewState.COMPLETE:
    case PromotionReviewState.READY:
      return "healthy"
    case PromotionReviewState.VERIFICATION_RUNNING:
    case PromotionReviewState.PROMOTING:
      return "progressing"
    case PromotionReviewState.APPROVAL_REQUIRED:
    case PromotionReviewState.HEALTH_HOLD:
    case PromotionReviewState.CONFIG_REVERIFICATION:
    case PromotionReviewState.APPROVAL_EXPIRED:
      return "degraded"
    case PromotionReviewState.FAILED:
    case PromotionReviewState.UNSUPPORTED_OR_MISSING_EVIDENCE:
      return "failed"
    case PromotionReviewState.NO_CANDIDATE:
      return "pending"
    default:
      return "unknown"
  }
}

function verificationSummaryBadge(
  candidate: PromotionCandidateDetail | undefined
): { tone: StatusTone; label: string } {
  if (!candidate) return { tone: "pending", label: "Nothing to check" }
  switch (candidate.phase) {
    case "AwaitingApproval":
    case "Ready":
    case "Promoting":
    case "Complete":
      return { tone: "healthy", label: "Passed" }
    case "Failed":
      return { tone: "failed", label: "Failed" }
    default:
      return { tone: "progressing", label: "Running" }
  }
}

interface ComparisonRow {
  key: string
  label: string
  acceptedDisplay: string
  acceptedTitle?: string
  acceptedSub?: string
  candidateDisplay: string
  candidateTitle?: string
  candidateSub?: string
  result: "match" | "changed" | "reverify" | "pending"
}

function buildComparisonRows(
  data: GetApplicationPromotionResponse,
  accepted: PromotionDeploymentSnapshot | undefined,
  candidate: PromotionCandidateDetail | undefined
): ComparisonRow[] {
  const targetLabel = [data.targetCluster, data.targetStage]
    .filter(Boolean)
    .join(", ") || "not named"

  const acceptedRevision = accepted?.revision || (accepted?.deployed ? "not reported" : "nothing")
  const candidateRevision = candidate?.revision || "none yet"
  const revisionResult: ComparisonRow["result"] = !candidate
    ? "pending"
    : accepted?.deployed && accepted.revision === candidate.revision
      ? "match"
      : "changed"

  const acceptedRel = accepted?.releaseName || "nothing"
  const candidateRel = candidate?.sourceReleaseName || "none yet"
  const releaseResult: ComparisonRow["result"] = !candidate
    ? "pending"
    : accepted?.deployed &&
        accepted.releaseUid &&
        accepted.releaseUid === candidate.sourceReleaseUid
      ? "match"
      : "changed"

  const acceptedCfg = shortHash(accepted?.configHash)
  const desiredCfg = shortHash(data.desiredTargetConfigHash)
  const configResult: ComparisonRow["result"] = !candidate
    ? data.acceptedMatchesDesiredConfig
      ? "match"
      : "changed"
    : !candidate.configMatchesDesired
      ? "reverify"
      : data.acceptedMatchesDesiredConfig
        ? "match"
        : "changed"

  const rows: ComparisonRow[] = [
    {
      key: "revision",
      label: "Commit",
      acceptedDisplay: shortCommit(acceptedRevision),
      acceptedTitle: accepted?.revision || undefined,
      candidateDisplay: shortCommit(candidateRevision),
      candidateTitle: candidate?.revision || undefined,
      result: revisionResult,
    },
    {
      key: "release",
      label: "Release",
      acceptedDisplay: acceptedRel,
      acceptedTitle: accepted?.releaseUid || accepted?.releaseName || undefined,
      acceptedSub: accepted?.releaseUid ? `id ${shortUid(accepted.releaseUid)}` : undefined,
      candidateDisplay: candidateRel,
      candidateTitle: candidate?.sourceReleaseUid || candidate?.sourceReleaseName || undefined,
      candidateSub: candidate?.sourceReleaseUid
        ? `id ${shortUid(candidate.sourceReleaseUid)}`
        : undefined,
      result: releaseResult,
    },
    {
      key: "configuration",
      label: "Setup",
      acceptedDisplay: acceptedCfg,
      acceptedTitle: accepted?.configHash || undefined,
      candidateDisplay: desiredCfg,
      candidateTitle: data.desiredTargetConfigHash || undefined,
      candidateSub:
        candidate && !candidate.configMatchesDesired && candidate.verificationConfigHash
          ? `checked ${shortHash(candidate.verificationConfigHash)}`
          : undefined,
      result: configResult,
    },
    {
      key: "target",
      label: "Runs in",
      acceptedDisplay: targetLabel,
      candidateDisplay: targetLabel,
      result: "match",
    },
  ]

  if (accepted?.componentDigest || candidate?.componentDigest) {
    const digestMatch =
      Boolean(accepted?.componentDigest) &&
      accepted?.componentDigest === candidate?.componentDigest
    rows.push({
      key: "digest",
      label: "Images",
      acceptedDisplay: shortComponentDigest(accepted?.componentDigest),
      acceptedTitle: accepted?.componentDigest || undefined,
      candidateDisplay: shortComponentDigest(candidate?.componentDigest),
      candidateTitle: candidate?.componentDigest || undefined,
      result: !candidate ? "pending" : digestMatch ? "match" : "changed",
    })
  }

  return rows
}

const RESULT: Record<ComparisonRow["result"], string> = {
  match: "The same",
  changed: "Changes",
  reverify: "Has to be checked again",
  pending: "Nothing to compare yet",
}

/** Where the next release stands, in one sentence. */
export function promotionSay(data: GetApplicationPromotionResponse): string {
  const stage = data.targetStage || "its stage"
  if (!data.configured || data.state === PromotionReviewState.NOT_CONFIGURED) {
    return "Releases do not come here from another application, so nothing waits at a gate."
  }
  const next = data.candidate?.sourceReleaseName
  if (!next) return `No release waits to go into ${stage}.`
  switch (data.state) {
    case PromotionReviewState.APPROVAL_REQUIRED:
      return `${next} is at the gate to ${stage}. It waits for your yes.`
    case PromotionReviewState.APPROVAL_EXPIRED:
      return `The yes for ${next} has run out. ${stage} needs a new one.`
    case PromotionReviewState.VERIFICATION_RUNNING:
      return `${next} is being checked before it goes into ${stage}.`
    case PromotionReviewState.CONFIG_REVERIFICATION:
      return `The setup of ${stage} changed, so ${next} has to be checked again.`
    case PromotionReviewState.HEALTH_HOLD:
      return `${next} is held before ${stage} until things look healthy.`
    case PromotionReviewState.FAILED:
      return `${next} did not pass its checks, so it stays out of ${stage}.`
    case PromotionReviewState.UNSUPPORTED_OR_MISSING_EVIDENCE:
      return `${next} cannot go into ${stage}: there is not enough evidence.`
    case PromotionReviewState.READY:
      return `${next} may go into ${stage}.`
    case PromotionReviewState.PROMOTING:
      return `${next} is going into ${stage} now.`
    case PromotionReviewState.COMPLETE:
      return `${next} is in ${stage}.`
    default:
      return `${next} is on its way to ${stage}. ${data.stateLabel}`
  }
}

export function ApplicationPromotionWorkbench({
  namespace,
  name,
  onMutated,
  className,
}: ApplicationPromotionWorkbenchProps) {
  const [selectedCheckCode, setSelectedCheckCode] = useState<string>("")
  const [confirmMode, setConfirmMode] = useState<ConfirmActionMode>(null)
  const [submitting, setSubmitting] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const [receipt, setReceipt] = useState<PromotionReceipt | null>(null)

  const query = useQuery({
    queryKey: ["application-promotion", namespace, name],
    queryFn: () => applicationClient.getApplicationPromotion({ namespace, name }),
    enabled: Boolean(namespace && name),
    refetchOnWindowFocus: false,
  })

  const data = query.data
  useApplicationSay(data ? promotionSay(data) : null)
  const accepted = data?.acceptedDeployment
  const candidate = data?.candidate
  const checks = data?.checks ?? []

  const activeCheck: PromotionCheckItem | undefined =
    checks.find((c) => c.code === selectedCheckCode) ??
    // The first gate that has not opened is the one to read.
    checks.find((c) => checkStatusTone(c.status) !== "healthy") ??
    checks[0]

  const handleRefresh = async () => {
    setActionError(null)
    await query.refetch()
  }

  const handleApproveCandidate = async () => {
    if (!data || !candidate) return
    setSubmitting(true)
    setActionError(null)
    setReceipt(null)
    try {
      const response = await applicationClient.approveApplicationPromotion({
        namespace: data.namespace,
        name: data.name,
        expectedApplicationUid: data.applicationUid,
        expectedGeneration: data.generation,
        expectedSourceReleaseUid: candidate.sourceReleaseUid,
        expectedTargetConfigHash: data.desiredTargetConfigHash,
      })
      setConfirmMode(null)
      setReceipt({ kind: "approve", data: response })
      await query.refetch()
      onMutated?.()
    } catch (err) {
      setActionError(
        err instanceof Error ? err.message : "Failed to approve promotion candidate"
      )
    } finally {
      setSubmitting(false)
    }
  }

  const handleRetryVerification = async () => {
    if (!data || !candidate) return
    setSubmitting(true)
    setActionError(null)
    setReceipt(null)
    try {
      const response = await applicationClient.retryApplicationPromotionVerification({
        namespace: data.namespace,
        name: data.name,
        expectedApplicationUid: data.applicationUid,
        expectedGeneration: data.generation,
        expectedSourceReleaseUid: candidate.sourceReleaseUid,
        expectedTargetConfigHash: data.desiredTargetConfigHash,
      })
      setConfirmMode(null)
      setReceipt({ kind: "retry", data: response })
      await query.refetch()
      onMutated?.()
    } catch (err) {
      setActionError(
        err instanceof Error
          ? err.message
          : "Failed to request verification retry"
      )
    } finally {
      setSubmitting(false)
    }
  }

  if (query.isPending && !data) {
    return <LineState kind="loading" title="Reading what waits to be promoted" className="mt-6" />
  }

  if (query.isError && !data) {
    return (
      <LineState
        kind="error"
        title="Promotion could not be read"
        className="mt-6"
        action={<ConsoleButton onClick={() => void handleRefresh()}>Try again</ConsoleButton>}
      >
        {query.error instanceof Error ? query.error.message : "Nothing is known about this application's promotion."}
      </LineState>
    )
  }

  if (!data) return null

  if (!data.configured || data.state === PromotionReviewState.NOT_CONFIGURED) {
    return (
      <LineState kind="empty" title="No release is promoted into this application" className="mt-6">
        <p>
          To bring releases here from another application, set <Mono>spec.trigger.type: Promotion</Mono> and name that application in{" "}
          <Mono>spec.trigger.from</Mono>.
        </p>
        <p className="pt-2 text-console text-muted-foreground">
          {data.syncPolicy ? `It syncs by ${data.syncPolicy}. ` : ""}
          {data.productionStatusNotice}
        </p>
      </LineState>
    )
  }

  const stage = data.targetStage || "its stage"
  const verificationPill = verificationSummaryBadge(candidate)
  const reviewTone = reviewStateTone(data.state)
  const comparisonRows = buildComparisonRows(data, accepted, candidate)
  const showBlocked =
    Boolean(data.blockedReason || data.blockedMessage) &&
    data.state !== PromotionReviewState.COMPLETE &&
    data.state !== PromotionReviewState.READY
  const showRetryButton = data.canRetryVerification || data.state === PromotionReviewState.FAILED

  return (
    <div className={className}>
      <PromotionGates data={data} selected={activeCheck?.code ?? ""} onSelect={setSelectedCheckCode} />

      <div className="mt-10 grid gap-x-10 gap-y-8 lg:grid-cols-2 xl:grid-cols-3">
        <Section
          title={data.canApprove ? "Waiting for you" : activeCheck?.label || "What stands in the way"}
          meta={<StatusPill tone={reviewTone} label={data.stateLabel || "Unknown"} />}
        >
          {activeCheck?.detail ? <p className="py-1 text-name leading-6">{activeCheck.detail}</p> : null}
          {showBlocked ? (
            <p className={cn("py-1", reviewTone === "failed" ? "text-status-failed-text" : "text-status-degraded-text")}>
              {data.blockedMessage || data.blockedReason}
              {data.blockedReason && data.blockedMessage ? <span className="text-muted-foreground"> ({data.blockedReason})</span> : null}
            </p>
          ) : null}

          {receipt ? (
            <div role="status" className="py-2">
              {receipt.kind === "approve" ? (
                <>
                  <p className="font-medium">Your yes for {receipt.data.sourceReleaseName} is recorded.</p>
                  <p className="text-note break-all text-(--text-secondary)">
                    Release {receipt.data.sourceReleaseUid}, setup {shortHash(receipt.data.targetConfigHash)}
                  </p>
                </>
              ) : (
                <>
                  <p className="font-medium">
                    It is being checked again, try {receipt.data.attemptsUsed} of {receipt.data.attemptsLimit}.
                  </p>
                  <p className="text-note break-all text-(--text-secondary)">
                    Token {receipt.data.verificationAttemptToken}, release {receipt.data.sourceReleaseUid}
                  </p>
                </>
              )}
            </div>
          ) : null}
          {actionError ? (
            <div role="alert" className="py-2">
              <p className="break-words text-status-failed-text">{actionError}</p>
              <ConsoleButton
                className={cn(SMALL_BUTTON, "mt-2")}
                onClick={() => {
                  setConfirmMode(null)
                  void handleRefresh()
                }}
              >
                Read it again
              </ConsoleButton>
            </div>
          ) : null}

          {confirmMode === "approve" && candidate ? (
            <Confirm
              label="Confirm candidate promotion approval"
              title={`Say yes to exactly this ${candidate.sourceReleaseName}`}
              busy={submitting}
              busyLabel="Recording"
              confirm={`Approve ${candidate.sourceReleaseName}`}
              onConfirm={() => void handleApproveCandidate()}
              onCancel={() => setConfirmMode(null)}
            >
              It counts only for release <Mono>{candidate.sourceReleaseUid}</Mono> with setup <Mono>{shortHash(data.desiredTargetConfigHash)}</Mono>. If
              either changes first, Paprika turns it down.
            </Confirm>
          ) : confirmMode === "retry" && candidate ? (
            <Confirm
              label="Confirm promotion verification retry"
              title={`Check it again, try ${candidate.attemptsUsed + 1} of ${candidate.attemptsLimit}`}
              busy={submitting}
              busyLabel="Asking"
              confirm="Check it again"
              onConfirm={() => void handleRetryVerification()}
              onCancel={() => setConfirmMode(null)}
            >
              The new try is for this release and this setup only. Earlier checks have to have stopped.
            </Confirm>
          ) : (
            <div className="flex flex-wrap gap-2.5 pt-3">
              <GuardedButton
                needs="gates.approve"
                tone="primary"
                disabled={!data.canApprove || submitting}
                title={data.canApprove ? undefined : data.approveDisabledReason || "There is nothing to approve"}
                onClick={() => {
                  setActionError(null)
                  setConfirmMode("approve")
                }}
              >
                Review approval
              </GuardedButton>
              {showRetryButton ? (
                <GuardedButton
                  needs="applications.sync"
                  disabled={!data.canRetryVerification || submitting}
                  title={data.canRetryVerification ? undefined : data.retryDisabledReason || "It cannot be checked again now"}
                  onClick={() => {
                    setActionError(null)
                    setConfirmMode("retry")
                  }}
                >
                  Retry the checks
                </GuardedButton>
              ) : null}
            </div>
          )}
          {!data.canApprove && data.approveDisabledReason && !confirmMode ? (
            <p className="pt-2 text-note text-muted-foreground">{data.approveDisabledReason}</p>
          ) : null}

          <Facts
            className="pt-4"
            items={[
              ...(activeCheck
                ? [
                    { label: "Gate", value: `${activeCheck.label}, ${checkStatusLabel(activeCheck.status).toLowerCase()}` },
                    ...(activeCheck.scope ? [{ label: "Looks at", value: activeCheck.scope.replace(/\s*→\s*/g, " to ") }] : []),
                    { label: "Rule", value: <Mono>{activeCheck.code}</Mono> },
                  ]
                : []),
              { label: "Checks", value: <StatusPill tone={verificationPill.tone} label={verificationPill.label} /> },
              ...(candidate
                ? [
                    {
                      label: "Tries",
                      value: `${candidate.attemptsUsed} of ${candidate.attemptsLimit}${candidate.verificationAttempt ? `, now ${candidate.verificationAttempt}` : ""}`,
                    },
                  ]
                : []),
              ...(candidate?.verificationPipelineRef
                ? [
                    {
                      label: "Checked by",
                      value: (
                        <Link
                          href={`/dashboard/pipelines/detail/?${new URLSearchParams({ namespace: data.namespace, name: candidate.verificationPipelineRef })}`}
                        >
                          {candidate.verificationPipelineRef}
                        </Link>
                      ),
                    },
                  ]
                : []),
            ]}
          />
          <p className="pt-3 text-note text-muted-foreground">{data.productionStatusNotice}</p>
          {data.governanceNotice ? <p className="pt-2 text-note text-muted-foreground">{data.governanceNotice}</p> : null}
        </Section>

        <Section
          title={`What changes in ${stage}`}
          actions={
            <Link
              href={`/dashboard/diff/?${new URLSearchParams({ namespace: data.namespace, name: data.name })}`}
              className={cn(TEXT_LINK, "text-note")}
            >
              Inspect changes
            </Link>
          }
        >
          <table className="w-full table-fixed text-left">
            <caption className="sr-only">What runs now against what comes next</caption>
            <thead>
              <tr className="text-note text-muted-foreground">
                <th scope="col" className="h-9 w-[27%] border-b border-rule-strong">
                  <span className="sr-only">What</span>
                </th>
                <th scope="col" className="border-b border-rule-strong pr-3 font-medium">
                  Now
                </th>
                <th scope="col" className="border-b border-rule-strong font-medium">
                  Next
                </th>
              </tr>
            </thead>
            <tbody>
              {comparisonRows.map((row) => (
                <tr key={row.key} className="border-b border-rule align-top last:border-b-0">
                  <th scope="row" className="py-2 pr-3 font-normal text-(--text-secondary)">
                    {row.label}
                  </th>
                  <td
                    className={cn("py-2 pr-3 text-note text-(--text-secondary)", row.key !== "target" && "font-mono break-all")}
                    title={row.acceptedTitle}
                  >
                    {row.acceptedDisplay}
                    {row.acceptedSub ? <span className="block text-muted-foreground">{row.acceptedSub}</span> : null}
                  </td>
                  <td className={cn("py-2 text-note", row.key !== "target" && "break-all")} title={row.candidateTitle}>
                    <span className={cn(row.key !== "target" && "font-mono", row.result === "changed" && "font-semibold")}>{row.candidateDisplay}</span>
                    {row.candidateSub ? <span className="block font-mono text-note text-muted-foreground">{row.candidateSub}</span> : null}
                    <span className={cn("block text-note break-normal", row.result === "reverify" ? "text-status-degraded-text" : "text-muted-foreground")}>
                      {RESULT[row.result]}
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </Section>

        <Section title="What the yes is tied to" className="lg:col-span-2 xl:col-span-1">
          <dl>
            {[
              { label: "Next release", value: candidate?.sourceReleaseUid },
              { label: "Its application", value: candidate?.sourceApplicationUid },
              { label: "Release now", value: accepted?.releaseUid },
              { label: "Setup wanted", value: data.desiredTargetConfigHash },
              { label: "Setup checked", value: candidate?.verificationConfigHash },
              { label: "Images", value: candidate?.componentDigest },
            ].map((row) =>
              row.value ? (
                <div key={row.label} className="flex items-center gap-4 border-b border-rule py-1.5">
                  <dt className="w-28 flex-none text-muted-foreground">{row.label}</dt>
                  <dd className="min-w-0 flex-1">
                    <CopyField value={row.value} label={row.label.toLowerCase()} className="flex w-full justify-between" />
                  </dd>
                </div>
              ) : null,
            )}
            <div className="flex items-center gap-4 py-2">
              <dt className="w-28 flex-none text-muted-foreground">Goes to</dt>
              <dd className="min-w-0 break-words">
                {[data.targetCluster, data.targetStage].filter(Boolean).join(", ") || "not named"}
                {data.syncPolicy ? `, synced by ${data.syncPolicy}` : ""}
              </dd>
            </div>
          </dl>
          <p className="flex flex-wrap items-center justify-between gap-3 pt-2 text-note text-muted-foreground">
            <span>
              {data.routeLabel ? `${data.routeLabel.replace(/\s*→\s*/g, " to ")}. ` : ""}Seen {formatObservedTimestamp(data.evidenceObservedAtUnixMs)}
            </span>
            <button type="button" disabled={query.isFetching || submitting} onClick={() => void handleRefresh()} className={TEXT_LINK}>
              {query.isFetching ? "Reading" : "Refresh"}
            </button>
          </p>
        </Section>
      </div>
    </div>
  )
}

function Mono(props: React.ComponentProps<"span">) {
  return <span className="font-mono text-note wrap-anywhere" {...props} />
}

/** The second look before something is recorded: what exactly, then yes or not now. */
function Confirm({
  label,
  title,
  busy,
  busyLabel,
  confirm,
  onConfirm,
  onCancel,
  children,
}: {
  label: string
  title: string
  busy: boolean
  busyLabel: string
  confirm: string
  onConfirm: () => void
  onCancel: () => void
  children: React.ReactNode
}) {
  return (
    <div role="region" aria-label={label} className="mt-3 border-l-[5px] border-line pl-4">
      <p className="font-cond text-count leading-6 font-semibold">{title}</p>
      <p className="text-(--text-secondary)">{children}</p>
      <div className="flex flex-wrap gap-2.5 pt-3">
        <ConsoleButton tone="primary" disabled={busy} onClick={onConfirm}>
          {busy ? busyLabel : confirm}
        </ConsoleButton>
        <ConsoleButton tone="quiet" disabled={busy} onClick={onCancel}>
          Not now
        </ConsoleButton>
      </div>
    </div>
  )
}
