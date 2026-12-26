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
        href: "/dashboard/insights/?panel=dashboards",
        description: "Dashboards, saved queries and metrics",
        // One page with several places in it, so its stops differ by what follows the path.
        stops: [
          {
            label: "Dashboards",
            href: "/dashboard/insights/?panel=dashboards",
            description: "Every dashboard, by folder",
          },
          {
            label: "Explore",
            href: "/dashboard/insights/?panel=explore",
            description: "Ask a data source a question and save it",
          },
          {
            label: "Logs",
            href: "/dashboard/insights/?panel=logs",
            description: "Search log lines",
          },
          {
            label: "Events",
            href: "/dashboard/insights/?panel=events",
            description: "Releases, incidents and notes on one timeline",
          },
          {
            label: "Alerts",
            href: "/dashboard/insights/?panel=alerts",
            description: "What is firing, and the rules that watch",
          },
          {
            label: "Workbenches",
            href: "/dashboard/insights/?panel=workbenches",
            description: "Root cause, releases, profiles, cost and journeys",
          },
          {
            label: "Sources",
            href: "/dashboard/insights/?panel=providers",
            description: "Where Insights reads its metrics, traces and records",
          },
          {
            label: "Chart types",
            href: "/dashboard/insights/?view=charts",
            description: "Every way to draw a signal, with sample data",
          },
        ],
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
        label: "Your access",
        href: "/dashboard/access/",
        description: "Your roles, and what they let you do",
      },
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

function split(href: string): { path: string; query: URLSearchParams } {
  const [path, query = ""] = href.split("?")
  return { path: normalizePathname(path), query: new URLSearchParams(query) }
}

function owns(stop: NavigationStop, pathname: string): boolean {
  const { path: href } = split(stop.href)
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

export interface NavigationPosition {
  item?: NavigationItem
  /** The smaller stop inside the item, when it has any. */
  stop?: NavigationStop
}

/**
 * The stop an address belongs to. The longest route wins, so Intelligence is
 * not mistaken for Pipelines. Stops that share a route are told apart by their
 * query; an address that names none of them belongs to the first.
 */
export function navigationPosition(
  rawPathname: string,
  search: string | URLSearchParams = "",
): NavigationPosition {
  const pathname = normalizePathname(rawPathname)
  const asked = new URLSearchParams(search)
  const matches = (stop: NavigationStop) =>
    Array.from(split(stop.href).query).every(([key, value]) => asked.get(key) === value)
  const found = NAVIGATION.flatMap((section) => section.items)
    .flatMap((item) => (item.stops ?? [item]).map((stop) => ({ item, stop })))
    .filter(({ stop }) => owns(stop, pathname))
    .sort((a, b) => split(b.stop.href).path.length - split(a.stop.href).path.length)
  const longest = found[0]
  if (!longest) return {}
  const onRoute = found.filter(({ stop }) => split(stop.href).path === split(longest.stop.href).path)
  const match = onRoute.find(({ stop }) => matches(stop)) ?? longest
  return { item: match.item, stop: match.item.stops ? match.stop : undefined }
}
