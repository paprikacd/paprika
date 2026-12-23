"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { WorkflowRunsPanel } from "@/components/dashboard/workflow-runs-panel"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageLoading } from "@/components/line/page-head"

export default function PipelineRunsPage() {
  return (
    <Suspense
      fallback={
        <PageLoading title="Runs">Reading the runs</PageLoading>
      }
    >
      <PipelineRunsContent />
    </Suspense>
  )
}

function PipelineRunsContent() {
  const searchParams = useSearchParams()
  const query = parseFleetQuery(searchParams.toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : "paprika-system"
  const project = query.projects.length === 1 ? query.projects[0].name : "default"

  return <WorkflowRunsPanel namespace={namespace} project={project} />
}
