"use client"

import { useSearchParams } from "next/navigation"
import { Suspense, useMemo } from "react"

import { PageLoading } from "@/components/line/page-head"
import { ToastStack } from "@/components/notifications/toast-stack"
import { OverviewView } from "@/components/overview/overview-view"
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
  return <OverviewView state={state} />
}
