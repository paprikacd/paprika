import { ChevronLeft } from "lucide-react"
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

  // A phone has room for one name beside the top bar's buttons. That is the step back, the nearest crumb that leads
  // somewhere. The page's own name is its heading, right below, and stays here for a screen reader.
  const stepBack = items.findLastIndex((item, index) => index < items.length - 1 && Boolean(item.href))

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
              className={cn(
                "flex min-w-0 items-center gap-x-2",
                !current && index !== stepBack && "max-sm:hidden",
                current && stepBack >= 0 && "max-sm:sr-only",
              )}
            >
              {item.href && !current ? (
                <Link
                  href={item.href}
                  className="flex min-w-0 items-center text-muted-foreground hover:text-foreground hover:no-underline pointer-coarse:min-h-11"
                >
                  <ChevronLeft
                    className="-ml-1 size-4 flex-none sm:hidden"
                    strokeWidth={1.75}
                    aria-hidden="true"
                  />
                  <span className="min-w-0 truncate">{item.label}</span>
                </Link>
              ) : (
                <span
                  aria-current={current ? "page" : undefined}
                  className={cn("min-w-0 truncate", current && "text-foreground")}
                >
                  {item.label}
                </span>
              )}
              {current ? null : <span aria-hidden="true" className="max-sm:hidden">/</span>}
            </li>
          )
        })}
      </ol>
    </nav>
  )
}
