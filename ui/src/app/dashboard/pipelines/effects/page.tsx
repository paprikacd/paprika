"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { EffectReconciliationPanel } from "@/components/dashboard/effect-reconciliation-panel"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageLoading } from "@/components/line/page-head"

export default function PipelineEffectsPage() {
  return (
    <Suspense
      fallback={
        <PageLoading title="Effects">Reading the effects</PageLoading>
      }
    >
      <PipelineEffectsContent />
    </Suspense>
  )
}

function PipelineEffectsContent() {
  const searchParams = useSearchParams()
  const query = parseFleetQuery(searchParams.toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : "paprika-system"
  const project = query.projects.length === 1 ? query.projects[0].name : "default"

  return <EffectReconciliationPanel namespace={namespace} project={project} />
}
