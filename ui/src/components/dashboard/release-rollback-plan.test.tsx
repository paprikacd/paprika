import { describe, expect, it, vi } from "vitest"
import { render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"

import { ReleaseRollbackPlanPanel } from "@/components/dashboard/release-rollback-plan"
import {
  GetReleaseRollbackPlanResponse,
  RollbackCandidateSummary,
  RollbackPlanBlocker,
  RollbackReleaseIdentity,
  RollbackReleaseResponse,
  RollbackResourceDelta,
  RollbackTargetIdentity,
} from "@/gen/paprika/v1/api_pb"

function f24Plan(overrides: Partial<GetReleaseRollbackPlanResponse> = {}) {
  return new GetReleaseRollbackPlanResponse({
    applicationName: "checkout",
    planVersion: "rbp-042a1b2c3d4e",
    observedAtUnixMs: BigInt(1700000000000),
    eligible: true,
    selectionMode: "controller-selected",
    currentRelease: new RollbackReleaseIdentity({
      namespace: "payments",
      name: "rel-281",
      uid: "uid-rel-281",
      phase: "Complete",
      revision: "v2.8.1",
      snapshotName: "snap-281",
      snapshotRetained: true,
    }),
    restoreSnapshot: new RollbackReleaseIdentity({
      namespace: "payments",
      name: "rel-280",
      uid: "uid-rel-280",
      phase: "Complete",
      revision: "v2.8.0",
      snapshotName: "snap-280",
      snapshotUid: "uid-snap-280",
      snapshotHash: "sha256:45b2d12099998888",
      snapshotRetained: true,
    }),
    target: new RollbackTargetIdentity({
      stageName: "production",
      stageUid: "uid-stage-prod",
      ring: 2,
      clusterName: "mel-prod",
      clusterMode: "direct",
      targetConfigHash: "sha256:abcdef1234567890",
      stageAvailable: true,
    }),
    changes: [
      new RollbackResourceDelta({
        apiVersion: "apps/v1",
        kind: "Deployment",
        namespace: "payments",
        name: "checkout-api",
        changeKind: "modify",
        fieldSummary: "Image",
        beforeSummary: "ghcr.io/acme/checkout@sha256:8ac491bf",
        afterSummary: "ghcr.io/acme/checkout@sha256:45b2d120",
        summary: "Image changes",
      }),
      new RollbackResourceDelta({
        apiVersion: "v1",
        kind: "ConfigMap",
        namespace: "payments",
        name: "checkout-config",
        changeKind: "modify",
        fieldSummary: "Config",
        beforeSummary: "config-42",
        afterSummary: "config-39",
        summary: "Config changes",
      }),
      new RollbackResourceDelta({
        apiVersion: "v1",
        kind: "Service",
        namespace: "payments",
        name: "checkout",
        changeKind: "unchanged",
        fieldSummary: "State",
        summary: "Unchanged",
      }),
    ],
    candidates: [
      new RollbackCandidateSummary({
        name: "rel-280",
        phase: "Complete",
        revision: "v2.8.0",
        snapshotName: "snap-280",
        snapshotRetained: true,
        controllerSelected: true,
      }),
      new RollbackCandidateSummary({
        name: "rel-279",
        phase: "Superseded",
        revision: "v2.7.9",
        snapshotName: "snap-279",
        snapshotRetained: true,
        controllerSelected: false,
      }),
    ],
    scopeNotice:
      "Resource rollback only: re-applies retained Kubernetes manifests to the target cluster. Database changes and migrations are not implicitly reversed.",
    syncBehaviorNotice:
      "Auto sync is enabled: a new source commit may converge desired Git state unless source is reverted.",
    ...overrides,
  })
}

describe("ReleaseRollbackPlanPanel", () => {
  it("keeps Current release and Restore snapshot distinct, renders F24 ledger, and executes on confirmation", async () => {
    const onExecute = vi.fn()
    const onSelectRestoreRelease = vi.fn()
    render(
      <ReleaseRollbackPlanPanel
        sourceReleaseName="rel-281"
        plan={f24Plan()}
        loading={false}
        loadError={null}
        submitting={false}
        actionError={null}
        receipt={null}
        selectedRestoreRelease=""
        onSelectRestoreRelease={onSelectRestoreRelease}
        onRefresh={vi.fn()}
        onExecute={onExecute}
        onClose={vi.fn()}
      />
    )

    // What changes comes first, and what does not is named too.
    const changes = screen.getByRole("table", { name: "What going back changes" })
    expect(within(changes).getByText("checkout-api")).toBeInTheDocument()
    expect(within(changes).getByText("ghcr.io/acme/checkout@sha256:45b2d120")).toBeInTheDocument()
    expect(within(changes).queryByText("checkout")).not.toBeInTheDocument()
    expect(screen.getByText("1 object stays the same")).toBeInTheDocument()

    await userEvent.click(screen.getByRole("button", { name: "What it covers" }))
    expect(screen.getByText("production on mel-prod")).toBeInTheDocument()
    expect(screen.getByText(/Resource rollback only:/)).toBeInTheDocument()
    expect(screen.getByText(/Auto sync is enabled:/)).toBeInTheDocument()

    await userEvent.click(screen.getByRole("button", { name: "From and to" }))
    const now = screen.getByRole("heading", { name: "Now" }).parentElement!
    expect(now).toHaveTextContent("rel-281")
    expect(now).toHaveTextContent("v2.8.1")
    expect(now).toHaveTextContent("uid-rel-281")
    const then = screen.getByRole("heading", { name: "Then" }).parentElement!
    expect(then).toHaveTextContent("rel-280")
    expect(then).toHaveTextContent("v2.8.0")
    expect(then).toHaveTextContent("snap-280")

    // Alternate snapshot selection calls back cleanly without executing
    await userEvent.selectOptions(screen.getByLabelText("Go back to another"), "rel-279")
    expect(onSelectRestoreRelease).toHaveBeenCalledWith("rel-279")
    expect(onExecute).not.toHaveBeenCalled()

    await userEvent.click(screen.getByRole("button", { name: "Go back to rel-280" }))
    expect(onExecute).toHaveBeenCalledTimes(1)
  })

  it("disables execution and surfaces specific blockers when snapshot is unavailable", () => {
    const blocked = f24Plan({
      eligible: false,
      blockers: [
        new RollbackPlanBlocker({
          code: "SNAPSHOT_UNAVAILABLE",
          message: 'Restore snapshot ConfigMap "snap-280" is missing or was garbage-collected.',
        }),
      ],
    })

    render(
      <ReleaseRollbackPlanPanel
        sourceReleaseName="rel-281"
        plan={blocked}
        loading={false}
        loadError={null}
        submitting={false}
        actionError={null}
        receipt={null}
        selectedRestoreRelease=""
        onSelectRestoreRelease={vi.fn()}
        onRefresh={vi.fn()}
        onExecute={vi.fn()}
        onClose={vi.fn()}
      />
    )

    expect(screen.getByRole("button", { name: "Cannot go back" })).toBeDisabled()
    expect(screen.getByRole("alert")).toHaveTextContent("garbage-collected")
  })

  it("shows stale-plan error with Refresh plan CTA and distinct receipt after acceptance", async () => {
    const onRefresh = vi.fn()
    const { rerender } = render(
      <ReleaseRollbackPlanPanel
        sourceReleaseName="rel-281"
        plan={f24Plan()}
        loading={false}
        loadError={null}
        submitting={false}
        actionError="target Stage/Cluster routing changed since rollback plan; refresh rollback plan"
        receipt={null}
        selectedRestoreRelease=""
        onSelectRestoreRelease={vi.fn()}
        onRefresh={onRefresh}
        onExecute={vi.fn()}
        onClose={vi.fn()}
      />
    )

    expect(screen.getByRole("alert")).toHaveTextContent("target Stage/Cluster routing changed")
    await userEvent.click(screen.getByRole("button", { name: "Work it out again" }))
    expect(onRefresh).toHaveBeenCalledTimes(1)

    rerender(
      <ReleaseRollbackPlanPanel
        sourceReleaseName="rel-281"
        plan={f24Plan()}
        loading={false}
        loadError={null}
        submitting={false}
        actionError={null}
        receipt={
          new RollbackReleaseResponse({
            currentReleaseName: "rel-281",
            currentReleaseUid: "uid-rel-281",
            restoreReleaseName: "rel-280",
            restoreReleaseUid: "uid-rel-280",
            snapshotName: "snap-280",
            snapshotHash: "sha256:45b2d12099998888",
            planVersion: "rbp-042a1b2c3d4e",
          })
        }
        selectedRestoreRelease=""
        onSelectRestoreRelease={vi.fn()}
        onRefresh={onRefresh}
        onExecute={vi.fn()}
        onClose={vi.fn()}
      />
    )

    const status = screen.getByRole("status")
    expect(status).toHaveTextContent("Current release: rel-281 (uid-rel-281)")
    expect(status).toHaveTextContent("Goes back to: rel-280 / snap-280")
    expect(screen.getByRole("button", { name: "Asked to go back" })).toBeDisabled()
  })
})
