import { describe, expect, it, vi } from "vitest"
import { render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { Release } from "@/gen/paprika/v1/api_pb"
import { ApplicationReleaseHistory, releasesSay } from "@/components/dashboard/application-release-history"

function makeRelease(index: number) {
  return new Release({
    name: `release-${String(index).padStart(2, "0")}`,
    namespace: "apps",
    application: "checkout-api",
    phase: index % 2 === 0 ? "Complete" : "Running",
    pipeline: "checkout-pipeline",
    target: "prod",
    createdAt: BigInt(1_700_000_000 + index),
    policyResults: [],
  })
}

describe("ApplicationReleaseHistory", () => {
  it("paginates app-scoped releases instead of rendering every release", async () => {
    const user = userEvent.setup()
    const releases = Array.from({ length: 10 }, (_, index) => makeRelease(index + 1))

    render(
      <ApplicationReleaseHistory
        releases={releases}
        onRollback={vi.fn()}
      />,
    )

    const list = screen.getByRole("table", { name: "Releases for this application, newest first" })
    expect(screen.getByText("1 to 8 of 10, newest first")).toBeInTheDocument()
    expect(within(list).getByText("release-01")).toBeInTheDocument()
    expect(within(list).getByText("release-08")).toBeInTheDocument()
    expect(within(list).queryByText("release-09")).not.toBeInTheDocument()
    expect(screen.getByText("Page 1 of 2")).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: /next releases/i }))

    expect(screen.getByText("9 to 10 of 10, newest first")).toBeInTheDocument()
    expect(within(list).getByText("release-09")).toBeInTheDocument()
    expect(within(list).getByText("release-10")).toBeInTheDocument()
    expect(within(list).queryByText("release-01")).not.toBeInTheDocument()
    expect(screen.getByRole("button", { name: /next releases/i })).toBeDisabled()
  })

  it("routes rollback actions for visible releases", async () => {
    const user = userEvent.setup()
    const onRollback = vi.fn()

    render(
      <ApplicationReleaseHistory
        releases={[makeRelease(1)]}
        onRollback={onRollback}
      />,
    )

    await user.click(screen.getByRole("button", { name: "Review rollback for release-01" }))

    expect(onRollback).toHaveBeenCalledWith(expect.objectContaining({ name: "release-01" }))
  })

  it("reads one release at a time and opens its way back from there", async () => {
    const onRollback = vi.fn()
    render(<ApplicationReleaseHistory releases={[makeRelease(2), makeRelease(1)]} currentReleaseName="release-02" onRollback={onRollback} />)

    expect(screen.getByRole("heading", { name: "release-02" })).toBeInTheDocument()
    await userEvent.click(screen.getByRole("button", { name: "release-01, Running" }))
    expect(screen.getByRole("heading", { name: "release-01" })).toBeInTheDocument()
    await userEvent.click(screen.getByRole("button", { name: "See what going back changes" }))
    expect(onRollback).toHaveBeenCalledWith(expect.objectContaining({ name: "release-01" }))
  })

  it("sums up the releases in one sentence", () => {
    expect(releasesSay([])).toBe("No releases are recorded for this application.")
    expect(releasesSay([makeRelease(2)])).toBe("1 release. None failed or went back.")
    const day = 86_400
    expect(
      releasesSay([
        new Release({ name: "b", phase: "Failed", createdAt: BigInt(1_700_000_000 + 3 * day) }),
        new Release({ name: "a", phase: "RolledBack", createdAt: BigInt(1_700_000_000) }),
      ]),
    ).toBe("2 releases in 3 days. 1 failed and 1 went back.")
  })
})
