"use client"

import Link from "next/link"
import { useMemo, useState, type ReactNode } from "react"

import { LineEntry, Nothing, SMALL_BUTTON, Track, counted, useApplicationSay } from "@/components/dashboard/application-parts"
import { Facts, Section } from "@/components/line/section"
import { Station, type StationState } from "@/components/line/station"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import type { Release } from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

const DEFAULT_RELEASE_PAGE_SIZE = 8
interface ApplicationReleaseHistoryProps {
  releases: Release[]
  /** Its name is taken off the front of a release's name where there is little room. */
  applicationName?: string
  /** The release the application is on. */
  currentReleaseName?: string
  rollingBack?: string | null
  selectedReleaseName?: string | null
  pageSize?: number
  onRollback: (release: Release) => void
  /** Stands between the line and the list: the review of a way back. */
  children?: ReactNode
}

function releasePhaseTone(phase: string): StatusTone {
  switch (phase.trim().toLowerCase()) {
    case "complete":
    case "succeeded":
      return "healthy"
    case "running":
    case "promoting":
    case "canarying":
    case "verifying":
      return "progressing"
    case "rolledback":
      return "degraded"
    case "failed":
      return "failed"
    case "pending":
    case "awaitingapproval":
      return "pending"
    default:
      return "unknown"
  }
}

const STATION: Record<StatusTone, StationState> = {
  healthy: "done",
  progressing: "live",
  degraded: "warn",
  failed: "fail",
  missing: "next",
  pending: "next",
  unknown: "open",
}

function createdMs(release: Release): number {
  const seconds = Number(release.createdAt ?? 0)
  return seconds > 0 ? seconds * 1000 : 0
}

function age(ms: number): string {
  if (!ms) return ""
  const minutes = Math.max(0, Math.floor((Date.now() - ms) / 60_000))
  if (minutes < 60) return `${minutes}m ago`
  if (minutes < 60 * 24) return `${Math.floor(minutes / 60)}h ago`
  return `${Math.floor(minutes / 1440)}d ago`
}

/** What the releases say, taken together. */
export function releasesSay(releases: readonly Release[]): string {
  if (!releases.length) return "No releases are recorded for this application."
  const times = releases.map(createdMs).filter(Boolean)
  const days = times.length > 1 ? Math.round((Math.max(...times) - Math.min(...times)) / 86_400_000) : 0
  const failed = releases.filter((r) => releasePhaseTone(r.phase) === "failed").length
  const back = releases.filter((r) => releasePhaseTone(r.phase) === "degraded").length
  const trouble = [failed ? `${failed} failed` : "", back ? `${back} went back` : ""].filter(Boolean).join(" and ")
  return `${counted(releases.length, "release")}${days ? ` in ${counted(days, "day")}` : ""}. ${trouble ? `${trouble}.` : "None failed or went back."}`
}

/**
 * The releases as stops on the line, oldest first, then the same releases as a
 * list. It pages because the server keeps an unbounded number of them.
 */
export function ApplicationReleaseHistory({
  releases,
  applicationName = "",
  currentReleaseName,
  rollingBack,
  selectedReleaseName,
  pageSize = DEFAULT_RELEASE_PAGE_SIZE,
  onRollback,
  children,
}: ApplicationReleaseHistoryProps) {
  const [page, setPage] = useState(0)
  const [picked, setPicked] = useState("")
  const pageCount = Math.max(1, Math.ceil(releases.length / pageSize))
  const currentPage = Math.min(page, pageCount - 1)

  const visibleReleases = useMemo(() => {
    const start = currentPage * pageSize
    return releases.slice(start, start + pageSize)
  }, [currentPage, pageSize, releases])

  const firstVisible = releases.length === 0 ? 0 : currentPage * pageSize + 1
  const lastVisible = Math.min(releases.length, (currentPage + 1) * pageSize)
  const shortName = (name: string) =>
    applicationName && name.startsWith(`${applicationName}-`) ? name.slice(applicationName.length + 1) : name
  const shown =
    releases.find((release) => release.name === (selectedReleaseName || picked || currentReleaseName)) ?? releases[0]
  useApplicationSay(releasesSay(releases))

  if (!shown) {
    return (
      <section>
        <LineEntry className="mt-8 flex h-[18px] items-center lg:-ml-2">
          <Track className="w-24 flex-none sm:w-[220px]" />
          <span className="h-[26px] w-[5px] bg-line" />
        </LineEntry>
        <Nothing>No releases have been recorded for this application.</Nothing>
      </section>
    )
  }

  const canReview = (release: Release) =>
    rollingBack !== release.name && release.phase !== "RolledBack" && release.phase !== "Superseded"

  return (
    <>
      <section aria-label="Releases on this page, oldest first" className="relative overflow-x-auto pt-5 lg:-ml-2">
        <ol className="flex list-none" style={{ minWidth: visibleReleases.length * 112 }}>
          {[...visibleReleases].reverse().map((release, index) => {
            const tone = releasePhaseTone(release.phase)
            const on = release.name === shown.name
            const newest = index === visibleReleases.length - 1
            const rail = (
              <>
                <Track className={cn("absolute left-0", newest ? "w-3" : "right-0")} />
                {newest ? <Track kind="rest" className="absolute right-0 left-3" /> : null}
                <Station state={STATION[tone]} />
              </>
            )
            return (
              <li key={release.name} className="min-w-0 flex-1">
                <button
                  type="button"
                  aria-pressed={on}
                  aria-label={`${release.name}, ${release.phase || "unknown"}`}
                  onClick={() => setPicked(release.name)}
                  className="group block w-full cursor-pointer text-left focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
                >
                  <span
                    className={cn(
                      "block truncate pr-3 pl-2 font-cond text-[26px] leading-9 font-semibold tracking-[-0.3px]",
                      on && "underline decoration-[3px] underline-offset-4",
                    )}
                  >
                    {shortName(release.name)}
                  </span>
                  {index === 0 ? (
                    <LineEntry className="relative flex h-9 items-center pl-2">{rail}</LineEntry>
                  ) : (
                    <span className="relative flex h-9 items-center pl-2">{rail}</span>
                  )}
                  <span className="block pl-2 text-note text-muted-foreground">
                    {age(createdMs(release)) || release.phase || "Unknown"}
                  </span>
                </button>
              </li>
            )
          })}
        </ol>
      </section>

      {children}

      <div className="mt-8 grid gap-x-10 gap-y-8 lg:grid-cols-[minmax(0,9fr)_minmax(0,4fr)]">
        <Section
          title="Every release"
          meta={`${firstVisible} to ${lastVisible} of ${releases.length}, newest first`}
        >
          <Table className="text-console">
            <caption className="sr-only">Releases for this application, newest first</caption>
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                {["Release", "State", "Goes to", "Rules", "Began", ""].map((label, index) => (
                  <TableHead key={label || index} scope="col" className="px-0 pr-4 last:pr-0">
                    {label || <span className="sr-only">Go back</span>}
                  </TableHead>
                ))}
              </TableRow>
            </TableHeader>
            <TableBody>
              {visibleReleases.map((release) => {
                const rules = policyWords(release)
                return (
                  <TableRow key={release.name} data-state={selectedReleaseName === release.name ? "selected" : undefined}>
                    <TableCell className="py-2 pr-4 pl-0 whitespace-normal">
                      <span className="block min-w-36 font-cond text-[17px] leading-[22px] font-semibold [overflow-wrap:anywhere]">{release.name}</span>
                      {release.rolledBackTo ? (
                        <span className="block text-note text-muted-foreground">went back to {release.rolledBackTo}</span>
                      ) : null}
                    </TableCell>
                    <TableCell className="py-2 pr-4 pl-0">
                      <StatusPill tone={releasePhaseTone(release.phase)} label={release.phase || "Unknown"} />
                    </TableCell>
                    <TableCell className="py-2 pr-4 pl-0 text-(--text-secondary)">{release.target}</TableCell>
                    <TableCell className={cn("py-2 pr-4 pl-0 tabular-nums", rules.failing ? "text-status-failed-text" : "text-(--text-secondary)")}>
                      {rules.label}
                    </TableCell>
                    <TableCell className="py-2 pr-4 pl-0 text-(--text-secondary) tabular-nums">
                      {createdMs(release) ? new Date(createdMs(release)).toLocaleString() : "not recorded"}
                    </TableCell>
                    <TableCell className="py-1.5 pr-0 pl-0 text-right">
                      <ConsoleButton
                        tone="quiet"
                        className={SMALL_BUTTON}
                        onClick={() => onRollback(release)}
                        disabled={!canReview(release)}
                        aria-label={`Review rollback for ${release.name}`}
                      >
                        Go back
                      </ConsoleButton>
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
          {pageCount > 1 ? (
            <div className="flex items-center gap-2 pt-3">
              <span className="mr-auto text-note text-muted-foreground tabular-nums">
                Page {currentPage + 1} of {pageCount}
              </span>
              <ConsoleButton
                className={SMALL_BUTTON}
                aria-label="Previous releases"
                onClick={() => setPage(Math.max(0, currentPage - 1))}
                disabled={currentPage === 0}
              >
                Newer
              </ConsoleButton>
              <ConsoleButton
                className={SMALL_BUTTON}
                aria-label="Next releases"
                onClick={() => setPage(Math.min(pageCount - 1, currentPage + 1))}
                disabled={currentPage >= pageCount - 1}
              >
                Older
              </ConsoleButton>
            </div>
          ) : null}
        </Section>

        <Section
          title={shortName(shown.name)}
          meta={<StatusPill tone={releasePhaseTone(shown.phase)} label={shown.phase || "Unknown"} />}
        >
          <Facts
            className="pt-2"
            items={[
              ...(shown.name === currentReleaseName ? [{ label: "Now", value: "The release the application is on" }] : []),
              ...(createdMs(shown) ? [{ label: "Began", value: new Date(createdMs(shown)).toLocaleString() }] : []),
              ...(shown.target ? [{ label: "Goes to", value: shown.target }] : []),
              ...(shown.currentStage ? [{ label: "Reached", value: shown.currentStage }] : []),
              ...(shown.pipeline
                ? [
                    {
                      label: "Built by",
                      value: (
                        <Link href={`/dashboard/pipelines/detail/?${new URLSearchParams({ namespace: shown.namespace, name: shown.pipeline })}`}>
                          {shown.pipeline}
                        </Link>
                      ),
                    },
                  ]
                : []),
              ...(shown.rolloutRef
                ? [
                    {
                      label: "Rollout",
                      value: (
                        <Link href={`/dashboard/rollouts/detail/?${new URLSearchParams({ namespace: shown.namespace, name: shown.rolloutRef })}`}>
                          {shown.rolloutRef}
                        </Link>
                      ),
                    },
                  ]
                : []),
              { label: "Rules", value: policyWords(shown).label },
              ...(shown.renderedManifestSnapshot
                ? [{ label: "Kept copy", value: <span className="font-mono text-note break-all">{shown.renderedManifestSnapshot}</span> }]
                : []),
              ...(shown.rolledBackTo ? [{ label: "Went back to", value: shown.rolledBackTo }] : []),
            ]}
          />
          {selectedReleaseName !== shown.name ? (
            <div className="pt-5">
              <ConsoleButton onClick={() => onRollback(shown)} disabled={!canReview(shown)}>
                See what going back changes
              </ConsoleButton>
            </div>
          ) : null}
        </Section>
      </div>
    </>
  )
}

function policyWords(release: Release): { label: string; failing: boolean } {
  const total = release.policyResults.length
  const passed = release.policyResults.filter((p) => p.passed).length
  return total ? { label: `${passed} of ${total} pass`, failing: passed < total } : { label: "not evaluated", failing: false }
}
