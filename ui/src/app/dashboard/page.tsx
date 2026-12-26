"use client"

import { useSearchParams } from "next/navigation"
import { Suspense, useMemo } from "react"

import { AccessView } from "@/app/dashboard/access/access-view"
import { PageLoading } from "@/components/line/page-head"
import { ToastStack } from "@/components/notifications/toast-stack"
import { OverviewView } from "@/components/overview/overview-view"
import { hasNoRole, useMyAccess } from "@/lib/access"
import { parseFleetQuery } from "@/lib/fleet-query"

export default function DashboardPage() {
  return (
    <>
      <Suspense
        fallback={<PageLoading title="Overview">Reading the fleet</PageLoading>}
      >
        <OverviewRoute />
      </Suspense>
      <ToastStack />
    </>
  )
}

/**
 * Scope lives in the URL so it can be shared, which means reading it needs a
 * `Suspense` boundary under static export.
 */
function OverviewRoute() {
  const searchParams = useSearchParams()
  const raw = searchParams.toString()
  const state = useMemo(() => parseFleetQuery(raw).state, [raw])
  const { data: access } = useMyAccess()
  // An empty fleet would say that nothing needs them. The reason is their role.
  if (hasNoRole(access)) return <AccessView />
  return <OverviewView state={state} />
}
