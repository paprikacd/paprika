"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { RecoveryRehearsalWorkbench } from "@/components/dashboard/recovery-rehearsal-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageBody, PageHead, PageLoading } from "@/components/line/page-head"

export default function IntelligenceRecoveryPage() {
  return (
    <Suspense fallback={<PageLoading title="Recovery">Loading</PageLoading>}>
      <IntelligenceRecoveryContent />
    </Suspense>
  )
}

function IntelligenceRecoveryContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""
  return (
    <div>
      <PageHead
        title="Recovery"
        say="Ways out of an incident, tried before you use one."
      />
      <PageBody>
        <RecoveryRehearsalWorkbench namespace={namespace} project={project} />
      </PageBody>
    </div>
  )
}
