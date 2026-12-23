"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { AgentOpsSupervisionWorkbench } from "@/components/dashboard/agent-ops-supervision-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageBody, PageHead, PageLoading } from "@/components/line/page-head"

export default function IntelligenceAgentOpsPage() {
  return (
    <Suspense fallback={<PageLoading title="Agents">Loading</PageLoading>}>
      <IntelligenceAgentOpsContent />
    </Suspense>
  )
}

function IntelligenceAgentOpsContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""
  return (
    <div>
      <PageHead
        title="Agents"
        say="What your agents did, what it cost, and where they stopped."
      />
      <PageBody>
        <AgentOpsSupervisionWorkbench namespace={namespace} project={project} />
      </PageBody>
    </div>
  )
}
