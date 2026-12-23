"use client"

import { entryButtonClass, EntryFrame } from "@/components/auth/entry-frame"
import { DocsLink } from "@/components/line/docs-link"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { CopyButton } from "@/components/ui/copy-button"

const FIRST_ASK = "Use Paprika to show fleet status and applications that need attention."

/**
 * Approval is complete; the client still needs to exchange its code. The
 * validated callback stays in the parent component's memory and is never
 * rendered, persisted, or sent to a second window.
 */
export function AuthorizationApproved({
  agent,
  account,
  instance,
  writeGranted,
  onContinue,
}: {
  /** What the agent calls itself, when it gave a name. */
  agent?: string
  account: string
  instance: string
  writeGranted: boolean
  onContinue: () => void
}) {
  const who = agent || "your agent"
  return (
    <EntryFrame
      station="done"
      title="You let it in."
      description={`Go back to ${who} so it can finish connecting.`}
      phase="approved"
      aside={
        <>
          <Section title="Ask it this first">
            <p className="mt-2 mb-3.5 font-cond text-[21px] leading-7 font-medium">“{FIRST_ASK}”</p>
            <div><CopyButton value={FIRST_ASK}>Copy it</CopyButton></div>
            <p className="mt-3 text-note leading-[18px] text-muted-foreground">
              It should name your applications. If it finds none, check which account you used.
            </p>
          </Section>
          <Section title="Read more">
            <DocsLink page="mcp-plugin" note="Prompts for health, releases and rollouts">What you can ask it</DocsLink>
            <DocsLink page="mcp-client-setup" note="What each permission covers">How connecting works</DocsLink>
            <DocsLink page="connected-agents" note="See your agents, and end one">Connected agents</DocsLink>
          </Section>
        </>
      }
    >
      <div role="status" className="sr-only">Access approved</div>
      <Facts
        items={[
          { label: "It can", value: <span className="font-semibold">{writeGranted ? "See and change your fleet" : "See your fleet"}</span> },
          { label: "As", value: <span className="break-all">{account}</span> },
          ...(instance ? [{ label: "On", value: <span className="break-all">{instance}</span> }] : []),
        ]}
      />
      <ConsoleButton tone="primary" className={`${entryButtonClass} h-auto min-h-[50px] py-2 whitespace-normal pointer-coarse:h-auto`} onClick={onContinue}>
        Go back to {who}
      </ConsoleButton>
      {/* authCodeTTL in internal/api/mcp/oauth.go. */}
      <p className="text-note leading-[18px] text-muted-foreground">
        It has to pick this up within 5 minutes, and it tells you when the connection is complete.
      </p>
    </EntryFrame>
  )
}
