import type { Metadata } from "next"
import { Suspense } from "react"

import { ObservabilityView } from "@/app/dashboard/observability/observability-view"
import { PageLoading } from "@/components/line/page-head"

export const metadata: Metadata = {
  title: "Observability",
  description:
    "Observability providers known to this server and MCP tool usage reported by the observability gateway.",
}

export default function ObservabilityPage() {
  return (
    <Suspense fallback={<PageLoading title="Observability">Reading providers</PageLoading>}>
      <ObservabilityView />
    </Suspense>
  )
}
