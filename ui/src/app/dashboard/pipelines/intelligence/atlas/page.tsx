"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { IntelligenceWorkspaceHeader } from "@/components/dashboard/intelligence-subnav"
import { LivingSystemAtlasWorkbench } from "@/components/dashboard/living-system-atlas-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"

export default function IntelligenceAtlasPage() {
  return (
    <Suspense fallback={<div className="px-[22px] py-[18px]"><div className="h-64 animate-pulse bg-inset" /></div>}>
      <IntelligenceAtlasContent />
    </Suspense>
  )
}

function IntelligenceAtlasContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : "production"
  const project = query.projects.length === 1 ? query.projects[0].name : "commerce"
  return (
    <div>
      <IntelligenceWorkspaceHeader title="Living system atlas" activeTab="atlas" />
      <div className="px-[22px] pt-[18px] pb-8">
        <LivingSystemAtlasWorkbench namespace={namespace} project={project} />
      </div>
    </div>
  )
}
