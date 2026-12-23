"use client"

import { useQuery } from "@tanstack/react-query"
import { useMemo, useState } from "react"
import {
  AlertTriangle,
  Box,
  CheckCircle2,
  Circle,
  Clock,
  Download,
  FileCode2,
  Fingerprint,
  Info,
  Layers,
  Loader2,
  Network,
  RefreshCw,
  Search,
  ShieldAlert,
  ShieldCheck,
  XCircle,
} from "lucide-react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { Button } from "@/components/ui/button"
import { CopyField } from "@/components/ui/copy-field"
import { StatusPill } from "@/components/ui/status-chip"
import {
  DataState,
  PreflightCapabilityState,
  PreflightOperationAction,
  PreflightResourceStatus,
  type GetDeploymentPreflightResponse,
  type PreflightCapability,
  type PreflightResourceEntry,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"
import { applicationClient } from "@/lib/use-application-data"
import { cn } from "@/lib/utils"

interface DeploymentPreflightWorkbenchProps {
  namespace: string
  name: string
  stages?: string[]
  defaultStage?: string
  className?: string
}

function resourceKey(r: PreflightResourceEntry): string {
  return `${r.kind}/${r.namespace || "_"}/${r.name}`
}

function formatUnixMs(unixMs?: bigint): string {
  if (!unixMs || unixMs === BigInt(0)) return "—"
  return new Date(Number(unixMs)).toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    timeZoneName: "short",
  })
}

function capabilityLabel(state: PreflightCapabilityState): string {
  switch (state) {
    case PreflightCapabilityState.SUPPORTED:
      return "Supported"
    case PreflightCapabilityState.UNSUPPORTED:
      return "Unsupported"
    case PreflightCapabilityState.UNREACHABLE:
      return "Unreachable"
    case PreflightCapabilityState.NOT_CHECKED:
      return "Not checked"
    case PreflightCapabilityState.FAILED:
      return "Failed"
    default:
      return "Unknown"
  }
}

function capabilityTone(state: PreflightCapabilityState): StatusTone {
  switch (state) {
    case PreflightCapabilityState.SUPPORTED:
      return "healthy"
    case PreflightCapabilityState.UNSUPPORTED:
    case PreflightCapabilityState.FAILED:
      return "failed"
    case PreflightCapabilityState.UNREACHABLE:
      return "degraded"
    default:
      return "unknown"
  }
}

function actionLabel(action: PreflightOperationAction): string {
  switch (action) {
    case PreflightOperationAction.CREATE:
      return "Create"
    case PreflightOperationAction.UPDATE:
      return "Update"
    case PreflightOperationAction.PROPOSED_PRUNE:
      return "Proposed prune"
    case PreflightOperationAction.PRUNE_PROTECTED:
      return "Prune protected"
    case PreflightOperationAction.UNCHANGED:
      return "Unchanged"
    case PreflightOperationAction.HOOK:
      return "Hook"
    default:
      return "Unknown"
  }
}

function resourceStatusLabel(status: PreflightResourceStatus): string {
  switch (status) {
    case PreflightResourceStatus.ADMISSION_PASSED:
      return "Admission passed"
    case PreflightResourceStatus.REVIEW:
      return "Review"
    case PreflightResourceStatus.BLOCKED:
      return "Blocked"
    case PreflightResourceStatus.UNCHANGED:
      return "Unchanged"
    default:
      return "Unknown"
  }
}

function ResourceStatusIcon({ status }: { status: PreflightResourceStatus }) {
  switch (status) {
    case PreflightResourceStatus.ADMISSION_PASSED:
      return <CheckCircle2 className="h-4 w-4 shrink-0 text-status-healthy-text" aria-hidden="true" />
    case PreflightResourceStatus.REVIEW:
      return <Clock className="h-4 w-4 shrink-0 text-status-degraded-text" aria-hidden="true" />
    case PreflightResourceStatus.BLOCKED:
      return <XCircle className="h-4 w-4 shrink-0 text-status-failed-text" aria-hidden="true" />
    case PreflightResourceStatus.UNCHANGED:
      return <Circle className="h-3.5 w-3.5 shrink-0 text-neutral-400" aria-hidden="true" />
    default:
      return <AlertTriangle className="h-4 w-4 shrink-0 text-status-degraded-text" aria-hidden="true" />
  }
}

function CapabilityIcon({ state }: { state: PreflightCapabilityState }) {
  switch (state) {
    case PreflightCapabilityState.SUPPORTED:
      return <CheckCircle2 className="h-4 w-4 shrink-0 text-status-healthy-text" aria-hidden="true" />
    case PreflightCapabilityState.UNSUPPORTED:
    case PreflightCapabilityState.FAILED:
      return <XCircle className="h-4 w-4 shrink-0 text-status-failed-text" aria-hidden="true" />
    case PreflightCapabilityState.UNREACHABLE:
      return <AlertTriangle className="h-4 w-4 shrink-0 text-status-degraded-text" aria-hidden="true" />
    default:
      return <Circle className="h-3.5 w-3.5 shrink-0 text-neutral-400" aria-hidden="true" />
  }
}

function ResourceKindIcon({ kind }: { kind: string }) {
  switch (kind) {
    case "Service":
    case "Ingress":
    case "NetworkPolicy":
      return <Network className="h-4 w-4 shrink-0 text-neutral-600" aria-hidden="true" />
    case "ConfigMap":
    case "Secret":
      return <FileCode2 className="h-4 w-4 shrink-0 text-neutral-600" aria-hidden="true" />
    default:
      return <Box className="h-4 w-4 shrink-0 text-neutral-600" aria-hidden="true" />
  }
}

function PreflightSchematic({ resource }: { resource: PreflightResourceEntry }) {
  const isPrune = resource.action === PreflightOperationAction.PROPOSED_PRUNE
  const isProtected = resource.action === PreflightOperationAction.PRUNE_PROTECTED
  const isCreate = resource.action === PreflightOperationAction.CREATE
  const isUpdate = resource.action === PreflightOperationAction.UPDATE

  const outcomeStroke = isPrune
    ? "var(--muted-foreground)"
    : isProtected
      ? "var(--status-degraded-text)"
      : isCreate
        ? "var(--status-healthy-text)"
        : isUpdate
          ? "var(--status-progressing-text)"
          : "var(--ahead)"
  const outcomeFill = isPrune
    ? "var(--surface-inset)"
    : isProtected
      ? "var(--status-degraded-fill)"
      : isCreate
        ? "var(--status-healthy-fill)"
        : isUpdate
          ? "var(--status-progressing-fill)"
          : "var(--surface-inset)"
  const dash = isPrune || isCreate ? "5 4" : undefined
  const outcomeLabel =
    isUpdate && resource.actionableFieldCount > 0
      ? `Update (${resource.actionableFieldCount} field${resource.actionableFieldCount === 1 ? "" : "s"})`
      : actionLabel(resource.action)

  return (
    <div className="rounded-[4px] border border-border bg-muted/30 p-3">
      <div className="mb-1 text-meta font-medium text-muted-foreground">Schematic</div>
      <svg
        viewBox="0 0 320 132"
        className="mx-auto h-auto w-full max-w-[320px]"
        role="img"
        aria-label={`${resource.kind} ${resource.name} planned action ${outcomeLabel}`}
      >
        <rect
          x="52"
          y="8"
          width="216"
          height="46"
          rx="6"
          fill="var(--card)"
          stroke="var(--muted-foreground)"
          strokeWidth="1.25"
        />
        <text
          x="160"
          y="27"
          textAnchor="middle"
          fontSize="12"
          fontWeight="600"
          fill="var(--foreground)"
        >
          {resource.kind}
        </text>
        <text
          x="160"
          y="44"
          textAnchor="middle"
          fontSize="11.5"
          fontFamily="ui-monospace, SFMono-Regular, Menlo, monospace"
          fill="var(--foreground)"
        >
          {resource.name.length > 28 ? `${resource.name.slice(0, 27)}…` : resource.name}
        </text>
        <line
          x1="160"
          y1="54"
          x2="160"
          y2="80"
          stroke="var(--muted-foreground)"
          strokeWidth="1.25"
          strokeDasharray="4 3"
        />
        <rect
          x="52"
          y="80"
          width="216"
          height="42"
          rx="6"
          fill={outcomeFill}
          stroke={outcomeStroke}
          strokeWidth="1.25"
          strokeDasharray={dash}
        />
        <text
          x="160"
          y="105"
          textAnchor="middle"
          fontSize="12.5"
          fontWeight="600"
          fill="var(--foreground)"
        >
          {outcomeLabel}
        </text>
      </svg>
    </div>
  )
}

function serializePreflightPlan(data: GetDeploymentPreflightResponse): string {
  const payload = {
    planId: data.planId,
    application: data.application
      ? { namespace: data.application.namespace, name: data.application.name }
      : null,
    candidateVersion: data.candidateVersion,
    releaseName: data.releaseName,
    contentHash: data.contentHash,
    configHash: data.configHash,
    observedAt: data.observedAtUnixMs ? new Date(Number(data.observedAtUnixMs)).toISOString() : null,
    expiresAt: data.expiresAtUnixMs ? new Date(Number(data.expiresAtUnixMs)).toISOString() : null,
    noChangesApplied: data.noChangesApplied,
    target: data.target
      ? {
          clusterNamespace: data.target.clusterNamespace,
          clusterName: data.target.clusterName,
          clusterLabel: data.target.clusterLabel,
          stageName: data.target.stageName,
          targetNamespace: data.target.targetNamespace,
          clusterMode: data.target.clusterMode,
          managementPolicies: data.target.managementPolicies,
        }
      : null,
    capabilities: [
      data.applyCapability,
      data.readCapability,
      data.verificationCapability,
      data.hooksCapability,
      data.rolloutCapability,
      data.admissionCapability,
    ]
      .filter((c): c is PreflightCapability => Boolean(c))
      .map((c) => ({
        operation: c.operation,
        state: capabilityLabel(c.state),
        detail: c.detail,
      })),
    resources: data.resources.map((r) => ({
      kind: r.kind,
      name: r.name,
      namespace: r.namespace,
      action: actionLabel(r.action),
      status: resourceStatusLabel(r.status),
      admissionState: capabilityLabel(r.admissionState),
      pruneProtected: r.pruneProtected,
      pruneProtectionReason: r.pruneProtectionReason,
      changedFieldCount: r.changedFieldCount,
      actionableFieldCount: r.actionableFieldCount,
    })),
    hooks: data.hooks.map((h) => ({
      phase: h.phase,
      kind: h.kind,
      name: h.name,
      capability: capabilityLabel(h.capabilityState),
      detail: h.capabilityDetail,
    })),
    localPolicyFindings: data.localPolicyFindings.map((f) => ({
      policyName: f.policyName,
      severity: f.severity,
      action: f.action,
      passed: f.passed,
      message: f.message,
    })),
    blockers: data.blockers,
    pointInTimeNotice: data.pointInTimeNotice,
    revalidationNotice: data.revalidationNotice,
  }
  return JSON.stringify(payload, null, 2)
}

export function DeploymentPreflightWorkbench({
  namespace,
  name,
  stages = [],
  defaultStage = "",
  className,
}: DeploymentPreflightWorkbenchProps) {
  const [selectedStage, setSelectedStage] = useState<string>(defaultStage)
  const [includeAdmission, setIncludeAdmission] = useState<boolean>(true)
  const [selectedKey, setSelectedKey] = useState<string | null>(null)
  const [exportNotice, setExportNotice] = useState<string | null>(null)

  const preflightQuery = useQuery({
    queryKey: ["deployment-preflight", namespace, name, selectedStage, includeAdmission],
    queryFn: () =>
      applicationClient.getDeploymentPreflight({
        namespace,
        name,
        stage: selectedStage,
        includeAdmission,
      }),
    enabled: Boolean(namespace && name),
    retry: false,
  })

  const data = preflightQuery.data

  const defaultSelectedResource = useMemo(() => {
    const list = data?.resources ?? []
    if (list.length === 0) return null
    return (
      list.find((r) => r.action === PreflightOperationAction.PROPOSED_PRUNE) ??
      list.find((r) => r.status === PreflightResourceStatus.BLOCKED) ??
      list[0]
    )
  }, [data])

  const selectedResource = useMemo(() => {
    const list = data?.resources ?? []
    if (selectedKey) {
      const found = list.find((r) => resourceKey(r) === selectedKey)
      if (found) return found
    }
    return defaultSelectedResource
  }, [data, selectedKey, defaultSelectedResource])

  const firstPruneResource = useMemo(() => {
    const list = data?.resources ?? []
    return (
      list.find((r) => r.action === PreflightOperationAction.PROPOSED_PRUNE) ??
      list.find((r) => r.action === PreflightOperationAction.PRUNE_PROTECTED) ??
      null
    )
  }, [data])

  const handleInspectPrune = () => {
    if (firstPruneResource) {
      setSelectedKey(resourceKey(firstPruneResource))
    }
  }

  const handleExportPlan = () => {
    if (!data) return
    const jsonText = serializePreflightPlan(data)
    if (typeof window !== "undefined" && typeof URL !== "undefined" && typeof URL.createObjectURL === "function") {
      const blob = new Blob([jsonText], { type: "application/json" })
      const url = URL.createObjectURL(blob)
      const anchor = document.createElement("a")
      anchor.href = url
      anchor.download = `${name}-preflight-${data.planId || "plan"}.json`
      anchor.click()
      URL.revokeObjectURL(url)
    }
    setExportNotice(`Exported ${data.planId || "plan"} JSON snapshot (no changes applied).`)
  }

  if (preflightQuery.isPending) {
    return (
      <Blueprint className={cn("p-6", className)}>
        <div className="flex items-center gap-2 text-sm text-muted-foreground">
          <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
          Computing target-aware deployment preflight…
        </div>
      </Blueprint>
    )
  }

  if (preflightQuery.isError || !data) {
    return (
      <Blueprint className={cn("p-6", className)}>
        <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex items-start gap-2.5 text-sm text-status-failed-text">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-status-failed-text" aria-hidden="true" />
            <div>
              <div className="font-semibold">Unable to compute deployment preflight</div>
              <p className="mt-0.5 text-note text-muted-foreground">
                {preflightQuery.error instanceof Error
                  ? preflightQuery.error.message
                  : "Check application target connectivity and authorization, then retry."}
              </p>
            </div>
          </div>
          <Button variant="outline" size="sm" onClick={() => void preflightQuery.refetch()}>
            <RefreshCw className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
            Retry
          </Button>
        </div>
      </Blueprint>
    )
  }

  if (data.state === DataState.NOT_CONFIGURED) {
    return (
      <Blueprint className={cn("p-6", className)}>
        <div className="flex items-start gap-2.5 text-sm text-foreground">
          <Info className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <div>
            <div className="font-semibold">Deployment preflight unavailable</div>
            <p className="mt-1 text-note text-muted-foreground">
              {data.unavailableReason || "Control-plane Kubernetes access is not configured."}
            </p>
          </div>
        </div>
      </Blueprint>
    )
  }

  const capabilities: PreflightCapability[] = [
    data.applyCapability,
    data.readCapability,
    data.verificationCapability,
    data.hooksCapability,
    data.rolloutCapability,
    data.admissionCapability,
  ].filter((c): c is PreflightCapability => Boolean(c))

  const targetDisplay = data.target
    ? `${data.target.clusterLabel || "in-cluster"} / ${data.target.stageName || "default"}`
    : "in-cluster"

  const createCount = data.resources.filter((r) => r.action === PreflightOperationAction.CREATE).length
  const updateCount = data.resources.filter((r) => r.action === PreflightOperationAction.UPDATE).length
  const pruneCount = data.resources.filter(
    (r) =>
      r.action === PreflightOperationAction.PROPOSED_PRUNE ||
      r.action === PreflightOperationAction.PRUNE_PROTECTED
  ).length

  const admissionEvidenceSummary = (() => {
    const cap = data.admissionCapability
    if (!cap) return "Not checked"
    if (cap.state === PreflightCapabilityState.SUPPORTED && data.admissionPassedCount > 0) {
      return `${data.admissionPassedCount} check${data.admissionPassedCount === 1 ? "" : "s"} passed`
    }
    if (cap.state === PreflightCapabilityState.FAILED) {
      return `${data.admissionPassedCount} passed, ${data.admissionFailedCount} failed`
    }
    return capabilityLabel(cap.state)
  })()

  const hookEvidenceSummary = (() => {
    const cap = data.hooksCapability
    if (!cap) return "Not checked"
    if (data.hooks.length === 0) return "None declared"
    if (cap.state === PreflightCapabilityState.SUPPORTED) {
      return `${data.hooks.length} declared (not run)`
    }
    return capabilityLabel(cap.state)
  })()

  const localPolicySummary = (() => {
    if (data.localPolicyFindings.length === 0) return "None evaluated"
    if (data.localPolicyFailedCount > 0) {
      return `${data.localPolicyFailedCount} enforced failure${data.localPolicyFailedCount === 1 ? "" : "s"}`
    }
    const warnFails = data.localPolicyFindings.filter((f) => !f.passed).length
    if (warnFails > 0) return `${warnFails} warning${warnFails === 1 ? "" : "s"}`
    return `${data.localPolicyFindings.length} passed`
  })()

  return (
    <div className={cn("space-y-4", className)} data-testid="deployment-preflight-workbench">
      {/* Top identity & read-only controls bar — intentionally NO Deploy now button */}
      <Blueprint className="p-4">
        <div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
          <div className="min-w-0 space-y-1">
            <h2 className="truncate text-lg font-semibold tracking-tight text-foreground">
              Deployment preflight: {name} {data.candidateVersion}
            </h2>
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-note text-muted-foreground">
              <span>
                Plan: <span className="font-mono font-medium text-foreground">{data.planId || "—"}</span>
              </span>
              <span>
                Target: <span className="font-medium text-foreground">{targetDisplay}</span>
              </span>
              <span>
                Observed: <span className="font-medium text-foreground">{formatUnixMs(data.observedAtUnixMs)}</span>
              </span>
              <span>
                Expires: <span className="font-medium text-foreground">{formatUnixMs(data.expiresAtUnixMs)}</span>
              </span>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <span
              className="inline-flex items-center gap-1.5 rounded-[4px] border border-border bg-card px-2.5 py-1.5 text-note font-medium text-foreground"
              data-testid="preflight-no-changes-badge"
            >
              <Circle className="h-3 w-3 text-neutral-400" aria-hidden="true" />
              No changes applied
            </span>
            <Button
              size="sm"
              variant="default"
              disabled={!firstPruneResource}
              onClick={handleInspectPrune}
              title={
                firstPruneResource
                  ? `Inspect ${firstPruneResource.kind}/${firstPruneResource.name}`
                  : "No proposed or protected prune candidates in this plan"
              }
            >
              <Search className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
              Inspect prune
            </Button>
            <Button size="sm" variant="outline" onClick={handleExportPlan}>
              <Download className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
              Export plan
            </Button>
            <button
              type="button"
              onClick={() => setIncludeAdmission((prev) => !prev)}
              aria-pressed={includeAdmission}
              className={cn(
                "rounded-[4px] border px-2.5 py-1.5 text-note transition-colors",
                includeAdmission
                  ? "border-status-progressing-line bg-status-progressing-fill font-semibold text-status-progressing-text"
                  : "border-border bg-card font-medium text-muted-foreground hover:text-foreground"
              )}
            >
              dryRun=All: {includeAdmission ? "On" : "Off"}
            </button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => void preflightQuery.refetch()}
              disabled={preflightQuery.isFetching}
              aria-label="Refresh preflight"
            >
              <RefreshCw
                className={cn("h-3.5 w-3.5", preflightQuery.isFetching && "animate-spin")}
                aria-hidden="true"
              />
            </Button>
          </div>
        </div>

        {stages.length > 1 ? (
          <div className="mt-3 flex flex-wrap items-center gap-1.5 border-t border-border pt-3">
            <span className="mr-1 text-meta font-medium text-muted-foreground">
              Stage
            </span>
            {stages.map((st) => {
              const active =
                selectedStage === st ||
                (!selectedStage && data.target?.stageName.toLowerCase() === st.toLowerCase())
              return (
                <button
                  key={st}
                  type="button"
                  onClick={() => setSelectedStage(st)}
                  className={cn(
                    "rounded-[4px] border px-2.5 py-1 text-note transition-colors",
                    active
                      ? "border-status-progressing-line bg-status-progressing-fill font-semibold text-status-progressing-text"
                      : "border-border bg-card font-medium text-muted-foreground hover:text-foreground"
                  )}
                >
                  {st}
                </button>
              )
            })}
          </div>
        ) : null}

        {exportNotice ? (
          <div className="mt-2.5 rounded-[4px] border border-status-progressing-line bg-status-progressing-fill px-3 py-1.5 text-note text-status-progressing-text">
            {exportNotice}
          </div>
        ) : null}
      </Blueprint>

      {/* Blockers banner — mixed evidence never hides blockers behind admission passes */}
      {data.blockers.length > 0 ? (
        <div
          className="rounded-lg border border-status-failed-line bg-status-failed-fill px-4 py-3 text-status-failed-text"
          role="alert"
          data-testid="preflight-blockers"
        >
          <div className="flex items-start gap-2.5">
            <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0 text-status-failed-text" aria-hidden="true" />
            <div className="min-w-0 space-y-1">
              <div className="text-note font-semibold text-status-failed-text">
                Preflight blockers ({data.blockers.length})
              </div>
              <ul className="list-disc space-y-0.5 pl-4 text-note leading-relaxed">
                {data.blockers.map((blocker, idx) => (
                  <li key={`${idx}-${blocker}`}>{blocker}</li>
                ))}
              </ul>
              <p className="text-meta text-status-failed-text">
                Server admission passes do not override unsupported target capabilities or enforced local policy failures.
              </p>
            </div>
          </div>
        </div>
      ) : null}

      {/* Main two-column workbench */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
        {/* Left column: Capability matrix + Resource plan + Hooks + Local Policy */}
        <div className="min-w-0 space-y-4 lg:col-span-7">
          {/* CAPABILITY card */}
          <Blueprint>
            <BoardHeader
              title="Capability"
              meta={`${data.target?.clusterMode || "direct"} target`}
            />
            <div className="p-4">
              <div className="mb-3 flex flex-wrap items-center gap-2 text-note text-muted-foreground">
                <Layers className="h-4 w-4 shrink-0 text-neutral-600" aria-hidden="true" />
                <span className="font-semibold text-foreground">Target operations</span>
                <span className="text-border">|</span>
                <span>
                  Separate transport, live read, hook, rollout, and admission support for{" "}
                  <span className="font-medium text-foreground">{targetDisplay}</span>.
                </span>
              </div>
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 xl:grid-cols-3">
                {capabilities.map((cap) => (
                  <div
                    key={cap.operation}
                    className="rounded-[4px] border border-border bg-muted/20 p-2.5"
                    data-testid={`capability-${cap.operation}`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-note font-semibold capitalize text-foreground">
                        {cap.operation}
                      </span>
                      <StatusPill
                        tone={capabilityTone(cap.state)}
                        label={capabilityLabel(cap.state)}
                      />
                    </div>
                    <p className="mt-1.5 text-meta leading-snug text-muted-foreground">
                      {cap.detail}
                    </p>
                  </div>
                ))}
              </div>
              {data.target && data.target.managementPolicies.length > 0 ? (
                <div className="mt-3 flex flex-wrap items-center gap-1.5 border-t border-border pt-2.5 text-meta text-muted-foreground">
                  <span className="font-medium text-foreground">Management policies:</span>
                  {data.target.managementPolicies.map((pol) => (
                    <span
                      key={pol}
                      className="rounded border border-border bg-card px-1.5 py-0.5 font-mono text-meta text-foreground"
                    >
                      {pol}
                    </span>
                  ))}
                </div>
              ) : null}
            </div>
          </Blueprint>

          {/* RESOURCE PLAN card */}
          <Blueprint>
            <BoardHeader
              title={`Resource plan (${data.resources.length})`}
              meta={`${createCount}C · ${updateCount}U · ${pruneCount}P`}
            />
            {data.resources.length === 0 ? (
              <div className="p-4 text-note text-muted-foreground">
                No sync resources found in the candidate manifest set.
              </div>
            ) : (
              <>
                {/* Desktop table */}
                <div className="hidden overflow-x-auto sm:block">
                  <table className="w-full border-collapse text-left text-note">
                    <thead>
                      <tr className="border-b border-border bg-muted/30 text-meta font-medium text-muted-foreground">
                        <th className="px-4 py-2.5">Operation</th>
                        <th className="px-3 py-2.5">Resource</th>
                        <th className="px-3 py-2.5">Action</th>
                        <th className="px-4 py-2.5">Status</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-border">
                      {data.resources.map((r) => {
                        const key = resourceKey(r)
                        const isSelected = selectedResource ? resourceKey(selectedResource) === key : false
                        return (
                          <tr
                            key={key}
                            onClick={() => setSelectedKey(key)}
                            className={cn(
                              "cursor-pointer transition-colors hover:bg-muted/40",
                              isSelected && "bg-status-progressing-fill shadow-[inset_3px_0_0_0_var(--route-line)]"
                            )}
                            data-testid={`preflight-row-${r.name}`}
                          >
                            <td className="px-4 py-2.5 font-semibold text-foreground">
                              <div className="flex items-center gap-2">
                                <ResourceKindIcon kind={r.kind} />
                                <span>{r.kind}</span>
                              </div>
                            </td>
                            <td className="px-3 py-2.5 font-mono text-foreground">
                              <div className="truncate">{r.name}</div>
                              {r.namespace ? (
                                <div className="text-meta text-muted-foreground">{r.namespace}</div>
                              ) : null}
                            </td>
                            <td className="px-3 py-2.5 font-medium text-foreground">
                              {actionLabel(r.action)}
                            </td>
                            <td className="px-4 py-2.5">
                              <div className="flex items-center gap-1.5 font-medium text-foreground">
                                <ResourceStatusIcon status={r.status} />
                                <span>{resourceStatusLabel(r.status)}</span>
                              </div>
                            </td>
                          </tr>
                        )
                      })}
                    </tbody>
                  </table>
                </div>

                {/* Mobile stacked list (zero horizontal overflow at 390px) */}
                <div className="divide-y divide-border sm:hidden">
                  {data.resources.map((r) => {
                    const key = resourceKey(r)
                    const isSelected = selectedResource ? resourceKey(selectedResource) === key : false
                    return (
                      <button
                        key={key}
                        type="button"
                        onClick={() => setSelectedKey(key)}
                        className={cn(
                          "flex w-full items-start justify-between gap-2 px-3.5 py-3 text-left transition-colors",
                          isSelected
                            ? "bg-status-progressing-fill shadow-[inset_3px_0_0_0_var(--route-line)]"
                            : "bg-card hover:bg-muted/40"
                        )}
                      >
                        <div className="min-w-0 space-y-0.5">
                          <div className="flex items-center gap-1.5 text-note font-semibold text-foreground">
                            <ResourceKindIcon kind={r.kind} />
                            <span>{r.kind}</span>
                          </div>
                          <div className="truncate font-mono text-note text-muted-foreground">
                            {r.name}
                          </div>
                          <div className="text-meta font-medium text-foreground">
                            {actionLabel(r.action)}
                          </div>
                        </div>
                        <div className="flex shrink-0 items-center gap-1 text-meta font-medium text-foreground">
                          <ResourceStatusIcon status={r.status} />
                          <span>{resourceStatusLabel(r.status)}</span>
                        </div>
                      </button>
                    )
                  })}
                </div>
              </>
            )}
          </Blueprint>

          {/* DECLARED HOOKS (separate from sync resources, never executed during preflight) */}
          {data.hooks.length > 0 ? (
            <Blueprint>
              <BoardHeader
                title={`Declared hooks (${data.hooks.length})`}
                meta="Not run in preflight"
              />
              <div className="divide-y divide-border">
                {data.hooks.map((h) => (
                  <div
                    key={`${h.phase}-${h.kind}-${h.name}`}
                    className="flex flex-col gap-1.5 px-4 py-3 sm:flex-row sm:items-center sm:justify-between"
                  >
                    <div className="min-w-0 space-y-0.5">
                      <div className="flex flex-wrap items-center gap-2 text-note">
                        <span className="rounded border border-border bg-muted/40 px-1.5 py-0.5 font-mono text-meta font-semibold text-foreground">
                          {h.phase}
                        </span>
                        <span className="font-semibold text-foreground">
                          {h.kind}/{h.name}
                        </span>
                        <span className="text-meta text-muted-foreground">
                          deletePolicy: {h.deletePolicy}
                        </span>
                      </div>
                      <p className="text-meta text-muted-foreground">{h.capabilityDetail}</p>
                    </div>
                    <StatusPill
                      tone={capabilityTone(h.capabilityState)}
                      label={capabilityLabel(h.capabilityState)}
                      className="self-start sm:self-auto"
                    />
                  </div>
                ))}
              </div>
            </Blueprint>
          ) : null}

          {/* LOCAL POLICY FINDINGS (explicitly separate from Kubernetes server admission) */}
          <Blueprint>
            <BoardHeader
              title={`Local policy (${data.localPolicyFindings.length})`}
              meta="CEL · separate from admission"
            />
            {data.localPolicyFindings.length === 0 ? (
              <div className="flex items-center gap-2 px-4 py-3 text-note text-muted-foreground">
                <ShieldCheck className="h-4 w-4 shrink-0 text-neutral-400" aria-hidden="true" />
                No local CEL policy checks matched this candidate manifest bundle.
              </div>
            ) : (
              <div className="divide-y divide-border">
                {data.localPolicyFindings.map((f, idx) => (
                  <div
                    key={`${f.policyName}-${idx}`}
                    className="flex flex-col gap-1.5 px-4 py-3 sm:flex-row sm:items-center sm:justify-between"
                  >
                    <div className="min-w-0 space-y-0.5">
                      <div className="flex flex-wrap items-center gap-2 text-note">
                        <span className="font-mono font-semibold text-foreground">
                          {f.policyName}
                        </span>
                        <span className="text-meta text-muted-foreground">
                          {f.severity} · {f.action}
                        </span>
                      </div>
                      {f.message ? (
                        <p className="text-meta text-muted-foreground">{f.message}</p>
                      ) : null}
                    </div>
                    <StatusPill
                      tone={f.passed ? "healthy" : f.action === "enforce" ? "failed" : "degraded"}
                      label={f.passed ? "Passed" : f.action === "enforce" ? "Blocked" : "Warning"}
                      className="self-start sm:self-auto"
                    />
                  </div>
                ))}
              </div>
            )}
          </Blueprint>
        </div>

        {/* Right column: Selected resource inspector + Evidence + Schematic + Binding */}
        <div className="min-w-0 space-y-4 lg:col-span-5">
          {selectedResource ? (
            <Blueprint className="p-4" data-testid="preflight-inspector">
              <div className="flex items-start gap-2.5 border-b border-border pb-3">
                <div className="mt-0.5 rounded-[4px] border border-border bg-muted/40 p-1.5">
                  <ResourceKindIcon kind={selectedResource.kind} />
                </div>
                <div className="min-w-0">
                  <h3 className="text-base font-semibold text-foreground">
                    {actionLabel(selectedResource.action)}
                  </h3>
                  <p className="truncate font-mono text-note text-muted-foreground">
                    {selectedResource.kind}: {selectedResource.name}
                  </p>
                </div>
              </div>

              <dl className="mt-3 space-y-2 text-note">
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Operation</dt>
                  <dd className="col-span-2 font-mono font-medium text-foreground">
                    {actionLabel(selectedResource.action)}
                  </dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Resource</dt>
                  <dd className="col-span-2 font-mono text-foreground">{selectedResource.kind}</dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Name</dt>
                  <dd className="col-span-2 break-all font-mono text-foreground">
                    {selectedResource.name}
                  </dd>
                </div>
                {selectedResource.namespace ? (
                  <div className="grid grid-cols-3 gap-2">
                    <dt className="text-muted-foreground">Namespace</dt>
                    <dd className="col-span-2 font-mono text-foreground">
                      {selectedResource.namespace}
                    </dd>
                  </div>
                ) : null}
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Target</dt>
                  <dd className="col-span-2 font-mono text-foreground">{targetDisplay}</dd>
                </div>
                {selectedResource.pruneProtectionReason ? (
                  <div className="grid grid-cols-3 gap-2">
                    <dt className="text-muted-foreground">Prune policy</dt>
                    <dd className="col-span-2 text-status-degraded-text">
                      {selectedResource.pruneProtectionReason}
                    </dd>
                  </div>
                ) : null}
                {selectedResource.statusDetail ? (
                  <div className="grid grid-cols-3 gap-2">
                    <dt className="text-muted-foreground">Detail</dt>
                    <dd className="col-span-2 text-muted-foreground">
                      {selectedResource.statusDetail}
                    </dd>
                  </div>
                ) : null}
              </dl>

              {/* EVIDENCE section (explicit mixed evidence — never conflated) */}
              <div className="mt-4 border-t border-border pt-3">
                <div className="mb-2 text-meta font-semibold text-muted-foreground">
                  Evidence
                </div>
                <div className="divide-y divide-border rounded-[4px] border border-border bg-card">
                  <div className="flex items-center justify-between gap-2 px-3 py-2 text-note">
                    <div className="flex items-center gap-2 font-medium text-foreground">
                      <CapabilityIcon
                        state={
                          data.admissionCapability?.state ?? PreflightCapabilityState.NOT_CHECKED
                        }
                      />
                      <span>Admission</span>
                    </div>
                    <span className="text-right text-muted-foreground">
                      {admissionEvidenceSummary}
                    </span>
                  </div>
                  <div className="flex items-center justify-between gap-2 px-3 py-2 text-note">
                    <div className="flex items-center gap-2 font-medium text-foreground">
                      <CapabilityIcon
                        state={data.hooksCapability?.state ?? PreflightCapabilityState.NOT_CHECKED}
                      />
                      <span>Required hook</span>
                    </div>
                    <span className="text-right text-muted-foreground">{hookEvidenceSummary}</span>
                  </div>
                  <div className="flex items-center justify-between gap-2 px-3 py-2 text-note">
                    <div className="flex items-center gap-2 font-medium text-foreground">
                      <CapabilityIcon
                        state={
                          data.rolloutCapability?.state ?? PreflightCapabilityState.NOT_CHECKED
                        }
                      />
                      <span>Rollout</span>
                    </div>
                    <span className="text-right text-muted-foreground">
                      {capabilityLabel(
                        data.rolloutCapability?.state ?? PreflightCapabilityState.NOT_CHECKED
                      )}
                    </span>
                  </div>
                  <div className="flex items-center justify-between gap-2 px-3 py-2 text-note">
                    <div className="flex items-center gap-2 font-medium text-foreground">
                      {data.localPolicyFailedCount > 0 ? (
                        <XCircle className="h-4 w-4 shrink-0 text-status-failed-text" aria-hidden="true" />
                      ) : data.localPolicyFindings.some((f) => !f.passed) ? (
                        <AlertTriangle
                          className="h-4 w-4 shrink-0 text-status-degraded-text"
                          aria-hidden="true"
                        />
                      ) : data.localPolicyFindings.length > 0 ? (
                        <CheckCircle2
                          className="h-4 w-4 shrink-0 text-status-healthy-text"
                          aria-hidden="true"
                        />
                      ) : (
                        <Circle className="h-3.5 w-3.5 shrink-0 text-neutral-400" aria-hidden="true" />
                      )}
                      <span>Local policy</span>
                    </div>
                    <span className="text-right text-muted-foreground">{localPolicySummary}</span>
                  </div>
                </div>
                {selectedResource.admissionDetail ? (
                  <p className="mt-1.5 text-meta text-muted-foreground">
                    Selected resource admission: {selectedResource.admissionDetail}
                  </p>
                ) : null}
              </div>

              {/* SCHEMATIC section */}
              <div className="mt-4 border-t border-border pt-3">
                <div className="mb-2 text-meta font-semibold text-muted-foreground">
                  Schematic
                </div>
                <PreflightSchematic resource={selectedResource} />
              </div>

              {/* Field-level diff when Update has changed fields */}
              {selectedResource.fields.length > 0 ? (
                <div className="mt-4 border-t border-border pt-3">
                  <div className="mb-2 text-meta font-semibold text-muted-foreground">
                    Changed fields ({selectedResource.changedFieldCount})
                  </div>
                  <div className="space-y-1.5">
                    {selectedResource.fields.map((f) => (
                      <div
                        key={f.path}
                        className="rounded border border-border bg-muted/20 px-2.5 py-1.5 text-meta"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="break-all font-mono font-semibold text-foreground">
                            {f.path}
                          </span>
                          {f.ignored ? (
                            <span className="shrink-0 rounded border border-border bg-card px-1.5 py-0.5 text-meta text-muted-foreground">
                              Ignored
                            </span>
                          ) : null}
                        </div>
                        <div className="mt-1 grid grid-cols-2 gap-2 font-mono text-meta">
                          <div className="break-all text-status-failed-text">- {f.live || "(absent)"}</div>
                          <div className="break-all text-status-healthy-text">
                            + {f.desired || "(absent)"}
                          </div>
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              ) : null}
            </Blueprint>
          ) : null}

          {/* Plan binding & point-in-time honesty card */}
          <Blueprint>
            <BoardHeader title="Plan binding" meta={data.planId || "snapshot"} />
            <div className="space-y-2.5 p-4 text-note">
              <div className="flex items-center gap-2 text-meta text-muted-foreground">
                <Fingerprint className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                <span>Immutable binding hashes for later execution revalidation</span>
              </div>
              <div className="space-y-1.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="shrink-0 text-muted-foreground">Content hash</span>
                  <CopyField value={data.contentHash || ""} label="content hash" className="max-w-[200px]" />
                </div>
                <div className="flex items-center justify-between gap-2">
                  <span className="shrink-0 text-muted-foreground">Config hash</span>
                  <CopyField value={data.configHash || ""} label="config hash" className="max-w-[200px]" />
                </div>
              </div>
              <div className="space-y-1.5 border-t border-border pt-2.5 text-meta leading-relaxed text-muted-foreground">
                <p>{data.pointInTimeNotice}</p>
                <p>{data.revalidationNotice}</p>
              </div>
            </div>
          </Blueprint>
        </div>
      </div>
    </div>
  )
}
