"use client"

import { useQuery } from "@tanstack/react-query"
import Link from "next/link"
import { useState } from "react"
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  Clock,
  ExternalLink,
  Fingerprint,
  FlaskConical,
  GitCommitHorizontal,
  Info,
  Layers,
  Loader2,
  RefreshCw,
  RotateCw,
  Settings2,
  ShieldAlert,
  ShieldCheck,
  Tag,
  XCircle,
} from "lucide-react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { Button } from "@/components/ui/button"
import { CopyField } from "@/components/ui/copy-field"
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

function shortHash(value?: string, length = 12): string {
  if (!value) return "—"
  const stripped = value.replace(/^sha256:/, "")
  if (stripped.length <= length) return value
  return value.startsWith("sha256:")
    ? `sha256:${stripped.slice(0, length)}`
    : stripped.slice(0, length)
}

function shortComponentDigest(value?: string): string {
  if (!value) return "—"
  const entries = value.split(",").map((part) => part.trim()).filter(Boolean)
  const formatted = entries.map((entry) => {
    const eqIdx = entry.indexOf("=")
    const atIdx = entry.indexOf("@sha256:")
    if (eqIdx > 0 && atIdx > eqIdx) {
      const comp = entry.slice(0, eqIdx)
      const sha = entry.slice(atIdx + 1)
      return `${comp} · ${shortHash(sha, 12)}`
    }
    return shortHash(entry, 16)
  })
  return formatted.join(", ")
}

function shortUid(value?: string): string {
  if (!value) return "—"
  if (value.length <= 14) return value
  return `${value.slice(0, 14)}…`
}

function formatObservedTimestamp(unixMs?: bigint): string {
  if (!unixMs || unixMs === BigInt(0)) return "—"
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
  if (!candidate) return { tone: "pending", label: "No candidate" }
  switch (candidate.phase) {
    case "AwaitingApproval":
    case "Ready":
    case "Promoting":
    case "Complete":
      return { tone: "healthy", label: "Verification Passed" }
    case "Failed":
      return { tone: "failed", label: "Verification Failed" }
    default:
      return { tone: "progressing", label: "Verification Running" }
  }
}

function checkStatusTone(status: string): StatusTone {
  switch (status.trim().toLowerCase()) {
    case "passed":
      return "healthy"
    case "failed":
    case "missing":
      return "failed"
    case "blocked":
      return "degraded"
    case "pending":
      return "progressing"
    default:
      return "unknown"
  }
}

function checkStatusLabel(status: string): string {
  switch (status.trim().toLowerCase()) {
    case "passed":
      return "Passed"
    case "failed":
      return "Failed"
    case "blocked":
      return "Blocked"
    case "missing":
      return "Missing"
    case "pending":
      return "Pending"
    default:
      return status || "Unknown"
  }
}

function CheckIcon({ code }: { code: string }) {
  switch (code) {
    case "PROMOTION_VERIFICATION":
      return <CheckCircle2 className="size-3.5 shrink-0 text-neutral-600" />
    case "EVIDENCE_COMPLETENESS":
      return <FlaskConical className="size-3.5 shrink-0 text-neutral-600" />
    case "CONFIGURATION_BINDING":
      return <Layers className="size-3.5 shrink-0 text-neutral-600" />
    case "CANDIDATE_APPROVAL":
      return <ShieldCheck className="size-3.5 shrink-0 text-neutral-600" />
    default:
      return <Info className="size-3.5 shrink-0 text-neutral-600" />
  }
}

interface ComparisonRow {
  key: string
  label: string
  icon: React.ReactNode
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
    .join(" / ") || "—"

  const acceptedRevision = accepted?.revision || (accepted?.deployed ? "—" : "Not deployed")
  const candidateRevision = candidate?.revision || "None"
  const revisionResult: ComparisonRow["result"] = !candidate
    ? "pending"
    : accepted?.deployed && accepted.revision === candidate.revision
      ? "match"
      : "changed"

  const acceptedRel = accepted?.releaseName || "Not deployed"
  const candidateRel = candidate?.sourceReleaseName || "None"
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
      label: "Revision",
      icon: <GitCommitHorizontal className="size-3.5 shrink-0 text-neutral-600" />,
      acceptedDisplay: acceptedRevision,
      acceptedTitle: accepted?.revision || undefined,
      candidateDisplay: candidateRevision,
      candidateTitle: candidate?.revision || undefined,
      result: revisionResult,
    },
    {
      key: "release",
      label: "Release",
      icon: <Tag className="size-3.5 shrink-0 text-neutral-600" />,
      acceptedDisplay: acceptedRel,
      acceptedTitle: accepted?.releaseUid || accepted?.releaseName || undefined,
      acceptedSub: accepted?.releaseUid ? `uid ${shortUid(accepted.releaseUid)}` : undefined,
      candidateDisplay: candidateRel,
      candidateTitle: candidate?.sourceReleaseUid || candidate?.sourceReleaseName || undefined,
      candidateSub: candidate?.sourceReleaseUid
        ? `uid ${shortUid(candidate.sourceReleaseUid)}`
        : undefined,
      result: releaseResult,
    },
    {
      key: "configuration",
      label: "Configuration",
      icon: <Settings2 className="size-3.5 shrink-0 text-neutral-600" />,
      acceptedDisplay: acceptedCfg,
      acceptedTitle: accepted?.configHash || undefined,
      candidateDisplay: desiredCfg,
      candidateTitle: data.desiredTargetConfigHash || undefined,
      candidateSub:
        candidate && !candidate.configMatchesDesired && candidate.verificationConfigHash
          ? `verified ${shortHash(candidate.verificationConfigHash)}`
          : undefined,
      result: configResult,
    },
    {
      key: "target",
      label: "Target",
      icon: <Layers className="size-3.5 shrink-0 text-neutral-600" />,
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
      label: "Component digest",
      icon: <Fingerprint className="size-3.5 shrink-0 text-neutral-600" />,
      acceptedDisplay: shortComponentDigest(accepted?.componentDigest),
      acceptedTitle: accepted?.componentDigest || undefined,
      candidateDisplay: shortComponentDigest(candidate?.componentDigest),
      candidateTitle: candidate?.componentDigest || undefined,
      result: !candidate ? "pending" : digestMatch ? "match" : "changed",
    })
  }

  return rows
}

function ComparisonResultBadge({ result }: { result: ComparisonRow["result"] }) {
  switch (result) {
    case "match":
      return (
        <span className="inline-flex items-center gap-1 font-mono text-meta font-semibold text-status-healthy-text">
          <CheckCircle2 className="size-3.5" />
          Match
        </span>
      )
    case "reverify":
      return (
        <span className="inline-flex items-center gap-1 font-mono text-meta font-semibold text-status-degraded-text">
          <AlertTriangle className="size-3.5" />
          Re-verify
        </span>
      )
    case "pending":
      return (
        <span className="inline-flex items-center gap-1 font-mono text-meta text-neutral-600">
          <Clock className="size-3.5" />
          Pending
        </span>
      )
    default:
      return (
        <span className="inline-flex items-center gap-1 font-mono text-meta font-semibold text-neutral-700">
          <ArrowRight className="size-3.5" />
          Changed
        </span>
      )
  }
}

function PromotionSchematic({
  appName,
  targetStage,
  accepted,
  candidate,
  desiredHash,
}: {
  appName: string
  targetStage: string
  accepted: PromotionDeploymentSnapshot | undefined
  candidate: PromotionCandidateDetail | undefined
  desiredHash: string
}) {
  const upstreamName = candidate?.sourceApplicationName || "upstream"
  const candidateHeader = candidate?.revision
    ? `${appName} ${candidate.revision}`
    : `${appName} (no candidate)`
  const upstreamSub = candidate
    ? `${candidate.sourceReleaseName || "—"} / ${shortHash(candidate.verificationConfigHash || desiredHash, 8)}`
    : "waiting for upstream release"
  const targetSub = accepted?.deployed
    ? `${accepted.releaseName || accepted.revision} / ${shortHash(accepted.configHash, 8)}`
    : "no accepted release"

  return (
    <div className="rounded-[2px] border border-rule-faint bg-inset p-3">
      <p className="font-mono text-kicker tracking-[0.06em] text-neutral-600 uppercase">
        Schematic
      </p>
      <div className="mt-2 flex flex-col items-center">
        <div className="max-w-full rounded-[2px] border border-rule bg-card px-3 py-1.5 text-center font-mono text-meta font-semibold text-foreground">
          <span className="break-all">{candidateHeader}</span>
        </div>
        <div className="h-3 w-px bg-rule" aria-hidden="true" />
        <div className="relative grid w-full grid-cols-2 gap-2 pt-2">
          <div
            className="pointer-events-none absolute top-0 right-1/4 left-1/4 h-px bg-rule"
            aria-hidden="true"
          />
          <div className="min-w-0 rounded-[2px] border border-rule bg-card px-2 py-1.5 text-center">
            <p className="truncate font-mono text-kicker font-semibold text-neutral-700">
              {upstreamName}
            </p>
            <p className="mt-0.5 truncate font-mono text-[11px] text-neutral-600" title={upstreamSub}>
              {upstreamSub}
            </p>
          </div>
          <div className="min-w-0 rounded-[2px] border border-rule bg-card px-2 py-1.5 text-center">
            <p className="truncate font-mono text-kicker font-semibold text-neutral-700">
              {targetStage || "target"}
            </p>
            <p className="mt-0.5 truncate font-mono text-[11px] text-neutral-600" title={targetSub}>
              {targetSub}
            </p>
          </div>
        </div>
      </div>
    </div>
  )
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
  const accepted = data?.acceptedDeployment
  const candidate = data?.candidate
  const checks = data?.checks ?? []

  const activeCheck: PromotionCheckItem | undefined =
    checks.find((c) => c.code === selectedCheckCode) ?? checks[0]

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
    return (
      <Blueprint className={className}>
        <BoardHeader title={`Review promotion · ${name}`} />
        <p role="status" aria-busy="true" className="px-4 py-8 text-note text-muted-foreground">
          Loading promotion candidate identity and verification state…
        </p>
      </Blueprint>
    )
  }

  if (query.isError && !data) {
    return (
      <Blueprint className={className}>
        <BoardHeader
          title={`Review promotion · ${name}`}
          actions={
            <Button variant="outline" size="sm" onClick={() => void handleRefresh()}>
              <RefreshCw className="size-3.5" />
              Retry
            </Button>
          }
        />
        <div
          role="alert"
          className="flex items-start gap-2.5 bg-status-failed-fill px-4 py-3 text-note text-status-failed-text"
        >
          <XCircle className="mt-0.5 size-4 shrink-0" />
          <p>
            {query.error instanceof Error
              ? query.error.message
              : "Could not load promotion status for this application."}
          </p>
        </div>
      </Blueprint>
    )
  }

  if (!data) return null

  if (!data.configured || data.state === PromotionReviewState.NOT_CONFIGURED) {
    return (
      <Blueprint className={className}>
        <BoardHeader
          title={`Promotion · ${data.name}`}
          meta={data.syncPolicy ? `${data.syncPolicy} sync` : undefined}
        />
        <div className="space-y-3 p-4 text-note">
          <div className="flex items-start gap-2.5 rounded-[2px] border border-rule bg-inset px-3.5 py-3 text-neutral-700">
            <Info className="mt-0.5 size-4 shrink-0 text-neutral-600" />
            <div>
              <p className="font-semibold text-foreground">
                No Promotion trigger configured
              </p>
              <p className="mt-0.5 text-muted-foreground">
                Configure <code className="font-mono text-meta">spec.trigger.type: Promotion</code> with an upstream{" "}
                <code className="font-mono text-meta">spec.trigger.from</code> Application to review candidate promotions here.
              </p>
            </div>
          </div>
          {data.productionStatusNotice ? (
            <p className="text-meta text-muted-foreground">{data.productionStatusNotice}</p>
          ) : null}
        </div>
      </Blueprint>
    )
  }

  const targetDisplay = [data.targetCluster, data.targetStage].filter(Boolean).join(" / ") || "—"
  const verificationPill = verificationSummaryBadge(candidate)
  const reviewTone = reviewStateTone(data.state)
  const comparisonRows = buildComparisonRows(data, accepted, candidate)
  const showBlockedBanner =
    Boolean(data.blockedReason || data.blockedMessage) &&
    data.state !== PromotionReviewState.COMPLETE &&
    data.state !== PromotionReviewState.READY
  const showRetryButton =
    data.canRetryVerification || data.state === PromotionReviewState.FAILED

  const acceptedContextSummary = accepted?.deployed
    ? [
        accepted.revision || "—",
        accepted.releaseName || "—",
        shortHash(accepted.configHash, 10),
      ].join(" / ")
    : "Not deployed"

  const candidateContextSummary = candidate
    ? [
        candidate.revision || "—",
        candidate.sourceReleaseName || "—",
        shortHash(data.desiredTargetConfigHash, 10),
      ].join(" / ")
    : "None pending"

  return (
    <div className={cn("space-y-4", className)}>
      {/* ── Top promotion review bar ─────────────────────────────────── */}
      <Blueprint>
        <BoardHeader
          title={`Review promotion · ${data.name}`}
          meta={`Target: ${targetDisplay}${data.routeLabel ? ` · ${data.routeLabel}` : ""}`}
        />

        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-rule px-4 py-3">
          <div className="flex flex-wrap items-center gap-2">
            <StatusPill
              tone={verificationPill.tone}
              label={verificationPill.label}
              className="gap-1.5 text-note"
            />
            <StatusPill
              tone={reviewTone}
              label={data.stateLabel || "Review state"}
              className="gap-1.5 text-note"
            />
            {data.syncPolicy ? (
              <span className="rounded-[2px] border border-rule bg-inset px-2 py-0.5 font-mono text-kicker text-neutral-700">
                syncPolicy: {data.syncPolicy}
              </span>
            ) : null}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              variant="default"
              size="sm"
              disabled={!data.canApprove || submitting}
              title={
                data.canApprove
                  ? "Open candidate-bound approval review"
                  : data.approveDisabledReason || "Candidate approval is not available"
              }
              onClick={() => {
                setActionError(null)
                setConfirmMode(confirmMode === "approve" ? null : "approve")
              }}
              className="gap-1.5 text-primary-foreground"
            >
              <ShieldCheck className="size-3.5" />
              Review approval
            </Button>

            {showRetryButton ? (
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={!data.canRetryVerification || submitting}
                title={
                  data.canRetryVerification
                    ? "Request a fresh bounded verification attempt"
                    : data.retryDisabledReason || "Verification retry is not available"
                }
                onClick={() => {
                  setActionError(null)
                  setConfirmMode(confirmMode === "retry" ? null : "retry")
                }}
                className="gap-1.5"
              >
                <RotateCw className="size-3.5" />
                Retry verification
              </Button>
            ) : null}

            <Link
              href={`/dashboard/diff/?namespace=${encodeURIComponent(data.namespace)}&name=${encodeURIComponent(data.name)}`}
              className="inline-flex h-8 items-center gap-1.5 rounded-[2px] border border-rule bg-card px-2.5 text-xs font-medium text-foreground no-underline hover:bg-inset"
            >
              <ExternalLink className="size-3.5" />
              Inspect changes
            </Link>

            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={query.isFetching || submitting}
              onClick={() => void handleRefresh()}
              className="gap-1.5"
            >
              <RefreshCw className={cn("size-3.5", query.isFetching && "animate-spin")} />
              Refresh
            </Button>
          </div>
        </div>

        {/* ── Deliberate candidate-bound confirmation drawer ────────── */}
        {confirmMode === "approve" && candidate ? (
          <div
            role="region"
            aria-label="Confirm candidate promotion approval"
            className="space-y-3 border-b border-primary/30 bg-primary/5 px-4 py-3.5"
          >
            <div className="flex items-start gap-2.5">
              <ShieldCheck className="mt-0.5 size-4 shrink-0 text-primary" />
              <div className="min-w-0 flex-1 space-y-1">
                <p className="font-cond text-label font-semibold tracking-[0.04em] text-foreground uppercase">
                  Authorize exact promotion candidate
                </p>
                <p className="text-note text-neutral-700">
                  Records <code className="font-mono text-meta">paprika.io/promote</code> bound strictly to this upstream release UID and desired target configuration. If the candidate or Application spec changes before admission, the server rejects this approval.
                </p>
              </div>
            </div>

            <dl className="grid grid-cols-1 gap-2 rounded-[2px] border border-rule bg-card p-3 sm:grid-cols-2">
              <div className="min-w-0">
                <dt className="font-mono text-kicker text-neutral-600 uppercase">
                  Candidate release & UID
                </dt>
                <dd className="mt-0.5 font-mono text-meta font-semibold break-all text-foreground">
                  {candidate.sourceReleaseName} · {candidate.sourceReleaseUid}
                </dd>
              </div>
              <div className="min-w-0">
                <dt className="font-mono text-kicker text-neutral-600 uppercase">
                  Bound target config hash
                </dt>
                <dd className="mt-0.5 font-mono text-meta font-semibold break-all text-foreground">
                  {data.desiredTargetConfigHash}
                </dd>
              </div>
            </dl>

            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                variant="default"
                size="sm"
                disabled={submitting}
                onClick={() => void handleApproveCandidate()}
                className="gap-1.5 text-primary-foreground"
              >
                {submitting ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <CheckCircle2 className="size-3.5" />
                )}
                {submitting ? "Approving candidate…" : `Approve ${candidate.sourceReleaseName}`}
              </Button>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={submitting}
                onClick={() => setConfirmMode(null)}
              >
                Cancel
              </Button>
            </div>
          </div>
        ) : null}

        {confirmMode === "retry" && candidate ? (
          <div
            role="region"
            aria-label="Confirm promotion verification retry"
            className="space-y-3 border-b border-status-degraded-line bg-status-degraded-fill/40 px-4 py-3.5"
          >
            <div className="flex items-start gap-2.5">
              <RotateCw className="mt-0.5 size-4 shrink-0 text-status-degraded-text" />
              <div className="min-w-0 flex-1 space-y-1">
                <p className="font-cond text-label font-semibold tracking-[0.04em] text-foreground uppercase">
                  Request bounded verification retry ({candidate.attemptsUsed + 1} of {candidate.attemptsLimit})
                </p>
                <p className="text-note text-neutral-700">
                  Allocates a fresh one-time retry token on <code className="font-mono text-meta">paprika.io/promotion-retry</code> bound to this candidate UID and target configuration. Requires all prior verification jobs to have stopped.
                </p>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                variant="default"
                size="sm"
                disabled={submitting}
                onClick={() => void handleRetryVerification()}
                className="gap-1.5 text-primary-foreground"
              >
                {submitting ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <RotateCw className="size-3.5" />
                )}
                {submitting ? "Requesting retry…" : "Confirm verification retry"}
              </Button>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={submitting}
                onClick={() => setConfirmMode(null)}
              >
                Cancel
              </Button>
            </div>
          </div>
        ) : null}

        {/* ── Action error banner with refresh CTA ──────────────────── */}
        {actionError ? (
          <div
            role="alert"
            className="flex flex-wrap items-start justify-between gap-3 border-b border-status-failed-line bg-status-failed-fill px-4 py-3 text-note text-status-failed-text"
          >
            <div className="flex min-w-0 flex-1 items-start gap-2">
              <ShieldAlert className="mt-0.5 size-4 shrink-0" />
              <p className="min-w-0 break-words">{actionError}</p>
            </div>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => {
                setConfirmMode(null)
                void handleRefresh()
              }}
              className="gap-1.5 border-status-failed-line bg-card text-foreground hover:bg-inset"
            >
              <RefreshCw className="size-3.5" />
              Refresh promotion plan
            </Button>
          </div>
        ) : null}

        {/* ── Post-action confirmation receipt ──────────────────────── */}
        {receipt ? (
          <div
            role="status"
            className="flex items-start gap-2.5 border-b border-status-healthy-line bg-status-healthy-fill px-4 py-3 text-note text-status-healthy-text"
          >
            <CheckCircle2 className="mt-0.5 size-4 shrink-0" />
            <div className="min-w-0 space-y-0.5">
              {receipt.kind === "approve" ? (
                <>
                  <p className="font-semibold">
                    Candidate approval recorded for {receipt.data.sourceReleaseName}
                  </p>
                  <p className="font-mono text-meta break-all">
                    UID {receipt.data.sourceReleaseUid} · config {shortHash(receipt.data.targetConfigHash)}
                  </p>
                </>
              ) : (
                <>
                  <p className="font-semibold">
                    Verification retry requested ({receipt.data.attemptsUsed}/{receipt.data.attemptsLimit})
                  </p>
                  <p className="font-mono text-meta break-all">
                    Token {receipt.data.verificationAttemptToken} · UID {receipt.data.sourceReleaseUid}
                  </p>
                </>
              )}
            </div>
          </div>
        ) : null}

        {/* ── Blocked / hold / re-verification banner ───────────────── */}
        {showBlockedBanner ? (
          <div
            className={cn(
              "flex items-start gap-2.5 px-4 py-3 text-note",
              reviewTone === "failed"
                ? "bg-status-failed-fill/70 text-status-failed-text"
                : "bg-status-degraded-fill/70 text-status-degraded-text"
            )}
          >
            <AlertTriangle className="mt-0.5 size-4 shrink-0" />
            <div className="min-w-0">
              {data.blockedReason ? (
                <span className="font-mono text-meta font-semibold">
                  {data.blockedReason}
                  {data.blockedMessage ? ": " : ""}
                </span>
              ) : null}
              <span>{data.blockedMessage}</span>
            </div>
          </div>
        ) : null}
      </Blueprint>

      {/* ── Main two-column workbench grid ──────────────────────────── */}
      <div className="grid grid-cols-1 gap-4 xl:grid-cols-[minmax(0,1fr)_350px]">
        {/* Left column: Context, Comparison table, Verification checks */}
        <div className="min-w-0 space-y-4">
          {/* Promotion Context */}
          <Blueprint>
            <BoardHeader title="Promotion context" />
            <dl className="grid grid-cols-1 gap-px bg-rule sm:grid-cols-2 lg:grid-cols-4">
              <div className="min-w-0 bg-card px-3.5 py-2.5">
                <dt className="font-mono text-kicker text-neutral-600 uppercase">
                  Application
                </dt>
                <dd className="mt-1 truncate font-mono text-note font-semibold text-foreground" title={data.name}>
                  {data.name}
                </dd>
                <dd className="mt-0.5 truncate font-mono text-kicker text-muted-foreground">
                  ns/{data.namespace}
                </dd>
              </div>
              <div className="min-w-0 bg-card px-3.5 py-2.5">
                <dt className="font-mono text-kicker text-neutral-600 uppercase">
                  Route
                </dt>
                <dd className="mt-1 truncate font-mono text-note font-semibold text-foreground" title={data.routeLabel}>
                  {data.routeLabel || "—"}
                </dd>
                <dd className="mt-0.5 truncate font-mono text-kicker text-muted-foreground" title={targetDisplay}>
                  {targetDisplay}
                </dd>
              </div>
              <div className="min-w-0 bg-card px-3.5 py-2.5">
                <dt className="font-mono text-kicker text-neutral-600 uppercase">
                  From (Accepted)
                </dt>
                <dd
                  className="mt-1 truncate font-mono text-note font-semibold text-foreground"
                  title={acceptedContextSummary}
                >
                  {acceptedContextSummary}
                </dd>
                <dd className="mt-0.5 font-mono text-kicker text-muted-foreground">
                  {accepted?.deployed ? "Currently deployed" : "No accepted release"}
                </dd>
              </div>
              <div className="min-w-0 bg-card px-3.5 py-2.5">
                <dt className="font-mono text-kicker text-neutral-600 uppercase">
                  To (Candidate)
                </dt>
                <dd
                  className="mt-1 truncate font-mono text-note font-semibold text-foreground"
                  title={candidateContextSummary}
                >
                  {candidateContextSummary}
                </dd>
                <dd className="mt-0.5 font-mono text-kicker text-muted-foreground">
                  {candidate ? `Phase: ${candidate.phase || "Pending"}` : "Waiting on upstream"}
                </dd>
              </div>
            </dl>
          </Blueprint>

          {/* Accepted / Candidate Comparison */}
          <Blueprint>
            <BoardHeader
              title="Accepted / candidate comparison"
              meta={accepted?.deployed ? "Accepted deployment vs pending candidate" : "Pending candidate intent"}
            />

            {/* Desktop table */}
            <div className="hidden overflow-x-auto md:block">
              <table className="w-full border-collapse text-left">
                <thead>
                  <tr className="border-b border-rule bg-inset font-mono text-kicker text-neutral-600 uppercase">
                    <th className="px-3.5 py-2 font-semibold">Facet</th>
                    <th className="px-3.5 py-2 font-semibold">
                      Accepted ({data.targetStage || "target"})
                    </th>
                    <th className="px-3.5 py-2 font-semibold">Candidate</th>
                    <th className="px-3.5 py-2 font-semibold">Result</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-rule-faint text-note">
                  {comparisonRows.map((row) => (
                    <tr key={row.key} className="bg-card">
                      <td className="px-3.5 py-2.5 font-medium text-foreground">
                        <span className="inline-flex items-center gap-2">
                          {row.icon}
                          {row.label}
                        </span>
                      </td>
                      <td className="px-3.5 py-2.5 font-mono text-meta text-foreground">
                        <div className="break-all" title={row.acceptedTitle}>
                          {row.acceptedDisplay}
                        </div>
                        {row.acceptedSub ? (
                          <div className="mt-0.5 text-kicker text-muted-foreground" title={row.acceptedTitle}>
                            {row.acceptedSub}
                          </div>
                        ) : null}
                      </td>
                      <td className="px-3.5 py-2.5 font-mono text-meta text-foreground">
                        <div className="break-all" title={row.candidateTitle}>
                          {row.candidateDisplay}
                        </div>
                        {row.candidateSub ? (
                          <div className="mt-0.5 text-kicker text-muted-foreground" title={row.candidateTitle}>
                            {row.candidateSub}
                          </div>
                        ) : null}
                      </td>
                      <td className="px-3.5 py-2.5 whitespace-nowrap">
                        <ComparisonResultBadge result={row.result} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            {/* Mobile stacked cards (0 horizontal overflow at 390px) */}
            <ul className="divide-y divide-rule-faint md:hidden">
              {comparisonRows.map((row) => (
                <li key={row.key} className="space-y-2 bg-card px-3.5 py-3">
                  <div className="flex items-center justify-between gap-2">
                    <span className="inline-flex items-center gap-1.5 text-note font-semibold text-foreground">
                      {row.icon}
                      {row.label}
                    </span>
                    <ComparisonResultBadge result={row.result} />
                  </div>
                  <div className="grid grid-cols-1 gap-1.5 rounded-[2px] bg-inset p-2.5 font-mono text-meta">
                    <div className="min-w-0">
                      <span className="text-kicker text-neutral-600 uppercase">
                        Accepted:{" "}
                      </span>
                      <span className="break-all text-foreground" title={row.acceptedTitle}>
                        {row.acceptedDisplay}
                      </span>
                    </div>
                    <div className="min-w-0">
                      <span className="text-kicker text-neutral-600 uppercase">
                        Candidate:{" "}
                      </span>
                      <span className="break-all text-foreground" title={row.candidateTitle}>
                        {row.candidateDisplay}
                      </span>
                    </div>
                  </div>
                </li>
              ))}
            </ul>
          </Blueprint>

          {/* Verification Summary */}
          <Blueprint>
            <BoardHeader
              title="Verification summary"
              meta={`${checks.length} checks · select a row to inspect`}
            />
            {checks.length === 0 ? (
              <p className="px-4 py-6 text-note text-muted-foreground">
                No promotion verification checks recorded yet.
              </p>
            ) : (
              <ul className="divide-y divide-rule-faint">
                {checks.map((check) => {
                  const isSelected = activeCheck?.code === check.code
                  return (
                    <li key={check.code}>
                      <button
                        type="button"
                        aria-pressed={isSelected}
                        onClick={() => setSelectedCheckCode(check.code)}
                        className={cn(
                          "flex w-full flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-left transition-colors focus-visible:outline-2 focus-visible:outline-inset focus-visible:outline-ring",
                          isSelected
                            ? "bg-primary/10"
                            : "bg-card hover:bg-inset"
                        )}
                      >
                        <div className="flex min-w-0 flex-1 items-center gap-2">
                          <CheckIcon code={check.code} />
                          <div className="min-w-0">
                            <p className="truncate text-note font-semibold text-foreground">
                              {check.label}
                            </p>
                            <p className="truncate font-mono text-kicker text-muted-foreground">
                              {check.scope}
                            </p>
                          </div>
                        </div>
                        <StatusPill
                          tone={checkStatusTone(check.status)}
                          label={checkStatusLabel(check.status)}
                          className="shrink-0 text-kicker"
                        />
                      </button>
                    </li>
                  )
                })}
              </ul>
            )}

            {candidate?.verificationPipelineRef ? (
              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-rule bg-inset px-3.5 py-2 text-meta">
                <span className="font-mono text-neutral-700">
                  Verification pipeline:{" "}
                  <strong className="font-semibold text-foreground">
                    {candidate.verificationPipelineRef}
                  </strong>
                </span>
                <Link
                  href={`/dashboard/pipelines/detail/?namespace=${encodeURIComponent(data.namespace)}&name=${encodeURIComponent(candidate.verificationPipelineRef)}`}
                  className="inline-flex items-center gap-1 font-mono text-meta font-semibold text-steel-700 no-underline hover:underline"
                >
                  Open pipeline
                  <ExternalLink className="size-3" />
                </Link>
              </div>
            ) : null}
          </Blueprint>
        </div>

        {/* Right rail: Evidence, Schematic, Full Identity & Binding, Production Status */}
        <div className="min-w-0 space-y-4">
          <Blueprint>
            <BoardHeader
              title="Evidence & identity"
              meta={activeCheck ? `Selected: ${activeCheck.label}` : undefined}
            />
            <div className="space-y-4 p-3.5">
              {/* Selected check detail */}
              {activeCheck ? (
                <dl className="space-y-1.5 text-meta">
                  <div className="flex items-baseline justify-between gap-2">
                    <dt className="text-neutral-600">Check</dt>
                    <dd className="text-right font-semibold text-foreground">
                      {activeCheck.label}
                    </dd>
                  </div>
                  <div className="flex items-baseline justify-between gap-2">
                    <dt className="text-neutral-600">Scope</dt>
                    <dd className="truncate text-right font-mono text-foreground" title={activeCheck.scope}>
                      {activeCheck.scope}
                    </dd>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <dt className="text-neutral-600">Result</dt>
                    <dd>
                      <StatusPill
                        tone={checkStatusTone(activeCheck.status)}
                        label={checkStatusLabel(activeCheck.status)}
                        className="text-kicker"
                      />
                    </dd>
                  </div>
                  {activeCheck.detail ? (
                    <p className="rounded-[2px] border border-rule-faint bg-inset px-2.5 py-2 text-meta leading-relaxed text-neutral-700">
                      {activeCheck.detail}
                    </p>
                  ) : null}
                </dl>
              ) : null}

              {/* Schematic */}
              <PromotionSchematic
                appName={data.name}
                targetStage={data.targetStage}
                accepted={accepted}
                candidate={candidate}
                desiredHash={data.desiredTargetConfigHash}
              />

              {/* Full Exact Identity & Binding */}
              <div className="space-y-2 border-t border-rule-faint pt-3">
                <p className="font-mono text-kicker font-semibold tracking-[0.06em] text-neutral-600 uppercase">
                  Identity & binding
                </p>
                <dl className="space-y-2 text-meta">
                  {candidate?.sourceReleaseUid ? (
                    <div className="flex items-center justify-between gap-2 overflow-hidden">
                      <dt className="shrink-0 text-neutral-600">Source release UID</dt>
                      <dd className="min-w-0 flex-1 overflow-hidden">
                        <CopyField
                          value={candidate.sourceReleaseUid}
                          label="source release UID"
                          className="w-full max-w-full"
                        />
                      </dd>
                    </div>
                  ) : null}
                  {candidate?.sourceApplicationUid ? (
                    <div className="flex items-center justify-between gap-2 overflow-hidden">
                      <dt className="shrink-0 text-neutral-600">Source app UID</dt>
                      <dd className="min-w-0 flex-1 overflow-hidden">
                        <CopyField
                          value={candidate.sourceApplicationUid}
                          label="source application UID"
                          className="w-full max-w-full"
                        />
                      </dd>
                    </div>
                  ) : null}
                  {accepted?.releaseUid ? (
                    <div className="flex items-center justify-between gap-2 overflow-hidden">
                      <dt className="shrink-0 text-neutral-600">Accepted release UID</dt>
                      <dd className="min-w-0 flex-1 overflow-hidden">
                        <CopyField
                          value={accepted.releaseUid}
                          label="accepted release UID"
                          className="w-full max-w-full"
                        />
                      </dd>
                    </div>
                  ) : null}
                  {data.desiredTargetConfigHash ? (
                    <div className="flex items-center justify-between gap-2 overflow-hidden">
                      <dt className="shrink-0 text-neutral-600">Desired config hash</dt>
                      <dd className="min-w-0 flex-1 overflow-hidden">
                        <CopyField
                          value={data.desiredTargetConfigHash}
                          label="desired target config hash"
                          className="w-full max-w-full"
                        />
                      </dd>
                    </div>
                  ) : null}
                  {candidate?.verificationConfigHash ? (
                    <div className="flex items-center justify-between gap-2 overflow-hidden">
                      <dt className="shrink-0 text-neutral-600">Verified config hash</dt>
                      <dd className="min-w-0 flex-1 overflow-hidden">
                        <CopyField
                          value={candidate.verificationConfigHash}
                          label="verified config hash"
                          className="w-full max-w-full"
                        />
                      </dd>
                    </div>
                  ) : null}
                  {candidate?.componentDigest ? (
                    <div className="flex items-center justify-between gap-2 overflow-hidden">
                      <dt className="shrink-0 text-neutral-600">Component digest</dt>
                      <dd className="min-w-0 flex-1 overflow-hidden">
                        <CopyField
                          value={candidate.componentDigest}
                          label="component digest"
                          className="w-full max-w-full"
                        />
                      </dd>
                    </div>
                  ) : null}
                  {candidate ? (
                    <div className="flex items-baseline justify-between gap-2">
                      <dt className="shrink-0 text-neutral-600">Verification retries</dt>
                      <dd className="font-mono text-foreground tabular-nums">
                        {candidate.attemptsUsed} / {candidate.attemptsLimit}
                        {candidate.verificationAttempt
                          ? ` (${candidate.verificationAttempt})`
                          : ""}
                      </dd>
                    </div>
                  ) : null}
                  <div className="flex items-baseline justify-between gap-2">
                    <dt className="shrink-0 text-neutral-600">Evidence observed</dt>
                    <dd className="font-mono text-foreground tabular-nums">
                      {formatObservedTimestamp(data.evidenceObservedAtUnixMs)}
                    </dd>
                  </div>
                </dl>
              </div>
            </div>
          </Blueprint>

          {/* Production Status callout */}
          {data.productionStatusNotice ? (
            <Blueprint>
              <BoardHeader title="Production status" />
              <div className="flex items-start gap-2.5 bg-card px-3.5 py-3 text-note text-foreground">
                <Info className="mt-0.5 size-4 shrink-0 text-steel-700" />
                <p className="min-w-0 leading-relaxed">{data.productionStatusNotice}</p>
              </div>
            </Blueprint>
          ) : null}

          {/* Governance boundary note */}
          {data.governanceNotice ? (
            <p className="rounded-[2px] border border-rule-faint bg-inset px-3 py-2.5 text-kicker leading-relaxed text-muted-foreground">
              {data.governanceNotice}
            </p>
          ) : null}
        </div>
      </div>
    </div>
  )
}
