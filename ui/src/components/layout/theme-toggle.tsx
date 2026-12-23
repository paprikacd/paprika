"use client"

import { Moon, Sun } from "lucide-react"

import { toggleTheme } from "@/lib/theme"
import { cn } from "@/lib/utils"

/**
 * Both icons are in the page and the stylesheet picks one, so the static page
 * needs no guess about the theme it will be shown in.
 */
export function ThemeToggle({ className }: { className?: string }) {
  return (
    <button
      type="button"
      onClick={toggleTheme}
      aria-label="Switch between light and dark"
      title="Switch between light and dark"
      className={cn(
        "inline-flex size-9 flex-none cursor-pointer items-center justify-center rounded-[4px] text-foreground hover:bg-inset pointer-coarse:size-11",
        className,
      )}
    >
      <Moon aria-hidden="true" className="size-[18px] dark:hidden" strokeWidth={1.75} />
      <Sun aria-hidden="true" className="hidden size-[18px] dark:block" strokeWidth={1.75} />
    </button>
  )
}
