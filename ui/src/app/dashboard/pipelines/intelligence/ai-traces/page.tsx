"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { AIWorkloadTraceWorkbench } from "@/components/dashboard/ai-trace-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageLoading } from "@/components/line/page-head"

export default function IntelligenceAITracesPage() {
  return (
    <Suspense fallback={<PageLoading title="AI traces">Reading the AI traces</PageLoading>}>
      <IntelligenceAITracesContent />
    </Suspense>
  )
}

function IntelligenceAITracesContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""
  return <AIWorkloadTraceWorkbench namespace={namespace} project={project} />
}
