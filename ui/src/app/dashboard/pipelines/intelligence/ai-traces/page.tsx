"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { AIWorkloadTraceWorkbench } from "@/components/dashboard/discovery-workbenches"
import { IntelligenceWorkspaceHeader } from "@/components/dashboard/intelligence-subnav"
import { parseFleetQuery } from "@/lib/fleet-query"

export default function IntelligenceAITracesPage() {
  return (
    <Suspense fallback={<div className="px-[22px] py-[18px]"><div className="h-64 animate-pulse bg-inset" /></div>}>
      <IntelligenceAITracesContent />
    </Suspense>
  )
}

function IntelligenceAITracesContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : "production"
  const project = query.projects.length === 1 ? query.projects[0].name : "ai-apps"
  return (
    <div>
      <IntelligenceWorkspaceHeader title="AI workload tracing" activeTab="ai-traces" />
      <div className="px-[22px] pt-[18px] pb-8">
        <AIWorkloadTraceWorkbench namespace={namespace} project={project} />
      </div>
    </div>
  )
}
