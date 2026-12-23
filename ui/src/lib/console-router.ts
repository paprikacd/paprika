"use client"

import { useEffect, useMemo } from "react"
import { useRouter as useNextRouter } from "next/navigation"

/**
 * Next (16.2) files the address a page was opened at under the page's bare path. A later link to the same page with
 * another query then lands back on the first one, so a filter or a menu stop seems to do nothing after a reload. The
 * console's pages are static, so a move inside one needs nothing from the server: these write the address themselves,
 * which Next reads back into `useSearchParams`.
 */
type NextRouter = ReturnType<typeof useNextRouter>

const bare = (path: string) => path.replace(/\/+$/, "")

/** Whether a browser address is the page that is open, whatever its query. An address with a hash is left to Next. */
function isThisPage(url: URL): boolean {
  return (
    url.origin === window.location.origin &&
    url.hash === "" &&
    bare(url.pathname) === bare(window.location.pathname)
  )
}

function moveWithinPage(url: URL, how: "push" | "replace", scroll: boolean) {
  if (url.href !== window.location.href) {
    if (how === "push") {
      window.history.pushState(null, "", url)
      // A page that reads its own part of the address follows it as it follows Back.
      window.dispatchEvent(new PopStateEvent("popstate", { state: null }))
    } else window.history.replaceState(null, "", url)
  }
  if (scroll && window.scrollY > 0) window.scrollTo(0, 0)
}

/** The app router, with moves inside the open page written straight to the address. */
export function useRouter(): NextRouter {
  const router = useNextRouter()
  return useMemo(() => {
    const go =
      (how: "push" | "replace"): NextRouter["push"] =>
      (href, options) => {
        // The router's paths leave out the build's base path; the address has it.
        const base = process.env.NEXT_PUBLIC_BASE_PATH ?? ""
        const url = new URL(href.startsWith("/") ? `${base}${href}` : href, window.location.href)
        if (isThisPage(url)) moveWithinPage(url, how, options?.scroll !== false)
        else if (options) router[how](href, options)
        else router[how](href)
      }
    return { ...router, push: go("push"), replace: go("replace") }
  }, [router])
}

/** A press that would open the link here, rather than in a new tab or as a download. */
export function opensHere(event: MouseEvent, link: HTMLAnchorElement): boolean {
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

/** Covers every link of the console at once, by listening for the press before the link does. */
export function useSamePageLinks() {
  useEffect(() => {
    const onClick = (event: MouseEvent) => {
      if (!(event.target instanceof Element)) return
      const link = event.target.closest<HTMLAnchorElement>("a[href]")
      if (!link || !opensHere(event, link)) return
      const url = new URL(link.href, window.location.href)
      if (!isThisPage(url)) return
      // Prevented, not stopped: the link's own handlers still run, so a press in the phone's menu closes it.
      event.preventDefault()
      moveWithinPage(url, "push", true)
    }
    document.addEventListener("click", onClick, { capture: true })
    return () => document.removeEventListener("click", onClick, { capture: true })
  }, [])
}
