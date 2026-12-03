import { Suspense } from "react"

import { WorkloadsView } from "./workloads-view"

export const metadata = { title: "Workloads" }

export default function WorkloadsPage() {
  return <Suspense fallback={<p className="p-5" role="status">Loading workloads…</p>}><WorkloadsView /></Suspense>
}
