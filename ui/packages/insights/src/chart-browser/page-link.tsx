import type { ReactNode } from "react"
import { HostLink, useHostBridge } from "../platform/host-bridge"

/**
 * A link to another Insights page. Embedded (memory routing), it goes out through the host bridge's onNavigate; with no
 * onNavigate, HostLink renders it inert, so the host page never moves.
 */
export function PageLink({ href, className, children }: { href: string; className?: string; children: ReactNode }) {
  return useHostBridge().routing === "memory"
    ? <HostLink className={className} href={href}>{children}</HostLink>
    : <a className={className} href={href}>{children}</a>
}
