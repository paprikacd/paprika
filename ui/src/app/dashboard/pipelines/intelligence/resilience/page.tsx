"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { ResilienceRiskWorkbench } from "@/components/dashboard/discovery-workbenches"
import { IntelligenceWorkspaceHeader } from "@/components/dashboard/intelligence-subnav"
import { parseFleetQuery } from "@/lib/fleet-query"

export default function IntelligenceResiliencePage() {
  return (
    <Suspense fallback={<div className="px-[22px] py-[18px]"><div className="h-64 animate-pulse bg-inset" /></div>}>
      <IntelligenceResilienceContent />
    </Suspense>
  )
}

function IntelligenceResilienceContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : "production"
  const project = query.projects.length === 1 ? query.projects[0].name : "commerce"
  return (
    <div>
      <IntelligenceWorkspaceHeader title="Emerging resilience risks" activeTab="resilience" />
      <div className="px-[22px] pt-[18px] pb-8">
        <ResilienceRiskWorkbench namespace={namespace} project={project} />
      </div>
    </div>
  )
}
