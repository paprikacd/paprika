"use client"

import { createPromiseClient } from "@connectrpc/connect"
import Link from "next/link"
import { useSearchParams } from "next/navigation"
import {
  AlertTriangle,
  Box,
  CheckCircle2,
  Circle,
  Download,
  ExternalLink,
  GitBranch,
  Info,
  Layers,
  Plus,
  RefreshCw,
  Save,
  Search,
  Trash2,
  XCircle,
} from "lucide-react"
import { useCallback, useEffect, useMemo, useState } from "react"

import { CopyField } from "@/components/ui/copy-field"
import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import {
  FleetObjectKey,
  ReleaseTrainCompatibilityInput,
  ReleaseTrainCompatibilityStatus,
  ReleaseTrainDependencySource,
  ReleaseTrainMemberReadiness,
  ReleaseTrainPlanState,
  type Application,
  type ReleaseTrainDependencyEdge,
  type ReleaseTrainEvaluatedMember,
  type ReleaseTrainPlanDetail,
  type ReleaseTrainPlanSummary,
} from "@/gen/paprika/v1/api_pb"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"
import { PageBody, PageHead } from "@/components/line/page-head"

export interface ReleaseTrainPlanClient {
  listReleaseTrainPlans: (req: { namespace?: string; project?: string }) => Promise<{
    plans: ReleaseTrainPlanSummary[]
    planningOnlyNotice: string
  }>
  getReleaseTrainPlan: (req: { namespace: string; name: string; project?: string }) => Promise<{
    plan?: ReleaseTrainPlanDetail
  }>
  reviewReleaseTrainPlan: (req: {
    namespace: string
    name: string
    project: string
    description: string
    members: FleetObjectKey[]
    compatibilityAssumptions: ReleaseTrainCompatibilityInput[]
  }) => Promise<{ plan?: ReleaseTrainPlanDetail }>
  saveReleaseTrainPlan: (req: {
    namespace: string
    name: string
    project: string
    description: string
    members: FleetObjectKey[]
    compatibilityAssumptions: ReleaseTrainCompatibilityInput[]
    expectedRevision: number
  }) => Promise<{
    plan?: ReleaseTrainPlanDetail
    revisionCreated: boolean
    unchangedNoop: boolean
  }>
  listApplications: (req: { namespace?: string }) => Promise<{ applications: Application[] }>
}

let cachedClient: ReleaseTrainPlanClient | null = null
function defaultPlanClient(): ReleaseTrainPlanClient {
  if (!cachedClient) {
    cachedClient = createPromiseClient(PaprikaService, createTransport())
  }
  return cachedClient
}

interface DraftCompatibilityRow {
  from: string
  to: string
  status: ReleaseTrainCompatibilityStatus
  note: string
}

interface ReleaseTrainPlanWorkbenchProps {
  client?: ReleaseTrainPlanClient
  initialPlan?: ReleaseTrainPlanDetail | null
}

function BlueprintMark({ className }: { className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={cn("pointer-events-none absolute size-2.5 text-steel-400/70 select-none", className)}
    >
      <svg viewBox="0 0 10 10" className="size-full" fill="none">
        <path d="M5 0V10M0 5H10" stroke="currentColor" strokeWidth="1" />
      </svg>
    </span>
  )
}

function formatRevision(rev: number): string {
  return rev > 0 ? String(rev).padStart(2, "0") : "draft"
}

function formatUtcTimestamp(unixMs: bigint | number | undefined): string {
  const num = Number(unixMs ?? 0)
  if (!Number.isFinite(num) || num <= 0) return "—"
  const d = new Date(num)
  return d.toISOString().replace("T", " ").slice(0, 16) + " UTC"
}

function planStateBadgeClass(state: ReleaseTrainPlanState): string {
  switch (state) {
    case ReleaseTrainPlanState.READY:
      return "border-status-healthy-line bg-status-healthy-fill text-status-healthy-text"
    case ReleaseTrainPlanState.BLOCKED:
      return "border-status-failed-line bg-status-failed-fill text-status-failed-text"
    case ReleaseTrainPlanState.STALE:
    case ReleaseTrainPlanState.NEEDS_REVIEW:
    default:
      return "border-status-degraded-line bg-status-degraded-fill text-status-degraded-text"
  }
}

function ReadinessIcon({ readiness }: { readiness: ReleaseTrainMemberReadiness }) {
  switch (readiness) {
    case ReleaseTrainMemberReadiness.READY:
      return <CheckCircle2 className="size-4 shrink-0 text-status-healthy-text" aria-hidden="true" />
    case ReleaseTrainMemberReadiness.VERIFYING:
      return <Circle className="size-4 shrink-0 text-steel-500" strokeWidth={2.2} aria-hidden="true" />
    case ReleaseTrainMemberReadiness.BLOCKED_BY_WINDOW:
    case ReleaseTrainMemberReadiness.FAILED:
    case ReleaseTrainMemberReadiness.BLOCKED_BY_DEPENDENCY:
      return <XCircle className="size-4 shrink-0 text-status-failed-text" aria-hidden="true" />
    case ReleaseTrainMemberReadiness.AWAITING_APPROVAL:
    case ReleaseTrainMemberReadiness.DRIFTED:
    case ReleaseTrainMemberReadiness.DEGRADED:
    default:
      return <AlertTriangle className="size-4 shrink-0 text-status-degraded-text" aria-hidden="true" />
  }
}

function dependencySourceLabel(source: ReleaseTrainDependencySource): string {
  switch (source) {
    case ReleaseTrainDependencySource.OBSERVED_PROMOTION:
      return "Observed promotion"
    case ReleaseTrainDependencySource.OBSERVED_OWNER:
      return "Owner RollingSync"
    case ReleaseTrainDependencySource.DECLARED_COMPATIBILITY:
      return "Declared assumption"
    default:
      return "Relationship"
  }
}

function compatibilityStatusLabel(status: ReleaseTrainCompatibilityStatus): string {
  switch (status) {
    case ReleaseTrainCompatibilityStatus.COMPATIBLE:
      return "Compatible"
    case ReleaseTrainCompatibilityStatus.INCOMPATIBLE:
      return "Incompatible"
    case ReleaseTrainCompatibilityStatus.UNKNOWN:
    default:
      return "Unknown"
  }
}

function parseMemberKey(raw: string, fallbackNs: string): { namespace: string; name: string } {
  const trimmed = raw.trim()
  const idx = trimmed.indexOf("/")
  if (idx > 0) {
    return { namespace: trimmed.slice(0, idx).trim(), name: trimmed.slice(idx + 1).trim() }
  }
  return { namespace: fallbackNs.trim(), name: trimmed }
}

function MemberSchematic({
  member,
  relatedEdges,
}: {
  member: ReleaseTrainEvaluatedMember
  relatedEdges: ReleaseTrainDependencyEdge[]
}) {
  const pinned = member.pinned
  const appLabel = pinned ? `${pinned.name} ${pinned.version || ""}`.trim() : "member"
  const releaseLabel = pinned?.releaseName || "unpinned release"
  const hasUpstream = relatedEdges.length > 0
  const svgHeight = hasUpstream ? 156 : 112

  return (
    <div className="rounded-[4px] border border-rule bg-neutral-50/70 p-3">
      <p className="mb-2 text-meta text-neutral-500">Schematic</p>
      <svg
        viewBox={`0 0 310 ${svgHeight}`}
        className="w-full"
        role="img"
        aria-label={`Pinned identity schematic for ${appLabel} and ${releaseLabel}`}
      >
        <rect x="65" y="10" width="180" height="32" rx="4" fill="var(--surface-inset)" stroke="var(--ahead)" strokeWidth="1.2" />
        <text x="155" y="30" textAnchor="middle" fill="var(--foreground)" fontSize="11.5" fontWeight="600" fontFamily="var(--font-mono)">
          {appLabel.length > 26 ? `${appLabel.slice(0, 25)}…` : appLabel}
        </text>
        <line x1="155" y1="42" x2="155" y2="66" stroke="var(--ahead)" strokeWidth="1.2" />
        <rect x="75" y="66" width="160" height="32" rx="4" fill="var(--card)" stroke="var(--ahead)" strokeWidth="1.2" />
        <text x="155" y="86" textAnchor="middle" fill="var(--foreground)" fontSize="11.5" fontFamily="var(--font-mono)">
          {releaseLabel.length > 24 ? `${releaseLabel.slice(0, 23)}…` : releaseLabel}
        </text>
        {hasUpstream ? (
          <>
            <line x1="155" y1="98" x2="155" y2="118" stroke="var(--ahead)" strokeDasharray="3 3" strokeWidth="1.1" />
            <rect x="12" y="118" width="286" height="28" rx="4" fill="var(--surface-inset)" stroke="var(--ahead)" strokeWidth="1" />
            <text x="155" y="135.5" textAnchor="middle" fill="var(--foreground)" fontSize="9.5" fontFamily="var(--font-mono)">
              {(() => {
                const raw = `${relatedEdges[0].fromName} -> ${relatedEdges[0].toName} (${dependencySourceLabel(relatedEdges[0].source)})`
                return raw.length > 44 ? `${raw.slice(0, 43)}…` : raw
              })()}
            </text>
          </>
        ) : null}
      </svg>
    </div>
  )
}

export function ReleaseTrainPlanWorkbench({
  client,
  initialPlan = null,
}: ReleaseTrainPlanWorkbenchProps) {
  const api = useMemo(() => client ?? defaultPlanClient(), [client])
  const searchParams = useSearchParams()
  const queryNs = searchParams.get("namespace") ?? ""
  const queryName = searchParams.get("name") ?? ""
  const queryProject = searchParams.get("project") ?? ""
  const queryOwner = searchParams.get("owner") ?? ""

  const [plans, setPlans] = useState<ReleaseTrainPlanSummary[]>([])
  const [activePlan, setActivePlan] = useState<ReleaseTrainPlanDetail | null>(initialPlan)
  const [selectedMemberKey, setSelectedMemberKey] = useState<string>("")
  const [loading, setLoading] = useState(!initialPlan)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [statusMessage, setStatusMessage] = useState<string | null>(null)

  // Draft / composer state
  const [composerOpen, setComposerOpen] = useState(false)
  const [availableApps, setAvailableApps] = useState<Application[]>([])
  const [draftNamespace, setDraftNamespace] = useState(queryNs || "production")
  const [draftName, setDraftName] = useState(queryName || "train-2026.11")
  const [draftProject, setDraftProject] = useState(queryProject || "default")
  const [draftDescription, setDraftDescription] = useState("")
  const [draftMembers, setDraftMembers] = useState<string[]>([])
  const [draftCompat, setDraftCompat] = useState<DraftCompatibilityRow[]>([])
  const [customMemberInput, setCustomMemberInput] = useState("")

  const syncDraftFromPlan = useCallback((plan: ReleaseTrainPlanDetail) => {
    setDraftNamespace(plan.namespace || "production")
    setDraftName(plan.name)
    setDraftProject(plan.project || "default")
    setDraftDescription(plan.description || "")
    setDraftMembers(
      plan.members
        .map((m) => (m.pinned ? `${m.pinned.namespace}/${m.pinned.name}` : ""))
        .filter(Boolean)
    )
    setDraftCompat(
      plan.dependencies
        .filter((d) => d.source === ReleaseTrainDependencySource.DECLARED_COMPATIBILITY)
        .map((d) => ({
          from: `${d.fromNamespace}/${d.fromName}`,
          to: `${d.toNamespace}/${d.toName}`,
          status: d.compatibilityStatus || ReleaseTrainCompatibilityStatus.UNKNOWN,
          note: d.note || "",
        }))
    )
  }, [])

  const loadPlanDetail = useCallback(
    async (namespace: string, name: string, project?: string) => {
      setLoading(true)
      setError(null)
      try {
        const res = await api.getReleaseTrainPlan({ namespace, name, project })
        if (res.plan) {
          setActivePlan(res.plan)
          syncDraftFromPlan(res.plan)
          const firstReady = res.plan.members.find(
            (m) => m.readiness === ReleaseTrainMemberReadiness.READY
          )
          const fallback = firstReady ?? res.plan.members[0]
          if (fallback?.pinned) {
            setSelectedMemberKey(`${fallback.pinned.namespace}/${fallback.pinned.name}`)
          }
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : "Failed to load release train plan.")
      } finally {
        setLoading(false)
      }
    },
    [api, syncDraftFromPlan]
  )

  useEffect(() => {
    if (initialPlan) return
    let cancelled = false
    async function hydrate() {
      try {
        const [listRes, appsRes] = await Promise.all([
          api.listReleaseTrainPlans({
            namespace: queryNs || undefined,
            project: queryProject || undefined,
          }),
          api.listApplications({ namespace: queryNs || undefined }).catch(() => ({ applications: [] })),
        ])
        if (cancelled) return
        setPlans(listRes.plans ?? [])
        setAvailableApps(appsRes.applications ?? [])

        const targetNs = queryNs || listRes.plans?.[0]?.namespace || ""
        const targetName = queryName || listRes.plans?.[0]?.name || ""
        const targetProject = queryProject || listRes.plans?.[0]?.project || undefined
        if (targetNs && targetName) {
          const res = await api.getReleaseTrainPlan({
            namespace: targetNs,
            name: targetName,
            project: targetProject,
          })
          if (cancelled) return
          if (res.plan) {
            setActivePlan(res.plan)
            syncDraftFromPlan(res.plan)
            const firstReady = res.plan.members.find(
              (m) => m.readiness === ReleaseTrainMemberReadiness.READY
            )
            const fallback = firstReady ?? res.plan.members[0]
            if (fallback?.pinned) {
              setSelectedMemberKey(`${fallback.pinned.namespace}/${fallback.pinned.name}`)
            }
          }
        } else {
          setActivePlan(null)
          if (queryOwner && appsRes.applications?.length) {
            setDraftMembers(appsRes.applications.map((a) => `${a.namespace}/${a.name}`))
            setComposerOpen(true)
          }
        }
      } catch (err) {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : "Failed to load release train plans.")
        }
      } finally {
        if (!cancelled) setLoading(false)
      }
    }
    void hydrate()
    return () => {
      cancelled = true
    }
  }, [api, initialPlan, queryName, queryNs, queryOwner, queryProject, syncDraftFromPlan])

  const selectedMember = useMemo(() => {
    if (!activePlan || activePlan.members.length === 0) return null
    const found = activePlan.members.find(
      (m) => m.pinned && `${m.pinned.namespace}/${m.pinned.name}` === selectedMemberKey
    )
    return found ?? activePlan.members[0]
  }, [activePlan, selectedMemberKey])

  const selectedMemberEdges = useMemo(() => {
    if (!activePlan || !selectedMember?.pinned) return []
    const key = `${selectedMember.pinned.namespace}/${selectedMember.pinned.name}`
    return activePlan.dependencies.filter(
      (e) => `${e.fromNamespace}/${e.fromName}` === key || `${e.toNamespace}/${e.toName}` === key
    )
  }, [activePlan, selectedMember])

  const buildRequestInputs = useCallback(() => {
    const members = draftMembers
      .map((raw) => parseMemberKey(raw, draftNamespace))
      .filter((m) => m.namespace && m.name)
      .map((m) => new FleetObjectKey({ namespace: m.namespace, name: m.name }))
    const compatibilityAssumptions = draftCompat
      .filter((c) => c.from.trim() && c.to.trim())
      .map((c) => {
        const from = parseMemberKey(c.from, draftNamespace)
        const to = parseMemberKey(c.to, draftNamespace)
        return new ReleaseTrainCompatibilityInput({
          fromNamespace: from.namespace,
          fromName: from.name,
          toNamespace: to.namespace,
          toName: to.name,
          status: c.status,
          note: c.note.trim(),
        })
      })
    return { members, compatibilityAssumptions }
  }, [draftCompat, draftMembers, draftNamespace])

  const handleReviewVersionSet = async () => {
    if (composerOpen && draftMembers.length > 0) {
      setSaving(true)
      setError(null)
      setStatusMessage(null)
      try {
        const { members, compatibilityAssumptions } = buildRequestInputs()
        const res = await api.reviewReleaseTrainPlan({
          namespace: draftNamespace.trim(),
          name: draftName.trim(),
          project: draftProject.trim() || "default",
          description: draftDescription.trim(),
          members,
          compatibilityAssumptions,
        })
        if (res.plan) {
          setActivePlan(res.plan)
          setStatusMessage("Draft version set reviewed against live state (not saved).")
          if (res.plan.members[0]?.pinned) {
            setSelectedMemberKey(`${res.plan.members[0].pinned.namespace}/${res.plan.members[0].pinned.name}`)
          }
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : "Failed to review version set.")
      } finally {
        setSaving(false)
      }
      return
    }
    if (activePlan && activePlan.revision > 0) {
      setStatusMessage(null)
      await loadPlanDetail(activePlan.namespace, activePlan.name, activePlan.project)
      setStatusMessage(`Re-evaluated ${activePlan.name} revision ${formatRevision(activePlan.revision)} against live state.`)
    } else {
      setComposerOpen(true)
    }
  }

  const handleSaveOrRefreshPlan = async (expectedRevisionOverride?: number) => {
    setSaving(true)
    setError(null)
    setStatusMessage(null)
    try {
      const { members, compatibilityAssumptions } = buildRequestInputs()
      const expectedRevision =
        expectedRevisionOverride !== undefined
          ? expectedRevisionOverride
          : activePlan && activePlan.name === draftName.trim() && activePlan.namespace === draftNamespace.trim()
            ? activePlan.revision
            : 0
      const res = await api.saveReleaseTrainPlan({
        namespace: draftNamespace.trim(),
        name: draftName.trim(),
        project: draftProject.trim() || "default",
        description: draftDescription.trim(),
        members,
        compatibilityAssumptions,
        expectedRevision,
      })
      if (res.plan) {
        setActivePlan(res.plan)
        syncDraftFromPlan(res.plan)
        setComposerOpen(false)
        setStatusMessage(
          res.unchangedNoop
            ? `No pin or membership changes — plan remains at revision ${formatRevision(res.plan.revision)}.`
            : `Saved pinned version set ${res.plan.name} revision ${formatRevision(res.plan.revision)}.`
        )
        const listRes = await api
          .listReleaseTrainPlans({
            namespace: queryNs || undefined,
            project: queryProject || undefined,
          })
          .catch(() => null)
        if (listRes?.plans) setPlans(listRes.plans)
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save release train plan.")
    } finally {
      setSaving(false)
    }
  }

  const handleExportPlan = () => {
    if (!activePlan) return
    const payload = JSON.stringify(activePlan.toJson(), null, 2)
    const blob = new Blob([payload], { type: "application/json" })
    const url = URL.createObjectURL(blob)
    const anchor = document.createElement("a")
    anchor.href = url
    anchor.download = `${activePlan.name}-rev${formatRevision(activePlan.revision)}.json`
    anchor.click()
    URL.revokeObjectURL(url)
  }

  const handleAddCustomMember = () => {
    const trimmed = customMemberInput.trim()
    if (!trimmed) return
    const parsed = parseMemberKey(trimmed, draftNamespace)
    const key = `${parsed.namespace}/${parsed.name}`
    if (!draftMembers.includes(key)) {
      setDraftMembers((prev) => [...prev, key])
    }
    setCustomMemberInput("")
  }

  const ownerRollingSyncMembers = useMemo(
    () => (activePlan?.members ?? []).filter((m) => m.rollingSync),
    [activePlan]
  )

  return (
    <>
    <PageHead
      title="Release trains"
      say="Which releases go out together, in what order, and what still blocks them."
    />
    <PageBody>
      {/* Top Plan Selector & Composer Toggle Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule pb-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          {plans.length > 0 ? (
            <label className="flex items-center gap-1.5 text-note text-neutral-600">
              <span className="sr-only">Select saved plan</span>
              <select
                aria-label="Saved release train plans"
                className="h-8 rounded-[4px] border border-rule bg-card px-2.5 font-mono text-note text-neutral-900"
                value={activePlan ? `${activePlan.namespace}/${activePlan.name}` : ""}
                onChange={(e) => {
                  const chosen = plans.find((p) => `${p.namespace}/${p.name}` === e.target.value)
                  if (chosen) void loadPlanDetail(chosen.namespace, chosen.name, chosen.project)
                }}
              >
                {plans.map((p) => (
                  <option key={`${p.namespace}/${p.name}`} value={`${p.namespace}/${p.name}`}>
                    {`${p.name} · rev ${formatRevision(p.revision)} (${p.project})`}
                  </option>
                ))}
              </select>
            </label>
          ) : (
            <span className="text-note text-neutral-500">Multi-application version sets</span>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() => setComposerOpen((v) => !v)}
            className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-[4px] border border-rule bg-card px-3 text-note font-medium text-neutral-800 hover:bg-neutral-50"
          >
            <Plus className="size-3.5" aria-hidden="true" />
            {composerOpen ? "Close editor" : "Edit / new version set"}
          </button>
        </div>
      </div>

      {/* Collapsible Version-Set Draft / Pin Editor */}
      {composerOpen ? (
        <section
          aria-label="Version-set composer"
          className="relative rounded-[4px] border border-rule bg-card p-4"
        >
          <BlueprintMark className="-top-1.5 -left-1.5" />
          <BlueprintMark className="-right-1.5 -bottom-1.5" />
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
            <div>
              <h2 className="font-cond text-sm font-semibold text-neutral-900">
                Compose or edit version set
              </h2>
              <p className="text-note text-neutral-600">
                Pin member Applications and declare explicit compatibility assumptions. Changing membership or pins creates a new revision on save.
              </p>
            </div>
            <span className="rounded-[4px] border border-rule bg-neutral-50 px-2 py-0.5 font-mono text-meta text-neutral-600">
              Planning only
            </span>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <label className="flex flex-col gap-1 text-note">
              <span className="font-medium text-neutral-700">Plan name</span>
              <input
                type="text"
                value={draftName}
                onChange={(e) => setDraftName(e.target.value)}
                placeholder="train-2026.11"
                className="h-8 rounded-[4px] border border-rule bg-card px-2.5 font-mono text-note text-neutral-900"
              />
            </label>
            <label className="flex flex-col gap-1 text-note">
              <span className="font-medium text-neutral-700">Namespace</span>
              <input
                type="text"
                value={draftNamespace}
                onChange={(e) => setDraftNamespace(e.target.value)}
                placeholder="production"
                className="h-8 rounded-[4px] border border-rule bg-card px-2.5 font-mono text-note text-neutral-900"
              />
            </label>
            <label className="flex flex-col gap-1 text-note">
              <span className="font-medium text-neutral-700">Project scope</span>
              <input
                type="text"
                value={draftProject}
                onChange={(e) => setDraftProject(e.target.value)}
                placeholder="commerce"
                className="h-8 rounded-[4px] border border-rule bg-card px-2.5 font-mono text-note text-neutral-900"
              />
            </label>
          </div>

          <div className="mt-3 grid grid-cols-1 gap-4 lg:grid-cols-2">
            {/* Member selector */}
            <div className="space-y-2 rounded-[4px] border border-rule bg-neutral-50/50 p-3">
              <p className="text-meta font-medium text-neutral-700">
                Pinned member applications ({draftMembers.length})
              </p>
              <div className="flex gap-2">
                <input
                  type="text"
                  value={customMemberInput}
                  onChange={(e) => setCustomMemberInput(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") {
                      e.preventDefault()
                      handleAddCustomMember()
                    }
                  }}
                  placeholder="namespace/application or application"
                  className="h-8 min-w-0 flex-1 rounded-[4px] border border-rule bg-card px-2.5 font-mono text-note text-neutral-900"
                />
                <button
                  type="button"
                  onClick={handleAddCustomMember}
                  className="inline-flex h-8 shrink-0 cursor-pointer items-center gap-1 rounded-[4px] border border-rule bg-card px-2.5 text-note font-medium text-neutral-800 hover:bg-neutral-50"
                >
                  <Plus className="size-3.5" aria-hidden="true" />
                  Add
                </button>
              </div>
              {availableApps.length > 0 ? (
                <div className="flex flex-wrap gap-1.5 pt-1">
                  {availableApps.slice(0, 12).map((app) => {
                    const key = `${app.namespace}/${app.name}`
                    const active = draftMembers.includes(key)
                    return (
                      <button
                        key={key}
                        type="button"
                        onClick={() =>
                          setDraftMembers((prev) =>
                            active ? prev.filter((k) => k !== key) : [...prev, key]
                          )
                        }
                        className={cn(
                          "cursor-pointer rounded-[4px] border px-2 py-0.5 font-mono text-meta",
                          active
                            ? "border-primary bg-primary/10 text-primary"
                            : "border-rule bg-card text-neutral-700 hover:bg-neutral-100"
                        )}
                      >
                        {active ? "✓ " : "+ "}
                        {app.name}
                      </button>
                    )
                  })}
                </div>
              ) : null}
              <ul className="space-y-1 pt-1">
                {draftMembers.map((key) => (
                  <li
                    key={key}
                    className="flex items-center justify-between rounded-[4px] border border-rule bg-card px-2.5 py-1 font-mono text-note text-neutral-800"
                  >
                    <span className="truncate">{key}</span>
                    <button
                      type="button"
                      aria-label={`Remove ${key}`}
                      onClick={() => setDraftMembers((prev) => prev.filter((k) => k !== key))}
                      className="cursor-pointer text-neutral-400 hover:text-status-failed-text"
                    >
                      <Trash2 className="size-3.5" aria-hidden="true" />
                    </button>
                  </li>
                ))}
              </ul>
            </div>

            {/* Compatibility assumption editor */}
            <div className="space-y-2 rounded-[4px] border border-rule bg-neutral-50/50 p-3">
              <div className="flex items-center justify-between">
                <p className="text-meta font-medium text-neutral-700">
                  Declared compatibility assumptions
                </p>
                <button
                  type="button"
                  onClick={() =>
                    setDraftCompat((prev) => [
                      ...prev,
                      {
                        from: draftMembers[0] ?? "",
                        to: draftMembers[1] ?? "",
                        status: ReleaseTrainCompatibilityStatus.COMPATIBLE,
                        note: "",
                      },
                    ])
                  }
                  className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-[4px] border border-rule bg-card px-2 text-meta font-medium text-neutral-700 hover:bg-neutral-50"
                >
                  <Plus className="size-3" aria-hidden="true" />
                  Add assumption
                </button>
              </div>
              {draftCompat.length === 0 ? (
                <p className="text-note text-neutral-500">
                  No manual compatibility assumptions declared. Observed promotion and ApplicationSet RollingSync edges are discovered automatically.
                </p>
              ) : (
                <div className="space-y-2">
                  {draftCompat.map((row, idx) => (
                    <div key={idx} className="grid grid-cols-1 gap-1.5 rounded-[4px] border border-rule bg-card p-2 sm:grid-cols-12">
                      <input
                        type="text"
                        aria-label={`Assumption ${idx + 1} from`}
                        value={row.from}
                        onChange={(e) =>
                          setDraftCompat((prev) =>
                            prev.map((r, i) => (i === idx ? { ...r, from: e.target.value } : r))
                          )
                        }
                        placeholder="from app"
                        className="h-7 rounded-[4px] border border-rule px-2 font-mono text-meta sm:col-span-3"
                      />
                      <input
                        type="text"
                        aria-label={`Assumption ${idx + 1} to`}
                        value={row.to}
                        onChange={(e) =>
                          setDraftCompat((prev) =>
                            prev.map((r, i) => (i === idx ? { ...r, to: e.target.value } : r))
                          )
                        }
                        placeholder="to app"
                        className="h-7 rounded-[4px] border border-rule px-2 font-mono text-meta sm:col-span-3"
                      />
                      <select
                        aria-label={`Assumption ${idx + 1} status`}
                        value={row.status}
                        onChange={(e) =>
                          setDraftCompat((prev) =>
                            prev.map((r, i) =>
                              i === idx
                                ? { ...r, status: Number(e.target.value) as ReleaseTrainCompatibilityStatus }
                                : r
                            )
                          )
                        }
                        className="h-7 rounded-[4px] border border-rule px-1.5 text-meta sm:col-span-3"
                      >
                        <option value={ReleaseTrainCompatibilityStatus.COMPATIBLE}>Compatible</option>
                        <option value={ReleaseTrainCompatibilityStatus.UNKNOWN}>Unknown</option>
                        <option value={ReleaseTrainCompatibilityStatus.INCOMPATIBLE}>Incompatible</option>
                      </select>
                      <div className="flex items-center gap-1 sm:col-span-3">
                        <input
                          type="text"
                          aria-label={`Assumption ${idx + 1} note`}
                          value={row.note}
                          onChange={(e) =>
                            setDraftCompat((prev) =>
                              prev.map((r, i) => (i === idx ? { ...r, note: e.target.value } : r))
                            )
                          }
                          placeholder="Evidence note"
                          className="h-7 min-w-0 flex-1 rounded-[4px] border border-rule px-2 text-meta"
                        />
                        <button
                          type="button"
                          aria-label={`Remove assumption ${idx + 1}`}
                          onClick={() => setDraftCompat((prev) => prev.filter((_, i) => i !== idx))}
                          className="cursor-pointer p-1 text-neutral-400 hover:text-status-failed-text"
                        >
                          <Trash2 className="size-3.5" aria-hidden="true" />
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>

          <div className="mt-3 flex flex-wrap items-center justify-end gap-2">
            <button
              type="button"
              disabled={saving || draftMembers.length === 0}
              onClick={() => void handleReviewVersionSet()}
              className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-[4px] border border-rule bg-card px-3 text-note font-medium text-neutral-800 hover:bg-neutral-50 disabled:opacity-50"
            >
              <Search className="size-3.5" aria-hidden="true" />
              Preview draft
            </button>
            <button
              type="button"
              disabled={saving || draftMembers.length === 0 || !draftName.trim()}
              onClick={() => void handleSaveOrRefreshPlan()}
              className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-[4px] bg-primary px-3 text-note font-medium text-primary-foreground hover:bg-primary/90 disabled:opacity-50"
            >
              <Save className="size-3.5" aria-hidden="true" />
              Save version set
            </button>
          </div>
        </section>
      ) : null}

      {error ? (
        <div role="alert" className="rounded-[4px] border border-status-failed-line bg-status-failed-fill px-3.5 py-2.5 text-note text-status-failed-text">
          {error}
        </div>
      ) : null}
      {statusMessage ? (
        <div role="status" className="rounded-[4px] border border-steel-300 bg-steel-50 px-3.5 py-2 text-note text-steel-900">
          {statusMessage}
        </div>
      ) : null}

      {loading && !activePlan ? (
        <div className="rounded-[4px] border border-rule bg-card p-8 text-center text-sm text-neutral-500">
          Loading release train plans…
        </div>
      ) : !activePlan ? (
        <div className="relative rounded-[4px] border border-rule bg-card p-8 text-center">
          <BlueprintMark className="-top-1.5 -left-1.5" />
          <BlueprintMark className="-right-1.5 -bottom-1.5" />
          <Layers className="mx-auto size-8 text-steel-400" aria-hidden="true" />
          <h2 className="mt-3 font-cond text-lg font-semibold text-neutral-900">
            No release-train version sets saved yet
          </h2>
          <p className="mx-auto mt-1 max-w-md text-note text-neutral-600">
            Create a read-only multi-application version set to pin candidate releases, review RollingSync owner batches, and inspect constituent blockers without creating an execution coordinator.
          </p>
          <button
            type="button"
            onClick={() => setComposerOpen(true)}
            className="mt-4 inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-[4px] bg-primary px-3.5 text-note font-medium text-primary-foreground hover:bg-primary/90"
          >
            <Plus className="size-3.5" aria-hidden="true" />
            Create version-set plan
          </button>
        </div>
      ) : (
        <>
          {/* Ruled Plan Header (matching F28U) */}
          <section
            aria-label="Release train plan header"
            className="relative rounded-[4px] border border-rule bg-card px-4 py-4 sm:px-5"
          >
            <BlueprintMark className="-top-1.5 -left-1.5" />
            <BlueprintMark className="-top-1.5 -right-1.5" />
            <BlueprintMark className="-bottom-1.5 -left-1.5" />
            <BlueprintMark className="-right-1.5 -bottom-1.5" />

            <div className="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
              <div className="min-w-0 space-y-1">
                <div className="flex flex-wrap items-center gap-2.5">
                  <h2 className="font-cond text-board leading-7 font-semibold">
                    Release train plan: {activePlan.name}
                  </h2>
                  <span
                    className={cn(
                      "inline-flex items-center gap-1.5 self-start rounded-[4px] border px-2.5 py-0.5 text-note font-medium sm:self-auto",
                      planStateBadgeClass(activePlan.planState)
                    )}
                  >
                    <AlertTriangle className="size-3.5 shrink-0" aria-hidden="true" />
                    {activePlan.planStateLabel || "Needs review"}
                  </span>
                </div>
                {activePlan.primaryOwnerLabel ? (
                  <p className="text-note text-neutral-600">
                    Owner · <span className="font-medium text-neutral-900">{activePlan.primaryOwnerLabel}</span>
                  </p>
                ) : null}
                <div className="flex flex-wrap items-center gap-x-4 gap-y-1 pt-1 text-note text-neutral-600">
                  <span>
                    Revision{" "}
                    <strong className="font-mono font-semibold text-neutral-900">
                      {formatRevision(activePlan.revision)}
                    </strong>
                  </span>
                  <span className="hidden text-neutral-300 sm:inline">|</span>
                  <span>
                    Target{" "}
                    <strong className="font-mono font-semibold text-neutral-900">
                      {activePlan.targetLabel || activePlan.namespace}
                    </strong>
                  </span>
                  <span className="hidden text-neutral-300 sm:inline">|</span>
                  <span>
                    Plan state{" "}
                    <strong className="font-mono font-semibold text-neutral-900">Planning</strong>
                  </span>
                  <span className="hidden text-neutral-300 sm:inline">|</span>
                  <span>
                    Project{" "}
                    <strong className="font-mono font-semibold text-neutral-900">
                      {activePlan.project}
                    </strong>
                  </span>
                </div>
              </div>

              {/* Actions: Review / Refresh pins (when stale) / Export / Open member ONLY */}
              <div className="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  disabled={saving}
                  onClick={() => void handleReviewVersionSet()}
                  className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-[4px] bg-primary px-3 text-note font-medium text-primary-foreground hover:bg-primary/90 disabled:opacity-50"
                >
                  <Search className="size-3.5" aria-hidden="true" />
                  Review version set
                </button>
                {activePlan.planStale && activePlan.revision > 0 ? (
                  <button
                    type="button"
                    disabled={saving}
                    onClick={() => void handleSaveOrRefreshPlan(activePlan.revision)}
                    className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-[4px] border border-status-degraded-line bg-status-degraded-fill px-3 text-note font-medium text-status-degraded-text hover:bg-status-degraded-fill disabled:opacity-50"
                  >
                    <RefreshCw className="size-3.5" aria-hidden="true" />
                    Refresh pins (rev {formatRevision(activePlan.revision + 1)})
                  </button>
                ) : null}
                {selectedMember?.links?.overviewUrl ? (
                  <Link
                    href={selectedMember.links.overviewUrl}
                    className="inline-flex h-8 items-center gap-1.5 rounded-[4px] border border-rule bg-card px-3 text-note font-medium text-neutral-800 hover:bg-neutral-50"
                  >
                    <ExternalLink className="size-3.5" aria-hidden="true" />
                    Open member
                  </Link>
                ) : null}
                <button
                  type="button"
                  onClick={handleExportPlan}
                  className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-[4px] border border-rule bg-card px-3 text-note font-medium text-neutral-800 hover:bg-neutral-50"
                >
                  <Download className="size-3.5" aria-hidden="true" />
                  Export
                </button>
              </div>
            </div>
          </section>

          {/* Stale Pin Drift & Graph Blocker Banner */}
          {activePlan.planStale || activePlan.planBlockers.length > 0 || activePlan.membershipDrift.length > 0 ? (
            <div
              role="status"
              className="rounded-[4px] border border-status-degraded-line bg-status-degraded-fill px-4 py-3 text-note text-status-degraded-text"
            >
              <div className="flex items-start gap-2">
                <AlertTriangle className="mt-0.5 size-4 shrink-0 text-status-degraded-text" aria-hidden="true" />
                <div className="min-w-0 space-y-1">
                  <p className="text-meta font-semibold">
                    {activePlan.planStale
                      ? "Pinned version set is stale — refresh to create a new review revision"
                      : "Plan integrity blockers prevent Ready status"}
                  </p>
                  <ul className="space-y-0.5">
                    {activePlan.planBlockers.map((b, i) => (
                      <li key={`pb-${i}`}>
                        <span className="font-mono font-semibold">[{b.code}]</span> {b.summary}: {b.detail}
                      </li>
                    ))}
                    {activePlan.membershipDrift.map((d, i) => (
                      <li key={`md-${i}`}>
                        <span className="font-mono font-semibold">[membership]</span> {d.detail}
                      </li>
                    ))}
                  </ul>
                </div>
              </div>
            </div>
          ) : null}

          {/* Main Split Surface: Version-Set Matrix + Owner Context (Left) | Selected Member Inspector (Right) */}
          <div className="grid grid-cols-1 items-start gap-4 lg:grid-cols-[minmax(0,1fr)_370px]">
            <div className="min-w-0 space-y-4">
              {/* VERSION-SET MATRIX */}
              <section
                aria-label="Version-set matrix"
                className="relative rounded-[4px] border border-rule bg-card"
              >
                <BlueprintMark className="-top-1.5 -left-1.5" />
                <BlueprintMark className="-top-1.5 -right-1.5" />
                <BlueprintMark className="-bottom-1.5 -left-1.5" />
                <BlueprintMark className="-right-1.5 -bottom-1.5" />

                <div className="flex items-center justify-between border-b border-rule px-4 py-3">
                  <h2 className="font-cond text-sm font-bold text-neutral-950">
                    Version-set matrix ({activePlan.members.length})
                  </h2>
                  <span className="rounded-[4px] border border-rule bg-neutral-50 px-2 py-0.5 font-mono text-meta text-neutral-600">
                    Planning only
                  </span>
                </div>

                {/* Desktop Table */}
                <div className="hidden overflow-x-auto sm:block">
                  <table className="w-full border-collapse text-left text-note">
                    <thead>
                      <tr className="border-b border-rule bg-neutral-50/70 font-mono text-meta font-medium text-neutral-500">
                        <th className="px-4 py-2.5">Member</th>
                        <th className="px-3 py-2.5">Version</th>
                        <th className="px-3 py-2.5">Release</th>
                        <th className="px-4 py-2.5">Readiness</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-rule">
                      {activePlan.members.map((member) => {
                        const pinned = member.pinned
                        if (!pinned) return null
                        const key = `${pinned.namespace}/${pinned.name}`
                        const isSelected = selectedMember?.pinned
                          ? `${selectedMember.pinned.namespace}/${selectedMember.pinned.name}` === key
                          : false
                        return (
                          <tr
                            key={key}
                            onClick={() => setSelectedMemberKey(key)}
                            className={cn(
                              "cursor-pointer transition-colors",
                              isSelected
                                ? "bg-primary/[0.08] shadow-[inset_3px_0_0_0_var(--color-primary)]"
                                : "hover:bg-neutral-50"
                            )}
                          >
                            <td className="px-4 py-3">
                              <div className="flex items-center gap-2.5">
                                <Box className="size-4 shrink-0 text-steel-500" aria-hidden="true" />
                                <div className="min-w-0">
                                  <div className="flex items-center gap-1.5">
                                    <span className="font-semibold text-neutral-950">{pinned.name}</span>
                                    {member.stale ? (
                                      <span className="rounded-[4px] border border-status-degraded-line bg-status-degraded-fill px-1.5 py-0.2 font-mono text-meta text-status-degraded-text">
                                        Drifted
                                      </span>
                                    ) : null}
                                  </div>
                                  {member.rollingSync ? (
                                    <span className="font-mono text-meta text-neutral-500">
                                      Step {member.rollingSync.stepIndex} · {member.rollingSync.applicationSetName}
                                    </span>
                                  ) : null}
                                </div>
                              </div>
                            </td>
                            <td className="px-3 py-3 font-mono text-neutral-800">
                              {pinned.version || "—"}
                            </td>
                            <td className="px-3 py-3 font-mono text-neutral-700">
                              {pinned.releaseName || "—"}
                            </td>
                            <td className="px-4 py-3">
                              <span className="inline-flex items-center gap-1.5 font-medium text-neutral-900">
                                <ReadinessIcon readiness={member.readiness} />
                                {member.readinessLabel || "Unknown"}
                              </span>
                            </td>
                          </tr>
                        )
                      })}
                    </tbody>
                  </table>
                </div>

                {/* Mobile 390px Stacked Cards */}
                <div className="divide-y divide-rule sm:hidden">
                  {activePlan.members.map((member) => {
                    const pinned = member.pinned
                    if (!pinned) return null
                    const key = `${pinned.namespace}/${pinned.name}`
                    const isSelected = selectedMember?.pinned
                      ? `${selectedMember.pinned.namespace}/${selectedMember.pinned.name}` === key
                      : false
                    return (
                      <button
                        key={key}
                        type="button"
                        onClick={() => setSelectedMemberKey(key)}
                        className={cn(
                          "flex w-full cursor-pointer flex-col gap-1.5 px-4 py-3 text-left transition-colors",
                          isSelected
                            ? "bg-primary/[0.08] shadow-[inset_3px_0_0_0_var(--color-primary)]"
                            : "hover:bg-neutral-50"
                        )}
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="inline-flex items-center gap-1.5 text-sm font-semibold text-neutral-950">
                            <Box className="size-3.5 text-steel-500" aria-hidden="true" />
                            {pinned.name}
                          </span>
                          <span className="inline-flex items-center gap-1 text-note font-medium text-neutral-900">
                            <ReadinessIcon readiness={member.readiness} />
                            {member.readinessLabel || "Unknown"}
                          </span>
                        </div>
                        <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 font-mono text-meta text-neutral-600">
                          <span>{pinned.version || "—"}</span>
                          <span>·</span>
                          <span>{pinned.releaseName || "—"}</span>
                          {member.stale ? (
                            <span className="rounded-[4px] border border-status-degraded-line bg-status-degraded-fill px-1 text-meta text-status-degraded-text">
                              Drifted
                            </span>
                          ) : null}
                        </div>
                      </button>
                    )
                  })}
                </div>
              </section>

              {/* Owner RollingSync Context (Read-Only Controller Input) */}
              {ownerRollingSyncMembers.length > 0 ? (
                <section
                  aria-label="Owner RollingSync context"
                  className="rounded-[4px] border border-rule bg-card p-4"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <h3 className="font-cond text-note font-bold text-neutral-900">
                      Owner-supplied RollingSync context
                    </h3>
                    <span className="font-mono text-meta text-neutral-500">
                      Read-only controller input
                    </span>
                  </div>
                  <p className="mt-1 text-note text-neutral-600">
                    {ownerRollingSyncMembers[0].rollingSync?.ownerNote}
                  </p>
                  <div className="mt-3 grid grid-cols-1 gap-2 sm:grid-cols-3">
                    {ownerRollingSyncMembers.map((m) => {
                      const rs = m.rollingSync
                      if (!rs || !m.pinned) return null
                      return (
                        <div
                          key={`${m.pinned.namespace}/${m.pinned.name}`}
                          className="rounded-[4px] border border-rule bg-neutral-50/70 px-3 py-2 text-note"
                        >
                          <div className="flex items-center justify-between gap-2">
                            <span className="font-semibold text-neutral-900">{m.pinned.name}</span>
                            <span className="font-mono text-meta text-steel-700">
                              {rs.unmatchedTrailingBatch
                                ? `Trailing (${rs.stepIndex})`
                                : `Step ${rs.stepIndex}/${rs.totalSteps}`}
                            </span>
                          </div>
                          <div className="mt-1 flex flex-wrap gap-x-2 text-meta text-neutral-600">
                            <span>maxUpdate: <strong className="font-mono">{rs.maxUpdate || "100%"}</strong></span>
                            {rs.waitingFor ? (
                              <span className="text-status-degraded-text">waiting: {rs.waitingFor}</span>
                            ) : null}
                          </div>
                        </div>
                      )
                    })}
                  </div>
                </section>
              ) : null}

              {/* Observed Dependencies vs Declared Compatibility Assumptions */}
              <section
                aria-label="Dependencies and compatibility assumptions"
                className="rounded-[4px] border border-rule bg-card p-4"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h3 className="font-cond text-note font-bold text-neutral-900">
                    Observed relationships &amp; declared compatibility ({activePlan.dependencies.length})
                  </h3>
                  <span className="font-mono text-meta text-neutral-500">
                    Observed edges stay distinct from manual claims
                  </span>
                </div>
                {activePlan.dependencies.length === 0 ? (
                  <p className="mt-2 text-note text-neutral-500">
                    No cross-application promotion edges, RollingSync step orderings, or manual compatibility assumptions recorded for this version set.
                  </p>
                ) : (
                  <ul className="mt-2.5 divide-y divide-rule border-t border-rule">
                    {activePlan.dependencies.map((edge, idx) => (
                      <li key={idx} className="flex flex-col gap-1 py-2.5 text-note sm:flex-row sm:items-center sm:justify-between">
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <GitBranch className="size-3.5 shrink-0 text-steel-500" aria-hidden="true" />
                            <span className="font-mono font-medium text-neutral-900">
                              {edge.fromName} → {edge.toName}
                            </span>
                            <span
                              className={cn(
                                "rounded-[4px] border px-1.5 py-0.5 font-mono text-meta",
                                edge.source === ReleaseTrainDependencySource.DECLARED_COMPATIBILITY
                                  ? "border-steel-300 bg-steel-50 text-steel-800"
                                  : "border-status-healthy-line bg-status-healthy-fill text-status-healthy-text"
                              )}
                            >
                              {dependencySourceLabel(edge.source)}
                            </span>
                            {edge.source === ReleaseTrainDependencySource.DECLARED_COMPATIBILITY ? (
                              <span
                                className={cn(
                                  "rounded-[4px] border px-1.5 py-0.5 font-mono text-meta",
                                  edge.compatibilityStatus === ReleaseTrainCompatibilityStatus.COMPATIBLE
                                    ? "border-status-healthy-line bg-status-healthy-fill text-status-healthy-text"
                                    : edge.compatibilityStatus === ReleaseTrainCompatibilityStatus.INCOMPATIBLE
                                      ? "border-status-failed-line bg-status-failed-fill text-status-failed-text"
                                      : "border-status-degraded-line bg-status-degraded-fill text-status-degraded-text"
                                )}
                              >
                                {compatibilityStatusLabel(edge.compatibilityStatus)}
                              </span>
                            ) : null}
                            {!edge.resolved ? (
                              <span className="rounded-[4px] border border-status-failed-line bg-status-failed-fill px-1.5 py-0.5 font-mono text-meta text-status-failed-text">
                                Unresolved
                              </span>
                            ) : null}
                            {edge.inCycle ? (
                              <span className="rounded-[4px] border border-status-failed-line bg-status-failed-fill px-1.5 py-0.5 font-mono text-meta text-status-failed-text">
                                Cycle
                              </span>
                            ) : null}
                          </div>
                          {edge.note ? (
                            <p className="mt-0.5 text-meta text-neutral-600">{edge.note}</p>
                          ) : null}
                        </div>
                      </li>
                    ))}
                  </ul>
                )}
              </section>

              {/* Planning-Only Scope Notice */}
              <p className="flex items-start gap-2 text-note text-neutral-500">
                <Info className="mt-0.5 size-3.5 shrink-0 text-neutral-400" aria-hidden="true" />
                <span>{activePlan.planningOnlyNotice}</span>
              </p>
            </div>

            {/* Right Column: Selected Member Inspector (matching F28U) */}
            {selectedMember?.pinned ? (
              <aside
                aria-label="Selected member inspector"
                className="relative rounded-[4px] border border-rule bg-card p-4"
              >
                <BlueprintMark className="-top-1.5 -left-1.5" />
                <BlueprintMark className="-top-1.5 -right-1.5" />
                <BlueprintMark className="-bottom-1.5 -left-1.5" />
                <BlueprintMark className="-right-1.5 -bottom-1.5" />

                <div className="flex items-start gap-2.5 border-b border-rule pb-3">
                  <Box className="mt-0.5 size-5 shrink-0 text-steel-600" aria-hidden="true" />
                  <div className="min-w-0">
                    <h2 className="font-cond text-lg leading-tight font-bold text-neutral-950">
                      {selectedMember.pinned.name}
                    </h2>
                    <p className="text-note text-neutral-500">Version-set member</p>
                  </div>
                </div>

                {/* Pinned Identity Key-Value Table */}
                <dl className="mt-3 space-y-2 text-note">
                  <div className="grid grid-cols-[100px_minmax(0,1fr)] items-baseline gap-2">
                    <dt className="text-neutral-500">Version</dt>
                    <dd className="font-mono font-medium text-neutral-950">
                      {selectedMember.pinned.version || "—"}
                    </dd>
                  </div>
                  <div className="grid grid-cols-[100px_minmax(0,1fr)] items-baseline gap-2">
                    <dt className="text-neutral-500">Release</dt>
                    <dd className="min-w-0 font-mono text-neutral-900">
                      {selectedMember.pinned.releaseName || "—"}
                    </dd>
                  </div>
                  {selectedMember.pinned.releaseUid ? (
                    <div className="grid grid-cols-[100px_minmax(0,1fr)] items-center gap-2">
                      <dt className="text-neutral-500">Release UID</dt>
                      <dd className="min-w-0">
                        <CopyField value={selectedMember.pinned.releaseUid} label="Release UID" />
                      </dd>
                    </div>
                  ) : null}
                  {selectedMember.pinned.sourceRevision ? (
                    <div className="grid grid-cols-[100px_minmax(0,1fr)] items-baseline gap-2">
                      <dt className="text-neutral-500">Source rev</dt>
                      <dd className="truncate font-mono text-neutral-800" title={selectedMember.pinned.sourceRevision}>
                        {selectedMember.pinned.sourceRevision}
                      </dd>
                    </div>
                  ) : null}
                  {selectedMember.pinned.imageIdentity ? (
                    <div className="grid grid-cols-[100px_minmax(0,1fr)] items-baseline gap-2">
                      <dt className="text-neutral-500">Image</dt>
                      <dd className="truncate font-mono text-meta text-neutral-800" title={selectedMember.pinned.imageIdentity}>
                        {selectedMember.pinned.imageIdentity}
                      </dd>
                    </div>
                  ) : null}
                  {selectedMember.pinned.configId ? (
                    <div className="grid grid-cols-[100px_minmax(0,1fr)] items-baseline gap-2">
                      <dt className="text-neutral-500">Config</dt>
                      <dd className="font-mono text-neutral-800">{selectedMember.pinned.configId}</dd>
                    </div>
                  ) : null}
                  <div className="grid grid-cols-[100px_minmax(0,1fr)] items-baseline gap-2">
                    <dt className="text-neutral-500">Target</dt>
                    <dd className="font-mono text-neutral-900">
                      {selectedMember.pinned.targetLabel || selectedMember.pinned.namespace}
                    </dd>
                  </div>
                  <div className="grid grid-cols-[100px_minmax(0,1fr)] items-baseline gap-2">
                    <dt className="text-neutral-500">Observed</dt>
                    <dd className="font-mono text-meta text-neutral-700">
                      {formatUtcTimestamp(selectedMember.pinned.observedAtUnixMs)}
                    </dd>
                  </div>
                  <div className="grid grid-cols-[100px_minmax(0,1fr)] items-center gap-2">
                    <dt className="text-neutral-500">Readiness</dt>
                    <dd className="inline-flex items-center gap-1.5 font-medium text-neutral-950">
                      <ReadinessIcon readiness={selectedMember.readiness} />
                      {selectedMember.readinessLabel || "Unknown"}
                    </dd>
                  </div>
                </dl>

                {/* Member Pin Drift Callout */}
                {selectedMember.drift.length > 0 ? (
                  <div className="mt-4 rounded-[4px] border border-status-degraded-line bg-status-degraded-fill p-2.5 text-note text-status-degraded-text">
                    <p className="text-meta font-semibold">
                      Pin drift detected ({selectedMember.drift.length})
                    </p>
                    <ul className="mt-1 space-y-1 text-meta">
                      {selectedMember.drift.map((d, i) => (
                        <li key={i}>
                          <span className="font-mono font-medium">{d.field}:</span>{" "}
                          <span className="line-through opacity-75">{d.pinnedValue}</span> →{" "}
                          <span className="font-mono font-semibold">{d.liveValue}</span>
                        </li>
                      ))}
                    </ul>
                  </div>
                ) : null}

                {/* Member Context */}
                <div className="mt-4 border-t border-rule pt-3">
                  <h3 className="text-meta font-semibold text-neutral-600">
                    Member context
                  </h3>
                  <dl className="mt-2 space-y-1.5 text-note">
                    <div className="grid grid-cols-[100px_minmax(0,1fr)] gap-2">
                      <dt className="text-neutral-500">Owner</dt>
                      <dd className="font-mono text-neutral-900">
                        {selectedMember.pinned.ownerName || "Standalone"}
                      </dd>
                    </div>
                    <div className="grid grid-cols-[100px_minmax(0,1fr)] gap-2">
                      <dt className="text-neutral-500">Controller</dt>
                      <dd className="font-mono text-neutral-900">
                        {selectedMember.pinned.ownerController || "Application"}
                      </dd>
                    </div>
                    {selectedMember.rollingSync ? (
                      <div className="grid grid-cols-[100px_minmax(0,1fr)] gap-2">
                        <dt className="text-neutral-500">Batch</dt>
                        <dd className="font-mono text-neutral-800">
                          {selectedMember.rollingSync.unmatchedTrailingBatch
                            ? `Trailing (${selectedMember.rollingSync.stepIndex})`
                            : `Step ${selectedMember.rollingSync.stepIndex}/${selectedMember.rollingSync.totalSteps}`}{" "}
                          · maxUpdate {selectedMember.rollingSync.maxUpdate || "100%"}
                        </dd>
                      </div>
                    ) : null}
                  </dl>
                </div>

                {/* Constituent Blockers */}
                {selectedMember.blockers.length > 0 ? (
                  <div className="mt-4 border-t border-rule pt-3">
                    <h3 className="text-meta font-semibold text-status-failed-text">
                      Constituent blockers ({selectedMember.blockers.length})
                    </h3>
                    <ul className="mt-2 space-y-1.5 text-note">
                      {selectedMember.blockers.map((b, i) => (
                        <li
                          key={i}
                          className="rounded-[4px] border border-status-failed-line bg-status-failed-fill px-2.5 py-2 text-status-failed-text"
                        >
                          <p className="font-medium">{b.summary}</p>
                          {b.detail ? <p className="mt-0.5 text-meta text-status-failed-text">{b.detail}</p> : null}
                        </li>
                      ))}
                    </ul>
                  </div>
                ) : null}

                {/* Schematic */}
                <div className="mt-4 border-t border-rule pt-3">
                  <h3 className="mb-2 text-meta font-semibold text-neutral-600">
                    Schematic
                  </h3>
                  <MemberSchematic member={selectedMember} relatedEdges={selectedMemberEdges} />
                </div>

                {/* Existing Member Workflow Links ONLY */}
                {selectedMember.links ? (
                  <div className="mt-4 border-t border-rule pt-3">
                    <h3 className="mb-2 text-meta font-semibold text-neutral-600">
                      Member workflows
                    </h3>
                    <div className="flex flex-wrap gap-1.5">
                      <Link
                        href={selectedMember.links.overviewUrl}
                        className="inline-flex items-center gap-1 rounded-[4px] border border-rule bg-neutral-50 px-2 py-1 text-meta font-medium text-neutral-800 hover:bg-neutral-100"
                      >
                        Overview <ExternalLink className="size-3" aria-hidden="true" />
                      </Link>
                      <Link
                        href={selectedMember.links.promotionUrl}
                        className="inline-flex items-center gap-1 rounded-[4px] border border-rule bg-neutral-50 px-2 py-1 text-meta font-medium text-neutral-800 hover:bg-neutral-100"
                      >
                        Promotion <ExternalLink className="size-3" aria-hidden="true" />
                      </Link>
                      <Link
                        href={selectedMember.links.preflightUrl}
                        className="inline-flex items-center gap-1 rounded-[4px] border border-rule bg-neutral-50 px-2 py-1 text-meta font-medium text-neutral-800 hover:bg-neutral-100"
                      >
                        Preflight <ExternalLink className="size-3" aria-hidden="true" />
                      </Link>
                      <Link
                        href={selectedMember.links.journalUrl}
                        className="inline-flex items-center gap-1 rounded-[4px] border border-rule bg-neutral-50 px-2 py-1 text-meta font-medium text-neutral-800 hover:bg-neutral-100"
                      >
                        Journal <ExternalLink className="size-3" aria-hidden="true" />
                      </Link>
                      {selectedMember.links.ownerUrl ? (
                        <Link
                          href={selectedMember.links.ownerUrl}
                          className="inline-flex items-center gap-1 rounded-[4px] border border-steel-300 bg-steel-50 px-2 py-1 text-meta font-medium text-steel-900 hover:bg-steel-100"
                        >
                          Owner set <ExternalLink className="size-3" aria-hidden="true" />
                        </Link>
                      ) : null}
                    </div>
                  </div>
                ) : null}
              </aside>
            ) : null}
          </div>
        </>
      )}
    </PageBody>
    </>
  )
}
