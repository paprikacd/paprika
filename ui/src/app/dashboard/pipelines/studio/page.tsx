"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { WorkflowStudio } from "@/components/dashboard/workflow-studio"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageLoading } from "@/components/line/page-head"

export default function PipelineStudioPage() {
  return (
    <Suspense
      fallback={
        <PageLoading title="Studio">Reading the workflows</PageLoading>
      }
    >
      <PipelineStudioContent />
    </Suspense>
  )
}

function PipelineStudioContent() {
  const searchParams = useSearchParams()
  const query = parseFleetQuery(searchParams.toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : "paprika-system"
  const project = query.projects.length === 1 ? query.projects[0].name : "default"

  return <WorkflowStudio namespace={namespace} project={project} />
}
