"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { LivingSystemAtlasWorkbench } from "@/components/dashboard/living-system-atlas-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageLoading } from "@/components/line/page-head"

export default function IntelligenceAtlasPage() {
  return (
    <Suspense fallback={<PageLoading title="What talks to what">Reading the map</PageLoading>}>
      <IntelligenceAtlasContent />
    </Suspense>
  )
}

function IntelligenceAtlasContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""
  return <LivingSystemAtlasWorkbench namespace={namespace} project={project} />
}
