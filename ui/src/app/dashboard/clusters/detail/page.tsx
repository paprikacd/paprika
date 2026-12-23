import { Suspense } from "react"

import { PageLoading } from "@/components/line/page-head"

import { ClusterDetailView } from "./cluster-detail-view"

export const metadata = {
  title: "Cluster",
}

/**
 * `?namespace=` and `?name=` identify the record, so the view is a client
 * component behind a Suspense boundary — the static export has no request to
 * read them from.
 */
export default function ClusterDetailPage() {
  return (
    <Suspense fallback={<PageLoading title="Cluster">Reading the cluster</PageLoading>}>
      <ClusterDetailView />
    </Suspense>
  )
}
