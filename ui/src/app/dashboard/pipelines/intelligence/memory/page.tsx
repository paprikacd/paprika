"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { IncidentMemoryWorkbench } from "@/components/dashboard/incident-memory-workbench"
import { IntelligenceWorkspaceHeader } from "@/components/dashboard/intelligence-subnav"
import { parseFleetQuery } from "@/lib/fleet-query"

export default function IntelligenceMemoryPage() {
  return (
    <Suspense fallback={<div className="px-[22px] py-[18px]"><div className="h-64 animate-pulse bg-inset" /></div>}>
      <IntelligenceMemoryContent />
    </Suspense>
  )
}

function IntelligenceMemoryContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : "production"
  const project = query.projects.length === 1 ? query.projects[0].name : "commerce"
  return (
    <div>
      <IntelligenceWorkspaceHeader title="Incident memory" activeTab="memory" />
      <div className="px-[22px] pt-[18px] pb-8">
        <IncidentMemoryWorkbench namespace={namespace} project={project} />
      </div>
    </div>
  )
}
