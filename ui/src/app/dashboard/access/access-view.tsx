"use client"

import Link from "next/link"

import { docsHref, DocsLink } from "@/components/line/docs-link"
import { LineState } from "@/components/line/line-state"
import { PageBody, PageHead } from "@/components/line/page-head"
import { Roster, RosterCell, RosterHead, RosterName, RosterRow } from "@/components/line/roster"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { CopyField } from "@/components/ui/copy-field"
import type { AccessGrant, GetMyAccessResponse } from "@/gen/paprika/v1/api_pb"
import { useMyAccess } from "@/lib/access"

import { accessSentence, roleName, ROLES, whatRoleCan, whereItCounts } from "./access-words"

const TITLE = "Your access"

/** What the person looking at it has been given, and what that lets them do. */
export function AccessView() {
  const query = useMyAccess()
  const access = query.data

  if (query.isPending) {
    return (
      <div aria-busy="true">
        <PageHead title={TITLE} line={false} />
        <LineState kind="loading" title="Reading your roles" className="mt-4" />
      </div>
    )
  }
  if (!access) {
    return (
      <>
        <PageHead title={TITLE} line={false} />
        <LineState
          kind="error"
          title="Your roles did not load"
          className="mt-8"
          action={<ConsoleButton tone="primary" onClick={() => void query.refetch()}>Try again</ConsoleButton>}
        >
          They still count. Only this page is missing them.
        </LineState>
      </>
    )
  }

  const usesRoles = access.mode === "enforce" || access.mode === "report"
  if (!usesRoles) {
    return (
      <>
        <PageHead title={TITLE} line={false} say={accessSentence(access)} />
        <LineState
          kind="off"
          title="Roles are off"
          className="mt-8"
          action={
            <a href={docsHref("auth")} target="_blank" rel="noopener noreferrer" className={consoleButtonClass("quiet")}>
              Read how roles work
            </a>
          }
        >
          Whoever runs this Paprika can give people roles, see what they would change, and then switch them on.
        </LineState>
        {access.subject ? <You access={access} className="mt-12 max-w-[560px]" /> : null}
      </>
    )
  }

  return (
    <>
      <PageHead title={TITLE} say={accessSentence(access)} line={access.grants.length > 0} />
      {access.grants.length === 0 ? (
        <LineState kind="empty" title="No role yet" className="mt-8">
          Ask whoever runs this Paprika for one, and give them the name you are known by here.
        </LineState>
      ) : null}
      <PageBody className="xl:grid xl:grid-cols-[minmax(0,1fr)_330px] xl:gap-x-12">
        <div className="flex min-w-0 flex-col gap-8">
          {access.grants.length > 0 ? <Grants grants={access.grants} /> : null}
          <RoleGuide />
        </div>
        <div className="flex min-w-0 flex-col gap-8">
          <You access={access} />
          {seesReport(access) ? (
            <Section title="Before roles decide">
              <p className="text-(--text-secondary)">Paprika lists what people and agents do that roles would refuse.</p>
              <Link href="/dashboard/access/report/" className={`${consoleButtonClass()} mt-3 self-start`}>
                See what roles would refuse
              </Link>
            </Section>
          ) : null}
          <Section title="Your agents">
            <p className="text-(--text-secondary)">
              An agent that uses Paprika as you can do what you can, up to {roleName(access.agentRole)}. It never
              gives anyone a role.
            </p>
            <Link href="/dashboard/agents/" className={`${consoleButtonClass()} mt-3 self-start`}>
              See your agents
            </Link>
          </Section>
        </div>
      </PageBody>
    </>
  )
}

/** The list names other people, so it is for admins of the whole install. */
function seesReport({ mode, grants }: GetMyAccessResponse): boolean {
  return mode === "report" && grants.some((grant) => grant.role === "admin" && grant.namespaces.length + grant.projects.length === 0)
}

function Grants({ grants }: { grants: readonly AccessGrant[] }) {
  return (
    <Roster label="Your roles">
      <thead>
        <RosterRow>
          <RosterHead>Role</RosterHead>
          <RosterHead>Where</RosterHead>
          <RosterHead wide>What it lets you do</RosterHead>
        </RosterRow>
      </thead>
      <tbody>
        {grants.map((grant, index) => (
          <RosterRow key={index}>
            <RosterName>
              <span className="font-cond text-[20px] leading-6 font-semibold">{roleName(grant.role)}</span>
            </RosterName>
            <RosterCell className="[overflow-wrap:anywhere]">
              {whereItCounts(grant)}
              {grant.limited ? (
                <span className="block text-note leading-[18px] text-status-degraded-text">
                  An older rule of this install allows less there.
                </span>
              ) : null}
            </RosterCell>
            <RosterCell wide>{whatRoleCan(grant.role)}</RosterCell>
          </RosterRow>
        ))}
      </tbody>
    </Roster>
  )
}

function RoleGuide() {
  return (
    <Section title="What each role may do">
      <dl className="mt-1">
        {ROLES.map(({ role, can }) => (
          <div key={role} className="grid gap-x-5 border-b border-rule py-2 last:border-b-0 sm:grid-cols-[7rem_minmax(0,1fr)]">
            <dt className="font-medium">{roleName(role)}</dt>
            <dd className="text-(--text-secondary)">{can}</dd>
          </div>
        ))}
      </dl>
      <DocsLink page="auth">How roles are given</DocsLink>
    </Section>
  )
}

function You({ access, className }: { access: GetMyAccessResponse; className?: string }) {
  return (
    <Section title="You" className={className}>
      <Facts
        items={[
          ...(access.email ? [{ label: "Signed in as", value: access.email }] : []),
          { label: "Known here as", value: <CopyField value={access.subject} label="the name you are known by here" /> },
        ]}
      />
    </Section>
  )
}
