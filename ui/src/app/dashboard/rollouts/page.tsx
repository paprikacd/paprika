import { Suspense } from "react"

import { PageLoading } from "@/components/line/page-head"

import { RolloutsView } from "./rollouts-view"

export const metadata = {
  title: "Rollouts",
}

/**
 * The view reads scope from the query string, so it sits behind a Suspense
 * boundary: with `output: "export"` the shell is prerendered and only this
 * subtree waits for the URL.
 */
export default function RolloutsPage() {
  return (
    <Suspense fallback={<PageLoading title="Rollouts">Loading rollouts</PageLoading>}>
      <RolloutsView />
    </Suspense>
  )
}
