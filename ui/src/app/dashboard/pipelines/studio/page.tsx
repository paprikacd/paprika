"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { WorkflowStudio } from "@/components/dashboard/workflow-studio"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageBody, PageHead, PageLoading } from "@/components/line/page-head"

export default function PipelineStudioPage() {
  return (
    <Suspense
      fallback={
        <PageLoading title="Studio">Loading</PageLoading>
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

  return (
    <div>
      <PageHead
        title="Studio"
        say="Draw a workflow, check it, and publish it."
      />
      <PageBody>
        <WorkflowStudio namespace={namespace} project={project} />
      </PageBody>
    </div>
  )
}
