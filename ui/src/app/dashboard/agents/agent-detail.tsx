"use client"

import { useEffect, useRef, useState, type Ref } from "react"

import { DocsLink } from "@/components/line/docs-link"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"

import {
  canChangeThings,
  dayLabel,
  endAgentAccess,
  hoursLabel,
  momentLabel,
  ownerLabel,
  partsOf,
  returnPlace,
  scopeLabel,
  SURFACE_SCOPES,
  whatItCan,
  type ConnectedAgent,
} from "./agent-access"

/** Ended here. `until` is unknown when the access had already gone. */
export interface Ended {
  until?: string
}

/** One agent, and ending its access. Give it a `key`, so a half-made decision never moves to another agent. */
export function AgentDetail({
  ref,
  agent,
  showOwner,
  accessTokenSeconds,
  ended,
  onEnded,
}: {
  ref?: Ref<HTMLElement>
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
  const others = agent.scopes.filter((scope) => !partsOf(agent).some((part) => SURFACE_SCOPES[part].includes(scope)))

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
    <Section ref={ref} title={<span className="break-all">{name}</span>} aria-label={name} actions={ended ? <StatusPill tone="unknown" label="Ended" /> : null}>
      <p className="text-(--text-secondary)">{whatItCan(agent, showOwner ? "the" : "your")}</p>
      <Facts
        className="mt-[18px] gap-y-2.5"
        items={[
          ...(showOwner ? [{ label: "Uses Paprika as", value: `${ownerLabel(agent)}${agent.yours ? " (you)" : ""}` }] : []),
          ...(others.length ? [{ label: "Also allowed", value: others.map(scopeLabel).join(", ") }] : []),
          {
            label: "Goes back to",
            value: (
              <>
                {returnPlace(agent.returnsTo)}
                {agent.returnsTo ? <span className="block font-mono text-[12.5px] leading-[18px] break-all text-muted-foreground">{agent.returnsTo}</span> : null}
              </>
            ),
          },
          { label: "Let in", value: dayLabel(agent.approvedAt) ?? "Before Paprika kept the date" },
          { label: "Last renewed", value: momentLabel(agent.lastRenewedAt) ?? "Not since it was let in" },
          ...(ended ? [] : [{ label: "Runs out", value: agent.expiresAt ? `${dayLabel(agent.expiresAt)}, unless it is used` : "Not recorded" }]),
          { label: "Signed up as", value: <span className="font-mono text-[12.5px] break-all">{agent.clientId}</span> },
        ]}
      />

      {ended ? (
        <EndedNote until={ended.until} />
      ) : confirming ? (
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
      ) : (
        <>
          <div className="mt-[18px]">
            <ConsoleButton tone="destructive" aria-label={`End access for ${name}`} onClick={() => setConfirming(true)}>
              End its access
            </ConsoleButton>
          </div>
          <p className="mt-[18px] text-note leading-[18px] text-muted-foreground">
            To let it do more or less, connect it again from the agent.
          </p>
        </>
      )}
      <div className="mt-[18px] border-t border-rule">
        <DocsLink page="mcp-client-setup">What each permission covers</DocsLink>
        <DocsLink page="connected-agents">How agent access works</DocsLink>
      </div>
    </Section>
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
      className="mt-[18px] grid gap-2 border-t border-rule pt-3.5 outline-none"
    >
      <h3 className="font-cond text-count leading-6 font-semibold">End its access?</h3>
      <p>
        It can&apos;t renew any more, and connecting it again asks for approval first. What it already holds
        works until {limit}.
      </p>
      {warnChanges ? (
        <p>Until then it can still make changes, so stop the agent itself too if you are worried.</p>
      ) : null}
      {error ? <p role="alert" className="font-medium text-status-failed-text">{error}</p> : null}
      <div className="mt-1.5 flex flex-wrap gap-2.5">
        <ConsoleButton tone="destructive" onClick={onEnd} disabled={isEnding}>
          {isEnding ? "Ending…" : "End it"}
        </ConsoleButton>
        <ConsoleButton tone="quiet" onClick={onKeep} disabled={isEnding}>Keep it</ConsoleButton>
      </div>
    </div>
  )
}

function EndedNote({ until }: { until?: string }) {
  const moment = momentLabel(until)
  return (
    <p role="status" className="mt-[18px]">
      {moment
        ? `It can't renew any more. What it already holds works until ${moment} at the latest.`
        : "Its access had already ended or changed. Refresh to see what is connected now."}
    </p>
  )
}
