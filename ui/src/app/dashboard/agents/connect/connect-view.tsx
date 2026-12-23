"use client"

import { useQuery } from "@tanstack/react-query"
import { ChevronDown } from "lucide-react"
import Link from "next/link"
import { useRef, useState, type ReactNode } from "react"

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

import { listAgents, type AgentSurface } from "../agent-access"
import { AgentsOff } from "../agents-view"
import { AGENTS, FIRST_ASK, PROBLEMS, setupFor, type Agent } from "./setup"

type Surface = AgentSurface["label"]

const CRUMBS = [{ label: "Connect an agent" }]

export function ConnectView() {
  // Only to learn which endpoints are on. When it cannot be read, the page
  // still helps: the steps are the same.
  const query = useQuery({
    queryKey: ["console", "agents", "yours"],
    queryFn: ({ signal }) => listAgents(false, signal),
    retry: false,
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  })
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
          <Steps on={known} />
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

function Steps({ on }: { on: readonly Surface[] | undefined }) {
  const [agent, setAgent] = useState<Agent>("Claude Code")
  const [picked, setPicked] = useState<Surface>("Fleet")
  const surface = on && !on.includes(picked) ? on[0] : picked
  // The static page cannot know where it is served from.
  const hydrated = useHydrated()
  const consoleURL = hydrated ? `${window.location.origin}${process.env.NEXT_PUBLIC_BASE_PATH ?? ""}` : ""
  const setup = setupFor(agent, surface, consoleURL)
  const ask = FIRST_ASK[surface]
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
        </Step>
        <Step title={setup.title} station="live">
          <p>{setup.say}</p>
          <pre className="min-h-[76px] w-full bg-inset px-3.5 py-3 font-mono text-note leading-[21px] whitespace-pre-wrap text-foreground [overflow-wrap:anywhere]">{setup.text}</pre>
          <CopyButton key={setup.text} tone="primary" value={setup.text} disabled={!hydrated}>{setup.copy}</CopyButton>
        </Step>
        <Step title="Say yes here" station="next">
          <p>Your browser opens Paprika. You see what it asks for, and choose. It can only ever do what you can do.</p>
        </Step>
        <Step title="Ask it something" station="next">
          <p>“{ask}”</p>
          <CopyButton key={ask} value={ask}>Copy it</CopyButton>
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
