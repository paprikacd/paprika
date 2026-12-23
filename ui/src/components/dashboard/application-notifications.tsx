"use client"

import { createPromiseClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { useMemo } from "react"

import { Nothing } from "@/components/dashboard/application-parts"
import { StatusPill } from "@/components/ui/status-chip"
import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import type {
  ListNotificationConfigsResponse,
  NotificationConfig,
  NotificationDestination,
} from "@/gen/paprika/v1/api_pb"
import { createTransport } from "@/lib/transport"

const defaultClient = createPromiseClient(PaprikaService, createTransport())

export interface ApplicationNotificationsClient {
  listNotificationConfigs: (request: {
    namespace?: string
  }) => Promise<ListNotificationConfigsResponse>
}

const APP_RELEVANT_TYPES = new Set(["", "application", "applications", "release", "releases", "*"])

export function configAppliesToApplication(config: NotificationConfig): boolean {
  if (!config.triggers || config.triggers.length === 0) return true
  return config.triggers.some((t) =>
    APP_RELEVANT_TYPES.has((t.resourceType ?? "").trim().toLowerCase()),
  )
}

export function describeDestination(dest: NotificationDestination): {
  channel: "Slack" | "Webhook" | "Email" | "Channel"
  target: string
} {
  if (dest.slackWebhookUrl) {
    return {
      channel: "Slack",
      target: dest.secretRef ? `secret/${dest.secretRef}` : redactUrlHost(dest.slackWebhookUrl),
    }
  }
  if (dest.webhookUrl) {
    return {
      channel: "Webhook",
      target: dest.secretRef ? `secret/${dest.secretRef}` : redactUrlHost(dest.webhookUrl),
    }
  }
  if (dest.email) {
    return { channel: "Email", target: dest.email }
  }
  if (dest.secretRef) {
    return { channel: "Channel", target: `secret/${dest.secretRef}` }
  }
  return { channel: "Channel", target: "configured" }
}

function redactUrlHost(raw: string): string {
  try {
    const parsed = new URL(raw)
    return parsed.host || "webhook"
  } catch {
    return "configured endpoint"
  }
}

function formatDeliveryTime(unixMs: bigint): string {
  if (!unixMs || unixMs === BigInt(0)) return "Not recorded"
  const date = new Date(Number(unixMs))
  return Number.isNaN(date.getTime()) ? "Not recorded" : date.toLocaleString()
}

/** Who is told about this application, and whether the last messages arrived. */
export function ApplicationNotifications({
  namespace,
  applicationName,
  client = defaultClient,
}: {
  namespace: string
  applicationName: string
  client?: ApplicationNotificationsClient
}) {
  const query = useQuery({
    queryKey: ["notification-configs", namespace],
    staleTime: 30_000,
    queryFn: () => client.listNotificationConfigs({ namespace }),
    enabled: Boolean(namespace),
  })

  const matchingConfigs = useMemo(
    () => (query.data?.notificationConfigs ?? []).filter(configAppliesToApplication),
    [query.data],
  )

  if (query.isLoading) {
    return (
      <p role="status" className="py-3 text-(--text-secondary)">
        Reading who is told.
      </p>
    )
  }
  if (query.isError) {
    return (
      <p role="alert" className="py-3 text-status-failed-text">
        Who is told about {namespace} could not be read.
      </p>
    )
  }
  if (matchingConfigs.length === 0) {
    return (
      <Nothing>
        Nobody is told. No NotificationConfig in {namespace} is about applications or releases, so {applicationName} sends no messages.
      </Nothing>
    )
  }

  return (
    <div data-testid="application-notifications">
      {matchingConfigs.map((cfg) => {
        const deliveries = [...(cfg.deliveries ?? [])].sort((a, b) =>
          Number((b.sentAtUnixMs ?? BigInt(0)) - (a.sentAtUnixMs ?? BigInt(0))),
        )
        return (
          <div key={`${cfg.namespace}/${cfg.name}`} className="border-b border-rule py-3 last:border-b-0">
            <h3 className="font-cond text-count leading-6 font-semibold">{cfg.name}</h3>
            <p className="text-note text-(--text-secondary)">
              In {cfg.namespace}
              {cfg.triggers.length ? `. Sends when ${cfg.triggers.map(triggerWords).join(", or ")}` : ""}
              {cfg.rateLimit?.minInterval ? `. At most once every ${cfg.rateLimit.minInterval}` : ""}
            </p>
            <ul className="list-none pt-1">
              {cfg.destinations.map((dest) => {
                const described = describeDestination(dest)
                return (
                  <li key={dest.name} className="flex flex-wrap items-baseline gap-x-2.5 py-0.5">
                    <span className="font-medium">{dest.name}</span>
                    <span className="text-note break-all text-(--text-secondary)">
                      {described.channel}, {described.target}
                    </span>
                  </li>
                )
              })}
            </ul>
            {deliveries.length === 0 ? (
              <p className="pt-1 text-note text-muted-foreground">Nothing has been sent yet.</p>
            ) : (
              <table className="mt-1.5 w-full text-left text-note">
                <caption className="sr-only">Recent deliveries for {cfg.name}</caption>
                <thead className="sr-only">
                  <tr>
                    <th scope="col">Sent to</th>
                    <th scope="col">When</th>
                    <th scope="col">Outcome</th>
                  </tr>
                </thead>
                <tbody>
                  {deliveries.map((delivery, idx) => (
                    <tr key={`${idx}-${delivery.destinationName}-${delivery.sentAtUnixMs}`} className="border-t border-rule">
                      <td className="py-1.5 pr-3 align-top">
                        {delivery.destinationName}
                        {delivery.phase ? <span className="text-muted-foreground">, {delivery.phase}</span> : null}
                        {delivery.error ? <span className="block break-words text-(--text-secondary)">{delivery.error}</span> : null}
                      </td>
                      <td className="py-1.5 pr-3 align-top text-muted-foreground tabular-nums">{formatDeliveryTime(delivery.sentAtUnixMs)}</td>
                      <td className="py-1.5 text-right align-top">
                        <StatusPill tone={delivery.success ? "healthy" : "failed"} label={delivery.success ? "Delivered" : "Failed"} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>
        )
      })}
    </div>
  )
}

function triggerWords(trigger: NotificationConfig["triggers"][number]): string {
  return [trigger.resourceType || "anything", `is ${trigger.phase || "in any state"}`, trigger.reason ? `because of ${trigger.reason}` : ""]
    .filter(Boolean)
    .join(" ")
}
