"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { IncidentIntelligenceWorkbench } from "@/components/dashboard/incident-intelligence-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageLoading } from "@/components/line/page-head"

export default function IncidentIntelligencePage() {
  return (
    <Suspense
      fallback={
        <PageLoading title="Now">Reading the incidents</PageLoading>
      }
    >
      <IncidentIntelligenceContent />
    </Suspense>
  )
}

function IncidentIntelligenceContent() {
  const searchParams = useSearchParams()
  const query = parseFleetQuery(searchParams.toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""

  return <IncidentIntelligenceWorkbench namespace={namespace} project={project} />
}
