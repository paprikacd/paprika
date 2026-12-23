"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { MissionDashboardWorkbench } from "@/components/dashboard/mission-dashboard-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageLoading } from "@/components/line/page-head"

export default function IntelligenceMissionsPage() {
  return (
    <Suspense fallback={<PageLoading title="Ask, and get a dashboard">Reading the sources</PageLoading>}>
      <IntelligenceMissionsContent />
    </Suspense>
  )
}

function IntelligenceMissionsContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""
  return <MissionDashboardWorkbench namespace={namespace} project={project} />
}
