import type { Metadata } from "next"
import { Suspense } from "react"

import { StreamView } from "./stream-view"

export const metadata: Metadata = {
  title: "Stream",
}

export default function StreamPage() {
  return (
    <Suspense>
      <StreamView />
    </Suspense>
  )
}
