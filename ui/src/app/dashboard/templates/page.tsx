import type { Metadata } from "next"
import { Suspense } from "react"

import { TemplatesView } from "@/app/dashboard/templates/templates-view"
import { PageLoading } from "@/components/line/page-head"

export const metadata: Metadata = {
  title: "Templates",
}

export default function TemplatesPage() {
  return (
    <Suspense fallback={<PageLoading title="Templates">Reading templates</PageLoading>}>
      <TemplatesView />
    </Suspense>
  )
}
