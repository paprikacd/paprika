import React, { createContext, useContext } from "react"

export interface HostLinkProps extends React.AnchorHTMLAttributes<HTMLAnchorElement> {
  href: string
  children?: React.ReactNode
}

export interface InsightsHostEvent {
  type: "navigate" | "open-application" | "back" | "dashboard-change" | "mock-query"
  payload?: Record<string, unknown>
  timestamp: number
}

export interface InsightsHostBridge {
  /** Base URL pathname where the Insights micro-frontend is mounted (defaults to current window.location.pathname). */
  basePath?: string
  /** Host route for managing shared observability providers (defaults to "/dashboard/observability/"). */
  observabilityPath?: string
  /** Public demo return URL, replacing build-time NEXT_PUBLIC_PAPRIKA_DEMO_HOME env coupling. */
  demoHome?: string
  /** Optional framework Link adapter (e.g. next/link or react-router Link). Defaults to a standard <a> tag. */
  LinkComponent?: React.ComponentType<HostLinkProps>
  /** Optional navigation interceptor invoked when the MFE clicks a host-owned route. */
  onNavigate?: (href: string) => void
  /** Optional structured lifecycle / telemetry event callback for the host shell. */
  onEvent?: (event: InsightsHostEvent) => void
  /**
   * Where the dashboard view (variables, time range, selection) lives. "url" (the default) writes it to the address and
   * browser history, as the console does. "memory" keeps it in the component and never touches the address or
   * history; links and navigation go out through onNavigate. The embed always uses "memory".
   */
  routing?: "url" | "memory"
  /** The view to open with under "memory" routing, as a search string (for example "?dashboard=ops&range=6h"). */
  initialView?: string
}

const HostBridgeContext = createContext<InsightsHostBridge>({})

/** The Insights route a view serialises under: the bridge's basePath, or the current path without one. */
export function bridgeBasePath(bridge?: InsightsHostBridge): string {
  if (bridge?.basePath) return bridge.basePath
  if (bridge?.routing !== "memory" && typeof window !== "undefined" && window.location?.pathname) {
    return window.location.pathname
  }
  return "/"
}

/** The public demo's return URL, or "" outside the demo. */
export function bridgeDemoHome(bridge?: InsightsHostBridge): string {
  return bridge?.demoHome ?? ""
}

export function resolveHostPath(targetPath: string, bridge?: InsightsHostBridge): string {
  if (targetPath === "/dashboard/observability/") {
    return bridge?.observabilityPath ?? targetPath
  }
  return targetPath
}

/**
 * Hands the bridge to the tree below. Each provider is its own instance: two embeds on one page keep their own
 * basePath, routing and onNavigate, so nothing here is held in a module-level variable.
 */
export function HostBridgeProvider({
  bridge,
  children,
}: {
  bridge: InsightsHostBridge
  children: React.ReactNode
}) {
  return <HostBridgeContext.Provider value={bridge}>{children}</HostBridgeContext.Provider>
}

export function useHostBridge(): InsightsHostBridge {
  return useContext(HostBridgeContext)
}

export function HostLink({ href, onClick, children, ...rest }: HostLinkProps) {
  const bridge = useHostBridge()
  const resolvedHref = resolveHostPath(href, bridge)

  if (bridge.LinkComponent) {
    const CustomLink = bridge.LinkComponent
    return (
      <CustomLink href={resolvedHref} onClick={onClick} {...rest}>
        {children}
      </CustomLink>
    )
  }

  return (
    <a
      href={resolvedHref}
      onClick={(event) => {
        onClick?.(event)
        if (!event.defaultPrevented && bridge.onNavigate) {
          event.preventDefault()
          bridge.onNavigate(resolvedHref)
          bridge.onEvent?.({
            type: "navigate",
            payload: { href: resolvedHref },
            timestamp: Date.now(),
          })
        }
      }}
      {...rest}
    >
      {children}
    </a>
  )
}
