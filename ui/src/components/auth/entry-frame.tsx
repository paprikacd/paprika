"use client"

import { useState, type ReactNode } from "react"

import { BrandMark } from "@/components/layout/brand"
import { ThemeToggle } from "@/components/layout/theme-toggle"
import { Station } from "@/components/line/station"
import { hollowTrackDown } from "@/components/line/track"
import type { AuthUser } from "@/lib/browser-session"
import { cn } from "@/lib/utils"

import styles from "./entry-frame.module.css"

export const entryBranchClass = styles.branch
/** The full-height buttons of these pages. */
export const entryButtonClass = "h-[50px] text-name pointer-coarse:h-[50px]"

/**
 * The one surface every step of getting in wears: sign-in, the provider's
 * callback, sign-out and an agent's request. `station` says how the step
 * stands: live while it waits for someone, done, or failed, where the line is
 * cut. `title={null}` keeps the heading's place while the page still learns
 * whether this is a returning visitor, so one greeting never turns into
 * another. A change of `phase` fades the body in.
 */
export function EntryFrame({
  title,
  description,
  station = "live",
  size = "page",
  aside,
  phase,
  children,
}: {
  title: string | null
  description?: ReactNode
  station?: "live" | "done" | "fail"
  /** `greeting` sets the name larger and lower, for a page with little on it. */
  size?: "greeting" | "page"
  /** Columns beside the text on a wide screen, under it on a narrow one. */
  aside?: ReactNode
  phase?: string
  children: ReactNode
}) {
  const cut = station === "fail"
  return (
    <div data-slot="entry-frame" className={cn(styles.frame, size === "greeting" && styles.wide, "bg-background text-foreground")}>
      <i aria-hidden="true" className={cn(styles.track, cut && styles.cut)} />
      {cut ? <i aria-hidden="true" className={styles.reached} /> : null}
      {/* Where the line leads: still ahead, or next once this step is done. */}
      <Station
        state={station === "done" ? "live" : "open"}
        className={cn(styles.end, "absolute size-6", cut && "border-ahead-band")}
      />
      {size === "greeting" && !cut ? (
        <p className={cn(styles.endWords, "hidden text-right font-cond text-board leading-7 font-semibold md:block")}>
          One control plane for every delivery
        </p>
      ) : null}

      <header className={cn(styles.head, "flex flex-none items-center justify-between pr-3 pl-3 sm:pr-7 sm:pl-10")}>
        <BrandMark />
        <ThemeToggle />
      </header>

      <div className={cn(styles.body, "flex flex-1 flex-wrap content-start gap-x-17 gap-y-10")}>
        <Station state={station} className={cn(styles.station, "absolute size-6")} />
        <main className={cn("w-full min-w-0", size === "greeting" ? "max-w-[420px]" : "max-w-[500px]")}>
          {title === null ? (
            <div aria-hidden="true" className="h-[66px] w-64 max-w-full bg-inset" />
          ) : (
            <h1
              key={title}
              className={cn(
                "animate-in font-cond text-[46px] leading-[44px] font-semibold tracking-[-0.9px] break-words duration-200 fade-in",
                size === "greeting" ? "sm:text-hero sm:leading-[66px]" : "sm:text-[60px] sm:leading-[56px]",
              )}
            >
              {title}
            </h1>
          )}
          {description ? (
            <p className="mt-3 text-[18px] leading-[26px] text-(--text-secondary)">{description}</p>
          ) : null}
          <div
            key={phase}
            className="mt-6 grid w-full max-w-[352px] animate-in grid-cols-[minmax(0,1fr)] gap-4 duration-200 ease-out fade-in sm:mt-7"
          >
            {children}
          </div>
        </main>
        {aside ? (
          <aside className="grid min-w-0 flex-[1_1_300px] content-start gap-x-14 gap-y-8 xl:grid-cols-2">
            {aside}
          </aside>
        ) : null}
      </div>
    </div>
  )
}

function EntryAvatar({ user }: { user: Pick<AuthUser, "name" | "email" | "picture"> }) {
  const [failed, setFailed] = useState(false)
  const label = user.name || user.email || "?"
  return (
    <span aria-hidden="true" className="flex size-[30px] flex-none items-center justify-center overflow-hidden rounded-full bg-line text-label font-semibold text-background">
      {user.picture && !failed
        // The provider picture URL is only a display hint, never an identity check.
        // eslint-disable-next-line @next/next/no-img-element
        ? <img src={user.picture} alt="" referrerPolicy="no-referrer" className="size-full object-cover" onError={() => setFailed(true)} />
        : label.slice(0, 1).toUpperCase()}
    </span>
  )
}

/** The signed-in account, as one recognisable row. */
export function EntryIdentity({ user, meta }: { user: AuthUser; meta: string }) {
  return (
    <div className="flex min-h-[34px] items-center gap-2.5">
      <EntryAvatar user={user} />
      <p className="min-w-0 break-words">
        {user.name ? <span className="mr-2.5 font-medium">{user.name}</span> : null}
        <span className="text-note text-muted-foreground">
          {user.email ? `${user.email}, ${meta}` : meta}
        </span>
      </p>
    </div>
  )
}

export interface EntryStep { label: string; state: "done" | "active" | "pending" }

const STEP_STATION = { done: "done", active: "live", pending: "next" } as const
const STEP_WORD = { done: "(done)", active: "(in progress)", pending: "(next)" } as const

/**
 * Waiting, said plainly. With steps, the wait is a short piece of line of its
 * own; every step is real work in flight, and none is staged for effect.
 */
export function EntryProgress({ message, steps }: { message: string; steps?: EntryStep[] }) {
  return (
    <div role="status" aria-live="polite" className="grid gap-4">
      {steps ? (
        <ol>
          {steps.map((step, index) => (
            <li key={step.label} data-state={step.state} className="relative flex h-12 items-center gap-4">
              {index < steps.length - 1 ? (
                <i
                  aria-hidden="true"
                  className={cn(
                    "absolute top-6 left-[6.5px] h-12",
                    step.state === "done" ? "w-[5px] bg-line" : hollowTrackDown,
                  )}
                />
              ) : null}
              <Station state={STEP_STATION[step.state]} />
              <span className={cn("font-cond text-[22px] leading-7 font-semibold", step.state === "pending" && "text-muted-foreground")}>
                {step.label}
              </span>
              <span className="sr-only">{STEP_WORD[step.state]}</span>
            </li>
          ))}
        </ol>
      ) : (
        <div aria-hidden="true" className={styles.rail}><span /></div>
      )}
      <p className="text-note break-words text-muted-foreground">{message}</p>
    </div>
  )
}

/** Holds the place of sign-in options that are still loading. */
export function EntryOptionsSkeleton() {
  return (
    <div aria-hidden="true" className="space-y-3.5">
      <div className="h-[50px] bg-inset" />
      <div className="h-3 w-40 bg-inset" />
    </div>
  )
}

/** What went wrong, in words with its mark. */
export function EntryAlert({ children }: { children: ReactNode }) {
  return (
    <p role="alert" className="flex gap-2.5 text-[15px] leading-[21px] font-medium text-status-failed-text">
      <i aria-hidden="true" className="mt-1.5 block size-[9px] flex-none rotate-45 bg-status-failed-text" />
      <span className="min-w-0 break-words">{children}</span>
    </p>
  )
}

export function firstName(user: Pick<AuthUser, "name"> | null | undefined): string {
  return user?.name?.trim().split(/\s+/)[0] ?? ""
}
