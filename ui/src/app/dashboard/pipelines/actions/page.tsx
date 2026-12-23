"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { ActionWorkbench } from "@/components/dashboard/action-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageLoading } from "@/components/line/page-head"

export default function PipelineActionsPage() {
  return (
    <Suspense
      fallback={
        <PageLoading title="Actions">Reading the actions</PageLoading>
      }
    >
      <PipelineActionsContent />
    </Suspense>
  )
}

function PipelineActionsContent() {
  const searchParams = useSearchParams()
  const query = parseFleetQuery(searchParams.toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : "paprika-system"
  const project = query.projects.length === 1 ? query.projects[0].name : "default"

  return <ActionWorkbench namespace={namespace} project={project} />
}
