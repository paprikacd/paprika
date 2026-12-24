"use client"

import Link from "next/link"
import { useCallback, useEffect, useMemo, useState } from "react"

import type {
  ApplyPipelineYAMLResponse,
  ValidatePipelineYAMLResponse,
} from "@/gen/paprika/v1/api_pb"
import { pipelineApi } from "@/app/dashboard/pipelines/pipeline-data"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { cn } from "@/lib/utils"

import { FIELD, Labelled, Notice } from "./page-bits"
import { PipelineYamlSource } from "./pipeline-yaml-source"

export const STARTER_PIPELINE_YAML = `apiVersion: pipelines.paprika.io/v1alpha1
kind: Pipeline
metadata:
  name: build-and-verify
  namespace: default
spec:
  maxParallel: 2
  steps:
    - name: checkout
      image: alpine/git:2.47
      script: |
        git status --short
    - name: lint
      image: golang:1.25
      depends:
        - checkout
      script: |
        go vet ./...
    - name: test
      image: golang:1.25
      depends:
        - checkout
      script: |
        go test ./...
    - name: package
      image: alpine:3.20
      depends:
        - lint
        - test
      script: |
        echo "packaged artifact"
      outputs:
        - name: release-notes
          path: configmap://build-and-verify-notes/summary.txt
`

export function rewriteClonedPipelineName(yaml: string, originalName: string, suffix: string): string {
  const safeBase = originalName.replace(/[^a-z0-9-]/gi, "-").toLowerCase().slice(0, 48)
  const nextName = `${safeBase}-${suffix}`
  const pattern = new RegExp(`(^\\s*name:\\s*)${originalName.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}(\\s*$)`, "m")
  if (pattern.test(yaml)) {
    return yaml.replace(pattern, `$1${nextName}$2`)
  }
  return yaml
}

export interface PipelineYAMLEditorProps {
  initialNamespace?: string
  initialName?: string
  cloneMode?: boolean
}

export function PipelineYAMLEditor({
  initialNamespace = "",
  initialName = "",
  cloneMode = false,
}: PipelineYAMLEditorProps) {
  const [namespace, setNamespace] = useState(initialNamespace || "default")
  const [project, setProject] = useState("default")
  const [yaml, setYaml] = useState(initialName ? "" : STARTER_PIPELINE_YAML)
  const targetLoadKey = initialNamespace && initialName ? `${initialNamespace}/${initialName}/${cloneMode ? "1" : "0"}` : ""
  const [loadedKey, setLoadedKey] = useState<string>(targetLoadKey ? "" : targetLoadKey)
  const loadingInitial = Boolean(targetLoadKey) && loadedKey !== targetLoadKey
  const [clonedBanner, setClonedBanner] = useState<string | null>(null)
  const [validation, setValidation] = useState<ValidatePipelineYAMLResponse | null>(null)
  const [dryRunResult, setDryRunResult] = useState<ApplyPipelineYAMLResponse | null>(null)
  const [dryRunYamlSnapshot, setDryRunYamlSnapshot] = useState<string>("")
  const [appliedResult, setAppliedResult] = useState<ApplyPipelineYAMLResponse | null>(null)
  const [validating, setValidating] = useState(false)
  const [previewing, setPreviewing] = useState(false)
  const [applying, setApplying] = useState(false)
  const [rpcError, setRpcError] = useState<string | null>(null)

  useEffect(() => {
    if (!targetLoadKey || !initialNamespace || !initialName) return
    let active = true
    pipelineApi()
      .validatePipelineYAML({
        namespace: initialNamespace,
        loadPipelineName: initialName,
      })
      .then((res) => {
        if (!active) return
        let loadedYaml = res.normalizedYaml || STARTER_PIPELINE_YAML
        if (cloneMode) {
          const suffix = `rerun-${Date.now().toString(36).slice(-5)}`
          loadedYaml = rewriteClonedPipelineName(loadedYaml, initialName, suffix)
          setClonedBanner(
            `This is a copy of ${initialNamespace}/${initialName}. Look at its name, then compare it with what is live.`
          )
        }
        setRpcError(null)
        setNamespace(res.pipelineNamespace || initialNamespace)
        setYaml(loadedYaml)
        setValidation(res)
      })
      .catch((err) => {
        if (!active) return
        setRpcError(err instanceof Error ? err.message : "The pipeline could not be read")
        setYaml(STARTER_PIPELINE_YAML)
      })
      .finally(() => {
        if (active) setLoadedKey(targetLoadKey)
      })
    return () => {
      active = false
    }
  }, [targetLoadKey, initialNamespace, initialName, cloneMode])

  const handleYamlChange = (next: string) => {
    setYaml(next)
    setAppliedResult(null)
  }

  const handleValidate = useCallback(async () => {
    setValidating(true)
    setRpcError(null)
    setAppliedResult(null)
    try {
      const res = await pipelineApi().validatePipelineYAML({
        namespace: namespace.trim(),
        yaml,
      })
      setValidation(res)
    } catch (err) {
      setRpcError(err instanceof Error ? err.message : "It could not be checked")
    } finally {
      setValidating(false)
    }
  }, [namespace, yaml])

  const handleDryRun = useCallback(async () => {
    setPreviewing(true)
    setRpcError(null)
    setAppliedResult(null)
    try {
      const res = await pipelineApi().applyPipelineYAML({
        namespace: namespace.trim(),
        project: project.trim() || "default",
        yaml,
        confirm: false,
      })
      setDryRunResult(res)
      setDryRunYamlSnapshot(yaml)
      if (res.validation) {
        setValidation(res.validation)
      }
    } catch (err) {
      setRpcError(err instanceof Error ? err.message : "It could not be compared")
    } finally {
      setPreviewing(false)
    }
  }, [namespace, project, yaml])

  const handleConfirmApply = useCallback(async () => {
    setApplying(true)
    setRpcError(null)
    try {
      const res = await pipelineApi().applyPipelineYAML({
        namespace: namespace.trim(),
        project: project.trim() || "default",
        yaml,
        confirm: true,
      })
      setAppliedResult(res)
      setDryRunResult(res)
      setDryRunYamlSnapshot(yaml)
      if (res.validation) {
        setValidation(res.validation)
      }
    } catch (err) {
      setRpcError(err instanceof Error ? err.message : "It was not applied")
    } finally {
      setApplying(false)
    }
  }, [namespace, project, yaml])

  const handleResetStarter = () => {
    setYaml(STARTER_PIPELINE_YAML)
    setNamespace("default")
    setClonedBanner(null)
    setValidation(null)
    setDryRunResult(null)
    setDryRunYamlSnapshot("")
    setAppliedResult(null)
    setRpcError(null)
  }

  const dryRunMatchesCurrentYaml =
    dryRunResult !== null &&
    dryRunYamlSnapshot === yaml &&
    Boolean(dryRunResult.validation?.valid) &&
    dryRunResult.action !== "unchanged"

  const lineCount = useMemo(() => (yaml ? yaml.split("\n").length : 0), [yaml])
  const diffLines = useMemo(
    () => (dryRunResult?.diff ? dryRunResult.diff.split("\n") : []),
    [dryRunResult]
  )

  const appliedPipeline = appliedResult?.applied ? appliedResult.pipeline : null
  const detailHref = appliedPipeline
    ? `/dashboard/pipelines/detail/?namespace=${encodeURIComponent(appliedPipeline.namespace)}&name=${encodeURIComponent(appliedPipeline.name)}`
    : null

  const title = !initialName ? "New pipeline" : cloneMode ? "Copy the pipeline" : "Edit the pipeline"
  const pipelineHref = `/dashboard/pipelines/detail/?namespace=${encodeURIComponent(initialNamespace)}&name=${encodeURIComponent(initialName)}`
  const crumbs = initialName ? [{ label: initialName, href: pipelineHref }, { label: title }] : []
  const added = diffLines.filter((line) => /^\+(?!\+\+)/.test(line)).length
  const removed = diffLines.filter((line) => /^-(?!--)/.test(line)).length

  if (loadingInitial) {
    return (
      <>
        <PageHead title={title} crumbs={crumbs} line={false} />
        <LineState kind="loading" title={`Reading ${initialName}`} className="mt-6" />
      </>
    )
  }

  return (
    <div>
      <PageHead
        title={title}
        crumbs={crumbs}
        say={`${initialName ? `${initialName} in ${initialNamespace}. ` : ""}Type on the left, and the line beside it follows. Nothing is saved until you apply it.`}
        line={false}
        actions={
          <>
            <Link href="/dashboard/pipelines/studio/" className={consoleButtonClass("quiet")}>
              Draw it in Studio
            </Link>
            {initialName ? (
              <Link href={pipelineHref} className={consoleButtonClass("quiet")}>
                Open the pipeline
              </Link>
            ) : null}
            <ConsoleButton onClick={handleResetStarter}>Load the starter</ConsoleButton>
          </>
        }
      />

      {clonedBanner ? (
        <Notice tone="good" className="pt-3">
          {clonedBanner}
        </Notice>
      ) : null}
      {rpcError ? (
        <Notice tone="fail" className="pt-3">
          {rpcError}
        </Notice>
      ) : null}
      {appliedPipeline && detailHref ? (
        <Notice tone="good" className="flex flex-wrap items-center gap-x-4 gap-y-2 pt-3">
          <span className="font-medium">
            {appliedPipeline.namespace}/{appliedPipeline.name} is{" "}
            {appliedResult?.action === "create" ? "created" : "updated"}.
          </span>
          <Link href={detailHref} className={consoleButtonClass()}>
            Open the pipeline
          </Link>
        </Notice>
      ) : null}

      <div className="mt-5 grid items-start gap-x-7 gap-y-8 xl:grid-cols-[minmax(0,1fr)_288px]">
        <PipelineYamlSource value={yaml} onChange={handleYamlChange} />

        <div className="grid min-w-0 gap-7">
          <Section
            title={
              validation && validation.waves.length > 0
                ? `${validation.waves.length} ${validation.waves.length === 1 ? "wave" : "waves"}`
                : "Does it fit"
            }
            actions={
              validation ? (
                <StatusPill
                  tone={validation.valid ? "healthy" : "failed"}
                  label={validation.valid ? "Checked" : "Needs a fix"}
                />
              ) : (
                <StatusPill tone="pending" label="Not checked yet" />
              )
            }
          >
            <p className="text-note text-(--text-secondary)">
              {validation
                ? `${validation.waves.reduce((sum, wave) => sum + wave.stepNames.length, 0)} steps, ${validation.maxParallel || 1} at once at most. ${lineCount} lines.`
                : `${lineCount} lines. Checking looks at every field and at the order of the steps.`}
            </p>
            {validation && validation.issues.length > 0 ? (
              <ul aria-label="What to fix">
                {validation.issues.map((issue, index) => (
                  <li
                    key={`${issue.field}-${index}`}
                    className="border-b border-rule py-2.5 last:border-b-0"
                  >
                    <StatusPill
                      tone={issue.severity === "warning" ? "degraded" : "failed"}
                      label={issue.field}
                      className="font-mono whitespace-normal [&_span]:first-letter:normal-case"
                    />
                    <p className="break-words">{issue.message}</p>
                  </li>
                ))}
              </ul>
            ) : null}
            {validation && validation.waves.length > 0 ? (
              <ol aria-label="The order it runs in" className="pt-1.5">
                {validation.waves.map((wave) => (
                  <li key={wave.waveIndex} className="flex gap-3 py-1 text-note">
                    <span className="flex-none text-muted-foreground">Wave {wave.waveIndex}</span>
                    <span className="min-w-0 break-words">
                      {wave.stepNames.join(", ")}
                      {wave.stepNames.length > 1 ? (
                        <span className="text-muted-foreground">, side by side</span>
                      ) : null}
                    </span>
                  </li>
                ))}
              </ol>
            ) : null}
            <div className="grid grid-cols-2 gap-3 pt-3">
              <Labelled label="Namespace">
                <input
                  type="text"
                  value={namespace}
                  onChange={(e) => setNamespace(e.target.value)}
                  placeholder="default"
                  className={FIELD}
                />
              </Labelled>
              <Labelled label="Project">
                <input
                  type="text"
                  value={project}
                  onChange={(e) => setProject(e.target.value)}
                  placeholder="default"
                  className={FIELD}
                />
              </Labelled>
            </div>
          </Section>

          <Section title="What would change">
            <p className="text-note text-(--text-secondary)">
              {!dryRunResult
                ? "Compare it with what is live first. That changes nothing."
                : dryRunResult.action === "unchanged"
                  ? "It is the same as what is live."
                  : diffLines.length === 0
                    ? "It has to fit before it can be compared."
                    : dryRunResult.action === "create"
                      ? `A new pipeline, ${added} lines.`
                      : `${added} lines new, ${removed} gone, against what is live.`}
            </p>
            {diffLines.length > 0 ? (
              <pre
                aria-label="Changes against what is live"
                tabIndex={0}
                className="mt-2 max-h-80 overflow-auto bg-inset py-2 font-mono text-meta leading-5"
              >
                {diffLines.map((line, index) => (
                  <div
                    key={index}
                    className={cn(
                      "min-w-fit px-3 whitespace-pre",
                      /^\+(?!\+\+)/.test(line)
                        ? "bg-diff-add-bg text-diff-add-text"
                        : /^-(?!--)/.test(line)
                          ? "text-diff-del-text line-through"
                          : "text-(--text-secondary)",
                    )}
                  >
                    {line || " "}
                  </div>
                ))}
              </pre>
            ) : null}
            {dryRunResult && dryRunYamlSnapshot !== yaml ? (
              <p className="pt-2 text-note text-status-degraded-text">
                You typed since then. Compare it again before you apply it.
              </p>
            ) : null}
            <div className="flex flex-wrap gap-2.5 pt-3">
              <ConsoleButton disabled={validating} onClick={() => void handleValidate()}>
                {validating ? "Checking" : validation ? "Check again" : "Check it"}
              </ConsoleButton>
              <ConsoleButton disabled={previewing} onClick={() => void handleDryRun()}>
                {previewing ? "Comparing" : "Compare with live"}
              </ConsoleButton>
              <ConsoleButton
                tone="primary"
                disabled={!dryRunMatchesCurrentYaml || applying}
                onClick={() => void handleConfirmApply()}
                className="w-full"
              >
                {applying ? "Applying" : "Apply it"}
              </ConsoleButton>
            </div>
          </Section>
        </div>
      </div>
    </div>
  )
}
