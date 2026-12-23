"use client"

import { useQuery } from "@tanstack/react-query"
import { useMemo, useState } from "react"

import { Nothing, SMALL_BUTTON, TextTabs, useApplicationSay } from "@/components/dashboard/application-parts"
import { PreflightLine } from "@/components/dashboard/preflight-line"
import {
  capabilityLabel,
  capabilityTone,
  formatUnixMs,
  outcomeWords,
  planCounts,
  preflightSay,
  resourceKey,
  resourceStatusLabel,
  serializePreflightPlan,
} from "@/components/dashboard/preflight-plan"
import { LineState } from "@/components/line/line-state"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { CopyField } from "@/components/ui/copy-field"
import { Seg } from "@/components/ui/seg"
import { StatusGlyph, StatusPill } from "@/components/ui/status-chip"
import {
  DataState,
  PreflightCapabilityState,
  PreflightOperationAction,
  PreflightResourceStatus,
  type PreflightCapability,
} from "@/gen/paprika/v1/api_pb"
import { applicationClient } from "@/lib/use-application-data"
import { cn } from "@/lib/utils"

interface DeploymentPreflightWorkbenchProps {
  namespace: string
  name: string
  stages?: string[]
  defaultStage?: string
  className?: string
}

const CAPABILITY_NAMES: Record<string, string> = {
  apply: "Apply",
  read: "Read what is live",
  verification: "Checks after it",
  hooks: "Hooks",
  rollout: "Rollout",
  admission: "Server checks",
}

export function DeploymentPreflightWorkbench({
  namespace,
  name,
  stages = [],
  defaultStage = "",
  className,
}: DeploymentPreflightWorkbenchProps) {
  const [selectedStage, setSelectedStage] = useState<string>(defaultStage)
  const [includeAdmission, setIncludeAdmission] = useState<boolean>(true)
  const [selectedKey, setSelectedKey] = useState<string | null>(null)
  const [exportNotice, setExportNotice] = useState<string | null>(null)

  const preflightQuery = useQuery({
    queryKey: ["deployment-preflight", namespace, name, selectedStage, includeAdmission],
    queryFn: () =>
      applicationClient.getDeploymentPreflight({
        namespace,
        name,
        stage: selectedStage,
        includeAdmission,
      }),
    enabled: Boolean(namespace && name),
    retry: false,
  })

  const data = preflightQuery.data
  const [part, setPart] = useState<"happens" | "fields">("happens")
  const [checks, setChecks] = useState<"rules" | "hooks">("rules")
  const [plan, setPlan] = useState<"can" | "plan">("can")
  useApplicationSay(data && data.state !== DataState.NOT_CONFIGURED ? preflightSay(data) : null)

  const defaultSelectedResource = useMemo(() => {
    const list = data?.resources ?? []
    if (list.length === 0) return null
    return (
      list.find((r) => r.action === PreflightOperationAction.PROPOSED_PRUNE) ??
      list.find((r) => r.status === PreflightResourceStatus.BLOCKED) ??
      list[0]
    )
  }, [data])

  const selectedResource = useMemo(() => {
    const list = data?.resources ?? []
    if (selectedKey) {
      const found = list.find((r) => resourceKey(r) === selectedKey)
      if (found) return found
    }
    return defaultSelectedResource
  }, [data, selectedKey, defaultSelectedResource])

  const firstPruneResource = useMemo(() => {
    const list = data?.resources ?? []
    return (
      list.find((r) => r.action === PreflightOperationAction.PROPOSED_PRUNE) ??
      list.find((r) => r.action === PreflightOperationAction.PRUNE_PROTECTED) ??
      null
    )
  }, [data])

  const handleInspectPrune = () => {
    if (firstPruneResource) {
      setSelectedKey(resourceKey(firstPruneResource))
    }
  }

  const handleExportPlan = () => {
    if (!data) return
    const jsonText = serializePreflightPlan(data)
    if (typeof window !== "undefined" && typeof URL !== "undefined" && typeof URL.createObjectURL === "function") {
      const blob = new Blob([jsonText], { type: "application/json" })
      const url = URL.createObjectURL(blob)
      const anchor = document.createElement("a")
      anchor.href = url
      anchor.download = `${name}-preflight-${data.planId || "plan"}.json`
      anchor.click()
      URL.revokeObjectURL(url)
    }
    setExportNotice(`Saved ${data.planId || "the plan"} as JSON.`)
  }

  if (preflightQuery.isPending) {
    return <LineState kind="loading" title="Trying it out, without changing anything" className={cn("mt-6", className)} />
  }

  if (preflightQuery.isError || !data) {
    return (
      <LineState
        kind="error"
        title="The dry run did not finish"
        className={cn("mt-6", className)}
        action={<ConsoleButton onClick={() => void preflightQuery.refetch()}>Try again</ConsoleButton>}
      >
        {preflightQuery.error instanceof Error
          ? preflightQuery.error.message
          : "Check that Paprika can reach the target and may read it."}
      </LineState>
    )
  }

  if (data.state === DataState.NOT_CONFIGURED) {
    return (
      <LineState kind="empty" title="A dry run is not available here" className={cn("mt-6", className)}>
        {data.unavailableReason || "Paprika has no Kubernetes access of its own on this installation."}
      </LineState>
    )
  }

  const capabilities: PreflightCapability[] = [
    data.applyCapability,
    data.readCapability,
    data.verificationCapability,
    data.hooksCapability,
    data.rolloutCapability,
    data.admissionCapability,
  ].filter((c): c is PreflightCapability => Boolean(c))

  const targetDisplay = data.target
    ? [data.target.clusterLabel || "the same cluster", data.target.stageName].filter(Boolean).join(", ")
    : "the same cluster"

  const admissionEvidenceSummary = (() => {
    const cap = data.admissionCapability
    if (!cap) return "Not checked"
    if (cap.state === PreflightCapabilityState.SUPPORTED && data.admissionPassedCount > 0) {
      return `${data.admissionPassedCount} check${data.admissionPassedCount === 1 ? "" : "s"} passed`
    }
    if (cap.state === PreflightCapabilityState.FAILED) {
      return `${data.admissionPassedCount} passed, ${data.admissionFailedCount} failed`
    }
    return capabilityLabel(cap.state)
  })()

  const hookEvidenceSummary = (() => {
    const cap = data.hooksCapability
    if (!cap) return "Not checked"
    if (data.hooks.length === 0) return "None"
    if (cap.state === PreflightCapabilityState.SUPPORTED) {
      return `${data.hooks.length} set up, not run`
    }
    return capabilityLabel(cap.state)
  })()

  const localPolicySummary = (() => {
    if (data.localPolicyFindings.length === 0) return "None apply"
    if (data.localPolicyFailedCount > 0) {
      return `${data.localPolicyFailedCount} failure${data.localPolicyFailedCount === 1 ? "" : "s"}`
    }
    const warnFails = data.localPolicyFindings.filter((f) => !f.passed).length
    if (warnFails > 0) return `${warnFails} warning${warnFails === 1 ? "" : "s"}`
    return `${data.localPolicyFindings.length} passed`
  })()

  const counts = planCounts(data.resources)
  const headline = [
    { count: counts.created, word: "new" },
    { count: counts.changed, word: "changed" },
    { count: counts.removed, word: "removed" },
    { count: counts.protected, word: "kept" },
  ].filter((part) => part.count > 0)
  const stage =
    stages.find((st) => st === selectedStage) ??
    stages.find((st) => st.toLowerCase() === data.target?.stageName.toLowerCase()) ??
    ""

  return (
    <div className={className} data-testid="deployment-preflight-workbench">
      {/* Read only on purpose: nothing here deploys. */}
      <div className="flex flex-wrap items-end gap-x-6 gap-y-3 pt-4">
        <h2 className="font-cond text-[44px] leading-[46px] font-semibold tracking-[-0.7px] sm:text-[56px] sm:leading-[58px] sm:tracking-[-0.9px]">
          <span className="sr-only">
            Dry run of {name} {data.candidateVersion}:{" "}
          </span>
          {headline.length === 0 ? "Nothing changes" : null}
          {headline.map(({ count, word }, index) => (
            <span key={word}>
              {index ? <span className="text-ahead">, </span> : null}
              {word === "removed" || word === "kept" ? (
                <button
                  type="button"
                  title="See what Git no longer has"
                  onClick={handleInspectPrune}
                  className="cursor-pointer decoration-[3px] underline-offset-[6px] hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                >
                  {count} {word}
                </button>
              ) : (
                `${count} ${word}`
              )}
            </span>
          ))}
        </h2>
        <div className="flex flex-wrap items-center gap-2 pb-2.5 lg:ml-auto">
          {stages.length > 1 ? (
            <Seg
              label="Stage"
              options={stages.map((st) => ({ value: st, label: st }))}
              value={stage}
              onValueChange={setSelectedStage}
            />
          ) : null}
          <ConsoleButton
            className={SMALL_BUTTON}
            aria-pressed={includeAdmission}
            title="Asks the cluster’s own API server too, with dryRun=All"
            onClick={() => setIncludeAdmission((prev) => !prev)}
          >
            Server checks it too
          </ConsoleButton>
          <ConsoleButton className={SMALL_BUTTON} onClick={handleExportPlan}>
            Export plan
          </ConsoleButton>
          <ConsoleButton className={SMALL_BUTTON} disabled={preflightQuery.isFetching} onClick={() => void preflightQuery.refetch()}>
            {preflightQuery.isFetching ? "Running" : "Run again"}
          </ConsoleButton>
        </div>
      </div>
      {exportNotice ? (
        <p role="status" className="text-note text-(--text-secondary)">
          {exportNotice}
        </p>
      ) : null}

      <PreflightLine
        resources={data.resources}
        hooks={data.hooks}
        selected={selectedResource ? resourceKey(selectedResource) : ""}
        onSelect={setSelectedKey}
      />

      {data.blockers.length > 0 ? (
        <div role="alert" data-testid="preflight-blockers" className="mt-6">
          <ul className="flex flex-col gap-1.5">
            {data.blockers.map((blocker, idx) => (
              <li key={`${idx}-${blocker}`} className="flex gap-2 text-name leading-6 text-status-failed-text">
                <StatusGlyph tone="failed" label="Blocks it" className="mt-1" />
                <span className="min-w-0 break-words">{blocker}</span>
              </li>
            ))}
          </ul>
          <p className="pt-1 pl-6 text-note text-muted-foreground">
            A pass from the server does not lift this.
          </p>
        </div>
      ) : null}

      <div className="mt-8 grid gap-x-10 gap-y-8 lg:grid-cols-2 xl:grid-cols-[minmax(0,1.3fr)_minmax(0,1.15fr)_minmax(0,1fr)]">
        {selectedResource ? (
          <Section
            title={<span className="[overflow-wrap:anywhere]">{selectedResource.name}</span>}
            data-testid="preflight-inspector"
            actions={
              <TextTabs
                label="What to see of this object"
                value={part}
                onValueChange={setPart}
                options={[
                  { value: "happens", label: "What happens" },
                  { value: "fields", label: "Fields", count: selectedResource.changedFieldCount },
                ]}
              />
            }
          >
            {part === "happens" ? (
              <>
                <p className="py-2 text-name leading-6">
                  {selectedResource.statusDetail || `${outcomeWords(selectedResource)}.`}
                </p>
                <Facts
                  items={[
                    { label: "Kind", value: selectedResource.kind },
                    { label: "Then", value: outcomeWords(selectedResource) },
                    {
                      label: "Verdict",
                      value: (
                        <StatusPill
                          tone={
                            selectedResource.status === PreflightResourceStatus.BLOCKED
                              ? "failed"
                              : selectedResource.status === PreflightResourceStatus.REVIEW
                                ? "degraded"
                                : selectedResource.status === PreflightResourceStatus.UNSPECIFIED
                                  ? "unknown"
                                  : "healthy"
                          }
                          label={resourceStatusLabel(selectedResource.status)}
                        />
                      ),
                    },
                    { label: "The server said", value: selectedResource.admissionDetail || capabilityLabel(selectedResource.admissionState) },
                    ...(selectedResource.pruneProtectionReason
                      ? [{ label: "When Git drops it", value: selectedResource.pruneProtectionReason }]
                      : []),
                    { label: "Lives in", value: [selectedResource.namespace, targetDisplay].filter(Boolean).join(", on ") },
                    ...(selectedResource.lastAppliedBy ? [{ label: "Last set by", value: selectedResource.lastAppliedBy }] : []),
                    ...(selectedResource.owner
                      ? [{ label: "Looked after by", value: [selectedResource.owner, selectedResource.onCall].filter(Boolean).join(", ") }]
                      : []),
                  ]}
                />
              </>
            ) : selectedResource.fields.length === 0 ? (
              <Nothing>
                {selectedResource.changedFieldCount
                  ? "The fields that change were not listed."
                  : "No field of this object changes."}
              </Nothing>
            ) : (
              <ul className="pt-1">
                {selectedResource.fields.map((f) => (
                  <li key={f.path} className="border-b border-rule py-2 font-mono text-note leading-5 break-all last:border-b-0">
                    <span className="font-medium">{f.path}</span>
                    {f.ignored ? <span className="font-sans text-muted-foreground"> left out of the comparison</span> : null}
                    <span className="block text-muted-foreground line-through">{f.live || "not there"}</span>
                    <span className="block">{f.desired || "not there"}</span>
                  </li>
                ))}
              </ul>
            )}
          </Section>
        ) : null}

        <Section
          meta={checks === "rules" ? localPolicySummary : hookEvidenceSummary}
          actions={
            <TextTabs
              className="order-first mr-auto"
              label="Rules or hooks"
              value={checks}
              onValueChange={setChecks}
              options={[
                { value: "rules", label: "Rules", count: data.localPolicyFindings.length },
                { value: "hooks", label: "Hooks", count: data.hooks.length },
              ]}
            />
          }
        >
          {checks === "rules" ? (
            data.localPolicyFindings.length === 0 ? (
              <Nothing>No rule of Paprika’s own applies to what would be deployed.</Nothing>
            ) : (
              <ul>
                {/* What stands in the way comes first. */}
                {[...data.localPolicyFindings]
                  .sort((a, b) => Number(a.passed) - Number(b.passed))
                  .map((f, idx) => (
                    <CheckRow
                      key={`${f.policyName}-${idx}`}
                      name={f.policyName}
                      detail={[f.message, ruleWords(f.severity, f.action)].filter(Boolean).join(". ")}
                      tone={f.passed ? "healthy" : f.action === "enforce" ? "failed" : "degraded"}
                      label={f.passed ? "Passed" : f.action === "enforce" ? "Blocked" : "Warning"}
                    />
                  ))}
              </ul>
            )
          ) : data.hooks.length === 0 ? (
            <Nothing>This application runs no hooks.</Nothing>
          ) : (
            <ul>
              {data.hooks.map((h) => (
                <CheckRow
                  key={`${h.phase}-${h.kind}-${h.name}`}
                  name={h.name}
                  detail={`${h.kind}, ${h.phase}. ${h.capabilityDetail}${h.deletePolicy ? ` Cleared by ${h.deletePolicy}.` : ""}`}
                  tone={capabilityTone(h.capabilityState)}
                  label={capabilityLabel(h.capabilityState)}
                />
              ))}
            </ul>
          )}
        </Section>

        <Section
          actions={
            <TextTabs
              className="order-first mr-auto"
              label="Whether it can run, or this plan"
              value={plan}
              onValueChange={setPlan}
              options={[
                { value: "can", label: "Can it run" },
                { value: "plan", label: "This plan" },
              ]}
            />
          }
          className="lg:max-xl:col-span-2"
        >
          {plan === "can" ? (
            <>
              <ul>
                {capabilities.map((cap) => (
                  <li key={cap.operation} data-testid={`capability-${cap.operation}`} className="border-b border-rule py-2">
                    <div className="flex items-baseline justify-between gap-3">
                      <span className="font-medium">{CAPABILITY_NAMES[cap.operation] ?? cap.operation}</span>
                      <StatusPill
                        tone={capabilityTone(cap.state)}
                        label={
                          cap === data.admissionCapability
                            ? admissionEvidenceSummary
                            : cap === data.hooksCapability
                              ? hookEvidenceSummary
                              : capabilityLabel(cap.state)
                        }
                      />
                    </div>
                    <p className="text-note leading-[18px] text-(--text-secondary)">{cap.detail}</p>
                  </li>
                ))}
              </ul>
              <p className="pt-3 text-note text-muted-foreground">
                {data.target?.clusterMode ? `Reached ${data.target.clusterMode === "direct" ? "directly" : `by ${data.target.clusterMode}`}. ` : ""}
                {data.target?.managementPolicies.length ? `Paprika may: ${data.target.managementPolicies.join(", ")}.` : ""}
              </p>
            </>
          ) : (
            <>
              <Facts
                className="py-2"
                items={[
                  { label: "Plan", value: <span className="font-mono text-note">{data.planId || "not named"}</span> },
                  { label: "Version", value: data.candidateVersion || "not reported" },
                  ...(data.releaseName ? [{ label: "Release", value: data.releaseName }] : []),
                  { label: "Goes to", value: targetDisplay },
                  { label: "Seen", value: formatUnixMs(data.observedAtUnixMs) },
                  { label: "Good until", value: formatUnixMs(data.expiresAtUnixMs) },
                ]}
              />
              <HashRow label="Content" value={data.contentHash} />
              <HashRow label="Setup" value={data.configHash} />
              <p className="pt-3 text-note text-muted-foreground">{data.pointInTimeNotice}</p>
              <p className="pt-2 text-note text-muted-foreground">{data.revalidationNotice}</p>
            </>
          )}
        </Section>
      </div>
    </div>
  )
}

/** How much a rule weighs: "High, enforced", "Medium, only warns". */
function ruleWords(severity: string, action: string): string {
  const does = action === "enforce" ? "enforced" : action === "warn" ? "only warns" : action
  const words = [severity, does].filter(Boolean).join(", ")
  return words.charAt(0).toUpperCase() + words.slice(1)
}

function CheckRow({
  name,
  detail,
  tone,
  label,
}: {
  name: string
  detail: string
  tone: React.ComponentProps<typeof StatusPill>["tone"]
  label: string
}) {
  return (
    <li className="border-b border-rule py-2.5 last:border-b-0">
      <div className="flex items-baseline justify-between gap-3">
        <span className="min-w-0 font-mono text-note font-medium break-all">{name}</span>
        <StatusPill tone={tone} label={label} />
      </div>
      <p className="text-note leading-[18px] text-(--text-secondary)">{detail}</p>
    </li>
  )
}

function HashRow({ label, value }: { label: string; value: string }) {
  if (!value) return null
  return (
    <div className="flex items-center gap-4 border-t border-rule py-1.5">
      <span className="w-20 flex-none text-muted-foreground">{label}</span>
      <CopyField value={value} label={`${label.toLowerCase()} hash`} className="flex min-w-0 flex-1 justify-between" />
    </div>
  )
}
