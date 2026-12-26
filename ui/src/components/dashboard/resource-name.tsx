import { cn } from "@/lib/utils"

/** The last part of a name, which is all that sets one pod apart from the next. */
export function nameEnd(name: string): string {
  const last = name.slice(name.lastIndexOf("-"))
  return last.length > 1 && last.length <= 11 && last.length < name.length ? last : name.slice(-6)
}

/** The name of an object on one line. When it doesn't fit, the cut falls before its last part and not after. */
export function ResourceName({ name, className }: { name: string; className?: string }) {
  const end = name.length > 12 ? nameEnd(name) : ""
  if (!end) return <span className={cn("min-w-0 truncate", className)}>{name}</span>
  return (
    <span className={cn("flex min-w-0", className)} title={name}>
      <span className="sr-only">{name}</span>
      <span aria-hidden="true" className="truncate">{name.slice(0, -end.length)}</span>
      <span aria-hidden="true" className="flex-none">{end}</span>
    </span>
  )
}
