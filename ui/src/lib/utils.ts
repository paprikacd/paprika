import { clsx, type ClassValue } from "clsx"
import { extendTailwindMerge } from "tailwind-merge"

/**
 * The console's own font sizes. Without them here, tailwind-merge reads
 * `text-meta` as a colour and drops it when a text colour follows.
 */
const twMerge = extendTailwindMerge({
  extend: {
    theme: {
      text: [
        "kicker",
        "meta",
        "micro",
        "note",
        "reason",
        "chip",
        "console",
        "label",
        "name",
        "count",
        "board",
        "stat",
        "weight",
        "canary",
        "figure",
        "title",
        "hero",
      ],
    },
  },
})

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}
