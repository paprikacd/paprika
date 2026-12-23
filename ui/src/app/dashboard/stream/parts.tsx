import Link from "next/link"
import type { ReactNode } from "react"

import type { StreamEntity } from "@/gen/paprika/stream/v1/stream_pb"
import { cn } from "@/lib/utils"
import { entityDisplayLabel } from "./stream-model"

/** Small pieces the stream's views share. */

export const inputClass =
  "h-9 w-full min-w-0 rounded-[4px] border border-rule-strong bg-card px-[11px] text-console text-foreground placeholder:text-muted-foreground pointer-coarse:h-11"

export const selectClass = cn(inputClass, "cursor-pointer")

/** An action or a way in that sits in a line of text. */
export const textLinkClass =
  "inline-flex cursor-pointer items-center text-left text-note font-medium text-(--text-link) no-underline hover:underline disabled:cursor-not-allowed disabled:opacity-45 pointer-coarse:min-h-11"

export function TextButton({ className, ...props }: React.ComponentProps<"button">) {
  return <button type="button" className={cn(textLinkClass, className)} {...props} />
}

export function Field({
  label,
  className,
  children,
}: {
  label: ReactNode
  className?: string
  children: ReactNode
}) {
  return (
    <label className={cn("flex min-w-0 flex-col gap-1.5", className)}>
      <span className="text-note font-medium text-(--text-secondary)">{label}</span>
      {children}
    </label>
  )
}

/** A column with nothing in it says why, in place of rows. */
export function Nothing({ children }: { children: ReactNode }) {
  return <p className="max-w-[60ch] py-2 text-pretty text-(--text-secondary)">{children}</p>
}

export const applicationHealthHref = (namespace: string, name: string) =>
  `/dashboard/application/?namespace=${encodeURIComponent(namespace)}&name=${encodeURIComponent(name)}&tab=health`

/** Before the server has said anything, an empty list means nothing. */
export function NotKnown() {
  return <Nothing>Not known until the stream connects.</Nothing>
}

/** What a signal is about: a link where it is an application Paprika knows. */
export function EntityName({ entity, className }: { entity?: StreamEntity; className?: string }) {
  const label = entityDisplayLabel(entity)
  return entity?.namespace && entity.application ? (
    <Link
      href={applicationHealthHref(entity.namespace, entity.application)}
      prefetch={false}
      className={cn(textLinkClass, className)}
    >
      {label}
    </Link>
  ) : (
    <span className={className}>{label}</span>
  )
}

export const plural = (n: number | bigint, one: string, many = `${one}s`) =>
  `${n.toLocaleString()} ${n.toString() === "1" ? one : many}`
