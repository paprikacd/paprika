import { Suspense } from "react"

import { PageLoading } from "@/components/line/page-head"
import { SandboxesView } from "./sandboxes-view"

export const metadata = { title: "Sandbox machines" }

export default function SandboxesPage() {
  return <Suspense fallback={<PageLoading title="Sandbox machines">Reading machines</PageLoading>}><SandboxesView /></Suspense>
}
