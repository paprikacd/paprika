"use client"

import { useSearchParams } from "next/navigation"
import { useCallback, useEffect, useMemo, useState } from "react"

import {
  FleetObjectKey,
  ReleaseTrainCompatibilityInput,
  ReleaseTrainCompatibilityStatus,
  ReleaseTrainDependencySource,
  type Application,
  type ReleaseTrainPlanDetail,
  type ReleaseTrainPlanSummary,
} from "@/gen/paprika/v1/api_pb"

import { defaultPlanClient, type ReleaseTrainPlanClient } from "./client"
import {
  formatRevision,
  memberKey,
  parseMemberKey,
  type DraftCompatibilityRow,
} from "./model"

/**
 * The saved plans, the one on screen, and the draft being edited. A plan only
 * describes a train: nothing here deploys, approves or rolls back a member.
 */
export function useReleaseTrainPlan(
  client: ReleaseTrainPlanClient | undefined,
  initialPlan: ReleaseTrainPlanDetail | null,
) {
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
  const [composer, setComposer] = useState<"closed" | "new" | "change">("closed")
  const [availableApps, setAvailableApps] = useState<Application[]>([])
  const [draftNamespace, setDraftNamespace] = useState(queryNs || "production")
  const [draftName, setDraftName] = useState(queryName)
  const [draftProject, setDraftProject] = useState(queryProject || "default")
  const [draftDescription, setDraftDescription] = useState("")
  const [draftMembers, setDraftMembers] = useState<string[]>([])
  const [draftCompat, setDraftCompat] = useState<DraftCompatibilityRow[]>([])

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
          setSelectedMemberKey("")
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : "The release train could not be loaded.")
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
          }
        } else {
          setActivePlan(null)
          if (queryOwner && appsRes.applications?.length) {
            setDraftMembers(appsRes.applications.map((a) => `${a.namespace}/${a.name}`))
            setComposer("new")
          }
        }
      } catch (err) {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : "The release trains could not be loaded.")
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

  const selectedMember =
    activePlan?.members.find((m) => memberKey(m) === selectedMemberKey) ?? null

  /** Opens the editor on an empty train, in the same place as the one on screen. */
  const startNew = () => {
    setDraftName("")
    setDraftDescription("")
    setDraftMembers([])
    setDraftCompat([])
    setComposer("new")
  }

  /** Opens the editor on the train on screen. */
  const startChange = () => {
    if (activePlan) syncDraftFromPlan(activePlan)
    setComposer("change")
  }

  /**
   * Shuts the editor and drops what was typed. "Refresh pins" saves the draft,
   * so the draft has to be the train on screen again.
   */
  const closeComposer = () => {
    if (activePlan) syncDraftFromPlan(activePlan)
    setComposer("closed")
  }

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

  const review = async () => {
    if (composer !== "closed" && draftMembers.length > 0) {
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
          setStatusMessage("Checked this draft against what runs now. It is not saved.")
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : "The check failed.")
      } finally {
        setSaving(false)
      }
      return
    }
    if (activePlan && activePlan.revision > 0) {
      setStatusMessage(null)
      await loadPlanDetail(activePlan.namespace, activePlan.name, activePlan.project)
      setStatusMessage(
        `Checked ${activePlan.name}, revision ${formatRevision(activePlan.revision)}, against what runs now.`
      )
    } else {
      setComposer("new")
    }
  }

  const save = async (expectedRevisionOverride?: number) => {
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
        setComposer("closed")
        setStatusMessage(
          res.unchangedNoop
            ? `Nothing changed, so it stays at revision ${formatRevision(res.plan.revision)}.`
            : `Saved ${res.plan.name}, revision ${formatRevision(res.plan.revision)}.`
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
      setError(err instanceof Error ? err.message : "The release train could not be saved.")
    } finally {
      setSaving(false)
    }
  }

  const exportPlan = () => {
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

  return {
    plans,
    activePlan,
    loadPlanDetail,
    selectedMember,
    setSelectedMemberKey,
    loading,
    saving,
    error,
    statusMessage,
    composer,
    closeComposer,
    startNew,
    startChange,
    availableApps,
    draft: {
      namespace: draftNamespace,
      setNamespace: setDraftNamespace,
      name: draftName,
      setName: setDraftName,
      project: draftProject,
      setProject: setDraftProject,
      description: draftDescription,
      setDescription: setDraftDescription,
      members: draftMembers,
      setMembers: setDraftMembers,
      compat: draftCompat,
      setCompat: setDraftCompat,
    },
    review,
    save,
    exportPlan,
  }
}

export type ReleaseTrainPlanData = ReturnType<typeof useReleaseTrainPlan>
