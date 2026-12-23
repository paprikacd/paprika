"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { WorkflowRunsPanel } from "@/components/dashboard/workflow-runs-panel"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageBody, PageHead, PageLoading } from "@/components/line/page-head"

export default function PipelineRunsPage() {
  return (
    <Suspense
      fallback={
        <PageLoading title="Runs">Loading</PageLoading>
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

  return (
    <div>
      <PageHead
        title="Runs"
        say="Workflow runs that can wait for hours and pick up where they stopped."
      />
      <PageBody>
        <WorkflowRunsPanel namespace={namespace} project={project} />
      </PageBody>
    </div>
  )
}
