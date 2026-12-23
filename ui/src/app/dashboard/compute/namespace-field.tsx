"use client"

import { useState, type FormEvent } from "react"

import { ConsoleButton } from "@/components/ui/console-button"
import { cn } from "@/lib/utils"
import { setRoute } from "./compute-route"

/** Narrows the page to one namespace. Give it the namespace as its key. */
export function NamespaceField({ namespace, className }: { namespace: string; className?: string }) {
  const [input, setInput] = useState(namespace)
  function submit(event: FormEvent) {
    event.preventDefault()
    setRoute({ namespace: input.trim(), machine: null, pod: null })
  }
  return <form onSubmit={submit} className={cn("flex min-w-0 items-center gap-2", className)}>
    <label className="flex h-[34px] w-[210px] max-w-full items-center gap-2 rounded-[4px] border border-rule-strong bg-card px-[11px] text-note text-muted-foreground focus-within:outline-2 focus-within:outline-offset-1 focus-within:outline-ring pointer-coarse:h-11">
      Namespace
      <input placeholder="All of them" pattern="[a-z0-9]([a-z0-9\-]{0,61}[a-z0-9])?" maxLength={63} value={input}
        onChange={event => setInput(event.target.value)}
        className="min-w-0 flex-1 border-0 bg-transparent text-console text-foreground outline-none placeholder:text-muted-foreground"/>
    </label>
    {input.trim() !== namespace && <ConsoleButton type="submit" className="h-[34px]">Show</ConsoleButton>}
  </form>
}
