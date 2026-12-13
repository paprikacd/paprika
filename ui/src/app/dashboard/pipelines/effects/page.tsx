"use client"

import Link from "next/link"
import { Suspense } from "react"
import { useSearchParams } from "next/navigation"

import { EffectReconciliationPanel } from "@/components/dashboard/effect-reconciliation-panel"
import { parseFleetQuery } from "@/lib/fleet-query"

export default function PipelineEffectsPage() {
  return (
    <Suspense
      fallback={
        <div className="px-[22px] py-[18px]">
          <div className="h-64 animate-pulse bg-inset" />
        </div>
      }
    >
      <PipelineEffectsContent />
    </Suspense>
  )
}

function PipelineEffectsContent() {
  const searchParams = useSearchParams()
  const query = parseFleetQuery(searchParams.toString()).state
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : "paprika-system"
  const project = query.projects.length === 1 ? query.projects[0].name : "default"

  return (
    <div>
      <div className="border-b border-rule bg-card px-[22px] pt-4">
        <p className="font-mono text-kicker tracking-[0.14em] text-steel-600 uppercase">
          Delivery · Workflows
        </p>
        <h1 className="mt-1 font-cond text-title leading-none font-semibold tracking-[0.01em]">
          Effect dispatch &amp; reconciliation
        </h1>
        <nav aria-label="Pipeline workspace views" className="mt-3 flex flex-wrap gap-1">
          <Link
            href="/dashboard/pipelines/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            Pipelines
          </Link>
          <Link
            href="/dashboard/pipelines/studio/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            Studio
          </Link>
          <Link
            href="/dashboard/pipelines/actions/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            Actions
          </Link>
          <Link
            href="/dashboard/pipelines/runs/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            Runs
          </Link>
          <Link
            href="/dashboard/pipelines/effects/"
            aria-current="page"
            className="border-b-2 border-primary px-3 py-1.5 font-mono text-meta font-semibold tracking-[0.06em] text-foreground uppercase"
          >
            Effects
          </Link>
          <Link
            href="/dashboard/pipelines/agents/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            Agents
          </Link>
          <Link
            href="/dashboard/pipelines/intelligence/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            Intelligence
          </Link>
        </nav>
      </div>

      <div className="px-[22px] pt-[18px] pb-8">
        <EffectReconciliationPanel namespace={namespace} project={project} />
      </div>
    </div>
  )
}
