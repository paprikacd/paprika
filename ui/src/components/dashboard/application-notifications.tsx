"use client"

import { createPromiseClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { Bell, Mail, Webhook } from "lucide-react"
import { useMemo } from "react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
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

  const totalDeliveries = useMemo(
    () => matchingConfigs.reduce((sum, cfg) => sum + (cfg.deliveries?.length ?? 0), 0),
    [matchingConfigs],
  )

  return (
    <Blueprint data-testid="application-notifications">
      <BoardHeader
        title="Notifications & deliveries"
        meta={
          query.isLoading
            ? "Loading…"
            : `${matchingConfigs.length} ${matchingConfigs.length === 1 ? "subscription" : "subscriptions"} · ${totalDeliveries} recent ${totalDeliveries === 1 ? "delivery" : "deliveries"}`
        }
      />

      {query.isLoading ? (
        <p role="status" className="px-3.5 py-5 text-note text-muted-foreground">
          Loading notification subscriptions in {namespace}…
        </p>
      ) : query.isError ? (
        <p role="alert" className="px-3.5 py-5 text-note text-status-failed-text">
          Could not load notification subscriptions for {namespace}.
        </p>
      ) : matchingConfigs.length === 0 ? (
        <p className="px-3.5 py-5 text-note text-muted-foreground">
          No NotificationConfig subscriptions target applications or releases in{" "}
          <span className="font-mono">{namespace}</span> for{" "}
          <span className="font-mono">{applicationName}</span>.
        </p>
      ) : (
        <div className="divide-y divide-rule">
          {matchingConfigs.map((cfg) => {
            const deliveries = [...(cfg.deliveries ?? [])].sort((a, b) =>
              Number((b.sentAtUnixMs ?? BigInt(0)) - (a.sentAtUnixMs ?? BigInt(0))),
            )

            return (
              <div key={`${cfg.namespace}/${cfg.name}`} className="space-y-3 px-3.5 py-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <Bell className="size-3.5 text-muted-foreground" aria-hidden="true" />
                    <span className="font-mono text-chip font-semibold">{cfg.name}</span>
                    <span className="font-mono text-meta text-muted-foreground">
                      ns/{cfg.namespace}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    {cfg.rateLimit?.minInterval ? (
                      <span className="rounded-[2px] border border-rule bg-inset px-1.5 py-0.5 font-mono text-meta text-muted-foreground">
                        min interval {cfg.rateLimit.minInterval}
                      </span>
                    ) : null}
                    <span className="rounded-[2px] border border-rule bg-inset px-1.5 py-0.5 font-mono text-meta text-muted-foreground">
                      {cfg.destinations.length}{" "}
                      {cfg.destinations.length === 1 ? "destination" : "destinations"}
                    </span>
                  </div>
                </div>

                {cfg.triggers.length > 0 ? (
                  <div className="flex flex-wrap gap-1.5">
                    {cfg.triggers.map((trigger, idx) => {
                      const parts = [
                        trigger.resourceType || "any resource",
                        trigger.phase || "any phase",
                        trigger.reason || "",
                      ].filter(Boolean)
                      return (
                        <span
                          key={`${cfg.name}-trigger-${idx}`}
                          className="rounded-[2px] border border-rule bg-inset px-2 py-0.5 font-mono text-meta text-neutral-700"
                        >
                          on {parts.join(" · ")}
                        </span>
                      )
                    })}
                  </div>
                ) : null}

                {cfg.destinations.length > 0 ? (
                  <ul className="flex flex-wrap gap-2 list-none">
                    {cfg.destinations.map((dest) => {
                      const described = describeDestination(dest)
                      const Icon = described.channel === "Email" ? Mail : Webhook
                      return (
                        <li
                          key={`${cfg.name}-dest-${dest.name}`}
                          className="inline-flex items-center gap-1.5 rounded-[2px] border border-rule bg-card px-2 py-1 font-mono text-meta"
                        >
                          <Icon className="size-3 text-muted-foreground" aria-hidden="true" />
                          <span className="font-semibold text-foreground">{dest.name}</span>
                          <span className="text-muted-foreground">
                            ({described.channel} · {described.target})
                          </span>
                        </li>
                      )
                    })}
                  </ul>
                ) : null}

                <div>
                  <p className="font-mono text-meta tracking-[0.06em] text-muted-foreground uppercase">
                    Recent deliveries
                  </p>
                  {deliveries.length === 0 ? (
                    <p className="mt-1 text-note text-muted-foreground">
                      No delivery attempts recorded yet.
                    </p>
                  ) : (
                    <div className="mt-1.5 overflow-x-auto border border-rule-soft">
                      <table className="w-full border-collapse text-left text-note">
                        <caption className="sr-only">
                          Recent deliveries for {cfg.name}
                        </caption>
                        <thead>
                          <tr className="border-b border-rule bg-muted font-mono text-meta text-muted-foreground">
                            <th className="px-2.5 py-1.5 font-medium">Destination</th>
                            <th className="px-2.5 py-1.5 font-medium">Phase</th>
                            <th className="px-2.5 py-1.5 font-medium">Outcome</th>
                            <th className="px-2.5 py-1.5 font-medium">Sent</th>
                            <th className="px-2.5 py-1.5 font-medium">Detail</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-rule-soft">
                          {deliveries.map((delivery, idx) => (
                            <tr
                              key={`${cfg.name}-del-${idx}-${delivery.destinationName}-${delivery.sentAtUnixMs.toString()}`}
                            >
                              <td className="px-2.5 py-1.5 font-mono text-meta font-semibold">
                                {delivery.destinationName}
                              </td>
                              <td className="px-2.5 py-1.5 font-mono text-meta">
                                {delivery.phase || "—"}
                              </td>
                              <td className="px-2.5 py-1.5">
                                <StatusPill
                                  tone={delivery.success ? "healthy" : "failed"}
                                  label={delivery.success ? "Delivered" : "Failed"}
                                />
                              </td>
                              <td className="px-2.5 py-1.5 font-mono text-meta text-muted-foreground whitespace-nowrap">
                                {formatDeliveryTime(delivery.sentAtUnixMs)}
                              </td>
                              <td className="px-2.5 py-1.5 text-meta text-muted-foreground">
                                {delivery.error || (delivery.success ? "Accepted" : "Delivery error")}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  )}
                </div>
              </div>
            )
          })}
        </div>
      )}
    </Blueprint>
  )
}
