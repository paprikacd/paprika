"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { AgentOpsSupervisionWorkbench } from "@/components/dashboard/agent-ops-supervision-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageLoading } from "@/components/line/page-head"

export default function IntelligenceAgentOpsPage() {
  return (
    <Suspense fallback={<PageLoading title="Agents">Reading the agents</PageLoading>}>
      <IntelligenceAgentOpsContent />
    </Suspense>
  )
}

function IntelligenceAgentOpsContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""
  return <AgentOpsSupervisionWorkbench namespace={namespace} project={project} />
}
