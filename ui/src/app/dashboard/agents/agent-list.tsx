"use client"

import { useRef } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { Station } from "@/components/line/station"
import { hollowTrack } from "@/components/line/track"
import { ago } from "@/lib/ago"
import { returnAddress } from "@/lib/return-address"
import { cn } from "@/lib/utils"

import {
  AGENT_SURFACES,
  agentKey,
  inDays,
  ownerLabel,
  parse,
  partsOf,
  runsOutSoon,
  scopeLabel,
  SURFACE_SCOPES,
  whatItCan,
  type ConnectedAgent,
} from "./agent-access"

const COLUMNS = AGENT_SURFACES.flatMap((surface) => SURFACE_SCOPES[surface.label])
const COLUMN_AT = [48, 63.5, 79, 94.5]
/** The list starts 8px left of the text, where the line arrives. */
const columnLeft = (scope: string) => `calc(8px + (100% - 8px) * ${COLUMN_AT[COLUMNS.indexOf(scope)] / 100})`

/**
 * Every agent as a branch of the line. It passes a stop for each thing it was
 * allowed; what it could have asked for and does not have stays hollow.
 */
export function AgentList({
  agents,
  label,
  showOwner,
  endedKeys,
  selected,
  onSelect,
}: {
  agents: readonly ConnectedAgent[]
  label: string
  showOwner: boolean
  endedKeys: ReadonlySet<string>
  selected: string
  onSelect: (key: string) => void
}) {
  const entry = useRef<HTMLElement>(null)
  useLineEntry(entry)
  return (
    <div className="min-w-0">
      <div aria-hidden="true" className="relative hidden h-[62px] md:block lg:-ml-2">
        {COLUMNS.map((scope) => (
          <span
            key={scope}
            className="absolute bottom-2 -translate-x-1/2 text-note leading-[17px] font-medium whitespace-nowrap text-muted-foreground"
            style={{ left: columnLeft(scope) }}
          >
            {scopeLabel(scope)}
          </span>
        ))}
      </div>
      <div className="relative mt-4 md:mt-0 lg:-ml-2">
        <i ref={entry} aria-hidden="true" data-line-entry className="absolute top-[69.5px] left-0 h-[5px] w-7 bg-line md:top-[47.5px]" />
        <i aria-hidden="true" className="absolute top-[69.5px] bottom-[21px] left-6 w-[5px] bg-line md:top-[47.5px] md:bottom-[26px]" />
        <ul aria-label={label}>
          {agents.map((agent) => (
            <li key={agentKey(agent)} className="group/row">
              <AgentRow
                agent={agent}
                showOwner={showOwner}
                ended={endedKeys.has(agentKey(agent))}
                selected={agentKey(agent) === selected}
                onSelect={() => onSelect(agentKey(agent))}
              />
            </li>
          ))}
        </ul>
      </div>
    </div>
  )
}

function AgentRow({ agent, showOwner, ended, selected, onSelect }: { agent: ConnectedAgent; showOwner: boolean; ended: boolean; selected: boolean; onSelect: () => void }) {
  const parts = partsOf(agent)
  const offered = parts.flatMap((part) => SURFACE_SCOPES[part])
  const end = offered[offered.length - 1]
  const last = offered.findLast((scope) => agent.scopes.includes(scope))
  const soon = runsOutSoon(agent)
  const renewed = ago(parse(agent.lastRenewedAt)?.getTime())
  const back = agent.returnsTo ? returnAddress(agent.returnsTo) : undefined
  const about = [
    showOwner ? ownerLabel(agent) : null,
    `${showOwner ? "" : "your "}${parts.map((part) => (part === "Fleet" ? "fleet" : "signals")).join(" and ")}`,
    back ? (back.local ? "on a computer" : `from ${back.host}`) : null,
  ].filter(Boolean).join(", ")
  const can = whatItCan(agent, showOwner ? "the" : "your")

  return (
    <button
      type="button"
      aria-pressed={selected}
      onClick={onSelect}
      className="group relative grid h-[94px] w-full cursor-pointer grid-cols-[minmax(0,1fr)_auto] content-start gap-x-4 pt-3.5 pr-3 pl-11 text-left focus-visible:-outline-offset-2 md:h-[76px]"
    >
      <span className={cn("truncate", ended && "text-muted-foreground")}>
        <span className="font-cond text-[20px] leading-6 font-semibold group-hover:underline group-aria-pressed:underline group-aria-pressed:decoration-2 group-aria-pressed:underline-offset-4">
          {agent.clientName || agent.clientId}
        </span>
        <span className="sr-only md:not-sr-only">
          <span className="sr-only">, </span>
          <span className="pl-2.5 text-(--text-secondary)">{about}</span>
        </span>
      </span>
      <span className={cn("text-note leading-6", soon !== undefined && !ended ? "font-medium text-status-degraded-text" : "text-muted-foreground")}>
        {ended ? "Ended" : soon !== undefined ? `Ends ${inDays(soon)}` : renewed ? `Renewed ${renewed}` : "Not renewed yet"}
      </span>
      <span className="col-span-2 -mr-3 truncate text-note leading-[18px] text-(--text-secondary) md:sr-only">{can}</span>

      {last ? (
        <i
          aria-hidden="true"
          className={cn("absolute top-[69.5px] left-7 md:top-[47.5px]", ended ? "h-0 border-t-[5px] border-dotted border-ahead" : "h-[5px] bg-line")}
          style={{ width: `calc(${columnLeft(last)} - 28px)` }}
        />
      ) : null}
      {last !== end && !ended ? (
        <i
          aria-hidden="true"
          className={cn("absolute top-[69.5px] md:top-[47.5px]", hollowTrack)}
          style={{ left: last ? columnLeft(last) : 28, width: last ? `calc(${columnLeft(end)} - ${columnLeft(last)})` : `calc(${columnLeft(end)} - 28px)` }}
        />
      ) : null}
      {offered.map((scope) => (
        <span key={scope} aria-hidden="true" className="absolute top-[63px] -ml-[9px] md:top-[41px]" style={{ left: columnLeft(scope) }}>
          <Station
            state={agent.scopes.includes(scope) ? "done" : "next"}
            className={ended ? "border-2 border-ahead bg-background" : selected && scope === last ? "bg-live" : undefined}
          />
        </span>
      ))}
      <i aria-hidden="true" className="absolute right-0 bottom-0 left-11 h-px bg-rule group-last/row:hidden" />
    </button>
  )
}
