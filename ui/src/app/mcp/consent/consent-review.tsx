"use client"

import type { ReactNode } from "react"

import { EntryAlert, entryBranchClass, entryButtonClass, EntryFrame, EntryIdentity } from "@/components/auth/entry-frame"
import { Station } from "@/components/line/station"
import { hollowTrack } from "@/components/line/track"
import { ConsoleButton } from "@/components/ui/console-button"
import type { AuthUser } from "@/lib/browser-session"
import { returnAddress } from "@/lib/return-address"
import { cn } from "@/lib/utils"

import type { ConsentRequest } from "./consent-request"

/** What an agent may do, hanging from the line: solid once it is allowed. */
function Permission({ name, scope, on, control, children }: { name: string; scope: string; on: boolean; control: ReactNode; children: ReactNode }) {
  return (
    <li className="relative border-b border-rule py-3.5 pl-[34px] first:border-t">
      <i aria-hidden="true" className={cn(entryBranchClass, "top-[24.5px]", on ? "h-[5px] bg-line" : hollowTrack)} />
      <Station state={on ? "done" : "next"} className="absolute top-[18px] left-0" />
      <div className="flex items-start justify-between gap-3">
        <h2 className="font-cond text-board leading-7 font-semibold">{name}</h2>
        {control}
      </div>
      <p className="text-[15px] leading-[21px] text-(--text-secondary)">
        {children} <span className="font-mono text-[12.5px] whitespace-nowrap text-muted-foreground">{scope}</span>
      </p>
    </li>
  )
}

/** A switch drawn as two stops: the knob is at one or the other. */
function AllowSwitch({ label, checked, onChange, disabled }: { label: string; checked: boolean; onChange: (next: boolean) => void; disabled: boolean }) {
  return (
    <button
      type="button"
      role="switch"
      aria-label={label}
      aria-checked={checked}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className="-my-1 inline-flex h-9 flex-none cursor-pointer items-center gap-[9px] font-medium disabled:cursor-wait pointer-coarse:-my-2 pointer-coarse:h-11"
    >
      <i aria-hidden="true" className="relative block h-[18px] w-10">
        <i className={cn("absolute inset-x-0 top-[6.5px] h-[5px]", checked ? "bg-line" : "bg-ahead")} />
        <i className={cn("absolute top-0 size-[18px] rounded-full", checked ? "right-0 bg-live" : "left-0 border-4 border-ahead bg-background")} />
      </i>
      {checked ? "Allowed" : "Off"}
    </button>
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
  writeOffered,
  grantWrite,
  onGrantWrite,
  isSubmitting,
  error,
  onAllow,
  onDeny,
}: {
  request: ConsentRequest
  user: AuthUser
  writeOffered: boolean
  grantWrite: boolean
  onGrantWrite: (next: boolean) => void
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
      {isSubmitting ? "One moment…" : grantWrite ? "Let it look and change" : "Let it look"}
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

      <ul aria-label="What it may do">
        <Permission name="See your fleet" scope="paprika:read" on control={<span className="pt-1.5 text-note leading-[18px] text-muted-foreground">Always</span>}>
          Applications, clusters, pipelines, rollouts, releases and logs.
        </Permission>
        {writeOffered ? (
          <Permission
            name="Change your fleet"
            scope="paprika:write"
            on={grantWrite}
            control={<AllowSwitch label="Let it change your fleet" checked={grantWrite} onChange={onGrantWrite} disabled={isSubmitting} />}
          >
            {grantWrite
              ? "As you, it can sync applications, approve or reject deployment gates, roll back releases, restart workloads, and control pipelines and rollouts: promote, abort, cancel, hold, resume, retry or skip steps."
              : `${request.requestedScopes === null ? "It did not say what it needs." : "It asked for this."} It stays off unless you turn it on.`}
          </Permission>
        ) : null}
      </ul>

      {error ? <EntryAlert>{error}</EntryAlert> : null}
      <div className="flex flex-wrap gap-2.5">{back.local ? [allow, deny] : [deny, allow]}</div>

      <div className="grid gap-1 text-note leading-[18px] text-muted-foreground">
        <p>It goes back to <span className="font-semibold text-foreground">{back.local ? "this computer" : back.host}</span></p>
        <p className="font-mono text-[12.5px] break-all">{redirectUri}</p>
        <p>It signed up as <span className="font-mono text-[12.5px] break-all">{clientId}</span></p>
        <p className="mt-1.5">
          Agents choose their own names, and Paprika does not check them. Allow this only if you just started connecting it.
        </p>
      </div>
    </EntryFrame>
  )
}
