"use client"

import { useQuery } from "@tanstack/react-query"
import { useMemo, useState } from "react"

import { Nothing, SMALL_BUTTON, TextTabs, useApplicationSay } from "@/components/dashboard/application-parts"
import { JournalEvent } from "@/components/dashboard/journal-event"
import { JournalLine } from "@/components/dashboard/journal-line"
import {
  day,
  filterOf,
  journalEntries,
  journalSay,
  serializeJournalExport,
  type JournalFilter,
} from "@/components/dashboard/journal-words"
import { LineState } from "@/components/line/line-state"
import { ConsoleButton } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import { DataState, ExecutionJournalEventCategory, type ExecutionJournalEvent } from "@/gen/paprika/v1/api_pb"
import { applicationClient } from "@/lib/use-application-data"
import { cn } from "@/lib/utils"

interface DeploymentExecutionJournalProps {
  namespace: string
  name: string
  defaultReleaseName?: string
  className?: string
}

export function DeploymentExecutionJournal({
  namespace,
  name,
  defaultReleaseName = "",
  className,
}: DeploymentExecutionJournalProps) {
  const [releaseFilter, setReleaseFilter] = useState(defaultReleaseName)
  const [selectedEventId, setSelectedEventId] = useState<string | null>(null)
  const [cursor, setCursor] = useState("")
  const [exportNotice, setExportNotice] = useState<string | null>(null)

  const journalQuery = useQuery({
    queryKey: ["deployment-execution-journal", namespace, name, releaseFilter, cursor],
    queryFn: () =>
      applicationClient.getDeploymentExecutionJournal({
        namespace,
        name,
        releaseName: releaseFilter,
        pageSize: 50,
        cursor,
      }),
    enabled: Boolean(namespace && name),
    retry: false,
  })

  const data = journalQuery.data
  const [filter, setFilter] = useState<JournalFilter>("all")
  useApplicationSay(data && data.state !== DataState.NOT_CONFIGURED ? journalSay(data) : null)

  const defaultSelectedEvent = useMemo(() => {
    const list = data?.events ?? []
    if (list.length === 0) return null
    return (
      list.find((ev) => ev.category === ExecutionJournalEventCategory.APPLY) ??
      list[list.length - 1]
    )
  }, [data])

  const selectedEvent: ExecutionJournalEvent | null = useMemo(() => {
    const list = data?.events ?? []
    if (selectedEventId) {
      const found = list.find((ev) => ev.eventId === selectedEventId)
      if (found) return found
    }
    return defaultSelectedEvent
  }, [data, selectedEventId, defaultSelectedEvent])

  const handleExportJournal = () => {
    if (!data) return
    const text = serializeJournalExport(data)
    if (
      typeof window !== "undefined" &&
      typeof URL !== "undefined" &&
      typeof URL.createObjectURL === "function"
    ) {
      const blob = new Blob([text], { type: "application/json" })
      const url = URL.createObjectURL(blob)
      const anchor = document.createElement("a")
      anchor.href = url
      anchor.download = `${name}-execution-journal.json`
      anchor.click()
      URL.revokeObjectURL(url)
    }
    setExportNotice("Saved what you see as JSON.")
  }

  if (journalQuery.isPending) {
    return <LineState kind="loading" title="Reading what was written down" className={cn("mt-6", className)} />
  }

  if (journalQuery.isError || !data) {
    return (
      <LineState
        kind="error"
        title="The journal could not be read"
        className={cn("mt-6", className)}
        action={<ConsoleButton onClick={() => void journalQuery.refetch()}>Try again</ConsoleButton>}
      >
        {journalQuery.error instanceof Error ? journalQuery.error.message : "Paprika did not answer."}
      </LineState>
    )
  }

  if (data.state === DataState.NOT_CONFIGURED) {
    return (
      <div data-testid="journal-not-configured" className={className}>
        <LineState kind="empty" title="No journal is kept here" className="mt-6">
          <p>
            {data.unavailableReason ||
              "Start Paprika with --execution-journal-dir and every deploy is written down as it happens."}
          </p>
          <p className="pt-2 text-console text-muted-foreground">{data.chronologyNotice}</p>
        </LineState>
      </div>
    )
  }

  const count = (kind: JournalFilter) => data.events.filter((ev) => filterOf(ev.category) === kind).length
  const filters = (
    [
      { value: "all", label: "Everything", count: data.events.length },
      { value: "checks", label: "Checks", count: count("checks") },
      { value: "traffic", label: "Traffic", count: count("traffic") },
      { value: "changes", label: "Changes", count: count("changes") },
    ] as const
  ).filter((option) => option.value === "all" || option.count > 0)
  const shown = filters.some((option) => option.value === filter) ? filter : "all"
  const entries = journalEntries(
    shown === "all" ? data.events : data.events.filter((ev) => filterOf(ev.category) === shown),
    data.gaps,
  )
  const release = releaseFilter || defaultReleaseName

  return (
    <div
      data-testid="deployment-execution-journal"
      className={cn("grid gap-x-12 gap-y-8 pt-1 lg:grid-cols-[minmax(0,2.2fr)_minmax(0,1fr)]", className)}
    >
      <section aria-label="Events, newest first" className="min-w-0">
        <JournalLine
          entries={entries}
          newest={data.nextCursor ? "" : (journalEntries(data.events, []).flatMap((e) => (e.kind === "event" ? [e.event.eventId] : []))[0] ?? "")}
          selected={selectedEvent?.eventId ?? ""}
          onSelect={setSelectedEventId}
          head={
            <>
              <TextTabs label="Which events" options={filters} value={shown} onValueChange={setFilter} className="mr-auto" />
              {release ? (
                <Seg
                  label="Whose events"
                  options={[
                    { value: "one", label: "This release", ariaLabel: `Only ${release}` },
                    { value: "all", label: "All releases" },
                  ]}
                  value={releaseFilter ? "one" : "all"}
                  onValueChange={(next) => {
                    setReleaseFilter(next === "one" ? release : "")
                    setCursor("")
                  }}
                />
              ) : null}
            </>
          }
          foot={
            <>
              {data.nextCursor ? (
                <ConsoleButton className={SMALL_BUTTON} onClick={() => setCursor(data.nextCursor)}>
                  Later events
                </ConsoleButton>
              ) : null}
              {cursor ? (
                <ConsoleButton className={SMALL_BUTTON} onClick={() => setCursor("")}>
                  From the start
                </ConsoleButton>
              ) : null}
              <p className="text-note text-muted-foreground">
                {data.windowStartUnixMs ? `From ${day(data.windowStartUnixMs)}, in the order things happened. ` : "In the order things happened. "}
                Keeps the last {data.retentionLimit.toLocaleString()},{" "}
                {Number(data.evictedCount) ? `${Number(data.evictedCount).toLocaleString()} dropped so far.` : "none dropped yet."}
              </p>
            </>
          }
        />
        {data.events.length === 0 ? <Nothing className="lg:pl-36">Nothing has been written down in this stretch yet.</Nothing> : null}
      </section>

      <div className="min-w-0">
        <div className="flex min-h-12 flex-wrap items-center justify-end gap-3">
          {exportNotice ? (
            <span role="status" className="text-note text-(--text-secondary)">
              {exportNotice}
            </span>
          ) : null}
          <ConsoleButton className={SMALL_BUTTON} onClick={handleExportJournal}>
            Export
          </ConsoleButton>
        </div>
        {selectedEvent ? (
          <JournalEvent
            key={selectedEvent.eventId}
            event={selectedEvent}
            events={data.events}
            namespace={namespace}
            name={name}
            configId={data.configId}
            targetLabel={data.targetLabel}
            onSelect={setSelectedEventId}
          />
        ) : null}
        <p data-testid="journal-recorded-history-badge" className="pt-6 text-note text-muted-foreground">
          {data.chronologyNotice || "This is what was written down. Nothing can be run from here."}
        </p>
      </div>
    </div>
  )
}
