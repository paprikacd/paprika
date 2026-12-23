"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { IncidentMemoryWorkbench } from "@/components/dashboard/incident-memory-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageLoading } from "@/components/line/page-head"

export default function IntelligenceMemoryPage() {
  return (
    <Suspense fallback={<PageLoading title="Memory">Reading past incidents</PageLoading>}>
      <IntelligenceMemoryContent />
    </Suspense>
  )
}

function IntelligenceMemoryContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""
  return <IncidentMemoryWorkbench namespace={namespace} project={project} />
}
