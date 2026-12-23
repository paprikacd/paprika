"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { AIWorkloadTraceWorkbench } from "@/components/dashboard/discovery-workbenches"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageBody, PageHead, PageLoading } from "@/components/line/page-head"

export default function IntelligenceAITracesPage() {
  return (
    <Suspense fallback={<PageLoading title="AI traces">Loading</PageLoading>}>
      <IntelligenceAITracesContent />
    </Suspense>
  )
}

function IntelligenceAITracesContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""
  return (
    <div>
      <PageHead
        title="AI traces"
        say="Each model call: what was asked, what came back, and how long it took."
      />
      <PageBody>
        <AIWorkloadTraceWorkbench namespace={namespace} project={project} />
      </PageBody>
    </div>
  )
}
