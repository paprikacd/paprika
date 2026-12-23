import {
  PreflightCapabilityState,
  PreflightOperationAction,
  PreflightResourceStatus,
  type GetDeploymentPreflightResponse,
  type PreflightCapability,
  type PreflightResourceEntry,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"

export function resourceKey(r: PreflightResourceEntry): string {
  return `${r.kind}/${r.namespace || "_"}/${r.name}`
}

export function formatUnixMs(unixMs?: bigint): string {
  if (!unixMs || unixMs === BigInt(0)) return "not reported"
  return new Date(Number(unixMs)).toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    timeZoneName: "short",
  })
}

export function capabilityLabel(state: PreflightCapabilityState): string {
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

export function capabilityTone(state: PreflightCapabilityState): StatusTone {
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

export function actionLabel(action: PreflightOperationAction): string {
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

export function resourceStatusLabel(status: PreflightResourceStatus): string {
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

/** What would happen to one object, in a few words under its stop. */
export function resourceWords(r: PreflightResourceEntry): string {
  if (r.status === PreflightResourceStatus.BLOCKED) {
    return r.action === PreflightOperationAction.PROPOSED_PRUNE ? "Removal blocked" : "Blocked"
  }
  switch (r.action) {
    case PreflightOperationAction.CREATE:
      return "New"
    case PreflightOperationAction.UPDATE:
      return r.actionableFieldCount > 0
        ? `Changes ${r.actionableFieldCount} field${r.actionableFieldCount === 1 ? "" : "s"}`
        : "Changes"
    case PreflightOperationAction.PROPOSED_PRUNE:
      return "Removed, look first"
    case PreflightOperationAction.PRUNE_PROTECTED:
      return "Kept, though Git dropped it"
    case PreflightOperationAction.UNCHANGED:
      return "Stays the same"
    case PreflightOperationAction.HOOK:
      return "Runs as a hook"
    default:
      return "Unknown"
  }
}

/** What is left on the cluster when the plan has run. */
export function outcomeWords(r: PreflightResourceEntry): string {
  switch (r.action) {
    case PreflightOperationAction.CREATE:
      return "It is made"
    case PreflightOperationAction.UPDATE:
      return "It is changed where it is"
    case PreflightOperationAction.PROPOSED_PRUNE:
      return "It is removed, because Git no longer has it"
    case PreflightOperationAction.PRUNE_PROTECTED:
      return "It stays, though Git no longer has it"
    case PreflightOperationAction.UNCHANGED:
      return "Nothing happens to it"
    case PreflightOperationAction.HOOK:
      return "It runs as a hook"
    default:
      return "Not known"
  }
}

export interface PlanCounts {
  created: number
  changed: number
  removed: number
  protected: number
}

export function planCounts(resources: readonly PreflightResourceEntry[]): PlanCounts {
  const of = (action: PreflightOperationAction) => resources.filter((r) => r.action === action).length
  return {
    created: of(PreflightOperationAction.CREATE),
    changed: of(PreflightOperationAction.UPDATE),
    removed: of(PreflightOperationAction.PROPOSED_PRUNE),
    protected: of(PreflightOperationAction.PRUNE_PROTECTED),
  }
}

/** Where it was tried and what stood in the way, in one sentence. */
export function preflightSay(data: GetDeploymentPreflightResponse): string {
  const where = data.target?.stageName || data.target?.clusterLabel || "the target"
  const stopped = data.blockers.length
  const nothing = data.noChangesApplied ? " Nothing has changed" : ""
  if (stopped === 0) return `A dry run on ${where}.${nothing ? `${nothing}, and nothing stands in the way.` : " Nothing stands in the way."}`
  const what = `${stopped === 1 ? "one thing blocks" : `${stopped} things block`} it.`
  return nothing ? `A dry run on ${where}.${nothing}, and ${what}` : `A dry run on ${where}. ${what.charAt(0).toUpperCase()}${what.slice(1)}`
}

export function serializePreflightPlan(data: GetDeploymentPreflightResponse): string {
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
