import { render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

const searchParamsState = vi.hoisted(() => ({ value: "" }))

vi.mock("next/navigation", () => ({
  useSearchParams: () => new URLSearchParams(searchParamsState.value),
}))

import {
  ReleaseTrainPlanWorkbench,
  type ReleaseTrainPlanClient,
} from "@/components/dashboard/release-train-plan"
import {
  ReleaseTrainCompatibilityStatus,
  ReleaseTrainDependencySource,
  ReleaseTrainDriftFinding,
  ReleaseTrainDriftKind,
  ReleaseTrainEvaluatedMember,
  ReleaseTrainMemberLinks,
  ReleaseTrainMemberReadiness,
  ReleaseTrainPinnedMember,
  ReleaseTrainPlanDetail,
  ReleaseTrainPlanState,
  ReleaseTrainPlanSummary,
  ReleaseTrainRollingSyncContext,
  ReleaseTrainBlocker,
  ReleaseTrainDependencyEdge,
} from "@/gen/paprika/v1/api_pb"

function buildCanonicalFixturePlan(stale = false): ReleaseTrainPlanDetail {
  return new ReleaseTrainPlanDetail({
    namespace: "production",
    name: "train-2026.11",
    project: "commerce",
    revision: 3,
    targetLabel: "mel-prod / production",
    primaryOwnerLabel: "commerce-prod · RollingSync",
    planState: stale ? ReleaseTrainPlanState.STALE : ReleaseTrainPlanState.NEEDS_REVIEW,
    planStateLabel: stale ? "Stale — refresh required" : "Needs review",
    planStale: stale,
    refreshCreatesNewRevision: stale,
    planningOnlyNotice:
      "Planning only — this version set carries no execution, approval, atomic deployment, or collective rollback authority.",
    members: [
      new ReleaseTrainEvaluatedMember({
        pinned: new ReleaseTrainPinnedMember({
          namespace: "production",
          name: "checkout",
          project: "commerce",
          applicationUid: "uid-app-checkout",
          releaseName: "rel-281",
          releaseUid: "uid-rel-281",
          version: "v2.8.1",
          sourceRevision: "v2.8.1",
          configId: "cfg-042",
          targetLabel: "mel-prod / production",
          ownerKind: "ApplicationSet",
          ownerNamespace: "production",
          ownerName: "commerce-prod",
          ownerController: "RollingSync",
          observedAtUnixMs: BigInt(Date.UTC(2026, 10, 11, 15, 0, 0)),
        }),
        readiness: ReleaseTrainMemberReadiness.VERIFYING,
        readinessLabel: "Verifying",
        stale,
        drift: stale
          ? [
              new ReleaseTrainDriftFinding({
                kind: ReleaseTrainDriftKind.CANDIDATE_REPLACED,
                memberKey: "production/checkout",
                field: "release",
                pinnedValue: "rel-281",
                liveValue: "rel-282",
                detail: "Live Release candidate changed since pinned.",
              }),
            ]
          : [],
        blockers: [
          new ReleaseTrainBlocker({
            code: "promotion_verifying",
            category: "verification",
            memberKey: "production/checkout",
            summary: "Verifying candidate",
            detail: "Promotion verification pipeline is still running.",
          }),
        ],
        rollingSync: new ReleaseTrainRollingSyncContext({
          applicationSetNamespace: "production",
          applicationSetName: "commerce-prod",
          strategyType: "RollingSync",
          stepIndex: 1,
          totalSteps: 2,
          maxUpdate: "1",
          ownerNote:
            "Owner-supplied ApplicationSet RollingSync context; this plan does not schedule waves or mutate generated children.",
        }),
        links: new ReleaseTrainMemberLinks({
          overviewUrl: "/dashboard/application/?namespace=production&name=checkout",
          promotionUrl: "/dashboard/application/?namespace=production&name=checkout&tab=promotion",
          preflightUrl: "/dashboard/application/?namespace=production&name=checkout&tab=preflight",
          journalUrl: "/dashboard/application/?namespace=production&name=checkout&tab=journal",
          ownerUrl: "/dashboard/applicationsets/detail/?namespace=production&name=commerce-prod",
        }),
      }),
      new ReleaseTrainEvaluatedMember({
        pinned: new ReleaseTrainPinnedMember({
          namespace: "production",
          name: "payments",
          project: "commerce",
          applicationUid: "uid-app-payments",
          releaseName: "rel-pay-114",
          releaseUid: "uid-rel-pay-114",
          version: "v1.14.0",
          sourceRevision: "sha-pay-114",
          configId: "cfg-pay-14",
          targetLabel: "mel-prod / production",
          ownerKind: "ApplicationSet",
          ownerNamespace: "production",
          ownerName: "commerce-prod",
          ownerController: "RollingSync",
          observedAtUnixMs: BigInt(Date.UTC(2026, 10, 11, 15, 0, 0)),
        }),
        readiness: ReleaseTrainMemberReadiness.READY,
        readinessLabel: "Ready",
        rollingSync: new ReleaseTrainRollingSyncContext({
          applicationSetNamespace: "production",
          applicationSetName: "commerce-prod",
          strategyType: "RollingSync",
          stepIndex: 1,
          totalSteps: 2,
          maxUpdate: "1",
          ownerNote:
            "Owner-supplied ApplicationSet RollingSync context; this plan does not schedule waves or mutate generated children.",
        }),
        links: new ReleaseTrainMemberLinks({
          overviewUrl: "/dashboard/application/?namespace=production&name=payments",
          promotionUrl: "/dashboard/application/?namespace=production&name=payments&tab=promotion",
          preflightUrl: "/dashboard/application/?namespace=production&name=payments&tab=preflight",
          journalUrl: "/dashboard/application/?namespace=production&name=payments&tab=journal",
          ownerUrl: "/dashboard/applicationsets/detail/?namespace=production&name=commerce-prod",
        }),
      }),
      new ReleaseTrainEvaluatedMember({
        pinned: new ReleaseTrainPinnedMember({
          namespace: "production",
          name: "inventory",
          project: "commerce",
          applicationUid: "uid-app-inventory",
          releaseName: "rel-inv-362",
          releaseUid: "uid-rel-inv-362",
          version: "v3.6.2",
          targetLabel: "mel-prod / production",
          ownerKind: "ApplicationSet",
          ownerNamespace: "production",
          ownerName: "commerce-prod",
          ownerController: "RollingSync",
          observedAtUnixMs: BigInt(Date.UTC(2026, 10, 11, 15, 0, 0)),
        }),
        readiness: ReleaseTrainMemberReadiness.BLOCKED_BY_WINDOW,
        readinessLabel: "Blocked by window",
        blockers: [
          new ReleaseTrainBlocker({
            code: "sync_window_blocked",
            category: "sync_window",
            memberKey: "production/inventory",
            summary: "Blocked by window",
            detail: "Settlement maintenance block active.",
          }),
        ],
        rollingSync: new ReleaseTrainRollingSyncContext({
          applicationSetNamespace: "production",
          applicationSetName: "commerce-prod",
          strategyType: "RollingSync",
          stepIndex: 2,
          totalSteps: 2,
          maxUpdate: "50%",
          ownerNote:
            "Owner-supplied ApplicationSet RollingSync context; this plan does not schedule waves or mutate generated children.",
        }),
        links: new ReleaseTrainMemberLinks({
          overviewUrl: "/dashboard/application/?namespace=production&name=inventory",
          promotionUrl: "/dashboard/application/?namespace=production&name=inventory&tab=promotion",
          preflightUrl: "/dashboard/application/?namespace=production&name=inventory&tab=preflight",
          journalUrl: "/dashboard/application/?namespace=production&name=inventory&tab=journal",
          ownerUrl: "/dashboard/applicationsets/detail/?namespace=production&name=commerce-prod",
        }),
      }),
    ],
    dependencies: [
      new ReleaseTrainDependencyEdge({
        fromNamespace: "production",
        fromName: "checkout",
        toNamespace: "production",
        toName: "payments",
        source: ReleaseTrainDependencySource.DECLARED_COMPATIBILITY,
        compatibilityStatus: ReleaseTrainCompatibilityStatus.COMPATIBLE,
        resolved: true,
        note: "API v2 compatibility verified in staging",
      }),
      new ReleaseTrainDependencyEdge({
        fromNamespace: "production",
        fromName: "inventory",
        toNamespace: "production",
        toName: "payments",
        source: ReleaseTrainDependencySource.OBSERVED_OWNER,
        resolved: true,
        note: "Owner commerce-prod RollingSync step 2 follows step 1",
      }),
    ],
  })
}

describe("ReleaseTrainPlanWorkbench", () => {
  beforeEach(() => {
    searchParamsState.value = ""
  })

  it("draws each release as a stop, says what holds the train, and offers nothing that moves it", async () => {
    const plan = buildCanonicalFixturePlan(false)
    const client: ReleaseTrainPlanClient = {
      listReleaseTrainPlans: vi.fn().mockResolvedValue({
        plans: [
          new ReleaseTrainPlanSummary({
            namespace: "production",
            name: "train-2026.11",
            project: "commerce",
            revision: 3,
            planStateLabel: "Needs review",
            memberCount: 3,
            readyCount: 1,
          }),
        ],
        planningOnlyNotice: plan.planningOnlyNotice,
      }),
      getReleaseTrainPlan: vi.fn().mockResolvedValue({ plan }),
      reviewReleaseTrainPlan: vi.fn().mockResolvedValue({ plan }),
      saveReleaseTrainPlan: vi.fn().mockResolvedValue({ plan, revisionCreated: false, unchangedNoop: true }),
      listApplications: vi.fn().mockResolvedValue({ applications: [] }),
    }

    render(<ReleaseTrainPlanWorkbench client={client} />)

    await screen.findByRole("heading", { level: 1, name: "train-2026.11" })
    expect(
      screen.getByText(
        "3 releases that go to mel-prod / production together. 1 is ready, and 2 hold it.",
      ),
    ).toBeInTheDocument()
    expect(screen.getByText("Needs review")).toBeInTheDocument()

    const stops = within(screen.getByRole("list", { name: "Releases on this train" }))
      .getAllByRole("listitem")
      .map((stop) => stop.textContent)
    expect(stops).toEqual([
      "checkoutv2.8.1Verifying",
      "paymentsv1.14.0Ready",
      "inventoryv3.6.2Blocked by window",
      "mel-prod / production1 of 3 ready",
    ])

    expect(
      screen.getByRole("heading", { name: "inventory: blocked by window" }),
    ).toBeInTheDocument()
    expect(screen.getByText("Settlement maintenance block active.")).toBeInTheDocument()

    // A link somebody declared says whether they fit; one that was only seen does not.
    const links = screen.getByRole("tabpanel", { name: "Who depends on whom" })
    expect(within(links).getByText(/^Said by a person/)).toBeInTheDocument()
    expect(within(links).getByText(/^Seen in the owner's order/)).toBeInTheDocument()
    expect(within(links).getAllByText("Fits")).toHaveLength(1)

    // Strict non-execution contract: never offer Deploy all / Approve all / Atomic deploy / Collective rollback!
    expect(screen.queryByRole("button", { name: /deploy all/i })).not.toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /approve all/i })).not.toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /rollback all/i })).not.toBeInTheDocument()

    const user = userEvent.setup()
    await user.click(screen.getByRole("tab", { name: "Waves" }))
    expect(screen.getByText(/this plan does not schedule waves/)).toBeInTheDocument()
    expect(screen.getByText(/Wave 2 of 2\. 50% at a time/)).toBeInTheDocument()

    // Pressing its stop opens what was pinned, what holds it, and its own pages.
    await user.click(screen.getByRole("button", { name: /^inventory/ }))
    const about = screen.getByRole("tabpanel", { name: "inventory" })
    expect(within(about).getByText("rel-inv-362")).toBeInTheDocument()
    expect(within(about).getByText("Settlement maintenance block active.")).toBeInTheDocument()
    expect(within(about).getByRole("link", { name: "Promotion" })).toHaveAttribute(
      "href",
      expect.stringContaining("name=inventory&tab=promotion"),
    )
  })

  it("surfaces stale pin drift and creates a new revision on Refresh pins", async () => {
    const stalePlan = buildCanonicalFixturePlan(true)
    const refreshedPlan = buildCanonicalFixturePlan(false)
    refreshedPlan.revision = 4

    const saveMock = vi.fn().mockResolvedValue({
      plan: refreshedPlan,
      revisionCreated: true,
      unchangedNoop: false,
    })
    const client: ReleaseTrainPlanClient = {
      listReleaseTrainPlans: vi.fn().mockResolvedValue({
        plans: [
          new ReleaseTrainPlanSummary({
            namespace: "production",
            name: "train-2026.11",
            project: "commerce",
            revision: 3,
            planStateLabel: "Stale — refresh required",
            planStale: true,
            memberCount: 3,
            readyCount: 1,
          }),
        ],
        planningOnlyNotice: stalePlan.planningOnlyNotice,
      }),
      getReleaseTrainPlan: vi.fn().mockResolvedValue({ plan: stalePlan }),
      reviewReleaseTrainPlan: vi.fn().mockResolvedValue({ plan: refreshedPlan }),
      saveReleaseTrainPlan: saveMock,
      listApplications: vi.fn().mockResolvedValue({ applications: [] }),
    }

    render(<ReleaseTrainPlanWorkbench client={client} />)

    const refreshBtn = await screen.findByRole("button", { name: /refresh pins \(rev 04\)/i })
    const user = userEvent.setup()
    await user.click(refreshBtn)

    await waitFor(() => {
      expect(saveMock).toHaveBeenCalledWith(
        expect.objectContaining({
          name: "train-2026.11",
          expectedRevision: 3,
        })
      )
    })
    expect(await screen.findByText(/Saved train-2026\.11, revision 04/i)).toBeInTheDocument()
  })

  it("starts a new train empty, and puts the train on screen back when that is dropped", async () => {
    const plan = buildCanonicalFixturePlan(true)
    const saveMock = vi
      .fn()
      .mockResolvedValue({ plan, revisionCreated: true, unchangedNoop: false })
    const client: ReleaseTrainPlanClient = {
      listReleaseTrainPlans: vi.fn().mockResolvedValue({ plans: [], planningOnlyNotice: "" }),
      getReleaseTrainPlan: vi.fn().mockResolvedValue({ plan }),
      reviewReleaseTrainPlan: vi.fn(),
      saveReleaseTrainPlan: saveMock,
      listApplications: vi.fn().mockResolvedValue({ applications: [] }),
    }
    searchParamsState.value = "namespace=production&name=train-2026.11"
    render(<ReleaseTrainPlanWorkbench client={client} />)
    const user = userEvent.setup()

    await user.click(await screen.findByRole("button", { name: "New train" }))
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("")
    expect(screen.getByRole("button", { name: "Save the train" })).toBeDisabled()
    // Refreshing saves the draft, so it waits until the draft is this train again.
    expect(screen.getByRole("button", { name: /refresh pins/i })).toBeDisabled()

    await user.click(screen.getByRole("button", { name: "Close" }))
    await user.click(screen.getByRole("button", { name: /refresh pins/i }))
    expect(saveMock).toHaveBeenCalledWith(
      expect.objectContaining({ name: "train-2026.11", expectedRevision: 3 }),
    )
    expect(saveMock.mock.calls[0][0].members).toHaveLength(3)
  })

  it("says there is no train yet and opens the editor from there", async () => {
    const client: ReleaseTrainPlanClient = {
      listReleaseTrainPlans: vi.fn().mockResolvedValue({ plans: [], planningOnlyNotice: "" }),
      getReleaseTrainPlan: vi.fn(),
      reviewReleaseTrainPlan: vi.fn(),
      saveReleaseTrainPlan: vi.fn(),
      listApplications: vi.fn().mockResolvedValue({ applications: [] }),
    }
    render(<ReleaseTrainPlanWorkbench client={client} />)

    expect(await screen.findByRole("heading", { name: "No train yet" })).toBeInTheDocument()
    await userEvent.click(screen.getByRole("button", { name: "New train" }))
    expect(screen.getByRole("heading", { name: "A new train" })).toBeInTheDocument()
  })
})
