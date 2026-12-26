"use client"

import { useRefusal, type Permission } from "@/lib/access"

import { ConsoleButton } from "./console-button"
import { Tooltip } from "./tooltip"

/**
 * A button that needs a permission. Someone without it still sees the button,
 * off, and reads why from the pointer, the keyboard or a screen reader, so it
 * stays in the tab order instead of being disabled.
 */
export function GuardedButton({
  needs,
  onClick,
  ...props
}: { needs: Permission } & React.ComponentProps<typeof ConsoleButton>) {
  const refusal = useRefusal(needs)
  if (!refusal) return <ConsoleButton onClick={onClick} {...props} />
  return (
    <Tooltip content={refusal}>
      <ConsoleButton {...props} disabled={false} aria-disabled="true" />
    </Tooltip>
  )
}
