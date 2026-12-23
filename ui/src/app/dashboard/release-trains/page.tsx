import { Suspense } from "react"

import { ReleaseTrainPlanWorkbench } from "@/components/dashboard/release-train-plan"
import { PageLoading } from "@/components/line/page-head"

export const metadata = {
  title: "Release trains",
}

export default function ReleaseTrainsPage() {
  return (
    <Suspense fallback={<PageLoading title="Release trains">Reading release plans</PageLoading>}>
      <ReleaseTrainPlanWorkbench />
    </Suspense>
  )
}
