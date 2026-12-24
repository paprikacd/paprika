"use client"

import type { ReactNode } from "react"

import { EntryAlert, entryBranchClass, entryButtonClass, EntryFrame, EntryIdentity } from "@/components/auth/entry-frame"
import { Facts } from "@/components/line/section"
import { Station } from "@/components/line/station"
import { ConsoleButton } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import type { AuthUser } from "@/lib/browser-session"
import { returnAddress } from "@/lib/return-address"
import { cn } from "@/lib/utils"

import { scopesFor, type Area, type Level } from "./access"
import type { ConsentRequest } from "./consent-request"

const LEVELS = [
  { value: "look", label: "Look" },
  { value: "change", label: "Look and change" },
] as const satisfies readonly { value: Level; label: string }[]

/** What the agent may do here, hanging from the line, with the choice when there is one. */
function AreaChoice({ area, level, onLevel, disabled }: {
  area: Area
  level: Level
  /** Absent when looking is all that can be given. */
  onLevel?: (next: Level) => void
  disabled: boolean
}) {
  return (
    <section aria-label={area.name} className="relative grid justify-items-start gap-2.5 border-y border-rule py-3.5 pl-[34px]">
      <i aria-hidden="true" className={cn(entryBranchClass, "top-[24.5px] h-[5px] bg-line")} />
      <Station state="done" className="absolute top-[18px] left-0" />
      <h2 className="font-cond text-board leading-7 font-semibold">{area.name}</h2>
      {onLevel ? (
        <Seg<Level>
          label={`What it may do with ${area.name.toLowerCase()}`}
          value={level}
          onValueChange={onLevel}
          options={LEVELS.map((option) => ({ ...option, disabled }))}
          className="h-9"
        />
      ) : null}
      <p aria-live="polite" className="text-[15px] leading-[21px] text-(--text-secondary)">{area.say[level]}</p>
    </section>
  )
}

/**
 * The question itself. An agent that goes back to a website gets the harder
 * wording, and "Don't allow" as the red button: nothing about it can be seen
 * on this computer. What is offered and what is granted is the same in both.
 */
export function ConsentReview({
  request,
  user,
  area,
  level,
  onLevel,
  isSubmitting,
  error,
  onAllow,
  onDeny,
}: {
  request: ConsentRequest
  user: AuthUser
  area: Area
  level: Level
  onLevel?: (next: Level) => void
  isSubmitting: boolean
  error: string | null
  onAllow: () => void
  onDeny: () => void
}) {
  const { clientId, clientName, redirectUri } = request
  const back = returnAddress(redirectUri)
  const calls = clientName ? `It calls itself ${clientName}` : "It gives no name for itself"
  const allow = (
    <ConsoleButton key="allow" tone={back.local ? "primary" : "secondary"} className={cn(entryButtonClass, back.local && "flex-1")} disabled={isSubmitting} onClick={onAllow}>
      {isSubmitting ? "One moment…" : level === "change" ? "Let it look and change" : "Let it look"}
    </ConsoleButton>
  )
  const deny = (
    <ConsoleButton key="deny" tone={back.local ? "secondary" : "primary"} className={cn(entryButtonClass, !back.local && "flex-1")} disabled={isSubmitting} onClick={onDeny}>
      Don’t allow
    </ConsoleButton>
  )

  return (
    <EntryFrame
      title={back.local ? `Let ${clientName || "this agent"} in?` : "Do you know this one?"}
      description={back.local ? `${calls} and runs on this computer.` : `${calls}, and it does not run on this computer.`}
      phase="review"
    >
      <EntryIdentity user={user} meta="signed in" />
      {back.local ? null : (
        <p className="flex gap-2.5 text-[15px] leading-[21px] font-medium text-status-degraded-text">
          <i aria-hidden="true" className="mt-[5px] block h-[10px] w-3 flex-none bg-status-degraded-text [clip-path:polygon(50%_0,100%_100%,0_100%)]" />
          Only go on if you started this yourself, just now. Whoever runs that address would use Paprika as you.
        </p>
      )}

      <AreaChoice area={area} level={level} onLevel={onLevel} disabled={isSubmitting} />

      {error ? <EntryAlert>{error}</EntryAlert> : null}
      <div className="flex flex-wrap gap-2.5">{back.local ? [allow, deny] : [deny, allow]}</div>

      <div className="grid gap-2.5 text-note leading-[18px] text-muted-foreground">
        <p>
          It goes back to <span className="font-semibold text-foreground">{back.local ? "this computer" : back.host}</span>. Agents
          choose their own names, and Paprika does not check them, so allow this only if you just started connecting it.
        </p>
        {/* A stranger's address is part of the question, so it stays open. */}
        <details open={!back.local}>
          <summary className="w-fit cursor-pointer font-medium text-foreground pointer-coarse:py-3">Its address and permissions</summary>
          <Facts
            className="mt-2 gap-x-3"
            items={[
              { label: "Goes to", value: <Code>{redirectUri}</Code> },
              { label: "Signed up as", value: <Code>{clientId}</Code> },
              { label: "Gets", value: <Code>{scopesFor(area, level).join(" ")}</Code> },
            ]}
          />
        </details>
      </div>
    </EntryFrame>
  )
}

function Code({ children }: { children: ReactNode }) {
  return <span className="font-mono text-[12.5px] break-all">{children}</span>
}
