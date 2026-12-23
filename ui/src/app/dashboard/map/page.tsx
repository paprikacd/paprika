import type { Metadata } from "next"
import { Suspense } from "react"

import { FleetMapView } from "@/app/dashboard/map/fleet-map-view"
import { PageLoading } from "@/components/line/page-head"

export const metadata: Metadata = {
  title: "Fleet map",
}

export default function FleetMapPage() {
  return (
    <Suspense fallback={<PageLoading title="Fleet map">Reading the fleet map</PageLoading>}>
      <FleetMapView />
    </Suspense>
  )
}
