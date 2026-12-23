"use client"

import { useQuery } from "@tanstack/react-query"
import { Bot, PowerOff, RefreshCw } from "lucide-react"
import { useEffect, useRef, useState, type ReactNode } from "react"

import { Badge } from "@/components/ui/badge"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { EmptyState } from "@/components/ui/empty-state"
import { Seg } from "@/components/ui/seg"
import { StatusPill } from "@/components/ui/status-chip"

import {
  agentKey,
  canChangeThings,
  dayLabel,
  daysLabel,
  endAgentAccess,
  hoursLabel,
  listAgents,
  momentLabel,
  ownerLabel,
  returnPlace,
  scopeLabel,
  type AgentList,
  type ConnectedAgent,
} from "./agent-access"

const DOCS = "https://paprikacd.github.io/paprika/docs"

type Whose = "yours" | "everyone"

/** Ended here. `until` is unknown when the access had already gone. */
interface Ended {
  until?: string
}

export function AgentsView() {
  const [whose, setWhose] = useState<Whose>("yours")
  // An ended agent leaves the server's list at once. It stays on screen, with
  // what happens next, until the list is loaded again on request.
  const [ended, setEnded] = useState<Record<string, Ended>>({})
  const query = useQuery({
    queryKey: ["console", "agents", whose],
    queryFn: ({ signal }) => listAgents(whose === "everyone", signal),
    retry: false,
    // Never show a remembered list: it could still hold an ended agent.
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  })
  const list = query.data

  async function reload() {
    await query.refetch()
    setEnded({})
  }

  return (
    <div className="px-5 pt-4 pb-8">
      <header className="mb-4 flex flex-wrap items-end justify-between gap-3">
        <div>
          <p className="font-mono text-kicker tracking-[0.2em] text-steel-600 uppercase">Access</p>
          <h1 className="mt-1 font-cond text-title leading-none font-semibold tracking-[0.01em]">
            Connected agents
          </h1>
          <p className="mt-2 max-w-prose text-reason text-muted-foreground">
            Agents that can use Paprika as {whose === "everyone" ? "the person who let them in" : "you"}.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2.5">
          {list?.canManageEveryone ? (
            <Seg<Whose>
              label="Whose agents"
              value={whose}
              onValueChange={(next) => {
                setWhose(next)
                setEnded({})
              }}
              options={[
                { value: "yours", label: "Yours", ariaLabel: "Show your agents" },
                { value: "everyone", label: "Everyone's", ariaLabel: "Show everyone's agents" },
              ]}
              className="pointer-coarse:h-11"
            />
          ) : null}
          <ConsoleButton onClick={() => void reload()} disabled={query.isFetching}>
            <RefreshCw aria-hidden className="size-3.5" />
            Refresh
          </ConsoleButton>
        </div>
      </header>

      {query.isPending ? (
        <p role="status" className="text-reason text-muted-foreground">Loading agents.</p>
      ) : query.isError || !list ? (
        <Blueprint role="alert">
          <EmptyState
            title="The list did not load"
            description="Agents that are connected keep working. Only this page is missing them."
            action={<ConsoleButton tone="primary" onClick={() => void reload()}>Try again</ConsoleButton>}
          />
        </Blueprint>
      ) : (
        <LoadedAgents
          list={list}
          showOwner={whose === "everyone"}
          ended={ended}
          onEnded={(agent, until) => setEnded((all) => ({ ...all, [agentKey(agent)]: { until } }))}
        />
      )}
    </div>
  )
}

function LoadedAgents({
  list,
  showOwner,
  ended,
  onEnded,
}: {
  list: AgentList
  showOwner: boolean
  ended: Record<string, Ended>
  onEnded: (agent: ConnectedAgent, until?: string) => void
}) {
  if (list.answered.length === 0) {
    return (
      <Blueprint>
        <EmptyState
          icon={PowerOff}
          title="Agents are switched off"
          description="This Paprika does not take connections from agents yet. Whoever runs it can switch them on."
          action={<DocsLink page="mcp-client-setup">How to switch it on</DocsLink>}
        />
      </Blueprint>
    )
  }

  const connected = list.agents.filter((agent) => !ended[agentKey(agent)]).length
  return (
    <div className="space-y-4">
      {list.failed.length > 0 ? (
        <p role="alert" className="border border-status-failed-line bg-status-failed-fill px-3 py-2.5 text-reason text-status-failed-text">
          {list.failed.map((surface) => surface.label).join(" and ")} agents did not load, so this list is
          missing them. They keep working.
        </p>
      ) : null}

      <Blueprint>
        {list.agents.length === 0 ? (
          <EmptyState
            icon={Bot}
            title="None yet"
            description="Connect Claude Code, Codex or another agent, and it can look at your fleet for you. You decide what it may do."
            action={<DocsLink page="mcp-client-setup">Connect an agent</DocsLink>}
          />
        ) : (
          <>
            <BoardHeader title={showOwner ? "Everyone's agents" : "Your agents"} meta={`${connected} connected`} />
            <ul aria-label={showOwner ? "Everyone's agents" : "Your agents"}>
              {list.agents.map((agent) => (
                <AgentRow
                  key={agentKey(agent)}
                  agent={agent}
                  showOwner={showOwner}
                  accessTokenSeconds={list.accessTokenSeconds}
                  ended={ended[agentKey(agent)]}
                  onEnded={(until) => onEnded(agent, until)}
                />
              ))}
            </ul>
          </>
        )}
      </Blueprint>

      <div className="max-w-prose space-y-1.5 text-reason text-muted-foreground">
        <p>
          Agents choose their own names, and Paprika does not check them. An agent renews about once
          every {hoursLabel(list.accessTokenSeconds)} while it is used, so “last renewed” can be that far behind its last use.
        </p>
        <p>
          Renewing also needs its person to have signed in to Paprika in the last {daysLabel(list.signInMaxAgeSeconds)}.
        </p>
        <p><DocsLink page="connected-agents">How agent access works</DocsLink></p>
      </div>
    </div>
  )
}

function AgentRow({
  agent,
  showOwner,
  accessTokenSeconds,
  ended,
  onEnded,
}: {
  agent: ConnectedAgent
  showOwner: boolean
  accessTokenSeconds: number
  ended?: Ended
  onEnded: (until?: string) => void
}) {
  const [confirming, setConfirming] = useState(false)
  const [isEnding, setIsEnding] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const name = agent.clientName || agent.clientId
  const holdsUntil = momentLabel(agent.accessUntil)
  const limit = holdsUntil ? `${holdsUntil} at the latest` : `up to ${hoursLabel(accessTokenSeconds)} from now`

  async function end() {
    setIsEnding(true)
    setError(null)
    try {
      onEnded(await endAgentAccess(agent))
      setConfirming(false)
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Paprika could not end this access. Try again.")
    } finally {
      setIsEnding(false)
    }
  }

  return (
    <li className="border-b border-rule-soft px-3.5 py-3.5 last:border-b-0">
      <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-3">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
            <h3 className="font-cond text-board leading-tight font-semibold break-all">{name}</h3>
            {ended ? <StatusPill tone="unknown" label="Ended" /> : null}
          </div>
          <ul aria-label={`What ${name} may do`} className="mt-1.5 flex flex-wrap gap-1.5">
            {agent.scopes.map((scope) => (
              <li key={scope}><Badge variant="outline">{scopeLabel(scope)}</Badge></li>
            ))}
          </ul>
        </div>
        {ended || confirming ? null : (
          <ConsoleButton tone="destructive" aria-label={`End access for ${name}`} onClick={() => setConfirming(true)}>
            End its access
          </ConsoleButton>
        )}
      </div>

      <dl className="mt-3 grid grid-cols-1 gap-x-6 gap-y-2 sm:grid-cols-2 xl:grid-cols-4">
        {showOwner ? <Fact label="Uses Paprika as">{ownerLabel(agent)}{agent.yours ? " (you)" : ""}</Fact> : null}
        <Fact label="Let in">{dayLabel(agent.approvedAt) ?? "Before Paprika kept the date"}</Fact>
        <Fact label="Last renewed">{momentLabel(agent.lastRenewedAt) ?? "Not since it was let in"}</Fact>
        {ended ? null : <Fact label="Runs out if unused">{dayLabel(agent.expiresAt) ?? "Not recorded"}</Fact>}
        <Fact label="Goes back to">
          {returnPlace(agent.returnsTo)}
          {agent.returnsTo ? <span className="block font-mono text-meta break-all text-muted-foreground">{agent.returnsTo}</span> : null}
        </Fact>
        <Fact label="Signed up as"><span className="font-mono text-meta break-all">{agent.clientId}</span></Fact>
      </dl>

      {confirming && !ended ? (
        <ConfirmEnd
          name={name}
          limit={limit}
          warnChanges={canChangeThings(agent)}
          isEnding={isEnding}
          error={error}
          onEnd={() => void end()}
          onKeep={() => {
            setConfirming(false)
            setError(null)
          }}
        />
      ) : null}
      {ended ? <EndedNote until={ended.until} /> : null}
    </li>
  )
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <dt className="font-mono text-kicker tracking-[0.14em] text-muted-foreground uppercase">{label}</dt>
      <dd className="mt-0.5 text-reason break-words text-foreground">{children}</dd>
    </div>
  )
}

function ConfirmEnd({
  name,
  limit,
  warnChanges,
  isEnding,
  error,
  onEnd,
  onKeep,
}: {
  name: string
  limit: string
  warnChanges: boolean
  isEnding: boolean
  error: string | null
  onEnd: () => void
  onKeep: () => void
}) {
  const panel = useRef<HTMLDivElement>(null)
  useEffect(() => panel.current?.focus(), [])
  return (
    <div
      ref={panel}
      role="group"
      aria-label={`End access for ${name}?`}
      tabIndex={-1}
      className="mt-3 border border-rule bg-inset px-3 py-3 focus-visible:outline-2 focus-visible:outline-ring"
    >
      <p className="font-cond text-name font-semibold">End its access?</p>
      <p className="mt-1 max-w-prose text-reason text-foreground">
        It can&apos;t renew any more, and connecting it again asks for approval first. What it already holds
        works until {limit}.
      </p>
      {warnChanges ? (
        <p className="mt-1 max-w-prose text-reason text-foreground">
          Until then it can still make changes, so stop the agent itself too if you are worried.
        </p>
      ) : null}
      {error ? <p role="alert" className="mt-2 text-reason text-status-failed-text">{error}</p> : null}
      <div className="mt-3 flex flex-wrap gap-2">
        <ConsoleButton tone="destructive" onClick={onEnd} disabled={isEnding}>
          {isEnding ? "Ending…" : "End it"}
        </ConsoleButton>
        <ConsoleButton onClick={onKeep} disabled={isEnding}>Keep it</ConsoleButton>
      </div>
    </div>
  )
}

function EndedNote({ until }: { until?: string }) {
  const moment = momentLabel(until)
  return (
    <p role="status" className="mt-3 max-w-prose text-reason text-foreground">
      {moment
        ? `It can't renew any more. What it already holds works until ${moment} at the latest.`
        : "Its access had already ended or changed. Refresh to see what is connected now."}
    </p>
  )
}

function DocsLink({ page, children }: { page: string; children: ReactNode }) {
  return (
    <a
      href={`${DOCS}/${page}/`}
      target="_blank"
      rel="noopener noreferrer"
      className="text-reason font-medium text-steel-700 underline underline-offset-2"
    >
      {children}
    </a>
  )
}
