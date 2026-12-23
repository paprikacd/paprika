import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen } from "@testing-library/react"
import type { ReactNode } from "react"
import { describe, expect, it, vi } from "vitest"

import {
  ApplicationNotifications,
  describeDestination,
  type ApplicationNotificationsClient,
} from "@/components/dashboard/application-notifications"
import {
  ListNotificationConfigsResponse,
  NotificationConfig,
  NotificationDelivery,
  NotificationDestination,
  NotificationRateLimit,
  NotificationTrigger,
} from "@/gen/paprika/v1/api_pb"

function renderWithQuery(ui: ReactNode) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  return render(<QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>)
}

describe("ApplicationNotifications", () => {
  it("renders matching subscriptions, redacted destinations, and recent delivery history", async () => {
    const client: ApplicationNotificationsClient = {
      listNotificationConfigs: vi.fn(async () =>
        new ListNotificationConfigsResponse({
          notificationConfigs: [
            new NotificationConfig({
              name: "prod-alerts",
              namespace: "payments",
              rateLimit: new NotificationRateLimit({ minInterval: "5m" }),
              triggers: [
                new NotificationTrigger({
                  resourceType: "Application",
                  phase: "Degraded",
                  reason: "SyncFailed",
                }),
              ],
              destinations: [
                new NotificationDestination({
                  name: "ops-slack",
                  slackWebhookUrl: "https://hooks.slack.com/services/T000/B000/SECRETTOKEN",
                }),
                new NotificationDestination({
                  name: "oncall-email",
                  email: "oncall@example.com",
                }),
              ],
              deliveries: [
                new NotificationDelivery({
                  destinationName: "ops-slack",
                  phase: "Degraded",
                  sentAtUnixMs: BigInt(1_765_000_000_000),
                  success: true,
                }),
                new NotificationDelivery({
                  destinationName: "oncall-email",
                  phase: "Failed",
                  sentAtUnixMs: BigInt(1_765_000_120_000),
                  success: false,
                  error: "SMTP dial timeout",
                }),
              ],
            }),
            new NotificationConfig({
              name: "pipeline-only",
              namespace: "payments",
              triggers: [
                new NotificationTrigger({
                  resourceType: "Pipeline",
                  phase: "Failed",
                }),
              ],
            }),
          ],
        }),
      ),
    }

    renderWithQuery(
      <ApplicationNotifications
        namespace="payments"
        applicationName="checkout-api"
        client={client}
      />,
    )

    expect(await screen.findByText("prod-alerts")).toBeInTheDocument()
    expect(screen.queryByText("pipeline-only")).not.toBeInTheDocument()
    expect(screen.getByText(/At most once every 5m/)).toBeInTheDocument()
    expect(screen.getByText(/hooks\.slack\.com/)).toBeInTheDocument()
    // Must not leak secret webhook token paths
    expect(screen.queryByText(/SECRETTOKEN/)).not.toBeInTheDocument()
    expect(screen.getByText("Delivered")).toBeInTheDocument()
    expect(screen.getByText("Failed")).toBeInTheDocument()
    // The state that triggered the message stands beside where it went.
    expect(screen.getByText(", Failed")).toBeInTheDocument()
    expect(screen.getByText("SMTP dial timeout")).toBeInTheDocument()
  })

  it("redacts webhook paths while keeping safe host and secret references", () => {
    expect(
      describeDestination(
        new NotificationDestination({
          name: "slack",
          slackWebhookUrl: "https://hooks.slack.com/services/A/B/C",
        }),
      ),
    ).toEqual({ channel: "Slack", target: "hooks.slack.com" })

    expect(
      describeDestination(
        new NotificationDestination({
          name: "hook",
          webhookUrl: "https://pager.internal/v1/notify?token=abc",
          secretRef: "pager-webhook",
        }),
      ),
    ).toEqual({ channel: "Webhook", target: "secret/pager-webhook" })
  })

  it("renders an honest empty state when no matching configs exist", async () => {
    const client: ApplicationNotificationsClient = {
      listNotificationConfigs: vi.fn(async () => new ListNotificationConfigsResponse({})),
    }
    renderWithQuery(
      <ApplicationNotifications namespace="prod" applicationName="api" client={client} />,
    )

    expect(
      await screen.findByText(/No NotificationConfig in prod is about applications or releases/),
    ).toBeInTheDocument()
  })
})
