import { Suspense } from "react"

import { WorkloadsView } from "./workloads-view"
import { PageLoading } from "@/components/line/page-head"

export const metadata = { title: "Workloads" }

export default function WorkloadsPage() {
  return <Suspense fallback={<PageLoading title="Workloads">Reading workloads</PageLoading>}><WorkloadsView /></Suspense>
}
