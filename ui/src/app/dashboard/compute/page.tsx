import { Suspense } from "react"
import { ComputeView } from "./compute-view"
import { PageLoading } from "@/components/line/page-head"

export const metadata = { title: "Compute" }

export default function ComputePage() {
  return <Suspense fallback={<PageLoading title="Compute">Reading machines</PageLoading>}><ComputeView /></Suspense>
}
