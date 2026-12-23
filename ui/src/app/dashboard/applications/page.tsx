import { Suspense } from "react"

import { FleetView } from "@/components/fleet/fleet-view"
import { PageLoading } from "@/components/line/page-head"

export default function ApplicationsPage() {
  return (
    <Suspense fallback={<PageLoading title="Applications">Reading the fleet</PageLoading>}>
      <FleetView />
    </Suspense>
  )
}
