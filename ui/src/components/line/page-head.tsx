"use client"

import type { ReactNode } from "react"

import type { BreadcrumbTrailItem } from "@/components/ui/breadcrumb-trail"
import { usePageCrumbs } from "@/components/layout/page-crumbs"
import { cn } from "@/lib/utils"

import { LineRule } from "./line-link"
import { LineState } from "./line-state"

const NO_CRUMBS: readonly BreadcrumbTrailItem[] = []

/**
 * The top of every page: its name, one sentence that says how things stand,
 * the actions the page is about, and the line the rest hangs from. `say`
 * states the state; it is not a description of the page.
 */
export function PageHead({
  title,
  titleProps,
  say,
  actions,
  crumbs = NO_CRUMBS,
  line = true,
  className,
}: {
  title: ReactNode
  /** For a page that names itself by its heading, or moves focus to it. */
  titleProps?: React.ComponentProps<"h1">
  say?: ReactNode
  actions?: ReactNode
  /** What comes after the menu's own stop in the trail, for a page inside it. */
  crumbs?: readonly BreadcrumbTrailItem[]
  /** Off for a page whose own drawing takes the line. */
  line?: boolean
  className?: string
}) {
  usePageCrumbs(crumbs)
  return (
    <>
      <header
        data-slot="page-head"
        className={cn("flex flex-wrap items-end gap-x-6 gap-y-3", className)}
      >
        <div className="min-w-0 flex-[1_1_20rem]">
          <h1
            {...titleProps}
            className={cn(
              "font-cond text-[44px] leading-[42px] font-semibold tracking-[-0.9px] break-words outline-none sm:text-title sm:leading-[54px]",
              titleProps?.className,
            )}
          >
            {title}
          </h1>
          {say ? (
            <div className="mt-2 max-w-[860px] text-name leading-[22px] text-pretty text-(--text-secondary)">
              {say}
            </div>
          ) : null}
        </div>
        {actions ? (
          <div className="flex flex-wrap items-center gap-2.5">{actions}</div>
        ) : null}
      </header>
      {line ? <LineRule className="mt-6" /> : null}
    </>
  )
}

/** What hangs from the line. */
export function PageBody({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      className={cn(
        "flex min-w-0 flex-col gap-8 pt-6",
        // The line is already the first board's rule.
        "[&>[data-slot=blueprint]:first-child]:border-t-0 [&>[data-slot=blueprint]:first-child]:pt-0",
        "[&>[data-slot=section]:first-child]:border-t-0 [&>[data-slot=section]:first-child]:pt-0",
        className,
      )}
      {...props}
    />
  )
}

/** The page before it knows anything: its name, and the line running on. */
export function PageLoading({
  title,
  children,
}: {
  title: ReactNode
  /** What is being read. */
  children: string
}) {
  return (
    <div aria-busy="true">
      <PageHead title={title} line={false} />
      <LineState kind="loading" title={children} className="mt-4" />
    </div>
  )
}
