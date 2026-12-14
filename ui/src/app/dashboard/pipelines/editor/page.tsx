"use client"

import Link from "next/link"
import { useSearchParams } from "next/navigation"
import { Suspense } from "react"

import { PipelineYAMLEditor } from "@/components/dashboard/pipeline-yaml-editor"

export default function PipelineEditorPage() {
  return (
    <Suspense
      fallback={
        <div className="px-[22px] py-[18px]">
          <div className="h-96 animate-pulse bg-inset" />
        </div>
      }
    >
      <PipelineEditorView />
    </Suspense>
  )
}

function PipelineEditorView() {
  const searchParams = useSearchParams()
  const namespace = searchParams.get("namespace") ?? ""
  const name = searchParams.get("name") ?? ""
  const cloneMode = searchParams.get("clone") === "1"

  return (
    <div>
      <div className="border-b border-rule bg-card px-[22px] pt-4">
        <p className="font-mono text-kicker tracking-[0.14em] text-steel-600 uppercase">
          Delivery
        </p>
        <h1 className="mt-1 font-cond text-title leading-none font-semibold tracking-[0.01em]">
          Pipeline YAML Editor
        </h1>
        <nav aria-label="Pipeline workspace views" className="mt-3 flex flex-wrap gap-1">
          <Link
            href="/dashboard/pipelines/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            Pipelines
          </Link>
          <Link
            href="/dashboard/pipelines/editor/"
            aria-current="page"
            className="border-b-2 border-primary px-3 py-1.5 font-mono text-meta font-semibold tracking-[0.06em] text-foreground uppercase"
          >
            YAML Editor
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
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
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
        <PipelineYAMLEditor
          initialNamespace={namespace}
          initialName={name}
          cloneMode={cloneMode}
        />
      </div>
    </div>
  )
}
