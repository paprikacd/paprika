"use client"

import { useCallback, useEffect, useMemo, useRef, useState } from "react"

import { CodeBlock, Row, SMALL_BUTTON } from "@/components/dashboard/application-parts"
import { Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusGlyph, StatusPill } from "@/components/ui/status-chip"
import {
  mergeResourcesFromApplication,
  resourceHealthTone,
  resourceSyncLabel,
  resourceSyncTone,
  type MergedResource,
} from "@/components/dashboard/resource-list-table"
import { STATUS_TONES } from "@/lib/status-tone"

interface InvestigationApplicationLike {
  name: string
  namespace: string
  phase?: string
  health?: string
  outOfSync?: number
  resources?: { kind: string; name: string; namespace: string; status: string }[]
  resourceHealth?: { kind: string; name: string; namespace: string; health: string; message: string }[]
  healthChecks?: { name: string; status: string; message: string; httpStatusCode: number }[]
  gates?: { name: string; status: string; message: string }[]
  conditions?: { type: string; status: string; reason: string; message: string }[]
  analysisResults?: { name: string; phase: string; passed: boolean; message: string }[]
}

interface InvestigationFindingLike {
  id: string
  severity: number
  title: string
  description?: string
  evidence?: { source: string; timestamp?: string; summary: string }[]
  playbook?: string[]
}

interface InvestigationResponseLike {
  findings?: InvestigationFindingLike[]
  summary?: string
  narrator?: string
  generatedAtMs?: bigint | number
}

interface RunState {
  loading: boolean
  error?: string
  source?: "auto" | "manual"
  response?: InvestigationResponseLike
}

type InvestigateFn = (resource: MergedResource) => Promise<InvestigationResponseLike>

export function InvestigationTriage({
  application,
  investigate,
  onSelectResource,
}: {
  application: InvestigationApplicationLike
  investigate: InvestigateFn
  onSelectResource: (resource: MergedResource) => void
}) {
  const autoRuns = useRef(new Set<string>())
  const [runs, setRuns] = useState<Record<string, RunState>>({})
  const resources = useMemo(() => rankInvestigationResources(application), [application])
  const topResource = resources[0]?.resource
  const supportingSignals = useMemo(() => collectSupportingSignals(application), [application])
  const shouldAutoRun = isApplicationUnhealthy(application) && Boolean(topResource)
  const autoSignature = topResource
    ? `${application.namespace}/${application.name}/${application.phase}/${application.health}/${application.outOfSync}/${resourceKey(topResource)}/${topResource.health}/${topResource.syncStatus}`
    : ""

  const runInvestigation = useCallback(
    async (resource: MergedResource, source: "auto" | "manual") => {
      const key = resourceKey(resource)
      setRuns((prev) => ({ ...prev, [key]: { loading: true, source } }))
      try {
        const response = await investigate(resource)
        setRuns((prev) => ({ ...prev, [key]: { loading: false, response, source } }))
      } catch (err) {
        setRuns((prev) => ({
          ...prev,
          [key]: {
            loading: false,
            error: err instanceof Error ? err.message : "Investigation failed",
            source,
          },
        }))
      }
    },
    [investigate],
  )

  useEffect(() => {
    if (!shouldAutoRun || !topResource || autoRuns.current.has(autoSignature)) return
    autoRuns.current.add(autoSignature)
    void runInvestigation(topResource, "auto")
  }, [autoSignature, runInvestigation, shouldAutoRun, topResource])

  if (resources.length === 0 && supportingSignals.length === 0) {
    return null
  }

  return (
    <Section
      title="What stands out"
      meta={`${resources.length} flagged, ${application.outOfSync ?? 0} out of sync`}
      data-testid="investigation-triage"
    >
      {resources.map(({ resource, reasons }) => (
        <Row
          key={resourceKey(resource)}
          title={resource.name}
          detail={
            <>
              {resource.kind} in {resource.namespace || "the whole cluster"}
              {reasons.map((reason) => (
                <span key={reason} className="block">
                  {reason}
                </span>
              ))}
            </>
          }
        >
          <p className="flex flex-wrap items-center gap-x-4 gap-y-1 pt-1.5">
            <StatusPill
              tone={resourceHealthTone(resource.health)}
              label={STATUS_TONES[resourceHealthTone(resource.health)].label}
            />
            <StatusPill tone={resourceSyncTone(resource.syncStatus)} label={resourceSyncLabel(resource.syncStatus)} />
          </p>
          <RunResult run={runs[resourceKey(resource)]} />
          <div className="flex flex-wrap gap-2 pt-2">
            <ConsoleButton
              className={SMALL_BUTTON}
              aria-label={`Run investigation for ${resource.name}`}
              onClick={() => void runInvestigation(resource, "manual")}
              disabled={runs[resourceKey(resource)]?.loading}
            >
              {runs[resourceKey(resource)]?.loading ? "Looking" : "Look into it"}
            </ConsoleButton>
            <ConsoleButton
              tone="quiet"
              className={SMALL_BUTTON}
              aria-label={`Open resource ${resource.name}`}
              onClick={() => onSelectResource(resource)}
            >
              Open
            </ConsoleButton>
          </div>
        </Row>
      ))}

      {supportingSignals.length > 0 ? (
        <div className="pt-4">
          <h3 className="font-cond text-count leading-6 font-semibold">Also said</h3>
          <ul className="list-none pt-1">
            {supportingSignals.map((signal) => (
              <li key={signal} className="flex items-start gap-2 py-1 text-note">
                <StatusGlyph tone="degraded" label="Signal" />
                <span className="min-w-0 break-words text-(--text-secondary)">{signal}</span>
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </Section>
  )
}

function RunResult({ run }: { run?: RunState }) {
  if (!run) return null
  if (run.loading) {
    return (
      <p role="status" className="pt-2 text-note text-muted-foreground">
        Looking into it
      </p>
    )
  }
  if (run.error) {
    return (
      <p role="alert" className="pt-2 text-note text-status-failed-text">
        {run.error}
      </p>
    )
  }
  const findings = run.response?.findings ?? []
  return (
    <div className="pt-2">
      <p className="font-medium">
        {run.response?.summary || (findings.length > 0 ? "It found something" : "It found nothing wrong")}
      </p>
      <p className="text-note text-muted-foreground">
        {run.source === "auto" ? "Looked by itself" : "You asked"}
        {run.response?.narrator ? `, by ${run.response.narrator}` : ""}
      </p>
      {findings.map((finding) => (
        <div key={finding.id} className="pt-2 text-note">
          <p className="font-medium">{finding.title}</p>
          {finding.description ? <p className="text-(--text-secondary)">{finding.description}</p> : null}
          {finding.evidence?.map((evidence, index) => (
            <p key={`${evidence.source}-${index}`} className="text-(--text-secondary)">
              {evidence.source}: {evidence.summary}
            </p>
          ))}
          {finding.playbook?.length ? <CodeBlock className="mt-2">{finding.playbook.join("\n")}</CodeBlock> : null}
        </div>
      ))}
    </div>
  )
}

function rankInvestigationResources(application: InvestigationApplicationLike) {
  const rows = mergeResourcesFromApplication(application)
  return rows
    .map((resource) => ({
      resource,
      reasons: reasonsForResource(resource),
      priority: priorityForResource(resource),
    }))
    .filter((row) => row.reasons.length > 0)
    .sort((a, b) => a.priority - b.priority || a.resource.kind.localeCompare(b.resource.kind) || a.resource.name.localeCompare(b.resource.name))
}

function reasonsForResource(resource: MergedResource) {
  const reasons: string[] = []
  if (["Degraded", "Failed"].includes(resource.health)) {
    reasons.push(resource.healthMessage || `${resource.kind} reports ${resource.health}`)
  }
  if (resource.syncStatus && resource.syncStatus !== "Synced") {
    reasons.push(`Sync status is ${resource.syncStatus}`)
  }
  return reasons
}

function priorityForResource(resource: MergedResource) {
  if (["Degraded", "Failed"].includes(resource.health)) return 0
  if (resource.syncStatus === "Missing") return 1
  if (resource.syncStatus === "OutOfSync") return 2
  if (resource.syncStatus === "Pruned") return 3
  return 10
}

function collectSupportingSignals(application: InvestigationApplicationLike) {
  const signals: string[] = []
  for (const check of application.healthChecks ?? []) {
    if (check.status && check.status !== "Healthy") {
      signals.push(`Health check ${check.name}: ${check.message || check.status}`)
    }
  }
  for (const gate of application.gates ?? []) {
    if (["Rejected", "Failed", "Blocked"].includes(gate.status)) {
      signals.push(`Gate ${gate.name}: ${gate.message || gate.status}`)
    }
  }
  for (const condition of application.conditions ?? []) {
    if (condition.status === "False" || condition.status === "Unknown") {
      signals.push(`Condition ${condition.type}: ${condition.message || condition.reason}`)
    }
  }
  for (const result of application.analysisResults ?? []) {
    if (!result.passed) {
      signals.push(`Analysis ${result.name}: ${result.message || result.phase}`)
    }
  }
  return signals
}

function isApplicationUnhealthy(application: InvestigationApplicationLike) {
  return (
    ["Degraded", "Failed", "Error"].includes(application.phase ?? "") ||
    ["Degraded", "Failed"].includes(application.health ?? "") ||
    (application.outOfSync ?? 0) > 0
  )
}

function resourceKey(resource: MergedResource) {
  return `${resource.kind}/${resource.namespace}/${resource.name}`
}
