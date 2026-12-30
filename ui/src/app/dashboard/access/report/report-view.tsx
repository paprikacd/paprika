"use client"

import { Code, ConnectError } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import Link from "next/link"
import { useState } from "react"

import { docsHref, DocsLink } from "@/components/line/docs-link"
import { LineState } from "@/components/line/line-state"
import { PageBody, PageHead } from "@/components/line/page-head"
import { Roster, RosterCell, RosterHead, RosterName, RosterRow } from "@/components/line/roster"
import { Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { ago } from "@/lib/ago"
import { applicationClient } from "@/lib/use-application-data"

import { roleName } from "../access-words"
import { groupRefusals, type RefusalGroup } from "./report-groups"

const TITLE = "What roles would refuse"
const CRUMBS = [{ label: TITLE }]
/** How many places a row names before it folds the rest away. */
const PLACES = 3

const dayAndTime = (at: number) =>
  new Date(at).toLocaleString(undefined, { day: "numeric", month: "short", hour: "numeric", minute: "2-digit" })

/** What people and agents did that roles would refuse, before roles decide. */
export function ReportView() {
  const query = useQuery({
    queryKey: ["console", "access-report"],
    queryFn: ({ signal }) => applicationClient.getAccessReport({}, { signal }),
    retry: false,
  })
  const report = query.data

  if (query.isPending) {
    return (
      <div aria-busy="true">
        <PageHead title={TITLE} crumbs={CRUMBS} line={false} />
        <LineState kind="loading" title="Reading the list" className="mt-4" />
      </div>
    )
  }
  if (!report) return <Failed error={query.error} retry={() => void query.refetch()} />
  if (report.mode !== "report") return <NoReport enforcing={report.mode === "enforce"} />

  const groups = groupRefusals(report)
  const since = dayAndTime(Number(report.sinceUnixMs))
  return (
    <>
      <PageHead
        title={TITLE}
        crumbs={CRUMBS}
        line={groups.length > 0}
        say={groups.length > 0 ? `These calls went through, and roles would have refused them. Watching since ${since}.` : `Watching since ${since}.`}
        actions={
          <ConsoleButton tone="quiet" disabled={query.isFetching} onClick={() => void query.refetch()}>
            {query.isFetching ? "Refreshing" : "Refresh"}
          </ConsoleButton>
        }
      />
      {groups.length === 0 ? (
        <LineState kind="empty" title="Nothing so far" className="mt-8">
          Everything people and agents did here, their roles allow too. A week usually covers the jobs that run rarely.
        </LineState>
      ) : null}
      <PageBody className="xl:grid xl:grid-cols-[minmax(0,1fr)_330px] xl:gap-x-12">
        <div className="min-w-0">
          {groups.length > 0 ? <Refusals groups={groups} /> : null}
          {report.full ? <p className="mt-3 text-note text-muted-foreground">Only the newest entries are kept. Older ones are gone.</p> : null}
          {report.kept ? null : (
            <p className="mt-3 text-note text-muted-foreground">This list starts again when the Paprika server restarts.</p>
          )}
        </div>
        <Section title="Before roles decide">
          <p className="text-(--text-secondary)">
            For each line you want to keep working, give that person the role it needs. Leave the others.
          </p>
          <p className="mt-2 text-(--text-secondary)">
            An agent stops at {roleName(report.agentRole)}, whoever it works for. Only the install&apos;s settings change that.
          </p>
          <p className="mt-2 text-(--text-secondary)">A line goes 30 days after it last happened, not when you give the role.</p>
          <DocsLink page="auth">Give roles and switch them on</DocsLink>
        </Section>
      </PageBody>
    </>
  )
}

function Refusals({ groups }: { groups: readonly RefusalGroup[] }) {
  return (
    <Roster label={TITLE}>
      <thead>
        <RosterRow>
          <RosterHead>Who</RosterHead>
          <RosterHead>What they did</RosterHead>
          <RosterHead wide>What it needs</RosterHead>
          <RosterHead end wide>Times</RosterHead>
          <RosterHead end wide>Last</RosterHead>
        </RosterRow>
      </thead>
      <tbody>
        {groups.map((group) => (
          <RosterRow key={group.key} className="[&>*]:align-top">
            <RosterName className="[overflow-wrap:anywhere]">
              <span className="font-medium">{group.agent ? `${group.agent}, an agent` : group.who}</span>
              {group.agent ? <span className="block text-note leading-[18px] text-(--text-secondary)">for {group.who}</span> : null}
            </RosterName>
            <RosterCell className="[overflow-wrap:anywhere]">
              <span className="text-foreground">{group.what}</span>
              {group.places.length > 0 ? <Places places={group.places} /> : null}
              <span className="block text-note leading-[18px] md:hidden">
                {group.needs}. {timesWords(group.count)}, last {lastWords(group.last)}.
              </span>
            </RosterCell>
            <RosterCell wide>{group.needs}</RosterCell>
            <RosterCell end wide>{group.count.toLocaleString()}</RosterCell>
            <RosterCell end wide className="whitespace-nowrap">
              <time dateTime={new Date(group.last).toISOString()} title={dayAndTime(group.last)}>{lastWords(group.last)}</time>
            </RosterCell>
          </RosterRow>
        ))}
      </tbody>
    </Roster>
  )
}

const timesWords = (count: number) => (count === 1 ? "Once" : `${count.toLocaleString()} times`)

/** The server's clock can be a little ahead of the reader's. */
const lastWords = (at: number) => ago(at) ?? "just now"

function Places({ places }: { places: readonly string[] }) {
  const [all, setAll] = useState(false)
  const hidden = places.length - PLACES
  return (
    <span className="block text-note leading-[18px]">
      on {(all ? places : places.slice(0, PLACES)).join(", ")}
      {hidden > 0 ? (
        <>
          {" "}
          <button
            type="button"
            aria-expanded={all}
            onClick={() => setAll(!all)}
            className="cursor-pointer font-medium text-(--text-link) hover:underline pointer-coarse:min-h-11"
          >
            {all ? "Show fewer" : `and ${hidden} more`}
          </button>
        </>
      ) : null}
    </span>
  )
}

function NoReport({ enforcing }: { enforcing: boolean }) {
  return (
    <>
      <PageHead title={TITLE} crumbs={CRUMBS} line={false} />
      <LineState
        kind="off"
        title={enforcing ? "Roles decide now" : "Roles are not being reported on"}
        className="mt-8"
        action={
          <a href={docsHref("auth")} target="_blank" rel="noopener noreferrer" className={consoleButtonClass("quiet")}>
            Read how roles work
          </a>
        }
      >
        {enforcing
          ? "So there is nothing left to try out. A refused call says why, where it happens."
          : "Whoever runs this Paprika can have it list what roles would refuse, before they refuse anything."}
      </LineState>
    </>
  )
}

function Failed({ error, retry }: { error: unknown; retry: () => void }) {
  const notYours = error instanceof ConnectError && error.code === Code.PermissionDenied
  return (
    <>
      <PageHead title={TITLE} crumbs={CRUMBS} line={false} />
      <LineState
        kind="error"
        title={notYours ? "This list is for owners of the whole install" : "The list did not load"}
        className="mt-8"
        action={
          notYours
            ? <Link href="/dashboard/access/" className={consoleButtonClass("primary")}>See your own access</Link>
            : <ConsoleButton tone="primary" onClick={retry}>Try again</ConsoleButton>
        }
      >
        {notYours ? "It names what other people did." : "Paprika still adds to it. Only this page is missing it."}
      </LineState>
    </>
  )
}
