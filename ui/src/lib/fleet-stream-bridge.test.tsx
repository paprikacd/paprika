import { describe, expect, it } from "vitest"
import { FleetEvent } from "@/gen/paprika/v1/api_pb"
import {
  collectApplicationTargets,
  formatFleetEventForNotifications,
  isFleetStreamRoute,
  planStreamInvalidations,
} from "./fleet-stream-bridge"

describe("fleet-stream-bridge helpers", () => {
  it("enables fleet streaming on fleet dashboard routes and skips login/insights", () => {
    expect(isFleetStreamRoute("/dashboard")).toBe(true)
    expect(isFleetStreamRoute("/dashboard/")).toBe(true)
    expect(isFleetStreamRoute("/dashboard/applications/")).toBe(true)
    expect(isFleetStreamRoute("/dashboard/application/")).toBe(true)
    expect(isFleetStreamRoute("/dashboard/insights/")).toBe(false)
    expect(isFleetStreamRoute("/dashboard/insights")).toBe(false)
    expect(isFleetStreamRoute("/login/")).toBe(false)
    expect(isFleetStreamRoute("/auth/callback")).toBe(false)
    expect(isFleetStreamRoute(null)).toBe(false)
  })

  it("formats FleetEvent into notification/toast JSON envelope", () => {
    const raw = formatFleetEventForNotifications(
      new FleetEvent({
        sequence: BigInt(7),
        eventType: "application",
        resourceType: "Application",
        namespace: "commerce",
        name: "checkout-api",
        phase: "Degraded",
        reason: "HealthCheckFailed",
        timestampMs: BigInt(1797384225000),
      }),
    )
    const parsed = JSON.parse(raw) as {
      seq: string
      type: string
      payload: { namespace: string; name: string; phase: string; resourceType: string; reason: string }
      timestamp: string
    }
    expect(parsed.seq).toBe("7")
    expect(parsed.type).toBe("application")
    expect(parsed.payload.namespace).toBe("commerce")
    expect(parsed.payload.name).toBe("checkout-api")
    expect(parsed.payload.phase).toBe("Degraded")
    expect(parsed.payload.resourceType).toBe("Application")
    expect(parsed.payload.reason).toBe("HealthCheckFailed")
    expect(parsed.timestamp).toContain("2026-12-16")
  })

  it("collects and deduplicates valid application targets for targeted cache invalidation", () => {
    const targets = collectApplicationTargets([
      { namespace: "commerce", name: "checkout-api" },
      { namespace: "commerce", name: "checkout-api" },
      { namespace: " ", name: "missing-ns" },
      { namespace: "payments", name: "" },
      { namespace: "payments", name: "ledger" },
    ])
    expect(targets).toEqual([
      { namespace: "commerce", name: "checkout-api" },
      { namespace: "payments", name: "ledger" },
    ])
  })

  it("classifies rollout and cluster stream events into targeted invalidation flags", () => {
    const plan = planStreamInvalidations([
      { resourceType: "Rollout", namespace: "commerce", name: "checkout-api" },
      { resourceType: "Cluster", namespace: "paprika-system", name: "prod-eu-1" },
      { resourceType: "Application", namespace: "payments", name: "ledger" },
    ])
    expect(plan.invalidateRollouts).toBe(true)
    expect(plan.invalidateClusters).toBe(true)
    expect(plan.applications).toEqual([
      { namespace: "commerce", name: "checkout-api" },
      { namespace: "payments", name: "ledger" },
    ])
  })
})
