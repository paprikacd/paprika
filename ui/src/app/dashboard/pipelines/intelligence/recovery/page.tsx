"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { RecoveryRehearsalWorkbench } from "@/components/dashboard/recovery-rehearsal-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageLoading } from "@/components/line/page-head"

export default function IntelligenceRecoveryPage() {
  return (
    <Suspense fallback={<PageLoading title="Ways out">Reading the ways out</PageLoading>}>
      <IntelligenceRecoveryContent />
    </Suspense>
  )
}

function IntelligenceRecoveryContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""
  return <RecoveryRehearsalWorkbench namespace={namespace} project={project} />
}
