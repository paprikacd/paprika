"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { AgentTaskWorkbench } from "@/components/dashboard/agent-task-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageBody, PageHead, PageLoading } from "@/components/line/page-head"

export default function PipelineAgentsPage() {
  return (
    <Suspense
      fallback={
        <PageLoading title="Agents">Loading</PageLoading>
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

  return (
    <div>
      <PageHead
        title="Agents"
        say="Agents that work inside a run, each with a limit on time, money and tools."
      />
      <PageBody>
        <AgentTaskWorkbench namespace={namespace} project={project} />
      </PageBody>
    </div>
  )
}
