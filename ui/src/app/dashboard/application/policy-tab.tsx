"use client"

import { useState } from "react"

import { ApplicationNotifications } from "@/components/dashboard/application-notifications"
import { Nothing, Row, TextTabs } from "@/components/dashboard/application-parts"
import { ApplicationSyncWindows } from "@/components/dashboard/application-sync-windows"
import { Section } from "@/components/line/section"
import { StatusPill } from "@/components/ui/status-chip"
import type { Application, Release } from "@/gen/paprika/v1/api_pb"

/** What decides whether a deploy may go: its hours, the rules on its release, and who hears about it. */
export function PolicyTab({
  application,
  release,
  onManualSync,
  manualSyncBusy,
}: {
  application: Application
  release: Release | null
  onManualSync: () => void
  manualSyncBusy: boolean
}) {
  const [view, setView] = useState<"rules" | "messages" | "conditions">("rules")
  const conditions = application.conditions ?? []
  const results = release?.policyResults ?? []
  const passed = results.filter((result) => result.passed).length

  return (
    <ApplicationSyncWindows
      namespace={application.namespace}
      name={application.name}
      onManualSync={onManualSync}
      manualSyncBusy={manualSyncBusy}
    >
      <Section>
        <TextTabs
          label="What else decides"
          value={view}
          onValueChange={setView}
          className="-mt-1"
          options={[
            { value: "rules", label: "Release rules", count: results.length ? `${passed} of ${results.length}` : undefined },
            { value: "messages", label: "Messages" },
            { value: "conditions", label: "Conditions", count: conditions.length },
          ]}
        />
        {view === "rules" ? (
          results.length ? (
            results.map((result, index) => (
              <Row
                key={`${result.name}-${index}`}
                title={result.name}
                detail={
                  <>
                    {result.message || "It left no message."}
                    <span className="block text-muted-foreground">
                      {[result.severity, result.action].filter(Boolean).join(", ")}
                    </span>
                  </>
                }
                end={<StatusPill tone={result.passed ? "healthy" : "failed"} label={result.passed ? "Pass" : "Fail"} />}
              />
            ))
          ) : (
            <Nothing>
              {release
                ? `No rules were evaluated for ${release.name}.`
                : "There is no current release, so no rules were evaluated."}
            </Nothing>
          )
        ) : null}
        {view === "messages" ? (
          <ApplicationNotifications namespace={application.namespace} applicationName={application.name} />
        ) : null}
        {view === "conditions" ? (
          conditions.length ? (
            conditions.map((condition) => (
              <Row
                key={condition.type}
                title={condition.type}
                detail={
                  <>
                    {[condition.reason, condition.message].filter(Boolean).join(". ")}
                    {condition.lastTransitionTime ? (
                      <span className="block text-muted-foreground tabular-nums">Changed {condition.lastTransitionTime}</span>
                    ) : null}
                  </>
                }
                end={
                  <StatusPill
                    tone={condition.status === "True" ? "healthy" : "degraded"}
                    label={condition.status}
                  />
                }
              />
            ))
          ) : (
            <Nothing>No conditions are reported.</Nothing>
          )
        ) : null}
      </Section>
    </ApplicationSyncWindows>
  )
}
