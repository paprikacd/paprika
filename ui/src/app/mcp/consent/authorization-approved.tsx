"use client"

import { entryButtonClass, EntryFrame } from "@/components/auth/entry-frame"
import { ConsoleButton } from "@/components/ui/console-button"
import { cn } from "@/lib/utils"

/**
 * Shown while the browser leaves for the agent, which is a moment at most.
 * The button is there for a browser that stays. The validated callback stays
 * in the parent component's memory and is never rendered, persisted, or sent
 * to a second window.
 */
export function AuthorizationApproved({ agent, onContinue }: {
  /** What the agent calls itself, when it gave a name. */
  agent?: string
  onContinue: () => void
}) {
  const who = agent || "your agent"
  return (
    <EntryFrame station="done" title="You let it in." description={`Taking you back to ${who}.`} phase="approved">
      <div role="status" className="sr-only">Access approved</div>
      <ConsoleButton className={cn(entryButtonClass, "h-auto min-h-[50px] py-2 whitespace-normal pointer-coarse:h-auto")} onClick={onContinue}>
        Go back to {who}
      </ConsoleButton>
      {/* authCodeTTL in internal/api/mcp/oauth.go. */}
      <p className="text-note leading-[18px] text-muted-foreground">
        Press this if nothing happens. It has to pick this up within 5 minutes.
      </p>
    </EntryFrame>
  )
}
