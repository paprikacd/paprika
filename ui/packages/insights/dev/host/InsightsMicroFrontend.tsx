import { Component, type ErrorInfo, type ReactNode } from "react"
import InsightsApp, { type InsightsAppProps } from "../../src/app"
import { HostBridgeProvider, type InsightsHostBridge } from "../../src/core"

// The full workspace for the dev host, from paprika-charts' mount.tsx. The published embed (src/embed) is the
// read-only viewer, so this wrapper around InsightsApp stays in the dev host.
export interface InsightsMicroFrontendProps extends InsightsAppProps {
  /** Framework-agnostic host bridge for navigation, basePath, and lifecycle telemetry. */
  hostBridge?: InsightsHostBridge
  /** Optional wrapper class name for sizing inside a host layout container. */
  className?: string
}

interface ErrorBoundaryState {
  error: Error | null
}

class MicroFrontendErrorBoundary extends Component<{ children: ReactNode; onReset?: () => void }, ErrorBoundaryState> {
  state: ErrorBoundaryState = { error: null }

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return { error }
  }

  componentDidCatch(error: Error, info: ErrorInfo): void {
    console.error("[Paprika Insights dev host] Boundary caught error:", error, info.componentStack)
  }

  render() {
    if (this.state.error) {
      return (
        <div
          role="alert"
          className="flex h-full min-h-[320px] flex-col items-center justify-center gap-3 bg-[#f5f7f7] p-8 text-center text-[#223139]"
        >
          <h2 className="text-lg font-semibold">Insights encountered a render error</h2>
          <p className="max-w-md font-mono text-xs text-[#52636f]">{this.state.error.message}</p>
          <button
            type="button"
            onClick={() => {
              this.setState({ error: null })
              this.props.onReset?.()
            }}
            className="rounded border border-[#2c455d] bg-[#2c455d] px-4 py-2 text-xs font-medium text-white hover:bg-[#1d2d3d]"
          >
            Remount
          </button>
        </div>
      )
    }
    return this.props.children
  }
}

export function InsightsMicroFrontend({ hostBridge = {}, className, ...appProps }: InsightsMicroFrontendProps) {
  return (
    <div className={className ?? "h-full w-full min-h-0"}>
      <MicroFrontendErrorBoundary>
        <HostBridgeProvider bridge={hostBridge}>
          <InsightsApp {...appProps} />
        </HostBridgeProvider>
      </MicroFrontendErrorBoundary>
    </div>
  )
}
