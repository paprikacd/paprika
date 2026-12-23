export interface NavigationStop {
  label: string
  href: string
  /** Says what the page is for, in the command palette. */
  description: string
}

export interface NavigationItem extends NavigationStop {
  /** Smaller stops on the same line, shown while the reader is inside the item. */
  stops?: readonly NavigationStop[]
}

export interface NavigationSection {
  label: string
  items: readonly NavigationItem[]
}

export const NAVIGATION: readonly NavigationSection[] = [
  {
    label: "Fleet",
    items: [
      {
        label: "Overview",
        href: "/dashboard/",
        description: "What needs you, what is moving and how much room is left",
      },
      {
        label: "Applications",
        href: "/dashboard/applications/",
        description: "Every application Paprika runs",
        stops: [
          {
            label: "All applications",
            href: "/dashboard/applications/",
            description: "Every application Paprika runs",
          },
          {
            label: "Application sets",
            href: "/dashboard/applicationsets/",
            description: "One definition that makes many applications",
          },
        ],
      },
      {
        label: "Workloads",
        href: "/dashboard/workloads/",
        description: "Sandboxes, what they use and what they ran",
      },
      {
        label: "Compute",
        href: "/dashboard/compute/",
        description: "Machines, pods and container health",
        stops: [
          {
            label: "Machines",
            href: "/dashboard/compute/",
            description: "Machines, pods and container health",
          },
          {
            label: "Compare providers",
            href: "/dashboard/compute/providers/",
            description: "Start times, use and price, side by side",
          },
          {
            label: "Sandbox machines",
            href: "/dashboard/compute/sandboxes/",
            description: "Which places are taken, and what they cost",
          },
        ],
      },
      {
        label: "Fleet map",
        href: "/dashboard/map/",
        description: "Every target, drawn by weight",
      },
      {
        label: "Stream",
        href: "/dashboard/stream/",
        description: "Changes, logs, metrics and traces as they arrive",
      },
      {
        label: "Insights",
        href: "/dashboard/insights/",
        description: "Dashboards, saved queries and metrics",
      },
      {
        label: "Intelligence",
        href: "/dashboard/pipelines/intelligence/",
        description: "What went wrong, what may go wrong, and ways out",
        stops: [
          {
            label: "Now",
            href: "/dashboard/pipelines/intelligence/",
            description: "Incidents, evidence and drift",
          },
          {
            label: "Agents",
            href: "/dashboard/pipelines/intelligence/agents/",
            description: "Agents at work and what they may do",
          },
          {
            label: "Atlas",
            href: "/dashboard/pipelines/intelligence/atlas/",
            description: "How the system fits together",
          },
          {
            label: "Recovery",
            href: "/dashboard/pipelines/intelligence/recovery/",
            description: "Rehearsed ways back",
          },
          {
            label: "Memory",
            href: "/dashboard/pipelines/intelligence/memory/",
            description: "Earlier incidents that look like this one",
          },
          {
            label: "Missions",
            href: "/dashboard/pipelines/intelligence/missions/",
            description: "Longer work given to agents",
          },
          {
            label: "Resilience",
            href: "/dashboard/pipelines/intelligence/resilience/",
            description: "What would break, and how badly",
          },
          {
            label: "AI traces",
            href: "/dashboard/pipelines/intelligence/ai-traces/",
            description: "What each model call did",
          },
        ],
      },
    ],
  },
  {
    label: "Delivery",
    items: [
      {
        label: "Pipelines",
        href: "/dashboard/pipelines/",
        description: "Pipelines, their runs and their steps",
        stops: [
          {
            label: "All pipelines",
            href: "/dashboard/pipelines/",
            description: "Pipelines, their runs and their steps",
          },
          {
            label: "Runs",
            href: "/dashboard/pipelines/runs/",
            description: "Workflow runs, including the ones that wait",
          },
          {
            label: "Studio",
            href: "/dashboard/pipelines/studio/",
            description: "Draw a workflow",
          },
          {
            label: "YAML editor",
            href: "/dashboard/pipelines/editor/",
            description: "Write a pipeline",
          },
          {
            label: "Actions",
            href: "/dashboard/pipelines/actions/",
            description: "The actions a workflow can take",
          },
          {
            label: "Agents",
            href: "/dashboard/pipelines/agents/",
            description: "Tasks given to agents, and their limits",
          },
          {
            label: "Effects",
            href: "/dashboard/pipelines/effects/",
            description: "What really happened outside Paprika",
          },
        ],
      },
      {
        label: "Rollouts",
        href: "/dashboard/rollouts/",
        description: "Releases on their way to all of the traffic",
      },
      {
        label: "Release trains",
        href: "/dashboard/release-trains/",
        description: "Releases planned to reach production together",
      },
      {
        label: "Sync & diff",
        href: "/dashboard/diff/",
        description: "What differs from Git",
      },
    ],
  },
  {
    label: "Sources",
    items: [
      {
        label: "Repositories",
        href: "/dashboard/repositories/",
        description: "Where applications come from",
      },
      {
        label: "Templates",
        href: "/dashboard/templates/",
        description: "Shapes that applications start from",
      },
      {
        label: "Clusters",
        href: "/dashboard/clusters/",
        description: "Registered clusters and their capacity",
      },
      {
        label: "Observability",
        href: "/dashboard/observability/",
        description: "Where metrics, logs and traces come from",
      },
    ],
  },
  {
    label: "Access",
    items: [
      {
        label: "Connected agents",
        href: "/dashboard/agents/",
        description: "Agents that use Paprika as you, and ending their access",
      },
    ],
  },
]

export function normalizePathname(pathname: string): string {
  return pathname === "/" ? pathname : pathname.replace(/\/+$/, "")
}

function owns(stop: NavigationStop, pathname: string): boolean {
  const href = normalizePathname(stop.href)
  if (href === "/dashboard") return pathname === href
  // One application, and one application set, belong to the lists they open from.
  if (href === "/dashboard/applications") {
    return (
      pathname === "/dashboard/application" ||
      pathname === href ||
      pathname.startsWith(`${href}/`)
    )
  }
  return pathname === href || pathname.startsWith(`${href}/`)
}

/** The longest route wins, so Intelligence is not mistaken for Pipelines. */
function closest<T extends NavigationStop>(
  stops: readonly T[],
  pathname: string,
): T | undefined {
  return stops
    .filter((stop) => owns(stop, pathname))
    .sort((a, b) => b.href.length - a.href.length)[0]
}

export interface NavigationPosition {
  item?: NavigationItem
  /** The smaller stop inside the item, when it has any. */
  stop?: NavigationStop
}

export function navigationPosition(rawPathname: string): NavigationPosition {
  const pathname = normalizePathname(rawPathname)
  const candidates = NAVIGATION.flatMap((section) => section.items).flatMap(
    (item) =>
      (item.stops ?? [item]).map((stop) => ({ ...stop, item, stop })),
  )
  const match = closest(candidates, pathname)
  if (!match) return {}
  return {
    item: match.item,
    stop: match.item.stops ? match.stop : undefined,
  }
}
