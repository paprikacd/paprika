"use client"

import { useRouter } from "next/navigation"
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  type ReactNode,
} from "react"

/** What a page asks before the console leaves it. */
export interface LeaveGuard {
  /** Answers whether the reader may go; false keeps them on the page. */
  mayLeave: () => Promise<boolean>
  /** Whether the address stays inside what the guard protects, so there is nothing to ask. */
  stays: (url: URL) => boolean
}

interface LeaveContextValue {
  register: (guard: LeaveGuard) => () => void
  leave: (href: string, go: () => void) => void
}

const LeaveContext = createContext<LeaveContextValue>({
  register: () => () => {},
  leave: (_href, go) => go(),
})

/** A press that would open the link here, rather than in a new tab or as a download. */
function opensHere(event: MouseEvent, link: HTMLAnchorElement): boolean {
  return (
    event.button === 0 &&
    !event.defaultPrevented &&
    !event.metaKey &&
    !event.ctrlKey &&
    !event.shiftKey &&
    !event.altKey &&
    (!link.target || link.target === "_self") &&
    !link.hasAttribute("download")
  )
}

/**
 * Lets one page ask before the console leaves it. Every link of the console is covered at once, by listening for the
 * press before the link does; code that navigates by itself goes through `useLeave`. Reloading and closing the tab
 * are the page's own to guard.
 */
export function LeaveGuardProvider({ children }: { children: ReactNode }) {
  const router = useRouter()
  const guard = useRef<LeaveGuard | null>(null)

  const leave = useCallback((href: string, go: () => void) => {
    const current = guard.current
    if (!current || current.stays(new URL(href, window.location.href))) return go()
    // The press that led here may still be closing the phone's menu, which makes the page behind it inert.
    window.setTimeout(() => {
      void current.mayLeave().then((accepted) => {
        if (accepted) go()
      })
    }, 0)
  }, [])

  useEffect(() => {
    const onClick = (event: MouseEvent) => {
      const current = guard.current
      if (!current || !(event.target instanceof Element)) return
      const link = event.target.closest<HTMLAnchorElement>("a[href]")
      if (!link || !opensHere(event, link)) return
      const url = new URL(link.href, window.location.href)
      if (url.origin !== window.location.origin || current.stays(url)) return
      // Prevented, not stopped: the link's own handlers still run, so a press in the phone's menu closes it.
      event.preventDefault()
      const base = process.env.NEXT_PUBLIC_BASE_PATH ?? ""
      const path = base && url.pathname.startsWith(`${base}/`) ? url.pathname.slice(base.length) : url.pathname
      leave(url.href, () => router.push(`${path}${url.search}${url.hash}`))
    }
    document.addEventListener("click", onClick, { capture: true })
    return () => document.removeEventListener("click", onClick, { capture: true })
  }, [leave, router])

  const register = useCallback((next: LeaveGuard) => {
    guard.current = next
    return () => {
      if (guard.current === next) guard.current = null
    }
  }, [])
  const value = useMemo(() => ({ register, leave }), [register, leave])
  return <LeaveContext.Provider value={value}>{children}</LeaveContext.Provider>
}

/** Registers the page's question. Returns the call that takes it back. */
export function useRegisterLeaveGuard() {
  return useContext(LeaveContext).register
}

/** Runs a navigation the console starts in code, once the page on screen agrees to be left. */
export function useLeave() {
  return useContext(LeaveContext).leave
}
