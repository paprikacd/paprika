"use client"

import { useEffect, useRef, useState } from "react"

import { ConsoleButton } from "@/components/ui/console-button"
import { copyToClipboard } from "@/lib/clipboard"

type CopyState = "idle" | "copied" | "failed"

const SAID: Record<CopyState, string> = {
  idle: "",
  copied: "Copied",
  failed: "It did not copy. Select the text and copy it yourself.",
}

/** Copies a text the page already shows, and says how that went. */
export function CopyButton({
  value,
  children,
  ...props
}: { value: string; children: string } & Omit<React.ComponentProps<typeof ConsoleButton>, "onClick" | "children">) {
  const [state, setState] = useState<CopyState>("idle")
  const timer = useRef<number | undefined>(undefined)
  useEffect(() => () => window.clearTimeout(timer.current), [])

  async function copy() {
    try {
      await copyToClipboard(value)
      setState("copied")
    } catch {
      setState("failed")
    }
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => setState("idle"), 2200)
  }

  return (
    <>
      <ConsoleButton {...props} onClick={() => void copy()}>
        {state === "copied" ? "Copied" : state === "failed" ? "Not copied" : children}
      </ConsoleButton>
      <span role="status" className="sr-only">{SAID[state]}</span>
    </>
  )
}
