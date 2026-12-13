"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { AgentOpsSupervisionWorkbench } from "@/components/dashboard/agent-ops-supervision-workbench"
import { IntelligenceWorkspaceHeader } from "@/components/dashboard/intelligence-subnav"
import { parseFleetQuery } from "@/lib/fleet-query"

export default function IntelligenceAgentOpsPage() {
  return (
    <Suspense fallback={<div className="px-[22px] py-[18px]"><div className="h-64 animate-pulse bg-inset" /></div>}>
      <IntelligenceAgentOpsContent />
    </Suspense>
  )
}

function IntelligenceAgentOpsContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : "production"
  const project = query.projects.length === 1 ? query.projects[0].name : "commerce"
  return (
    <div>
      <IntelligenceWorkspaceHeader title="Agent operations" activeTab="agents" />
      <div className="px-[22px] pt-[18px] pb-8">
        <AgentOpsSupervisionWorkbench namespace={namespace} project={project} />
      </div>
    </div>
  )
}
