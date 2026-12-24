"use client"

import { useQuery } from "@tanstack/react-query"
import { ChevronDown } from "lucide-react"
import Link from "next/link"
import { useEffect, useRef, useState, type ReactNode } from "react"

import { DocsLink } from "@/components/line/docs-link"
import { useLineEntry } from "@/components/line/line-link"
import { PageHead } from "@/components/line/page-head"
import { Section } from "@/components/line/section"
import { Station, type StationState } from "@/components/line/station"
import { hollowTrack, hollowTrackDown } from "@/components/line/track"
import { consoleButtonClass } from "@/components/ui/console-button"
import { CopyButton } from "@/components/ui/copy-button"
import { Seg } from "@/components/ui/seg"
import { useHydrated } from "@/lib/use-hydrated"
import { cn } from "@/lib/utils"

import { agentKey, listAgents, whatItCan, type AgentSurface, type ConnectedAgent } from "../agent-access"
import { AgentsOff } from "../agents-view"
import { AGENTS, FIRST_ASK, PROBLEMS, setupFor, type Agent } from "./setup"

type Surface = AgentSurface["label"]

const CRUMBS = [{ label: "Connect an agent" }]

/** How often to look for the agent, and for how long. */
const LOOK_EVERY = 4_000
const LOOK_FOR = 15 * 60_000

/**
 * Which endpoints are on, and the agent that was let in while this page was
 * open. When the list cannot be read, the page still helps: the steps are the
 * same.
 */
function useArrival() {
  const [arrived, setArrived] = useState<ConnectedAgent>()
  const [isLooking, setIsLooking] = useState(true)
  const before = useRef<ReadonlySet<string>>(undefined)
  const query = useQuery({
    queryKey: ["console", "agents", "yours"],
    queryFn: ({ signal }) => listAgents(false, signal),
    retry: false,
    staleTime: 0,
    gcTime: 0,
    refetchInterval: ({ state }) => (isLooking && state.data?.answered.length ? LOOK_EVERY : false),
    refetchOnWindowFocus: isLooking,
  })
  useEffect(() => {
    const timer = window.setTimeout(() => setIsLooking(false), LOOK_FOR)
    return () => window.clearTimeout(timer)
  }, [])
  const { data } = query
  useEffect(() => {
    // An endpoint that did not answer would make its agents look new later.
    if (!data || data.failed.length > 0) return
    if (!before.current) {
      before.current = new Set(data.agents.map(agentKey))
      return
    }
    // Access from before Paprika kept the date can change its ID on renewal.
    const fresh = data.agents.find((agent) => agent.approvedAt && !before.current?.has(agentKey(agent)))
    if (!fresh) return
    setArrived(fresh)
    setIsLooking(false)
  }, [data])
  return { query, arrived }
}

export function ConnectView() {
  const { query, arrived } = useArrival()
  const known = query.data && query.data.failed.length === 0 ? query.data.answered.map((surface) => surface.label) : undefined
  const isOff = known?.length === 0

  return (
    <div>
      <PageHead
        title="Connect an agent"
        crumbs={CRUMBS}
        line={false}
        say={isOff
          ? "Your own agent can look at your fleet for you, once this is on."
          : "Your own agent can look at your fleet, and change it if you let it. It takes about a minute."}
        actions={<Link href="/dashboard/agents/" className={consoleButtonClass("quiet")}>Connected agents</Link>}
      />
      {isOff ? <AgentsOff className="mt-8" /> : (
        <>
          <Steps on={known} oneAddress={query.data?.oneAddress ?? false} arrived={arrived} />
          <div className="mt-11 grid gap-x-14 gap-y-7 lg:grid-cols-[minmax(0,7fr)_minmax(0,4fr)]">
            <Section title="If it does not work">
              {PROBLEMS.map((problem) => (
                <details key={problem.title} className="group border-b border-rule last:border-b-0">
                  <summary className="flex min-h-[42px] cursor-pointer list-none items-center justify-between gap-3 text-[15px] font-medium pointer-coarse:min-h-11 [&::-webkit-details-marker]:hidden">
                    {problem.title}
                    <ChevronDown aria-hidden="true" className="size-4 flex-none group-open:rotate-180" strokeWidth={1.75} />
                  </summary>
                  <p className="max-w-[620px] pr-10 pb-3 text-[15px] leading-[21px] text-(--text-secondary)">{problem.say}</p>
                </details>
              ))}
            </Section>
            <Section title="Read more">
              <DocsLink page="mcp-client-setup" note="Every agent, step by step">Connect any agent</DocsLink>
              <DocsLink page="mcp-plugin" note="Adds ready-made skills to Claude Code and Codex">Install it as a plugin</DocsLink>
              <DocsLink page="api" note="The calls behind it">Build your own</DocsLink>
            </Section>
          </div>
        </>
      )}
    </div>
  )
}

function Steps({ on, oneAddress, arrived }: { on: readonly Surface[] | undefined; oneAddress: boolean; arrived: ConnectedAgent | undefined }) {
  const [agent, setAgent] = useState<Agent>("Claude Code")
  const [picked, setPicked] = useState<Surface>("Fleet")
  const surface = oneAddress ? "Fleet" : on && !on.includes(picked) ? on[0] : picked
  // The static page cannot know where it is served from.
  const hydrated = useHydrated()
  const consoleURL = hydrated ? `${window.location.origin}${process.env.NEXT_PUBLIC_BASE_PATH ?? ""}` : ""
  const setup = setupFor(agent, surface, consoleURL)
  const ask = FIRST_ASK[arrived?.surface.label ?? surface]
  const entry = useRef<HTMLElement>(null)
  useLineEntry(entry)

  return (
    <div className="relative mt-6 lg:-ml-2 lg:pl-2 xl:mt-[34px]">
      <i ref={entry} aria-hidden="true" data-line-entry className="absolute top-[11.5px] left-0 hidden h-[5px] w-4 bg-line lg:block xl:top-[7.5px]" />
      <ol className="grid gap-x-10 gap-y-[30px] xl:grid-cols-[236px_minmax(0,1fr)_216px_216px]">
        <Step title="Pick yours" station="done">
          <fieldset className="w-full">
            <legend className="sr-only">Which agent</legend>
            {AGENTS.map((name) => (
              <label key={name} className="flex h-10 cursor-pointer items-center gap-3 border-b border-rule text-name text-(--text-secondary) has-checked:font-semibold has-checked:text-foreground has-focus-visible:outline-2 has-focus-visible:outline-ring pointer-coarse:h-11">
                <input type="radio" name="agent" value={name} checked={name === agent} onChange={() => setAgent(name)} className="peer sr-only" />
                <i aria-hidden="true" className="size-3.5 flex-none rounded-full border-2 border-ahead peer-checked:border-[5px] peer-checked:border-line" />
                {name}
              </label>
            ))}
          </fieldset>
          {oneAddress ? (
            <p className="text-note text-muted-foreground">One connection for your fleet and your signals. You choose each when it asks.</p>
          ) : (
            <>
              <p className="text-note text-muted-foreground">What should it look at?</p>
              <Seg<Surface>
                label="What it looks at"
                value={surface}
                onValueChange={setPicked}
                options={[
                  { value: "Fleet", label: "Your fleet", disabled: on && !on.includes("Fleet") },
                  { value: "Observe", label: "Your signals", disabled: on && !on.includes("Observe") },
                ]}
                className="h-9"
              />
              {on && on.length < 2 ? (
                <p className="text-note text-muted-foreground">
                  {on[0] === "Fleet" ? "Signals are" : "The fleet is"} not open to agents on this console.
                </p>
              ) : null}
            </>
          )}
        </Step>
        <Step title={setup.title} station={arrived ? "done" : "live"}>
          <p>{setup.say}</p>
          {setup.install ? (
            <a href={hydrated ? setup.install.href : undefined} className={consoleButtonClass(arrived ? "secondary" : "primary")}>{setup.install.label}</a>
          ) : null}
          <pre className="min-h-[76px] w-full bg-inset px-3.5 py-3 font-mono text-note leading-[21px] whitespace-pre-wrap text-foreground [overflow-wrap:anywhere]">{setup.text}</pre>
          <CopyButton key={setup.text} tone={setup.install || arrived ? "secondary" : "primary"} value={setup.text} disabled={!hydrated}>{setup.copy}</CopyButton>
        </Step>
        <Step title={arrived ? "It is in" : "Say yes"} station={arrived ? "done" : "next"}>
          <div role="status" className="grid justify-items-start gap-3">
            {arrived ? (
              <>
                <p><span className="font-semibold break-words text-foreground">{arrived.clientName || arrived.clientId}</span> just connected. {whatItCan(arrived)}</p>
                <Link href="/dashboard/agents/" className="font-medium">See or end its access</Link>
              </>
            ) : (
              <p>Your browser opens Paprika and asks what it may do. Answer, and you are back in your agent. This page notices.</p>
            )}
          </div>
        </Step>
        <Step title="Ask it something" station={arrived ? "live" : "next"}>
          <p>“{ask}”</p>
          <CopyButton key={ask} tone={arrived ? "primary" : "secondary"} value={ask}>Copy it</CopyButton>
        </Step>
      </ol>
    </div>
  )
}

/** One stop, with the track to the next: down the side, or across when all four fit. */
function Step({ title, station, children }: { title: string; station: StationState; children: ReactNode }) {
  const reached = station === "done"
  return (
    <li className="group/step relative grid min-w-0 content-start justify-items-start gap-3 pl-[34px] text-[15px] leading-[21px] text-(--text-secondary) xl:pt-8 xl:pl-0">
      <i aria-hidden="true" className={cn("absolute top-3.5 -bottom-[44px] left-[6.5px] group-last/step:hidden xl:hidden", reached ? "w-[5px] bg-line" : hollowTrackDown)} />
      <i aria-hidden="true" className={cn("absolute top-[7.5px] -right-10 left-0 hidden group-last/step:right-0 xl:block", reached ? "h-[5px] bg-line" : hollowTrack)} />
      <Station state={station} className="absolute top-[5px] left-0 xl:top-px" />
      <h2 className="font-cond text-board leading-7 font-semibold text-foreground">{title}</h2>
      {children}
    </li>
  )
}
