"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { IncidentIntelligenceWorkbench } from "@/components/dashboard/incident-intelligence-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageBody, PageHead, PageLoading } from "@/components/line/page-head"

export default function IncidentIntelligencePage() {
  return (
    <Suspense
      fallback={
        <PageLoading title="Now">Loading</PageLoading>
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

  return (
    <div>
      <PageHead
        title="Now"
        say="What is going wrong now, the evidence for it, and what could be done."
      />
      <PageBody>
        <IncidentIntelligenceWorkbench namespace={namespace} project={project} />
      </PageBody>
    </div>
  )
}
