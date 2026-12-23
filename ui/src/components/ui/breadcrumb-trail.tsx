import Link from "next/link"

import { cn } from "@/lib/utils"

export interface BreadcrumbTrailItem {
  label: string
  href?: string
}

/**
 * Gamma BreadcrumbTrail, adapted to the console. It wraps rather than
 * clipping, links every ancestor that has a route, and marks only the final
 * crumb as the current page. Project keys contain slashes, so callers encode
 * them when building the href.
 */
export function BreadcrumbTrail({
  items,
  className,
}: {
  items: readonly BreadcrumbTrailItem[]
  className?: string
}) {
  if (items.length === 0) return null

  return (
    <nav
      aria-label="Breadcrumb"
      data-slot="breadcrumb-trail"
      className={cn("font-medium text-muted-foreground", className)}
    >
      <ol className="flex min-w-0 list-none items-center gap-x-2">
        {items.map((item, index) => {
          const current = index === items.length - 1
          return (
            <li
              key={`${item.label}-${index}`}
              // A phone has room for where you are and one step back.
              className={cn(
                "flex min-w-0 items-center gap-x-2",
                index < items.length - 2 && "max-sm:hidden",
              )}
            >
              {index > 0 ? (
                <span aria-hidden="true">
                  /
                </span>
              ) : null}
              {item.href && !current ? (
                <Link
                  href={item.href}
                  className="min-w-0 truncate text-muted-foreground hover:text-foreground hover:no-underline"
                >
                  {item.label}
                </Link>
              ) : (
                <span
                  aria-current={current ? "page" : undefined}
                  className={cn("min-w-0 truncate", current && "text-foreground")}
                >
                  {item.label}
                </span>
              )}
            </li>
          )
        })}
      </ol>
    </nav>
  )
}
