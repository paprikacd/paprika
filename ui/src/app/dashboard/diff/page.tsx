import { Suspense } from "react"

import { SyncDiffWorkbench } from "@/components/dashboard/sync-diff-workbench"
import { PageLoading } from "@/components/line/page-head"

export const metadata = {
  title: "Sync & diff",
}

export default function DiffPage() {
  return (
    <Suspense fallback={<PageLoading title="What differs from Git">Reading what differs from Git</PageLoading>}>
      <SyncDiffWorkbench />
    </Suspense>
  )
}
