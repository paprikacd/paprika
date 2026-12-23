import type { Metadata } from "next"
import { Suspense } from "react"

import { ClustersView } from "@/app/dashboard/clusters/clusters-view"
import { PageLoading } from "@/components/line/page-head"

export const metadata: Metadata = {
  title: "Clusters",
}

export default function ClustersPage() {
  return (
    <Suspense fallback={<PageLoading title="Clusters">Reading clusters</PageLoading>}>
      <ClustersView />
    </Suspense>
  )
}
