import { forwardRef, type AnchorHTMLAttributes } from "react"
import { fireEvent, render, screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { buildDashboardURL } from "../drilldown"
import { serialiseDashboardView } from "../dashboard-view"
import {
  bridgeBasePath,
  bridgeDemoHome,
  HostBridgeProvider,
  HostLink,
  resolveHostPath,
  useHostBridge,
  type HostLinkProps,
  type InsightsHostBridge,
} from "./host-bridge"

afterEach(() => {
  window.history.replaceState(null, "", "/")
})

function renderLink(bridge: InsightsHostBridge, href = "/dashboard/insights/?dashboard=a") {
  return render(
    <HostBridgeProvider bridge={bridge}>
      <HostLink href={href}>Open</HostLink>
    </HostBridgeProvider>,
  )
}

describe("HostLink", () => {
  it("renders the host's LinkComponent with the resolved href", () => {
    const hrefs: string[] = []
    const FrameworkLink = forwardRef<HTMLAnchorElement, HostLinkProps & AnchorHTMLAttributes<HTMLAnchorElement>>(
      function FrameworkLink({ href, children, ...rest }, ref) {
        hrefs.push(href)
        return <a ref={ref} data-framework-link="" href={`/framework${href}`} {...rest}>{children}</a>
      },
    )
    renderLink({ LinkComponent: FrameworkLink, observabilityPath: "/console/observe/" }, "/dashboard/observability/")
    const link = screen.getByRole("link", { name: "Open" })
    expect(link).toHaveAttribute("data-framework-link")
    expect(link).toHaveAttribute("href", "/framework/console/observe/")
    expect(hrefs).toEqual(["/console/observe/"])
  })

  it("without a LinkComponent, prevents the browser navigation and hands the href to onNavigate", () => {
    const onNavigate = vi.fn()
    const onEvent = vi.fn()
    renderLink({ onNavigate, onEvent })
    const link = screen.getByRole("link", { name: "Open" })
    expect(link).toHaveAttribute("href", "/dashboard/insights/?dashboard=a")
    const click = new MouseEvent("click", { bubbles: true, cancelable: true })
    fireEvent(link, click)
    expect(click.defaultPrevented).toBe(true)
    expect(onNavigate).toHaveBeenCalledWith("/dashboard/insights/?dashboard=a")
    expect(onEvent).toHaveBeenCalledWith(expect.objectContaining({ type: "navigate", payload: { href: "/dashboard/insights/?dashboard=a" } }))
  })

  it("leaves an ordinary link alone when the host gives no navigation hook", () => {
    renderLink({})
    const link = screen.getByRole("link", { name: "Open" })
    const click = new MouseEvent("click", { bubbles: true, cancelable: true })
    // happy-dom would navigate the test window; the default is stopped after the handler has run.
    link.addEventListener("click", (event) => { expect(event.defaultPrevented).toBe(false); event.preventDefault() })
    fireEvent(link, click)
  })

  it("resolves the observability route to the bridge's observabilityPath", () => {
    renderLink({ observabilityPath: "/paprika/dashboard/observability/" }, "/dashboard/observability/")
    expect(screen.getByRole("link", { name: "Open" })).toHaveAttribute("href", "/paprika/dashboard/observability/")
  })
})

describe("host bridge paths", () => {
  it("resolves a custom basePath, observabilityPath and demoHome, and standalone defaults", () => {
    const bridge: InsightsHostBridge = {
      basePath: "/dashboard/insights/",
      observabilityPath: "/console/observe/",
      demoHome: "https://paprika.dev/demo",
    }
    expect(bridgeBasePath(bridge)).toBe("/dashboard/insights/")
    expect(bridgeDemoHome(bridge)).toBe("https://paprika.dev/demo")
    expect(resolveHostPath("/dashboard/observability/", bridge)).toBe("/console/observe/")
    expect(resolveHostPath("/other/route", bridge)).toBe("/other/route")

    expect(bridgeDemoHome({})).toBe("")
    expect(resolveHostPath("/dashboard/observability/", {})).toBe("/dashboard/observability/")
  })

  it("builds dashboard links under the bridge's basePath while refusing open redirects and traversal", () => {
    // The host's route is the bridge's basePath, which serialiseDashboardView passes as both the base and the route.
    expect(buildDashboardURL({ dashboardId: "service-overview" }, "/", "/")).toBe("/?dashboard=service-overview")
    expect(serialiseDashboardView({ dashboardId: "service-overview" }, { bridge: { basePath: "/" } })).toBe("/?dashboard=service-overview")
    expect(buildDashboardURL({ dashboardId: "service-overview" }, "/mfe/insights/", "/mfe/insights/")).toBe("/mfe/insights/?dashboard=service-overview")

    expect(() => buildDashboardURL({ dashboardId: "service-overview" }, "//evil.example/")).toThrow()
    expect(() => buildDashboardURL({ dashboardId: "service-overview" }, "/../etc/passwd")).toThrow()
    expect(() => buildDashboardURL({ dashboardId: "service-overview" }, "/untrusted/path")).toThrow()
  })

  it("writes dashboard views under the console's base path (Review Focus 2)", () => {
    // The address is not under the base path, so only the bridge can supply it.
    window.history.replaceState(null, "", "/")
    function Href() {
      return <output>{serialiseDashboardView({ dashboardId: "a" }, { bridge: useHostBridge() })}</output>
    }
    render(<HostBridgeProvider bridge={{ basePath: "/paprika/dashboard/insights/" }}><Href /></HostBridgeProvider>)
    expect(screen.getByRole("status").textContent?.startsWith("/paprika/dashboard/insights/?dashboard=a")).toBe(true)
  })
})
