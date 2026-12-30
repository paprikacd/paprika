"use client"

import { useState } from "react"

import { CodeBlock, Fold, Nothing, Row, TextTabs, counted, useApplicationSay } from "@/components/dashboard/application-parts"
import { ApplicationSLOs } from "@/components/dashboard/application-slos"
import { HookTimeline } from "@/components/dashboard/hook-timeline"
import type { InspectedResource } from "@/components/dashboard/resource-detail-panel"
import { resourceHealthTone, type FlatTreeNode } from "@/components/dashboard/resource-list-table"
import { LineRule } from "@/components/line/line-link"
import { Section } from "@/components/line/section"
import { Seg } from "@/components/ui/seg"
import { StatusPill } from "@/components/ui/status-chip"
import type { Application, Condition, Release } from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"

import { ProbeResponse, RecentCheckIssues, failureReason } from "./health-check-evidence"
import { durationSeconds } from "./uptime-history"
import { useHealthClock } from "./use-health-clock"

function time(value: bigint | string | number | undefined): string {
  if (!value || value === BigInt(0)) return "Not recorded"
  const date = new Date(typeof value === "bigint" ? Number(value) * 1000 : value)
  return Number.isNaN(date.getTime()) ? "Not recorded" : date.toLocaleString()
}

function resultTone(status: string): StatusTone {
  if (["Healthy", "Succeeded", "Passed", "Complete"].includes(status)) return "healthy"
  if (["Failed", "Unhealthy", "Error"].includes(status)) return "failed"
  if (["Degraded", "RolledBack"].includes(status)) return "degraded"
  if (["Running", "Progressing", "Verifying"].includes(status)) return "progressing"
  return "unknown"
}

/** How the checks and the objects stand, in one sentence. */
export function healthSay({
  checks,
  passing,
  failing,
  healthy,
  resources,
}: {
  checks: number
  passing: number
  failing: number
  healthy: number
  resources: number
}): string {
  const asked = !checks
    ? "No checks are set up, so nobody asks whether it answers."
    : passing === checks
      ? checks === 1 ? "Its check passes." : `All ${checks} checks pass.`
      : failing
        ? `${failing} of ${counted(checks, "check")} ${failing === 1 ? "fails" : "fail"}.`
        : `${passing} of ${counted(checks, "check")} passed just now. The rest have no fresh answer.`
  if (!resources) return `${asked} The health of its objects is not reported.`
  return `${asked} ${healthy === resources ? `All ${counted(resources, "object")} are healthy.` : `${healthy} of ${counted(resources, "object")} are healthy.`}`
}

type Side = "release" | "analysis" | "conditions"

export function ApplicationHealth({ application, release, resources, observedAt, releaseLoading, onSelectResource, children }: {
  application: Application
  release: Release | null
  resources: FlatTreeNode[]
  observedAt?: number
  releaseLoading: boolean
  onSelectResource: (resource: InspectedResource) => void
  /** What Insights knows about it: alerts and dashboards. */
  children?: React.ReactNode
}) {
  const [show, setShow] = useState<"look" | "all">("all")
  const [side, setSide] = useState<Side>("release")
  const now = useHealthClock()
  const checks = application.healthChecks ?? []
  const definitions = application.healthCheckDefinitions ?? []
  const checkNames = [...new Set([...definitions.map((check) => check.name), ...checks.map((check) => check.name)])]
  const health = application.resourceHealth ?? []
  const healthy = health.filter((resource) => resource.health === "Healthy").length
  const visibleHealth = show === "look" ? health.filter((resource) => resource.health !== "Healthy") : health
  const nodes = new Map(resources.map((node) => [`${node.namespace}/${node.kind}/${node.name}`, node]))
  const analysis = application.analysisResults ?? []
  const conditions = [
    ...(application.conditions ?? []).map((condition) => ({ of: "Application", condition })),
    ...(release?.conditions ?? []).map((condition) => ({ of: "Release", condition })),
  ]

  const freshChecks = checkNames.filter((name) => {
    const check = checks.find((item) => item.name === name)
    const interval = durationSeconds(definitions.find((item) => item.name === name)?.interval || "30s") || 30
    return check?.checkedAt && now - Number(check.checkedAt) <= interval * 2 && Number(check.checkedAt) <= now
  })
  const passing = checks.filter((check) => check.status === "Healthy" && freshChecks.includes(check.name)).length
  const allPassing = checkNames.length > 0 && passing === checkNames.length
  const failing = checks.filter((check) => ["Failed", "Unhealthy", "Error", "Degraded"].includes(check.status)).length
  useApplicationSay(healthSay({ checks: checkNames.length, passing, failing, healthy, resources: health.length }))

  return (
    <div className="min-w-0" aria-label="Application health details">
      {definitions.some((check) => check.slo) ? <ApplicationSLOs application={application} /> : <LineRule className="mt-1" />}

      <div className="mt-8 grid gap-x-10 gap-y-8 lg:grid-cols-2 xl:grid-cols-[minmax(0,4.6fr)_minmax(0,4.2fr)_minmax(0,4.4fr)]">
        <Section
          title="Right now"
          meta={
            <span title={`Read ${time(observedAt)}`}>
              {observedAt ? `read at ${new Date(observedAt).toLocaleTimeString()}, ` : ""}every 15 seconds
            </span>
          }
        >
          {checkNames.length ? (
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-rule py-2">
              <StatusPill
                tone={allPassing ? "healthy" : failing ? "degraded" : "unknown"}
                label={allPassing ? "All checks passing" : failing ? "Checks need attention" : "Waiting for fresh checks"}
              />
            </div>
          ) : (
            <Nothing>No HTTP or CEL checks are set up for this application. Add one to watch whether it answers.</Nothing>
          )}
          {checkNames.map((name) => {
            const check = checks.find((item) => item.name === name)
            const definition = definitions.find((item) => item.name === name)
            const probe = definition?.httpProbe
            const old = check?.status === "Healthy" && !freshChecks.includes(name)
            return (
              <Fold
                key={name}
                open={!!check && check.status !== "Healthy"}
                title={name}
                detail={
                  check?.checkedAt
                    ? `${check.durationMillis} ms${check.httpStatusCode ? `, HTTP ${check.httpStatusCode}` : ""}, every ${definition?.interval || "30s"}`
                    : "Waiting for the first result"
                }
                end={<StatusPill tone={old ? "unknown" : resultTone(check?.status ?? "")} label={old ? "Stale" : check?.status || "Not evaluated"} />}
              >
                {check?.reason ? <p className="font-medium">{failureReason(check.reason)}</p> : null}
                <p className="text-(--text-secondary)">{check?.message || "It left no message."}</p>
                {probe ? (
                  <p className="font-mono text-note break-all">
                    {probe.method || "GET"} {probe.url}, expected HTTP {probe.expectedStatus || 200}, timeout {probe.timeout || 5}s
                  </p>
                ) : null}
                {definition?.expression ? <CodeBlock>{definition.expression}</CodeBlock> : null}
                {check?.httpBody ? <ProbeResponse body={check.httpBody} truncated={check.bodyTruncated} /> : null}
                <p className="text-note text-muted-foreground tabular-nums">Checked {time(check?.checkedAt)}</p>
              </Fold>
            )
          })}
          <RecentCheckIssues application={application} />
        </Section>

        <Section
          title="What it runs"
          actions={
            <Seg
              label="Which objects to list"
              value={show}
              onValueChange={setShow}
              options={[
                { value: "look", label: "Needs attention" },
                { value: "all", label: "All" },
              ]}
            />
          }
        >
          {health.length === 0 ? (
            <Nothing>No object has reported its health yet.</Nothing>
          ) : visibleHealth.length === 0 ? (
            <Nothing>Every object that reports is healthy.</Nothing>
          ) : (
            <div className="max-h-[36rem] overflow-auto">
              <table className="w-full text-left">
                <caption className="sr-only">Resource health observations</caption>
                <thead className="sr-only">
                  <tr>
                    <th scope="col">Object and what it says</th>
                    <th scope="col">Health</th>
                  </tr>
                </thead>
                <tbody>
                  {visibleHealth.map((resource) => {
                    const key = `${resource.namespace}/${resource.kind}/${resource.name}`
                    const node = nodes.get(key)
                    const ready = node && typeof node.total === "number" && node.total > 0 ? `${node.ready ?? 0} of ${node.total}` : ""
                    return (
                      <tr key={key} className="border-b border-rule last:border-b-0">
                        <td className="py-2 pr-3 align-top">
                          <button
                            type="button"
                            aria-label={`${resource.kind} ${resource.name}`}
                            onClick={() => onSelectResource({ ...resource, syncStatus: node?.syncStatus ?? "", healthMessage: resource.message })}
                            className="cursor-pointer text-left font-cond text-[17px] leading-[22px] font-semibold wrap-anywhere hover:underline pointer-coarse:min-h-11"
                          >
                            {resource.name}
                          </button>
                          <p className="text-note leading-[18px] text-(--text-secondary)">
                            {resource.kind}. {resource.message || "It says nothing more."}
                          </p>
                        </td>
                        <td className="py-2.5 text-right align-top">
                          <StatusPill
                            tone={resourceHealthTone(resource.health)}
                            label={[resource.health || "Unknown", ready].filter(Boolean).join(", ")}
                          />
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          )}
          <p className="mt-auto pt-3 text-note text-muted-foreground">
            {health.length ? `${healthy} of ${health.length} healthy. ` : ""}This is what the controller sees in the cluster, not a test of the address people use.
          </p>
        </Section>

        <Section className="lg:col-span-2 xl:col-span-1">
          <TextTabs
            label="What the release and the cluster say"
            value={side}
            onValueChange={setSide}
            className="-mt-1"
            options={[
              { value: "release", label: "Release" },
              { value: "analysis", label: "Analysis", count: analysis.length },
              { value: "conditions", label: "Conditions", count: conditions.length },
            ]}
          />
          {side === "release" ? <ReleaseChecks release={release} loading={releaseLoading} /> : null}
          {side === "analysis" ? (
            analysis.length ? (
              analysis.map((result) => (
                <Row
                  key={`${result.name}/${result.phase}`}
                  title={result.name}
                  detail={[result.message || result.phase, time(result.checkedAt)].join(", ")}
                  end={<StatusPill tone={result.passed ? "healthy" : "failed"} label={result.passed ? "Passed" : "Failed"} />}
                />
              ))
            ) : (
              <Nothing>No analysis has reported for this application.</Nothing>
            )
          ) : null}
          {side === "conditions" ? (
            conditions.length ? (
              conditions.map(({ of, condition }) => <ConditionRow key={`${of}/${condition.type}`} of={of} condition={condition} />)
            ) : (
              <Nothing>No conditions are reported.</Nothing>
            )
          ) : null}
        </Section>
      </div>

      {children ? <div className="mt-8 grid items-start gap-x-10 gap-y-8 empty:hidden lg:grid-cols-2">{children}</div> : null}
    </div>
  )
}

function ReleaseChecks({ release, loading }: { release: Release | null; loading: boolean }) {
  if (!release) {
    return <Nothing>{loading ? "Reading the release." : "There is no current release to check."}</Nothing>
  }
  const gates = release.verificationChecks ?? []
  return (
    <>
      <Row title={release.name} end={<StatusPill tone={resultTone(release.phase)} label={release.phase || "Unknown"} />} />
      <HookTimeline hooks={release.hookStatuses ?? []} />
      {gates.map((check, index) => (
        <Row
          key={`${check.type}/${index}`}
          className="border-t border-b-0"
          title={check.type}
          detail={check.endpoint ? <span className="font-mono break-all">{check.endpoint}</span> : null}
          end={<span className="text-note text-muted-foreground">{check.timeoutSeconds ? `${check.timeoutSeconds}s limit` : "usual time limit"}</span>}
        />
      ))}
      <p className="border-t border-rule pt-2.5 text-note text-muted-foreground">
        {gates.length ? "" : "No checks are set up for its releases. "}
        {release.phase === "Complete"
          ? "It passed the checks it was set up with. How long each took and what it answered are not kept."
          : "This is the result as a whole. A missing answer is not a pass."}
      </p>
    </>
  )
}

function ConditionRow({ of, condition }: { of: string; condition: Condition }) {
  return (
    <Row
      title={condition.type}
      detail={
        <>
          {[condition.reason, condition.message].filter(Boolean).join(". ") || "It left no message."}
          <span className="block text-muted-foreground tabular-nums">
            {of}, changed {time(condition.lastTransitionTime)}, generation {condition.observedGeneration.toString()}
          </span>
        </>
      }
      end={<StatusPill tone={condition.status === "True" ? "healthy" : condition.status === "False" ? "degraded" : "unknown"} label={condition.status} />}
    />
  )
}
