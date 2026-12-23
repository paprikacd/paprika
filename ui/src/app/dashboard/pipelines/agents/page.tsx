"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { AgentTaskWorkbench } from "@/components/dashboard/agent-task-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageLoading } from "@/components/line/page-head"

export default function PipelineAgentsPage() {
  return (
    <Suspense
      fallback={
        <PageLoading title="Agents">Reading the agents</PageLoading>
      }
    >
      <PipelineAgentsContent />
    </Suspense>
  )
}

function PipelineAgentsContent() {
  const searchParams = useSearchParams()
  const query = parseFleetQuery(searchParams.toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : "paprika-system"
  const project = query.projects.length === 1 ? query.projects[0].name : "default"

  return <AgentTaskWorkbench namespace={namespace} project={project} />
}
