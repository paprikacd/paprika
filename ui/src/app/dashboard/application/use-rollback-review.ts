"use client"

import { useCallback, useEffect, useState } from "react"

import type { GetReleaseRollbackPlanResponse, Release, RollbackReleaseResponse } from "@/gen/paprika/v1/api_pb"
import { applicationClient as client } from "@/lib/use-application-data"

/**
 * The review of a way back. Opening it only reads: the server works out a plan,
 * and going back is bound to exactly that plan.
 */
export function useRollbackReview(namespace: string, fetchData: () => Promise<void>) {
  const [release, setRelease] = useState<Release | null>(null)
  const [rollbackRestoreTarget, setRollbackRestoreTarget] = useState("")
  const [rollbackPlanNonce, setRollbackPlanNonce] = useState(0)
  const [rollbackPlanState, setRollbackPlanState] = useState<{
    key: string
    plan: GetReleaseRollbackPlanResponse | null
    error: string | null
  } | null>(null)
  const [rollbackSubmitting, setRollbackSubmitting] = useState(false)
  const [rollbackActionError, setRollbackActionError] = useState<string | null>(null)
  const [rollbackReceipt, setRollbackReceipt] = useState<RollbackReleaseResponse | null>(null)

  const open = useCallback((next: Release) => {
    setRelease(next)
    setRollbackRestoreTarget("")
    setRollbackActionError(null)
    setRollbackReceipt(null)
    setRollbackPlanNonce((n) => n + 1)
  }, [])

  const rollbackPlanKey = release
    ? `${release.namespace}/${release.name}/${rollbackRestoreTarget}/${rollbackPlanNonce}`
    : ""

  useEffect(() => {
    if (!release || !rollbackPlanKey) return
    let active = true
    client
      .getReleaseRollbackPlan({
        namespace: release.namespace || namespace,
        name: release.name,
        restoreReleaseName: rollbackRestoreTarget,
      })
      .then((res) => {
        if (active) {
          setRollbackPlanState({ key: rollbackPlanKey, plan: res, error: null })
        }
      })
      .catch((err) => {
        if (active) {
          setRollbackPlanState({
            key: rollbackPlanKey,
            plan: null,
            error: err instanceof Error ? err.message : "Failed to load rollback plan",
          })
        }
      })
    return () => {
      active = false
    }
  }, [namespace, rollbackPlanKey, rollbackRestoreTarget, release])

  const rollbackPlanSettled = Boolean(rollbackPlanKey) && rollbackPlanState?.key === rollbackPlanKey
  const rollbackPlan = rollbackPlanSettled ? rollbackPlanState.plan : null
  const rollbackPlanError = rollbackPlanSettled ? rollbackPlanState.error : null
  const rollbackPlanLoading = Boolean(release) && !rollbackPlanSettled

  const handleRefreshRollbackPlan = useCallback(() => {
    setRollbackActionError(null)
    setRollbackReceipt(null)
    setRollbackPlanNonce((n) => n + 1)
  }, [])

  const handleSelectRestoreRelease = useCallback((restoreName: string) => {
    setRollbackRestoreTarget(restoreName)
    setRollbackActionError(null)
    setRollbackReceipt(null)
    setRollbackPlanNonce((n) => n + 1)
  }, [])

  const handleExecuteBoundRollback = useCallback(async () => {
    if (
      !rollbackPlan ||
      !rollbackPlan.eligible ||
      !rollbackPlan.currentRelease ||
      !rollbackPlan.restoreSnapshot ||
      !rollbackPlan.target
    ) {
      return
    }
    setRollbackSubmitting(true)
    setRollbackActionError(null)
    setRollbackReceipt(null)
    try {
      const response = await client.rollbackRelease({
        namespace: rollbackPlan.currentRelease.namespace || namespace,
        name: rollbackPlan.currentRelease.name,
        expectedCurrentReleaseUid: rollbackPlan.currentRelease.uid,
        restoreReleaseName: rollbackPlan.restoreSnapshot.name,
        expectedRestoreReleaseUid: rollbackPlan.restoreSnapshot.uid,
        expectedSnapshotName: rollbackPlan.restoreSnapshot.snapshotName,
        expectedSnapshotUid: rollbackPlan.restoreSnapshot.snapshotUid,
        expectedSnapshotHash: rollbackPlan.restoreSnapshot.snapshotHash,
        expectedTargetConfigHash: rollbackPlan.target.targetConfigHash,
        expectedPlanVersion: rollbackPlan.planVersion,
      })
      setRollbackReceipt(response)
      await fetchData().catch(() => {})
    } catch (err) {
      setRollbackActionError(
        err instanceof Error ? err.message : "Failed to execute bound rollback"
      )
    } finally {
      setRollbackSubmitting(false)
    }
  }, [fetchData, namespace, rollbackPlan])

  return {
    release,
    open,
    close: () => setRelease(null),
    submitting: rollbackSubmitting,
    panel: {
      plan: rollbackPlan,
      loading: rollbackPlanLoading,
      loadError: rollbackPlanError,
      submitting: rollbackSubmitting,
      actionError: rollbackActionError,
      receipt: rollbackReceipt,
      selectedRestoreRelease: rollbackRestoreTarget,
      onSelectRestoreRelease: handleSelectRestoreRelease,
      onRefresh: handleRefreshRollbackPlan,
      onExecute: () => void handleExecuteBoundRollback(),
    },
  }
}
