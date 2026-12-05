import { Suspense } from "react"
import { ComputeView } from "./compute-view"

export const metadata = { title: "Compute" }

export default function ComputePage() {
  return <Suspense fallback={<p role="status" className="p-5">Loading compute inventory…</p>}><ComputeView /></Suspense>
}
