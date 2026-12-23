"use client"

import { StatusPill } from "@/components/ui/status-chip"
import type { FleetDriftResourceEntry } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import { detailWasRead, entryStatus, gvkString, resourceRowKey } from "./fleet-model"

/** Every object that was compared, one row each. Pressing one opens it. */
export function FleetTable({
  resources,
  selectedKey,
  onSelect,
}: {
  resources: readonly FleetDriftResourceEntry[]
  selectedKey: string
  onSelect: (key: string) => void
}) {
  if (resources.length === 0) {
    return (
      <p className="py-2 text-label text-(--text-secondary)">
        No managed resources match the current filter.
      </p>
    )
  }
  return (
    <table className="w-full table-fixed border-collapse text-label text-(--text-secondary)">
      <caption className="sr-only">
        Objects compared with Git. Press one to read what differs.
      </caption>
      <thead>
        <tr className="border-b border-rule-strong text-left text-note text-muted-foreground [&>th]:h-9 [&>th]:pr-4 [&>th]:font-medium">
          <th scope="col">Object</th>
          <th scope="col" className="hidden w-[28%] md:table-cell">
            Application
          </th>
          <th scope="col" className="hidden w-[16%] md:table-cell">
            Cluster
          </th>
          <th scope="col" className="w-[34%] md:w-[24%]">
            How it stands
          </th>
        </tr>
      </thead>
      <tbody>
        {resources.map((entry) => {
          const key = resourceRowKey(entry)
          const active = key === selectedKey
          const status = entryStatus(entry)
          const application = `${entry.applicationNamespace}/${entry.applicationName}`
          return (
            <tr
              key={key}
              className={cn(
                "border-b border-rule last:border-b-0 hover:bg-inset",
                active && "bg-selected",
              )}
            >
              <th scope="row" className="py-1.5 pr-4 text-left font-normal">
                <button
                  type="button"
                  aria-pressed={active}
                  onClick={() => onSelect(key)}
                  className="block w-full min-w-0 cursor-pointer border-0 bg-transparent p-0 text-left focus-visible:outline-2 focus-visible:outline-ring pointer-coarse:min-h-11"
                >
                  <span
                    title={entry.resourceName}
                    className="block truncate font-cond text-[18px] leading-6 font-semibold text-foreground"
                  >
                    {entry.resourceName}
                  </span>
                  <span className="block truncate text-note text-muted-foreground">
                    {gvkString(entry)}
                  </span>
                  <span className="block truncate text-note text-muted-foreground md:hidden">
                    {application} on {entry.clusterLabel || "an unnamed cluster"}
                  </span>
                </button>
              </th>
              <td className="hidden truncate py-1.5 pr-4 md:table-cell" title={application}>
                {application}
              </td>
              <td className="hidden truncate py-1.5 pr-4 md:table-cell">
                {entry.clusterLabel || <span className="sr-only">Not reported</span>}
              </td>
              <td className="py-1.5">
                <StatusPill tone={status.tone} label={status.label} />
                {detailWasRead(entry) && entry.changedFieldCount > 0 ? (
                  <span className="block text-note text-muted-foreground">
                    {[
                      entry.actionableFieldCount > 0
                        ? `${entry.actionableFieldCount} to look at`
                        : "",
                      entry.ignoredFieldCount > 0 ? `${entry.ignoredFieldCount} kept` : "",
                    ]
                      .filter(Boolean)
                      .join(", ")}
                  </span>
                ) : null}
              </td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}
