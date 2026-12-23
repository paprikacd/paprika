import type { Metadata } from "next"
import { Suspense } from "react"

import { RepositoriesView } from "@/app/dashboard/repositories/repositories-view"
import { PageLoading } from "@/components/line/page-head"

export const metadata: Metadata = {
  title: "Repositories",
}

export default function RepositoriesPage() {
  return (
    <Suspense fallback={<PageLoading title="Repositories">Reading sources</PageLoading>}>
      <RepositoriesView />
    </Suspense>
  )
}
