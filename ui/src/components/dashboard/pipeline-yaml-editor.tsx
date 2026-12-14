"use client"

import Link from "next/link"
import { useCallback, useEffect, useId, useMemo, useState } from "react"
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  FileCode2,
  GitBranch,
  Loader2,
  Play,
  ShieldCheck,
} from "lucide-react"

import type {
  ApplyPipelineYAMLResponse,
  ValidatePipelineYAMLResponse,
} from "@/gen/paprika/v1/api_pb"
import { pipelineApi } from "@/app/dashboard/pipelines/pipeline-data"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { Button } from "@/components/ui/button"
import { StatusPill } from "@/components/ui/status-chip"
import { cn } from "@/lib/utils"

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

  const nsInputId = useId()
  const projectInputId = useId()
  const editorId = useId()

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
            `Cloned from ${initialNamespace}/${initialName}. Review metadata.name and run a dry-run diff before applying.`
          )
        }
        setRpcError(null)
        setNamespace(res.pipelineNamespace || initialNamespace)
        setYaml(loadedYaml)
        setValidation(res)
      })
      .catch((err) => {
        if (!active) return
        setRpcError(err instanceof Error ? err.message : "Failed to load pipeline YAML")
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
      setRpcError(err instanceof Error ? err.message : "Validation request failed")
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
      setRpcError(err instanceof Error ? err.message : "Dry-run preview failed")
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
      setRpcError(err instanceof Error ? err.message : "Apply failed")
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

  return (
    <div className="flex flex-col gap-4">
      {clonedBanner ? (
        <div
          role="status"
          className="border border-primary/30 bg-primary/5 px-4 py-2.5 text-note text-foreground"
        >
          {clonedBanner}
        </div>
      ) : null}

      {rpcError ? (
        <div
          role="alert"
          className="border border-status-failed-line bg-status-failed-fill px-4 py-2.5 text-note text-status-failed-text"
        >
          {rpcError}
        </div>
      ) : null}

      {appliedPipeline && detailHref ? (
        <div
          role="status"
          className="flex flex-wrap items-center justify-between gap-3 border border-status-healthy-line bg-status-healthy-fill px-4 py-3 text-note text-status-healthy-text"
        >
          <div className="flex items-center gap-2">
            <CheckCircle2 aria-hidden className="size-4 flex-none" />
            <span>
              Pipeline{" "}
              <strong className="font-mono">
                {appliedPipeline.namespace}/{appliedPipeline.name}
              </strong>{" "}
              {appliedResult?.action === "create" ? "created" : "updated"} successfully.
            </span>
          </div>
          <Link
            href={detailHref}
            className="inline-flex items-center gap-1 border border-status-healthy-line bg-card px-2.5 py-1 font-mono text-meta text-foreground hover:bg-inset"
          >
            Open Pipeline detail
            <ArrowRight aria-hidden className="size-3.5" />
          </Link>
        </div>
      ) : null}

      <div className="grid items-start gap-4 xl:grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)]">
        <Blueprint className="min-w-0">
          <BoardHeader
            title="Pipeline-as-Code YAML"
            meta={`${lineCount} lines · v1alpha1`}
            actions={
              <Button variant="outline" size="sm" type="button" onClick={handleResetStarter}>
                <FileCode2 aria-hidden className="size-3.5" />
                Load starter
              </Button>
            }
          />

          <div className="flex flex-wrap items-end gap-3 border-b border-rule bg-inset/40 px-4 py-3">
            <label htmlFor={nsInputId} className="flex min-w-[140px] flex-1 flex-col gap-1">
              <span className="font-mono text-kicker tracking-[0.08em] text-steel-600 uppercase">
                Target namespace
              </span>
              <input
                id={nsInputId}
                type="text"
                value={namespace}
                onChange={(e) => setNamespace(e.target.value)}
                placeholder="default"
                className="h-8 border border-rule bg-card px-2.5 font-mono text-note text-foreground"
              />
            </label>
            <label htmlFor={projectInputId} className="flex min-w-[140px] flex-1 flex-col gap-1">
              <span className="font-mono text-kicker tracking-[0.08em] text-steel-600 uppercase">
                Project label
              </span>
              <input
                id={projectInputId}
                type="text"
                value={project}
                onChange={(e) => setProject(e.target.value)}
                placeholder="default"
                className="h-8 border border-rule bg-card px-2.5 font-mono text-note text-foreground"
              />
            </label>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                variant="outline"
                size="sm"
                type="button"
                disabled={validating || loadingInitial}
                onClick={() => void handleValidate()}
              >
                {validating ? (
                  <Loader2 aria-hidden className="size-3.5 animate-spin" />
                ) : (
                  <ShieldCheck aria-hidden className="size-3.5" />
                )}
                Validate &amp; preview DAG
              </Button>
              <Button
                variant="outline"
                size="sm"
                type="button"
                disabled={previewing || loadingInitial}
                onClick={() => void handleDryRun()}
              >
                {previewing ? (
                  <Loader2 aria-hidden className="size-3.5 animate-spin" />
                ) : (
                  <GitBranch aria-hidden className="size-3.5" />
                )}
                Dry-run diff
              </Button>
            </div>
          </div>

          <div className="p-3">
            <label htmlFor={editorId} className="sr-only">
              Pipeline YAML manifest
            </label>
            {loadingInitial ? (
              <div className="h-[460px] animate-pulse bg-inset" />
            ) : (
              <textarea
                id={editorId}
                aria-label="Pipeline YAML manifest"
                value={yaml}
                onChange={(e) => handleYamlChange(e.target.value)}
                spellCheck={false}
                rows={24}
                className="w-full resize-y border border-rule bg-inset/30 p-3 font-mono text-xs leading-5 text-foreground focus:border-primary focus:outline-none"
              />
            )}
          </div>
        </Blueprint>

        <div className="flex min-w-0 flex-col gap-4">
          <Blueprint className="min-w-0">
            <BoardHeader
              title="Validation & DAG execution waves"
              meta={
                validation
                  ? `${validation.pipelineNamespace || namespace}/${validation.pipelineName || "unnamed"}`
                  : "Not validated yet"
              }
              actions={
                validation ? (
                  <StatusPill
                    tone={validation.valid ? "healthy" : "failed"}
                    label={validation.valid ? "Valid" : "Invalid"}
                  />
                ) : undefined
              }
            />

            <div className="flex flex-col gap-3 px-4 py-3.5">
              {!validation ? (
                <p className="text-note text-muted-foreground">
                  Run <strong>Validate &amp; preview DAG</strong> to check schema constraints, detect
                  dependency cycles, and inspect topological execution waves.
                </p>
              ) : (
                <>
                  {validation.issues.length > 0 ? (
                    <ul className="flex flex-col gap-1.5" aria-label="Validation issues">
                      {validation.issues.map((issue, idx) => (
                        <li
                          key={`${issue.field}-${idx}`}
                          className={cn(
                            "flex items-start gap-2 border px-3 py-2 text-note",
                            issue.severity === "warning"
                              ? "border-status-degraded-line bg-status-degraded-fill text-status-degraded-text"
                              : "border-status-failed-line bg-status-failed-fill text-status-failed-text"
                          )}
                        >
                          <AlertTriangle aria-hidden className="mt-0.5 size-3.5 flex-none" />
                          <div className="min-w-0">
                            <span className="font-mono font-semibold">{issue.field}:</span>{" "}
                            <span className="break-words">{issue.message}</span>
                          </div>
                        </li>
                      ))}
                    </ul>
                  ) : (
                    <div className="flex items-center gap-2 border border-status-healthy-line bg-status-healthy-fill px-3 py-2 text-note text-status-healthy-text">
                      <CheckCircle2 aria-hidden className="size-4 flex-none" />
                      <span>
                        Schema and DAG verified ({validation.waves.length}{" "}
                        {validation.waves.length === 1 ? "wave" : "waves"}, max parallel{" "}
                        {validation.maxParallel || 1}).
                      </span>
                    </div>
                  )}

                  {validation.waves.length > 0 ? (
                    <div>
                      <p className="font-mono text-kicker tracking-[0.08em] text-steel-600 uppercase">
                        Topological execution waves
                      </p>
                      <ol className="mt-2 flex flex-col gap-2" aria-label="Execution waves">
                        {validation.waves.map((wave) => (
                          <li
                            key={wave.waveIndex}
                            className="flex flex-wrap items-center gap-2 border border-rule bg-inset/35 px-3 py-2"
                          >
                            <span className="font-mono text-meta font-semibold text-steel-600 uppercase">
                              Wave {wave.waveIndex}
                            </span>
                            <div className="flex flex-wrap items-center gap-1.5">
                              {wave.stepNames.map((step) => (
                                <span
                                  key={step}
                                  className="border border-rule bg-card px-2 py-0.5 font-mono text-note text-foreground"
                                >
                                  {step}
                                </span>
                              ))}
                            </div>
                            {wave.stepNames.length > 1 ? (
                              <span className="ml-auto font-mono text-meta text-muted-foreground">
                                parallel
                              </span>
                            ) : null}
                          </li>
                        ))}
                      </ol>
                    </div>
                  ) : null}
                </>
              )}
            </div>
          </Blueprint>

          <Blueprint className="min-w-0">
            <BoardHeader
              title="Dry-run diff & guarded apply"
              meta={dryRunResult ? `Action: ${dryRunResult.action}` : "Preview required before apply"}
            />

            <div className="flex flex-col gap-3 px-4 py-3.5">
              {!dryRunResult ? (
                <p className="text-note text-muted-foreground">
                  Run <strong>Dry-run diff</strong> to compare your manifest against the cluster and
                  unlock guarded apply.
                </p>
              ) : (
                <>
                  {diffLines.length > 0 ? (
                    <pre
                      aria-label="Pipeline YAML unified diff"
                      className="max-h-72 overflow-auto border border-rule bg-inset/30 p-3 font-mono text-xs leading-5"
                    >
                      {diffLines.map((line, i) => (
                        <div
                          key={i}
                          className={cn(
                            "whitespace-pre",
                            line.startsWith("+") && !line.startsWith("+++")
                              ? "bg-status-healthy-fill text-status-healthy-text"
                              : line.startsWith("-") && !line.startsWith("---")
                                ? "bg-status-failed-fill text-status-failed-text"
                                : line.startsWith("@@")
                                  ? "text-steel-600"
                                  : "text-foreground"
                          )}
                        >
                          {line}
                        </div>
                      ))}
                    </pre>
                  ) : (
                    <p className="font-mono text-note text-muted-foreground">
                      {dryRunResult.action === "unchanged"
                        ? "No changes compared with the live Pipeline manifest."
                        : "Resolve validation errors above before applying."}
                    </p>
                  )}

                  {dryRunYamlSnapshot !== yaml ? (
                    <p className="text-note text-status-degraded-text">
                      Manifest changed since last dry-run. Run <strong>Dry-run diff</strong> again
                      before applying.
                    </p>
                  ) : null}

                  <div className="flex flex-wrap items-center justify-end gap-2">
                    <Button
                      size="sm"
                      type="button"
                      disabled={!dryRunMatchesCurrentYaml || applying}
                      onClick={() => void handleConfirmApply()}
                    >
                      {applying ? (
                        <Loader2 aria-hidden className="size-3.5 animate-spin" />
                      ) : (
                        <Play aria-hidden className="size-3.5" />
                      )}
                      Confirm &amp; apply Pipeline
                    </Button>
                  </div>
                </>
              )}
            </div>
          </Blueprint>
        </div>
      </div>
    </div>
  )
}
