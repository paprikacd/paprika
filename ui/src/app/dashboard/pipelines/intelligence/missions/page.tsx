"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { MissionDashboardWorkbench } from "@/components/dashboard/discovery-workbenches"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageBody, PageHead, PageLoading } from "@/components/line/page-head"

export default function IntelligenceMissionsPage() {
  return (
    <Suspense fallback={<PageLoading title="Missions">Loading</PageLoading>}>
      <IntelligenceMissionsContent />
    </Suspense>
  )
}

function IntelligenceMissionsContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""
  return (
    <div>
      <PageHead
        title="Missions"
        say="Ask a question and get a dashboard built for it."
      />
      <PageBody>
        <MissionDashboardWorkbench namespace={namespace} project={project} />
      </PageBody>
    </div>
  )
}
