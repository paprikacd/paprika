"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { ResilienceRiskWorkbench } from "@/components/dashboard/discovery-workbenches"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageBody, PageHead, PageLoading } from "@/components/line/page-head"

export default function IntelligenceResiliencePage() {
  return (
    <Suspense fallback={<PageLoading title="Resilience">Loading</PageLoading>}>
      <IntelligenceResilienceContent />
    </Suspense>
  )
}

function IntelligenceResilienceContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""
  return (
    <div>
      <PageHead
        title="Resilience"
        say="What may break next. Paprika only suggests; a person starts everything."
      />
      <PageBody>
        <ResilienceRiskWorkbench namespace={namespace} project={project} />
      </PageBody>
    </div>
  )
}
