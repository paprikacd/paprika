import React, { createContext, useContext, useEffect } from "react"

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
}

const HostBridgeContext = createContext<InsightsHostBridge>({})

let activeBridgeConfig: InsightsHostBridge = {}

export function setActiveHostBridge(config: InsightsHostBridge): void {
  activeBridgeConfig = config
}

export function getActiveBasePath(): string {
  if (activeBridgeConfig.basePath) return activeBridgeConfig.basePath
  if (typeof window !== "undefined" && window.location?.pathname) {
    return window.location.pathname
  }
  return "/"
}

export function getActiveObservabilityPath(): string {
  return activeBridgeConfig.observabilityPath ?? "/dashboard/observability/"
}

export function getDemoHome(): string {
  return activeBridgeConfig.demoHome ?? ""
}

export function resolveHostPath(targetPath: string, bridge?: InsightsHostBridge): string {
  if (targetPath === "/dashboard/observability/") {
    return bridge?.observabilityPath ?? activeBridgeConfig.observabilityPath ?? targetPath
  }
  return targetPath
}

export function HostBridgeProvider({
  bridge,
  children,
}: {
  bridge: InsightsHostBridge
  children: React.ReactNode
}) {
  // Synchronously register runtime bridge config so non-React modules (e.g. URL serialisers)
  // read the active host basePath during first render as well as after mount.
  setActiveHostBridge(bridge)

  useEffect(() => {
    setActiveHostBridge(bridge)
  }, [bridge])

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
