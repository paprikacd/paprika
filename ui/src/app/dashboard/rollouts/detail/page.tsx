import { Suspense } from "react"

import { PageLoading } from "@/components/line/page-head"

import { RolloutDetailView } from "./rollout-detail-view"

export const metadata = {
  title: "Rollout",
}

/**
 * `?namespace=` and `?name=` identify the record, so the view is a client
 * component behind a Suspense boundary — the static export has no request to
 * read them from.
 */
export default function RolloutDetailPage() {
  return (
    <Suspense fallback={<PageLoading title="Rollout">Loading rollout</PageLoading>}>
      <RolloutDetailView />
    </Suspense>
  )
}
