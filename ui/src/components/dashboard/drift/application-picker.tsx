"use client"

import type { UseQueryResult } from "@tanstack/react-query"
import Link from "next/link"
import { useId, useMemo } from "react"

import { consoleButtonClass } from "@/components/ui/console-button"
import type { FleetApplicationsPage } from "@/lib/fleet-client"

const APPLICATION_OPTION_LIMIT = 100

interface PickerOption {
  namespace: string
  name: string
  driftCount: number
}

function pickerOptions(page: FleetApplicationsPage | undefined): PickerOption[] {
  return (page?.applications ?? [])
    .slice(0, APPLICATION_OPTION_LIMIT)
    .flatMap((summary) =>
      summary.identity
        ? [
            {
              namespace: summary.identity.namespace,
              name: summary.identity.name,
              driftCount: summary.driftCount,
            },
          ]
        : [],
    )
}

/** Picks the application, out of the ones that differ from Git. */
export function ApplicationPicker({
  applications,
  current,
  isLoading,
  onChange,
}: {
  applications: FleetApplicationsPage | undefined
  current: string
  isLoading: boolean
  onChange: (value: string) => void
}) {
  const id = useId()
  const options = useMemo(() => {
    const listed = pickerOptions(applications).map((option) => {
      const value = `${option.namespace}/${option.name}`
      return { value, label: `${value}, ${option.driftCount} differ` }
    })
    // One that matches Git is not in the list, and its count is not known here.
    if (current !== "" && !listed.some((option) => option.value === current)) {
      listed.unshift({ value: current, label: current })
    }
    return listed
  }, [applications, current])

  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
      <label htmlFor={id} className="text-note text-muted-foreground">
        Application
      </label>
      <select
        id={id}
        value={current}
        disabled={isLoading}
        onChange={(event) => onChange(event.target.value)}
        className="h-9 w-full min-w-0 rounded-[4px] border border-rule-strong bg-card px-2.5 text-label focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring sm:w-auto sm:min-w-64 pointer-coarse:h-11"
      >
        <option value="">
          {isLoading ? "Loading applications…" : "Choose an application"}
        </option>
        {options.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </select>
      {applications && Number(applications.total) > options.length ? (
        <p className="text-note text-muted-foreground">
          {options.length} listed, of {applications.total.toString()} that differ
        </p>
      ) : null}
    </div>
  )
}

/** The applications that differ, to pick from before one is open. */
export function DriftedApplications({
  query,
  onPick,
}: {
  query: UseQueryResult<FleetApplicationsPage>
  onPick: (application: string) => void
}) {
  if (query.isLoading) {
    return (
      <p role="status" className="py-4 text-label text-(--text-secondary)">
        Reading which applications differ…
      </p>
    )
  }
  if (query.isError) {
    return (
      <p role="alert" className="py-4 text-label text-status-failed-text">
        The applications could not be read.
      </p>
    )
  }
  const options = pickerOptions(query.data)
  if (options.length === 0) {
    return (
      <div className="py-4 text-label text-(--text-secondary)">
        <p>
          Any application can still be compared object by object. Open it from the list of
          applications.
        </p>
        <Link href="/dashboard/applications/" className={`${consoleButtonClass()} mt-3`}>
          Open applications
        </Link>
      </div>
    )
  }
  return (
    <>
      <ul aria-label="Applications that differ from Git">
        {options.map((option) => {
          const key = `${option.namespace}/${option.name}`
          return (
            <li key={key} className="border-b border-rule last:border-b-0">
              <button
                type="button"
                onClick={() => onPick(key)}
                className="flex min-h-11 w-full cursor-pointer items-baseline gap-x-3 border-0 bg-transparent py-2 text-left hover:bg-inset focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
              >
                <span className="min-w-0 truncate font-cond text-[20px] leading-6 font-semibold">
                  {option.name}
                </span>
                <span className="text-note text-muted-foreground">{option.namespace}</span>
                <span className="ml-auto flex-none text-label text-(--text-secondary) tabular-nums">
                  {option.driftCount} {option.driftCount === 1 ? "object" : "objects"}
                </span>
              </button>
            </li>
          )
        })}
      </ul>
      <Link
        href="/dashboard/applications/"
        className="inline-block pt-3 text-note font-medium text-(--text-link)"
      >
        All applications
      </Link>
    </>
  )
}
