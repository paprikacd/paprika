"use client"

import { useSearchParams } from "next/navigation"
import { Suspense } from "react"

import { PipelineYAMLEditor } from "@/components/dashboard/pipeline-yaml-editor"
import { PageLoading } from "@/components/line/page-head"

export default function PipelineEditorPage() {
  return (
    <Suspense
      fallback={
        <PageLoading title="Pipeline">Reading the pipeline</PageLoading>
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
    <PipelineYAMLEditor
      initialNamespace={namespace}
      initialName={name}
      cloneMode={cloneMode}
    />
  )
}
