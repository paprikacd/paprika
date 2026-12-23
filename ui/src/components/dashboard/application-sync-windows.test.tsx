import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

vi.mock("@/lib/use-application-data", () => ({
  applicationClient: {
    getApplicationSyncWindows: vi.fn(),
  },
}))

import { GetApplicationSyncWindowsResponse } from "@/gen/paprika/v1/api_pb"

import { ApplicationSyncWindows, deployHoursSay } from "./application-sync-windows"

function renderWithQuery(ui: React.ReactElement) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>)
}

// Synthetic review fixture from issue #243 / F26:
// 11 Nov 2026 Australia/Melbourne (AEDT = UTC+11).
// Now = 14:25 AEDT (03:25 UTC).
// Allow 14:00-16:00, Maintenance block 14:15-14:45, Settlement block 14:40-15:15.
// Combined block = 14:15-15:15. Next eligible = 15:15-16:00 AEDT (04:15-05:00 UTC).
function makeOverlappingBlocksFixture(): GetApplicationSyncWindowsResponse {
  const t = (iso: string) => BigInt(Date.parse(iso))
  return new GetApplicationSyncWindowsResponse({
    namespace: "payments",
    name: "checkout",
    stage: "production",
    availableStages: ["staging", "production"],
    effectiveTimezone: "Australia/Melbourne",
    evaluatedAtUnixMs: t("2026-11-11T03:25:00Z"),
    horizonStartUnixMs: t("2026-11-11T03:00:00Z"),
    horizonEndUnixMs: t("2026-11-11T05:00:00Z"),
    valid: true,
    syncPolicy: "Auto",
    current: {
      allowed: false,
      code: "BLOCKED_ACTIVE_BLOCK",
      reason: "Blocked by block rule #2 (15 14 * * *) until 14:45 AEDT. Block rules take precedence over active allow windows.",
      nextTransitionUnixMs: t("2026-11-11T03:45:00Z"),
      activeRuleIndexes: [0, 1],
      blockingRuleIndexes: [1],
      allowingRuleIndexes: [0],
    },
    rules: [
      {
        index: 0,
        kind: "Allow",
        schedule: "0 14 * * *",
        duration: "2h",
        timezone: "Australia/Melbourne",
        effectiveTimezone: "Australia/Melbourne",
        stages: ["production"],
        appliesToStage: true,
        valid: true,
        activeAtEvaluated: true,
      },
      {
        index: 1,
        kind: "Block",
        schedule: "15 14 * * *",
        duration: "30m",
        timezone: "Australia/Melbourne",
        effectiveTimezone: "Australia/Melbourne",
        stages: ["production"],
        appliesToStage: true,
        valid: true,
        activeAtEvaluated: true,
      },
      {
        index: 2,
        kind: "Block",
        schedule: "40 14 * * *",
        duration: "35m",
        timezone: "Australia/Melbourne",
        effectiveTimezone: "Australia/Melbourne",
        stages: ["production"],
        appliesToStage: true,
        valid: true,
        activeAtEvaluated: false,
      },
    ],
    intervals: [
      {
        startUnixMs: t("2026-11-11T03:00:00Z"),
        endUnixMs: t("2026-11-11T03:15:00Z"),
        allowed: true,
        code: "ALLOWED_WITHIN_ALLOW",
        reason: "Eligible by window rules: within allow rule #1 (0 14 * * *) with no active block.",
        activeRuleIndexes: [0],
        allowingRuleIndexes: [0],
      },
      {
        startUnixMs: t("2026-11-11T03:15:00Z"),
        endUnixMs: t("2026-11-11T03:40:00Z"),
        allowed: false,
        code: "BLOCKED_ACTIVE_BLOCK",
        reason: "Blocked by block rule #2 (15 14 * * *) until 14:45 AEDT.",
        activeRuleIndexes: [0, 1],
        blockingRuleIndexes: [1],
        allowingRuleIndexes: [0],
        containsEvaluatedAt: true,
      },
      {
        startUnixMs: t("2026-11-11T03:40:00Z"),
        endUnixMs: t("2026-11-11T03:45:00Z"),
        allowed: false,
        code: "BLOCKED_ACTIVE_BLOCK",
        reason: "Blocked by block rule #2 (15 14 * * *) and block rule #3 (40 14 * * *).",
        activeRuleIndexes: [0, 1, 2],
        blockingRuleIndexes: [1, 2],
        allowingRuleIndexes: [0],
      },
      {
        startUnixMs: t("2026-11-11T03:45:00Z"),
        endUnixMs: t("2026-11-11T04:15:00Z"),
        allowed: false,
        code: "BLOCKED_ACTIVE_BLOCK",
        reason: "Blocked by block rule #3 (40 14 * * *) until 15:15 AEDT.",
        activeRuleIndexes: [0, 2],
        blockingRuleIndexes: [2],
        allowingRuleIndexes: [0],
      },
      {
        startUnixMs: t("2026-11-11T04:15:00Z"),
        endUnixMs: t("2026-11-11T05:00:00Z"),
        allowed: true,
        code: "ALLOWED_WITHIN_ALLOW",
        reason: "Eligible by window rules: within allow rule #1 (0 14 * * *) with no active block.",
        activeRuleIndexes: [0],
        allowingRuleIndexes: [0],
      },
    ],
    combinedBlocks: [
      {
        startUnixMs: t("2026-11-11T03:15:00Z"),
        endUnixMs: t("2026-11-11T04:15:00Z"),
        ruleIndexes: [1, 2],
      },
    ],
    nextEligible: {
      startUnixMs: t("2026-11-11T04:15:00Z"),
      endUnixMs: t("2026-11-11T05:00:00Z"),
    },
    transitions: [
      { atUnixMs: t("2026-11-11T03:15:00Z"), ruleIndexes: [1], summary: "block rule #2 (15 14 * * *) starts" },
      { atUnixMs: t("2026-11-11T03:40:00Z"), ruleIndexes: [2], summary: "block rule #3 (40 14 * * *) starts" },
      { atUnixMs: t("2026-11-11T03:45:00Z"), ruleIndexes: [1], summary: "block rule #2 (15 14 * * *) ends" },
      { atUnixMs: t("2026-11-11T04:15:00Z"), ruleIndexes: [2], summary: "block rule #3 (40 14 * * *) ends" },
    ],
    eligibilityNotice:
      "Window eligibility reflects configured sync-window rules assuming unchanged configuration. It does not indicate release readiness, reserve an execution slot, establish queue position, or promise execution time.",
    manualOverrideNotice:
      "Manual sync overrides sync windows only when triggered through the separately authorized manual sync action; automatic sync and self-heal follow the combined window policy.",
  })
}

describe("ApplicationSyncWindows", () => {
  it("renders overlapping block forecast, separates next transition from next eligible, and updates inspector on selection", async () => {
    const user = userEvent.setup()
    const onManualSync = vi.fn()
    renderWithQuery(
      <ApplicationSyncWindows
        namespace="payments"
        name="checkout"
        initialData={makeOverlappingBlocksFixture()}
        onManualSync={onManualSync}
      />
    )

    expect(screen.getByText(/does not indicate release readiness/i)).toBeTruthy()

    const inspector = screen.getByRole("region", { name: "Selected stretch of deploy hours" })
    // Default selection is the interval containing Now (14:15-14:40).
    expect(within(inspector).getByRole("heading", { name: "Closed" })).toBeTruthy()
    expect(within(inspector).getByText(/Blocked by block rule #2/)).toBeTruthy()
    // One rule ends at 14:45, which is not the same as opening.
    expect(within(inspector).getByText(/14:45 .*when one rule starts or ends\. It may still stay closed/)).toBeTruthy()
    // Next eligible is 15:15-16:00, not 14:45.
    expect(within(inspector).getByText("Next opens").nextSibling).toHaveTextContent(/15:15 to 16:00/)

    // Select the 15:15-16:00 stretch on the road without executing any action.
    const road = screen.getByRole("group", { name: "Deploy hours ahead" })
    const stretches = within(road).getAllByRole("button")
    expect(stretches).toHaveLength(5)
    await user.click(stretches[4])
    expect(within(inspector).getByRole("heading", { name: "Open" })).toBeTruthy()
    expect(within(inspector).getByText(/Eligible by window rules: within allow rule #1/)).toBeTruthy()
    expect(within(inspector).getByText(/04:15 to 05:00 UTC/)).toBeTruthy()
    expect(onManualSync).not.toHaveBeenCalled()

    // The list holds the same stretches from the same evaluator intervals.
    await user.click(screen.getByRole("button", { name: "List" }))
    const rows = within(screen.getByRole("table")).getAllByRole("row")
    expect(rows).toHaveLength(6)
    await user.click(within(rows[2]).getByRole("button"))
    expect(within(inspector).getByText(/Blocked by block rule #2/)).toBeTruthy()

    await user.click(screen.getByRole("button", { name: "Changes ahead 4" }))
    expect(screen.getByText("block rule #3 (40 14 * * *) ends")).toBeTruthy()

    // The separately authorized manual sync is explicit and only runs on a press.
    await user.click(screen.getByRole("button", { name: "Sync production now anyway" }))
    expect(onManualSync).toHaveBeenCalledTimes(1)
  })

  it("says whether deploys may go now and when that changes", () => {
    const data = makeOverlappingBlocksFixture()
    expect(deployHoursSay(data)).toBe("production is closed for deploys. It opens in 50 min.")
    data.nextEligible = undefined
    expect(deployHoursSay(data)).toBe("production is closed for deploys, and does not open in the time shown.")
    data.valid = false
    expect(deployHoursSay(data)).toContain("not valid")
  })

  it("shows exact validation errors and zero fabricated forecast when configuration is invalid", () => {
    const invalid = new GetApplicationSyncWindowsResponse({
      namespace: "payments",
      name: "checkout",
      stage: "production",
      effectiveTimezone: "UTC",
      evaluatedAtUnixMs: BigInt(Date.parse("2026-11-11T03:25:00Z")),
      valid: false,
      current: {
        allowed: false,
        code: "BLOCKED_INVALID_CONFIG",
        reason: 'Blocked by invalid sync window configuration: timezone "Mars/Phobos": unknown time zone Mars/Phobos',
      },
      validationErrors: [
        {
          ruleIndex: 0,
          schedule: "0 14 * * *",
          duration: "2h",
          timezone: "Mars/Phobos",
          message: 'timezone "Mars/Phobos": unknown time zone Mars/Phobos',
        },
      ],
      rules: [
        {
          index: 0,
          kind: "Allow",
          schedule: "0 14 * * *",
          duration: "2h",
          timezone: "Mars/Phobos",
          effectiveTimezone: "Mars/Phobos",
          appliesToStage: true,
          valid: false,
          error: 'timezone "Mars/Phobos": unknown time zone Mars/Phobos',
        },
      ],
    })

    renderWithQuery(
      <ApplicationSyncWindows namespace="payments" name="checkout" initialData={invalid} />
    )

    expect(screen.getByRole("alert")).toHaveTextContent(/cannot be worked out until these are fixed/i)
    expect(screen.getByRole("alert")).toHaveTextContent(/Mars\/Phobos/)
    expect(screen.queryByRole("table")).toBeNull()
    expect(screen.queryByText(/Next opens/i)).toBeNull()
  })
})
