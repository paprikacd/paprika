import { Suspense } from "react"

import { PageLoading } from "@/components/line/page-head"
import { ProvidersView } from "./providers-view"

export const metadata = { title: "Compare providers" }

export default function ProvidersPage() {
  return <Suspense fallback={<PageLoading title="Compare providers">Reading machines</PageLoading>}><ProvidersView /></Suspense>
}
