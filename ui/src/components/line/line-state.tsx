"use client"

import { useRef, type ReactNode } from "react"

import { cn } from "@/lib/utils"

import { useLineEntry } from "./line-link"
import { Station } from "./station"

/**
 * What the line looks like when there is nothing to draw. Loading, it runs on
 * ahead; empty, it stops at a buffer; cut, it ends at a cross and the rest is
 * dotted; switched off, it is dotted from where it could go on. The words under it carry the meaning.
 */
export function LineState({
  kind,
  title,
  children,
  action,
  className,
}: {
  kind: "loading" | "empty" | "off" | "error"
  title: string
  children?: ReactNode
  action?: ReactNode
  className?: string
}) {
  const ref = useRef<HTMLDivElement>(null)
  useLineEntry(ref)
  return (
    <div
      role={kind === "error" ? "alert" : "status"}
      data-line-state={kind}
      className={cn("lg:-ml-2", className)}
    >
      <div
        ref={ref}
        aria-hidden="true"
        data-line-entry
        className="flex h-[18px] items-center"
      >
        <span
          className={cn(
            "h-[5px] flex-none bg-line",
            kind === "loading" ? "w-[120px]" : "w-24 sm:w-[220px]",
          )}
        />
        {kind === "loading" ? (
          <span className="h-[5px] flex-1 bg-inset bg-[linear-gradient(90deg,var(--surface-inset),var(--ahead),var(--surface-inset))] bg-[length:40%_100%] bg-no-repeat motion-safe:animate-[line-run_1.8s_linear_infinite]" />
        ) : null}
        {kind === "empty" ? <span className="h-[26px] w-[5px] bg-line" /> : null}
        {kind === "error" ? <Station state="fail" className="mx-4" /> : null}
        {kind === "error" || kind === "off" ? (
          <span className="h-0 flex-1 border-t-[5px] border-dotted border-ahead" />
        ) : null}
      </div>
      <div className={cn("pt-6 lg:pl-2", kind !== "loading" && "sm:pt-9 sm:pl-[220px]")}>
        <h2 className="font-cond text-board leading-7 font-semibold text-foreground">
          {title}
        </h2>
        {children ? (
          <div className="mt-2 max-w-[60ch] text-name leading-[22px] text-pretty text-(--text-secondary)">
            {children}
          </div>
        ) : null}
        {action ? <div className="mt-5 flex flex-wrap gap-2.5">{action}</div> : null}
      </div>
    </div>
  )
}
