"use client"

import { useSearchParams } from "next/navigation"
import { Suspense } from "react"

import { PipelineYAMLEditor } from "@/components/dashboard/pipeline-yaml-editor"
import { PageBody, PageHead, PageLoading } from "@/components/line/page-head"

export default function PipelineEditorPage() {
  return (
    <Suspense
      fallback={
        <PageLoading title="YAML editor">Loading</PageLoading>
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
      <PageHead
        title="YAML editor"
        say="Write a pipeline by hand. It is checked before it is saved."
      />
      <PageBody>
        <PipelineYAMLEditor
          initialNamespace={namespace}
          initialName={name}
          cloneMode={cloneMode}
        />
      </PageBody>
    </div>
  )
}
