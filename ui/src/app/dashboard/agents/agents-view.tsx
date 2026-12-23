"use client"

import { useQuery } from "@tanstack/react-query"
import { RefreshCw } from "lucide-react"
import Link from "next/link"
import { useRef, useState } from "react"

import { docsHref } from "@/components/line/docs-link"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { CopyButton } from "@/components/ui/copy-button"
import { Seg } from "@/components/ui/seg"

import {
  agentKey,
  agentsSentence,
  daysLabel,
  hoursLabel,
  listAgents,
  type AgentList as LoadedList,
} from "./agent-access"
import { AgentDetail, type Ended } from "./agent-detail"
import { AgentList } from "./agent-list"

type Whose = "yours" | "everyone"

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
  const everyone = whose === "everyone"

  async function reload() {
    await query.refetch()
    setEnded({})
  }

  return (
    <div>
      <PageHead
        title="Connected agents"
        line={false}
        say={
          list?.agents.length
            ? agentsSentence(list.agents.filter((agent) => !ended[agentKey(agent)]), everyone)
            : "Agents you let use Paprika as you show up here."
        }
        actions={
          <>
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
                className="h-9"
              />
            ) : null}
            <ConsoleButton tone="quiet" onClick={() => void reload()} disabled={query.isFetching}>
              <RefreshCw aria-hidden className="size-3.5" />
              Refresh
            </ConsoleButton>
            {/* An empty page asks this itself, and a page that is off cannot. */}
            {list?.agents.length ? <ConnectLink>Connect an agent</ConnectLink> : null}
          </>
        }
      />
      {query.isPending ? (
        <LineState kind="loading" title="Reading your agents" className="mt-4" />
      ) : query.isError || !list ? (
        <LineState
          kind="error"
          title="The list did not load"
          className="mt-8"
          action={<ConsoleButton tone="primary" onClick={() => void reload()}>Try again</ConsoleButton>}
        >
          Agents that are connected keep working. Only this page is missing them.
        </LineState>
      ) : list.answered.length === 0 ? (
        <AgentsOff className="mt-8" />
      ) : (
        <>
          {list.failed.length > 0 ? (
            <p role="alert" className="mt-5 max-w-prose font-medium text-status-failed-text">
              {list.failed.map((surface) => surface.label).join(" and ")} agents did not load, so this list is
              missing them. They keep working.
            </p>
          ) : null}
          {list.agents.length === 0 ? (
            <LineState
              kind="empty"
              title="None yet"
              className="mt-8"
              action={
                <>
                  <ConnectLink>Connect your first</ConnectLink>
                  <GuideLink page="connected-agents">Read how it works</GuideLink>
                </>
              }
            >
              Connect Claude Code, Codex or another agent, and it can look at your fleet for you. You decide what it may do.
            </LineState>
          ) : (
            <LoadedAgents
              // A new list starts at its own first agent.
              key={whose}
              list={list}
              showOwner={everyone}
              ended={ended}
              onEnded={(key, until) => setEnded((all) => ({ ...all, [key]: { until } }))}
            />
          )}
        </>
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
  list: LoadedList
  showOwner: boolean
  ended: Record<string, Ended>
  onEnded: (key: string, until?: string) => void
}) {
  const [picked, setPicked] = useState("")
  const detail = useRef<HTMLElement>(null)
  const agent = list.agents.find((one) => agentKey(one) === picked) ?? list.agents[0]
  const key = agentKey(agent)

  return (
    <div className="grid gap-x-12 gap-y-8 xl:grid-cols-[minmax(0,1fr)_330px]">
      <div className="min-w-0">
        <AgentList
          agents={list.agents}
          label={showOwner ? "Everyone's agents" : "Your agents"}
          showOwner={showOwner}
          endedKeys={new Set(Object.keys(ended))}
          selected={key}
          onSelect={(next) => {
            setPicked(next)
            // Under the list on a narrow screen, so bring it into view.
            requestAnimationFrame(() => detail.current?.scrollIntoView?.({ block: "nearest" }))
          }}
        />
        <div className="mt-3.5 max-w-[80ch] space-y-1.5 text-note leading-[18px] text-muted-foreground">
          <p>Filled is allowed, hollow is not. An agent stays in while it is used.</p>
          <p>
            Agents choose their own names, and Paprika does not check them. An agent renews about once
            every {hoursLabel(list.accessTokenSeconds)} while it is used, so “renewed” can be that far behind its last use.
          </p>
          <p>
            Renewing also needs its person to have signed in to Paprika in the last {daysLabel(list.signInMaxAgeSeconds)}.
          </p>
        </div>
      </div>
      <div className="min-w-0 xl:pt-6">
        <AgentDetail
          key={key}
          ref={detail}
          agent={agent}
          showOwner={showOwner}
          accessTokenSeconds={list.accessTokenSeconds}
          ended={ended[key]}
          onEnded={(until) => onEnded(key, until)}
        />
      </div>
    </div>
  )
}

/** Neither endpoint is on, so there is nothing to connect to. */
export function AgentsOff({ className }: { className?: string }) {
  return (
    <LineState
      kind="off"
      title="Agents are switched off"
      className={className}
      action={
        <>
          <GuideLink page="mcp-client-setup" primary>How to switch it on</GuideLink>
          <CopyButton tone="quiet" value={docsHref("mcp-client-setup")}>Copy the link for them</CopyButton>
        </>
      }
    >
      This console does not take connections from agents yet. Whoever runs it can switch them on.
    </LineState>
  )
}

function ConnectLink({ children }: { children: string }) {
  return <Link href="/dashboard/agents/connect/" className={consoleButtonClass("primary")}>{children}</Link>
}

function GuideLink({ page, primary = false, children }: { page: string; primary?: boolean; children: string }) {
  return (
    <a href={docsHref(page)} target="_blank" rel="noopener noreferrer" className={consoleButtonClass(primary ? "primary" : "quiet")}>
      {children}
    </a>
  )
}
