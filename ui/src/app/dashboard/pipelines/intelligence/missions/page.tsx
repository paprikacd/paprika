"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { MissionDashboardWorkbench } from "@/components/dashboard/discovery-workbenches"
import { IntelligenceWorkspaceHeader } from "@/components/dashboard/intelligence-subnav"
import { parseFleetQuery } from "@/lib/fleet-query"

export default function IntelligenceMissionsPage() {
  return (
    <Suspense fallback={<div className="px-[22px] py-[18px]"><div className="h-64 animate-pulse bg-inset" /></div>}>
      <IntelligenceMissionsContent />
    </Suspense>
  )
}

function IntelligenceMissionsContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : "production"
  const project = query.projects.length === 1 ? query.projects[0].name : "commerce"
  return (
    <div>
      <IntelligenceWorkspaceHeader title="Adaptive mission dashboards" activeTab="missions" />
      <div className="px-[22px] pt-[18px] pb-8">
        <MissionDashboardWorkbench namespace={namespace} project={project} />
      </div>
    </div>
  )
}
