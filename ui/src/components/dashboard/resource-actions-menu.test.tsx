import { Code, ConnectError } from "@connectrpc/connect"
import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import {
  ResourceActionsMenu,
  actionsForResourceKind,
  extractCurrentReplicas,
  type ResourceActionsClient,
} from "@/components/dashboard/resource-actions-menu"
import { ApplyResourcePatchResponse, PatchType } from "@/gen/paprika/v1/api_pb"

describe("ResourceActionsMenu", () => {
  it("exposes curated actions per workload kind and hides menu for non-workloads", () => {
    expect(actionsForResourceKind("Deployment").map((a) => a.id)).toEqual([
      "restart",
      "scale",
      "pause",
      "resume",
    ])
    expect(actionsForResourceKind("StatefulSet").map((a) => a.id)).toEqual(["restart", "scale"])
    expect(actionsForResourceKind("DaemonSet").map((a) => a.id)).toEqual(["restart"])
    expect(actionsForResourceKind("ConfigMap")).toEqual([])
    expect(extractCurrentReplicas("spec:\n  replicas: 4\n")).toBe(4)

    const { container } = render(
      <ResourceActionsMenu
        applicationNamespace="prod"
        applicationName="web"
        resourceKind="ConfigMap"
        resourceName="cfg"
        resourceNamespace="prod"
      />,
    )
    expect(container.firstChild).toBeNull()
  })

  it("runs dry-run diff preview before applying restart and calls onApplied on confirm", async () => {
    const user = userEvent.setup()
    const onApplied = vi.fn()
    const applyResourcePatch = vi
      .fn()
      .mockResolvedValueOnce(
        new ApplyResourcePatchResponse({
          dryRun: true,
          applied: false,
          warning: "this change is outside Git and will be reverted on next sync",
          diff: "--- live\n+++ dry-run\n@@ -1,2 +1,2 @@\n+  restartedAt: 2026-12-14T00:00:00Z",
        }),
      )
      .mockResolvedValueOnce(
        new ApplyResourcePatchResponse({
          dryRun: false,
          applied: true,
          diff: "--- live\n+++ applied\n@@ -1,2 +1,2 @@\n+  restartedAt: 2026-12-14T00:00:00Z",
        }),
      )

    const client: ResourceActionsClient = { applyResourcePatch }

    render(
      <ResourceActionsMenu
        applicationNamespace="prod"
        applicationName="web"
        resourceKind="Deployment"
        resourceName="web-api"
        resourceNamespace="prod"
        client={client}
        onApplied={onApplied}
      />,
    )

    await user.click(screen.getByTestId("resource-actions-trigger"))
    await user.click(screen.getByRole("menuitem", { name: /Restart workload/ }))

    await waitFor(() =>
      expect(screen.getByText(/outside Git and will be reverted/)).toBeInTheDocument(),
    )
    expect(applyResourcePatch).toHaveBeenCalledTimes(1)
    expect(applyResourcePatch.mock.calls[0][0]).toMatchObject({
      kind: "Deployment",
      resourceName: "web-api",
      patchType: PatchType.MERGE_PATCH,
      confirm: false,
    })

    await user.click(screen.getByTestId("confirm-resource-action"))

    await waitFor(() =>
      expect(screen.getByRole("status")).toHaveTextContent(
        /Restart workload applied to Deployment\/web-api\./,
      ),
    )
    expect(applyResourcePatch).toHaveBeenCalledTimes(2)
    expect(applyResourcePatch.mock.calls[1][0].confirm).toBe(true)
    expect(onApplied).toHaveBeenCalledTimes(1)
  })

  it("validates scale replica bounds and previews then applies scale merge patch", async () => {
    const user = userEvent.setup()
    const applyResourcePatch = vi
      .fn()
      .mockResolvedValueOnce(
        new ApplyResourcePatchResponse({
          dryRun: true,
          applied: false,
          diff: "--- live\n+++ dry-run\n-  replicas: 2\n+  replicas: 5",
        }),
      )
      .mockResolvedValueOnce(
        new ApplyResourcePatchResponse({
          dryRun: false,
          applied: true,
          diff: "--- live\n+++ applied\n-  replicas: 2\n+  replicas: 5",
        }),
      )

    render(
      <ResourceActionsMenu
        applicationNamespace="prod"
        applicationName="web"
        resourceKind="Deployment"
        resourceName="web-api"
        resourceNamespace="prod"
        liveManifest={"spec:\n  replicas: 2\n"}
        client={{ applyResourcePatch }}
      />,
    )

    await user.click(screen.getByTestId("resource-actions-trigger"))
    await user.click(screen.getByRole("menuitem", { name: /Scale replicas/ }))

    const input = screen.getByLabelText(/Desired replicas/i)
    expect(input).toHaveValue(2)

    await user.clear(input)
    await user.type(input, "5")
    await user.click(screen.getByRole("button", { name: /Preview dry-run diff/i }))

    await waitFor(() => expect(screen.getByTestId("confirm-resource-action")).toBeInTheDocument())
    expect(applyResourcePatch.mock.calls[0][0]).toMatchObject({
      patch: '{"spec":{"replicas":5}}',
      confirm: false,
    })

    await user.click(screen.getByTestId("confirm-resource-action"))
    await waitFor(() => expect(applyResourcePatch).toHaveBeenCalledTimes(2))
    expect(applyResourcePatch.mock.calls[1][0]).toMatchObject({
      patch: '{"spec":{"replicas":5}}',
      confirm: true,
    })
  })

  it("reports permission refusals cleanly without claiming changes", async () => {
    const user = userEvent.setup()
    const applyResourcePatch = vi.fn().mockRejectedValue(
      new ConnectError("forbidden", Code.PermissionDenied),
    )

    render(
      <ResourceActionsMenu
        applicationNamespace="prod"
        applicationName="web"
        resourceKind="Deployment"
        resourceName="web-api"
        resourceNamespace="prod"
        client={{ applyResourcePatch }}
      />,
    )

    await user.click(screen.getByTestId("resource-actions-trigger"))
    await user.click(screen.getByRole("menuitem", { name: /Pause rollout/ }))

    await waitFor(() =>
      expect(screen.getByRole("alert")).toHaveTextContent(/do not have write permission/),
    )
    expect(screen.queryByTestId("confirm-resource-action")).not.toBeInTheDocument()
  })
})
