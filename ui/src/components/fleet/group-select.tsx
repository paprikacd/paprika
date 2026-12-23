import type { GroupDimension } from "@/components/fleet/fleet-rows"
import type { FleetGroup, FleetView } from "@/lib/fleet-query"

const WORDS: Record<GroupDimension, string> = {
  none: "Not grouped",
  project: "By project",
  cluster: "By cluster",
  stage: "By stage",
  health: "By health",
}

/** What each view can be grouped by; the queue is one list by design. */
const CHOICES: Record<FleetView, readonly GroupDimension[]> = {
  table: ["none", "project", "cluster", "stage"],
  treemap: ["project", "cluster", "stage"],
  // Clusters are the matrix's columns, so its rows are one of the other two.
  matrix: ["project", "stage"],
  queue: [],
}

export function GroupSelect({
  view,
  group,
  rows,
  onChange,
}: {
  view: FleetView
  group: GroupDimension
  /** The matrix groups by its rows, which the URL may set on their own. */
  rows: FleetGroup
  onChange: (group: GroupDimension) => void
}) {
  const choices = CHOICES[view]
  if (choices.length === 0) return null
  const value = view === "matrix" ? rows : group
  const options = choices.includes(value) ? choices : [...choices, value]
  return (
    <select
      aria-label="Group applications"
      value={value}
      onChange={(event) => onChange(event.target.value as GroupDimension)}
      className="h-9 cursor-pointer rounded-[4px] border border-rule-strong bg-card px-2.5 text-label font-medium text-foreground hover:bg-inset pointer-coarse:h-11"
    >
      {options.map((option) => (
        <option key={option} value={option}>
          {WORDS[option]}
        </option>
      ))}
    </select>
  )
}
