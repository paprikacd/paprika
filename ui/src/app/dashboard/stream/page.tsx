import type { Metadata } from "next"
import { Suspense } from "react"

import { StreamView } from "./stream-view"
import { PageLoading } from "@/components/line/page-head"

export const metadata: Metadata = {
  title: "Stream",
}

export default function StreamPage() {
  return (
    <Suspense fallback={<PageLoading title="Stream">Opening the stream</PageLoading>}>
      <StreamView />
    </Suspense>
  )
}
