import { act, fireEvent, render, renderHook, screen } from "@testing-library/react"
import { useState, type ReactNode } from "react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { readDashboardLink, serialiseDashboardView, useDashboardView, type ViewAction } from "../dashboard-view"
import { GammaSelect } from "../gamma/select"
import { HostBridgeProvider, HostLink, useHostBridge, type InsightsHostBridge } from "./host-bridge"
import { PortalContainerProvider, usePortalContainer, useShortcutTarget } from "./portal-container"

afterEach(() => {
  vi.restoreAllMocks()
  window.history.replaceState(null, "", "/")
})

/** Serialises a view with the bridge of the provider it renders under. It re-renders on its own, as a live view does. */
function ViewHref({ testId }: { testId: string }) {
  const bridge = useHostBridge()
  const [step, setStep] = useState(0)
  return (
    <>
      <output data-testid={testId}>{serialiseDashboardView({ dashboardId: "ops", variables: { step: String(step) } }, { bridge })}</output>
      <button type="button" onClick={() => setStep((value) => value + 1)}>Step {testId}</button>
    </>
  )
}

describe("two host bridges on one page (Review Focus 1)", () => {
  it("keeps each instance's basePath and onNavigate", () => {
    const first = vi.fn()
    const second = vi.fn()
    render(
      <>
        <HostBridgeProvider bridge={{ basePath: "/first/insights/", onNavigate: first }}>
          <HostLink href="/first/target">First link</HostLink>
          <ViewHref testId="first-view" />
        </HostBridgeProvider>
        <HostBridgeProvider bridge={{ basePath: "/second/insights/", onNavigate: second }}>
          <HostLink href="/second/target">Second link</HostLink>
          <ViewHref testId="second-view" />
        </HostBridgeProvider>
      </>,
    )
    // Each view changes after both instances have mounted, so neither reads the other's bridge.
    fireEvent.click(screen.getByRole("button", { name: "Step first-view" }))
    fireEvent.click(screen.getByRole("button", { name: "Step second-view" }))
    fireEvent.click(screen.getByRole("button", { name: "Step first-view" }))
    fireEvent.click(screen.getByRole("link", { name: "First link" }))
    fireEvent.click(screen.getByRole("link", { name: "Second link" }))
    expect(first).toHaveBeenCalledExactlyOnceWith("/first/target")
    expect(second).toHaveBeenCalledExactlyOnceWith("/second/target")
    expect(screen.getByTestId("first-view").textContent).toMatch(/^\/first\/insights\/\?dashboard=ops&vars=/)
    expect(screen.getByTestId("second-view").textContent).toMatch(/^\/second\/insights\/\?dashboard=ops&vars=/)
  })
})

describe("memory routing", () => {
  const memory: InsightsHostBridge = { routing: "memory", basePath: "/embedded/", initialView: "?dashboard=ops&range=6h" }
  const wrapper = ({ children }: { children: ReactNode }) => <HostBridgeProvider bridge={memory}>{children}</HostBridgeProvider>

  it("never writes the address or history for any view action", () => {
    window.history.replaceState(null, "", "/host/page?keep=1")
    const href = location.href
    const length = history.length
    const push = vi.spyOn(window.history, "pushState")
    const replace = vi.spyOn(window.history, "replaceState")
    const { result } = renderHook(() => useDashboardView("ops", false), { wrapper })
    const steps: [ViewAction, Parameters<typeof result.current.apply>[0]][] = [
      ["variables", { dashboardId: "ops", variables: { env: "prod" } }],
      ["range", { dashboardId: "ops", variables: { env: "prod" }, range: "24h" }],
      ["brush", { dashboardId: "ops", customTimeRange: { from: "2026-01-01T00:00:00.000Z", to: "2026-01-01T01:00:00.000Z" } }],
      ["navigate", { dashboardId: "other" }],
    ]
    for (const [action, state] of steps) act(() => result.current.apply(state, action))
    expect(push).not.toHaveBeenCalled()
    expect(replace).not.toHaveBeenCalled()
    expect(history.length).toBe(length)
    expect(location.href).toBe(href)
  })

  it("reads the link from initialView, not the host address", () => {
    window.history.replaceState(null, "", "/host/page?dashboard=host-owned")
    expect(readDashboardLink(memory).navigation).toEqual({ dashboardId: "ops", range: "6h" })
    expect(readDashboardLink({ routing: "memory" }).navigation).toBeNull()
    expect(readDashboardLink({}).navigation).toEqual({ dashboardId: "host-owned" })
  })
})

describe("portal container", () => {
  it("renders an opened GammaSelect menu inside the provided container", () => {
    const container = document.createElement("div")
    render(
      <PortalContainerProvider container={container}>
        <GammaSelect aria-label="Range" value="a" onValueChange={() => {}} options={[{ value: "a", label: "A" }, { value: "b", label: "B" }]} />
      </PortalContainerProvider>,
    )
    fireEvent.click(screen.getByRole("combobox", { name: "Range" }))
    const listbox = container.querySelector("[role=listbox]")
    expect(listbox).not.toBeNull()
    expect(document.body.querySelector("[data-gamma-portal]")).toBeNull()
  })

  it("defaults to document.body and document, and scopes shortcuts to a shadow root", () => {
    const { result } = renderHook(() => ({ container: usePortalContainer(), target: useShortcutTarget() }))
    expect(result.current.container).toBe(document.body)
    expect(result.current.target).toBe(document)
    const host = document.createElement("div")
    const shadow = host.attachShadow({ mode: "open" })
    const portal = document.createElement("div")
    shadow.appendChild(portal)
    const scoped = renderHook(() => useShortcutTarget(), {
      wrapper: ({ children }) => <PortalContainerProvider container={portal}>{children}</PortalContainerProvider>,
    })
    expect(scoped.result.current).toBe(shadow)
  })
})
