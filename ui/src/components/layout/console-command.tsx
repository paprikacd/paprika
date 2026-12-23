"use client"

import { useCallback, useEffect, useMemo, useRef, useState } from "react"

import { useLeave } from "@/components/layout/leave-guard"
import { NAVIGATION, type NavigationStop } from "@/components/layout/navigation"
import { QuickCommand, type QuickCommandItem } from "@/components/ui/quick-command"
import { applicationURL } from "@/lib/application-url"
import { useRouter } from "@/lib/console-router"
import { queryApplications } from "@/lib/fleet-client"
import { DEFAULT_FLEET_QUERY } from "@/lib/fleet-query"
import type { NamespacedKey } from "@/lib/fleet-query"

/**
 * The console's own destinations. They are always available, even when the
 * fleet index is not configured, so the palette never opens empty-handed.
 */
interface Destination extends QuickCommandItem {
  href: string
}

const destination = (stop: NavigationStop, group: string): Destination => ({
  id: `destination:${stop.href}`,
  label: stop.label,
  group,
  description: stop.description,
  href: stop.href,
})

/** The menu's stops, then the smaller stops inside each one. */
const DESTINATIONS: readonly Destination[] = [
  ...NAVIGATION.flatMap((section) =>
    section.items.map((item) => destination(item, "Go to")),
  ),
  ...NAVIGATION.flatMap((section) => section.items).flatMap((item) =>
    (item.stops ?? [])
      .filter((stop) => stop.href !== item.href)
      .map((stop) => destination(stop, item.label)),
  ),
]

function matches(item: QuickCommandItem, query: string): boolean {
  const needle = query.trim().toLowerCase()
  if (!needle) return true
  return [item.label, item.group, item.description ?? ""]
    .join(" ")
    .toLowerCase()
    .includes(needle)
}

/** The palette lists commands; the destination it opens stays with the host. */
function asCommand(destination: Destination): QuickCommandItem {
  return {
    id: destination.id,
    label: destination.label,
    group: destination.group,
    description: destination.description,
  }
}

/**
 * The console's command palette.
 *
 * One search field, two kinds of result: the console's own destinations, and
 * the applications the fleet index knows about. The index search is
 * typo-tolerant and server-counted, so the palette asks the index rather than
 * filtering a list it does not have; the destinations are filtered here.
 */
export function ConsoleCommand({ className }: { className?: string }) {
  const router = useRouter()
  const leave = useLeave()
  const [query, setQuery] = useState("")
  const [applications, setApplications] = useState<
    (QuickCommandItem & { identity: NamespacedKey })[]
  >([])
  const timer = useRef<number | undefined>(undefined)

  useEffect(() => () => window.clearTimeout(timer.current), [])

  const runSearch = useCallback((text: string) => {
    window.clearTimeout(timer.current)
    if (!text.trim()) {
      setApplications([])
      return
    }
    timer.current = window.setTimeout(() => {
      void queryApplications(
        { ...DEFAULT_FLEET_QUERY, q: text.trim() },
        { pageSize: 6 },
      )
        .then((page) => {
          setApplications(
            page.applications
              .filter((application) => application.identity)
              .map((application) => ({
                id: `application:${application.identity?.namespace}/${application.identity?.name}`,
                label: application.identity?.name ?? "",
                group: "Applications",
                description: [
                  application.identity?.namespace,
                  application.attentionLabel,
                ]
                  .filter(Boolean)
                  .join(" · "),
                keywords: [application.attentionDetail ?? ""],
                identity: application.identity as NamespacedKey,
              })),
          )
        })
        .catch(() => {
          // A palette that cannot reach the index still offers destinations.
          setApplications([])
        })
    }, 180)
  }, [])

  const items = useMemo<QuickCommandItem[]>(() => {
    const destinations = DESTINATIONS.filter((item) => matches(item, query)).map(
      asCommand,
    )
    return [...destinations, ...applications]
  }, [applications, query])

  const choose = (item: QuickCommandItem) => {
    if (item.id.startsWith("application:")) {
      const identity = applications.find((entry) => entry.id === item.id)?.identity
      if (identity) {
        const href = applicationURL(identity)
        leave(href, () => router.push(href))
      }
      return
    }
    const destination = DESTINATIONS.find((entry) => entry.id === item.id)
    if (destination) leave(destination.href, () => router.push(destination.href))
  }

  return (
    <QuickCommand
      items={items}
      filterItems={false}
      shortcut
      label="Search commands"
      triggerText="Find"
      placeholder="A page or an application"
      onQueryChange={(text) => {
        setQuery(text)
        runSearch(text)
      }}
      onSelect={choose}
      className={className}
    />
  )
}
