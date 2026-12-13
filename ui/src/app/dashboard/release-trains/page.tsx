import { Suspense } from "react"

import { ReleaseTrainPlanWorkbench } from "@/components/dashboard/release-train-plan"

export const metadata = {
  title: "Release trains",
}

export default function ReleaseTrainsPage() {
  return (
    <Suspense fallback={<ReleaseTrainsFallback />}>
      <ReleaseTrainPlanWorkbench />
    </Suspense>
  )
}

function ReleaseTrainsFallback() {
  return (
    <div aria-busy="true" className="flex min-w-0 flex-col">
      <div className="border-b border-rule bg-card px-5 py-4">
        <p className="font-mono text-kicker tracking-[0.2em] text-steel-600 uppercase">
          Release planning
        </p>
        <h1 className="mt-1 font-cond text-title leading-none font-semibold tracking-[0.01em]">
          Release train plans
        </h1>
      </div>
      <p role="status" className="px-5 py-6 text-note text-neutral-700">
        Loading version-set plans…
      </p>
    </div>
  )
}
