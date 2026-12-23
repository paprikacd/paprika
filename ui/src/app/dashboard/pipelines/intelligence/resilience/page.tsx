"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { ResilienceRiskWorkbench } from "@/components/dashboard/resilience-risk-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageLoading } from "@/components/line/page-head"

export default function IntelligenceResiliencePage() {
  return (
    <Suspense fallback={<PageLoading title="What may break next">Reading the risks</PageLoading>}>
      <IntelligenceResilienceContent />
    </Suspense>
  )
}

function IntelligenceResilienceContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""
  return <ResilienceRiskWorkbench namespace={namespace} project={project} />
}
