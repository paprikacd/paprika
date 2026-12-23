"use client"

import { Suspense, useSyncExternalStore, type ReactNode } from "react"
import { usePathname } from "next/navigation"

import {
  ConsoleHeader,
  ConsoleScopeProvider,
} from "@/components/layout/console-header"
import { LeaveGuardProvider } from "@/components/layout/leave-guard"
import { normalizePathname } from "@/components/layout/navigation"
import { PageCrumbsProvider } from "@/components/layout/page-crumbs"
import { Sidebar } from "@/components/layout/sidebar"
import { LineProvider } from "@/components/line/line-link"
import { SessionNotice } from "@/components/auth/session-notice"
import { useSamePageLinks } from "@/lib/console-router"

const unchanging = () => () => {}

/**
 * Whether the page stands without the console around it. Two Insights pages do: the public demo, which is a copy of
 * Insights alone, and one widget framed in an application page. The frame is told by its address, which a prerendered
 * page does not know yet, so until then Insights is drawn bare rather than flashing a menu inside a tile.
 */
function useBare(pathname: string): boolean {
  const insights = normalizePathname(pathname) === "/dashboard/insights"
  const framed = useSyncExternalStore(
    unchanging,
    () => new URLSearchParams(window.location.search).has("embed"),
    () => true,
  )
  return insights && (framed || Boolean(process.env.NEXT_PUBLIC_PAPRIKA_DEMO_HOME))
}

export function AppShell({ children }: { children: ReactNode }) {
  useSamePageLinks()
  const bare = useBare(usePathname())
  if (bare) return <><SessionNotice />{children}</>

  return (
    <ConsoleScopeProvider>
      <PageCrumbsProvider>
        <LeaveGuardProvider>
          <div className="min-h-dvh bg-background">
            <SessionNotice />
            <a
              href="#dashboard-main"
              data-dashboard-skip-link
              className="sr-only fixed top-4 left-4 z-[100] rounded-[4px] bg-primary px-4 py-3 font-semibold text-primary-foreground focus:not-sr-only"
            >
              Skip to fleet content
            </a>
            <LineProvider>
              <Sidebar />
              <div data-dashboard-shell-content className="lg:pl-nav">
                {/* The header reads scope from the URL, so it opts out of
                    prerendering; the fallback holds the bar's height to stop the
                    page shifting when it hydrates. */}
                <Suspense
                  fallback={<div className="sticky top-14 z-30 h-12 bg-background lg:top-0 lg:h-header" />}
                >
                  <ConsoleHeader />
                </Suspense>
                <main
                  id="dashboard-main"
                  tabIndex={-1}
                  className="min-h-[calc(100dvh-6.5rem)] px-4 pb-8 outline-none lg:min-h-[calc(100dvh-var(--spacing-header))] lg:pr-8 lg:pl-10"
                >
                  {children}
                </main>
              </div>
            </LineProvider>
          </div>
        </LeaveGuardProvider>
      </PageCrumbsProvider>
    </ConsoleScopeProvider>
  )
}
