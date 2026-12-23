"use client"

import { Row } from "@/components/dashboard/application-parts"
import { healthLabelOf, healthToneOf, syncLabelOf, syncToneOf } from "@/components/fleet/fleet-rows"
import { PageBody, PageHead } from "@/components/line/page-head"
import { Facts, Section } from "@/components/line/section"
import { StatusPill } from "@/components/ui/status-chip"
import type { FleetApplicationSummary, FleetConnectionStatus } from "@/lib/fleet-client"

const CONNECTION_LABELS: Record<FleetConnectionStatus, string> = {
  healthy: "Connected",
  unhealthy: "Disconnected",
  disabled: "Disabled",
  not_configured: "Not configured",
  unspecified: "Unknown",
}

/** Each cluster the application is on, and whether that cluster still answers. */
export function ApplicationPlacements({ application }: { application: FleetApplicationSummary }) {
  if (application.targets.length === 0) return null
  return (
    <Section title="Where it runs">
      <ul className="list-none">
        {application.targets.map((target) => (
          <li key={target.stableId} className="border-b border-rule last:border-b-0">
            <Row
              title={target.clusterLabel || target.cluster?.name || "Unknown cluster"}
              detail={
                <>
                  {target.stage ? `${target.stage}, ` : ""}
                  <span className={target.clusterConnection === "unhealthy" ? "text-status-failed-text" : undefined}>
                    {CONNECTION_LABELS[target.clusterConnection]}
                  </span>
                  {target.cluster ? (
                    <span className="block text-muted-foreground">
                      {target.cluster.namespace}/{target.cluster.name}
                    </span>
                  ) : null}
                </>
              }
              end={<StatusPill tone={healthToneOf(target.health)} label={healthLabelOf(target.health)} />}
            />
          </li>
        ))}
      </ul>
    </Section>
  )
}

export function ObservedApplicationDetail({ application, refreshError }: { application: FleetApplicationSummary; refreshError?: boolean }) {
  const identity = application.identity
  const unknownSync = application.sync === "unknown" || application.sync === "unspecified"
  return (
    <div>
      <PageHead
        title={identity?.name}
        crumbs={[{ label: identity?.name ?? "" }]}
        say={`Read-only observation in ${identity?.namespace}. Satellites report how it stands across its clusters.`}
      />
      <PageBody>
        {refreshError ? (
          <p role="alert" className="text-status-degraded-text">
            Its clusters could not be read again. This is the last report.
          </p>
        ) : null}
        {application.attentionDetail ? <p role="status">{application.attentionDetail}</p> : null}
        <div className="grid gap-x-10 gap-y-8 lg:grid-cols-2">
          <Section title="What was seen">
            <Facts
              className="pt-2"
              items={[
                { label: "Health", value: <StatusPill tone={healthToneOf(application.health)} label={healthLabelOf(application.health)} /> },
                { label: "Against Git", value: <StatusPill tone={syncToneOf(application.sync)} label={syncLabelOf(application.sync)} /> },
                { label: "Objects", value: String(application.resourceCount) },
                { label: "Differ from Git", value: unknownSync ? "Unknown" : String(application.driftCount) },
                {
                  label: "Commit",
                  value: application.sourceRevision ? (
                    <span className="font-mono text-note break-all">{application.sourceRevision}</span>
                  ) : (
                    "Unknown"
                  ),
                },
              ]}
            />
          </Section>
          <ApplicationPlacements application={application} />
        </div>
      </PageBody>
    </div>
  )
}
