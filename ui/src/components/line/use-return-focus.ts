"use client"

import { useEffect, useRef } from "react"

/** The id a list gives the link that opens an item, so focus can find it again. */
export const openerId = (key: string) => `open-${key}`

/**
 * A list and the item it opens share one route. When the reader comes back
 * from an item, focus goes to the link that opened it. `open` is the item's
 * key, or an empty string for the list.
 */
export function useReturnFocus(open: string) {
  const last = useRef("")
  useEffect(() => {
    if (open) {
      last.current = open
      return
    }
    if (last.current) document.getElementById(openerId(last.current))?.focus()
    last.current = ""
  }, [open])
}
