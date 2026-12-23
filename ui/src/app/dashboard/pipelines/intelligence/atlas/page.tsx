"use client"

import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { LivingSystemAtlasWorkbench } from "@/components/dashboard/living-system-atlas-workbench"
import { parseFleetQuery } from "@/lib/fleet-query"
import { PageBody, PageHead, PageLoading } from "@/components/line/page-head"

export default function IntelligenceAtlasPage() {
  return (
    <Suspense fallback={<PageLoading title="Atlas">Loading</PageLoading>}>
      <IntelligenceAtlasContent />
    </Suspense>
  )
}

function IntelligenceAtlasContent() {
  const query = parseFleetQuery(useSearchParams().toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : ""
  const project = query.projects.length === 1 ? query.projects[0].name : ""
  return (
    <div>
      <PageHead
        title="Atlas"
        say="What talks to what, and what each part last told Paprika."
      />
      <PageBody>
        <LivingSystemAtlasWorkbench namespace={namespace} project={project} />
      </PageBody>
    </div>
  )
}
