"use client"

import Link from "next/link"
import { usePathname, useRouter, useSearchParams } from "next/navigation"
import { LogOut, Menu as MenuIcon, X } from "lucide-react"
import { Suspense, useEffect, useRef, useState } from "react"

import { BrandMark } from "@/components/layout/brand"
import {
  NAVIGATION,
  navigationPosition,
  normalizePathname,
  type NavigationItem,
  type NavigationPosition,
} from "@/components/layout/navigation"
import { useLeave } from "@/components/layout/leave-guard"
import { usePublishedStopNotes } from "@/components/layout/page-crumbs"
import { useAuth } from "@/lib/auth-context"
import { prefetchRouteData } from "@/lib/prefetch"
import { getBrowserQueryClient } from "@/lib/query-provider"
import { cn } from "@/lib/utils"

const focusableSelector = [
  "a[href]",
  "button:not([disabled])",
  '[tabindex]:not([tabindex="-1"])',
].join(",")

/** The menu reads the address's query too, so it opts out of prerendering; without one it is already right. */
export function Sidebar() {
  return (
    <Suspense fallback={<Menu search="" />}>
      <MenuAtAddress />
    </Suspense>
  )
}

function MenuAtAddress() {
  return <Menu search={useSearchParams().toString()} />
}

function Menu({ search }: { search: string }) {
  const pathname = normalizePathname(usePathname())
  const position = navigationPosition(pathname, search)
  const router = useRouter()
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [hash, setHash] = useState("")
  const triggerRef = useRef<HTMLButtonElement>(null)
  const closeRef = useRef<HTMLButtonElement>(null)
  const drawerRef = useRef<HTMLElement>(null)
  const mobileHeaderRef = useRef<HTMLElement>(null)
  const desktopSidebarRef = useRef<HTMLElement>(null)

  useEffect(() => {
    const updateHash = () => {
      setHash(window.location.hash)
      setDrawerOpen(false)
    }
    updateHash()
    window.addEventListener("hashchange", updateHash)
    return () => window.removeEventListener("hashchange", updateHash)
  }, [])

  useEffect(() => {
    if (pathname === "/dashboard" && hash === "#applications") {
      router.replace("/dashboard/applications/")
    }
  }, [hash, pathname, router])

  useEffect(() => {
    if (typeof window.matchMedia !== "function") return
    const desktop = window.matchMedia("(min-width: 1024px)")
    const closeAtDesktop = (event: MediaQueryListEvent) => {
      if (event.matches) setDrawerOpen(false)
    }
    desktop.addEventListener("change", closeAtDesktop)
    return () => desktop.removeEventListener("change", closeAtDesktop)
  }, [])

  useEffect(() => {
    if (!drawerOpen) return

    const trigger = triggerRef.current
    const previousOverflow = document.body.style.overflow
    const restoreInert = makeElementsInert([
      document.querySelector<HTMLElement>("[data-dashboard-skip-link]"),
      document.querySelector<HTMLElement>("[data-dashboard-shell-content]"),
      mobileHeaderRef.current,
      desktopSidebarRef.current,
    ])
    document.body.style.overflow = "hidden"
    closeRef.current?.focus()

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault()
        setDrawerOpen(false)
        return
      }
      if (event.key !== "Tab") return

      const focusable = Array.from(
        drawerRef.current?.querySelectorAll<HTMLElement>(focusableSelector) ?? [],
      )
      if (focusable.length === 0) {
        event.preventDefault()
        return
      }
      const first = focusable[0]
      const last = focusable[focusable.length - 1]
      if (!drawerRef.current?.contains(document.activeElement)) {
        event.preventDefault()
        const destination = event.shiftKey ? last : first
        destination.focus()
      } else if (event.shiftKey && document.activeElement === first) {
        event.preventDefault()
        last.focus()
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault()
        first.focus()
      }
    }

    const handleFocusIn = (event: FocusEvent) => {
      if (event.target instanceof Node && !drawerRef.current?.contains(event.target)) {
        closeRef.current?.focus()
      }
    }

    document.addEventListener("keydown", handleKeyDown)
    document.addEventListener("focusin", handleFocusIn)
    return () => {
      document.removeEventListener("keydown", handleKeyDown)
      document.removeEventListener("focusin", handleFocusIn)
      restoreInert()
      document.body.style.overflow = previousOverflow
      if (trigger?.isConnected) trigger.focus()
    }
  }, [drawerOpen])

  return (
    <>
      {/* The top bar is the page's one banner, so this strip, a way home and the menu's button, is named as navigation. */}
      <nav
        aria-label="Paprika"
        ref={mobileHeaderRef}
        data-dashboard-mobile-header
        className="sticky top-0 z-50 flex h-14 items-center justify-between bg-background px-4 lg:hidden"
      >
        <BrandLink />
        <button
          ref={triggerRef}
          type="button"
          className="-mr-2.5 inline-flex size-11 cursor-pointer items-center justify-center rounded-[4px] text-foreground hover:bg-inset"
          aria-label="Open navigation"
          aria-controls="paprika-mobile-navigation"
          aria-expanded={drawerOpen}
          onClick={() => setDrawerOpen(true)}
        >
          <MenuIcon className="size-5" strokeWidth={1.5} aria-hidden="true" />
        </button>
      </nav>

      <aside
        ref={desktopSidebarRef}
        data-dashboard-desktop-sidebar
        className="fixed inset-y-0 left-0 z-10 hidden w-nav flex-col bg-background lg:flex"
      >
        <div className="flex h-header flex-none items-center pl-6">
          <BrandLink />
        </div>
        <SidebarNavigation
          position={position}
          onNavigate={() => setDrawerOpen(false)}
        />
        <SidebarFootnote />
      </aside>

      {drawerOpen ? (
        <div className="fixed inset-0 z-[60] lg:hidden">
          <button
            type="button"
            tabIndex={-1}
            aria-hidden="true"
            data-testid="navigation-backdrop"
            className="absolute inset-0 cursor-default bg-foreground/50 animate-in fade-in duration-200"
            onClick={() => setDrawerOpen(false)}
          />
          <aside
            ref={drawerRef}
            id="paprika-mobile-navigation"
            role="dialog"
            aria-modal="true"
            aria-label="Fleet navigation"
            className="relative flex h-dvh w-[min(20rem,calc(100vw-3rem))] flex-col bg-background animate-in slide-in-from-left duration-300"
          >
            <div className="flex h-14 flex-none items-center justify-between px-4">
              <BrandLink />
              <button
                ref={closeRef}
                type="button"
                className="-mr-2.5 inline-flex size-11 cursor-pointer items-center justify-center rounded-[4px] text-foreground hover:bg-inset"
                aria-label="Close navigation"
                onClick={() => setDrawerOpen(false)}
              >
                <X className="size-5" strokeWidth={1.5} aria-hidden="true" />
              </button>
            </div>
            {/* The drawer is a touch surface, so its rows keep the 44px
                target the dense desktop rail does not need. */}
            <SidebarNavigation
              position={position}
              roomy
              onNavigate={() => setDrawerOpen(false)}
            />
            <SidebarFootnote roomy />
          </aside>
        </div>
      ) : null}
    </>
  )
}

function makeElementsInert(elements: Array<HTMLElement | null>) {
  const inertElements = elements.filter((element): element is HTMLElement => element !== null)
  const snapshots = Array.from(new Set(inertElements)).map((element) => ({
      element,
      hadAttribute: element.hasAttribute("inert"),
      value: element.getAttribute("inert"),
    }))
  for (const { element } of snapshots) {
    element.setAttribute("inert", "")
  }
  return () => {
    for (const { element, hadAttribute, value } of snapshots) {
      if (hadAttribute) {
        element.setAttribute("inert", value ?? "")
      } else {
        element.removeAttribute("inert")
      }
    }
  }
}

/**
 * The menu is a line with a stop for each page. The stop you are at is the
 * red one, and the page's own drawing starts from it (see `LineProvider`).
 */
function SidebarNavigation({
  position,
  roomy,
  onNavigate,
}: {
  position: NavigationPosition
  roomy?: boolean
  onNavigate: () => void
}) {
  return (
    <nav
      aria-label="Fleet sections"
      className="min-h-0 flex-1 overflow-y-auto [scrollbar-width:none]"
    >
      <div className="relative before:absolute before:top-4 before:right-[22px] before:bottom-4 before:w-0.5 before:bg-ahead">
        {NAVIGATION.map((section) => (
          <section
            key={section.label}
            aria-labelledby={`nav-${section.label.toLowerCase()}`}
          >
            <h2
              id={`nav-${section.label.toLowerCase()}`}
              className="h-7 pt-2.5 pl-6 font-sans text-meta leading-4 font-medium text-muted-foreground"
            >
              {section.label}
            </h2>
            {section.items.map((item) => (
              <SidebarItem
                key={item.label}
                item={item}
                position={position}
                roomy={roomy}
                onNavigate={onNavigate}
              />
            ))}
          </section>
        ))}
      </div>
    </nav>
  )
}

function SidebarItem({
  item,
  position,
  roomy,
  onNavigate,
}: {
  item: NavigationItem
  position: NavigationPosition
  roomy?: boolean
  onNavigate: () => void
}) {
  const inside = position.item?.href === item.href
  const here = inside && !position.stop
  const notes = usePublishedStopNotes()
  const handlePrefetch = () => {
    if (!here) prefetchRouteData(getBrowserQueryClient(), item.href)
  }
  return (
    <>
      <Link
        href={item.href}
        prefetch={false}
        aria-current={here ? "page" : inside ? "true" : undefined}
        onClick={onNavigate}
        onMouseEnter={handlePrefetch}
        onFocus={handlePrefetch}
        className={cn(
          "group relative flex items-center pr-[42px] pl-6 text-[15px] leading-5 hover:text-foreground hover:no-underline",
          roomy ? "min-h-11" : "h-7",
          inside
            ? "font-semibold text-foreground"
            : "font-medium text-(--text-secondary)",
        )}
      >
        {item.label}
        {here ? (
          <CurrentStop desktop={!roomy} />
        ) : (
          <i
            aria-hidden="true"
            className={cn(
              "absolute right-[19px] size-2 rounded-full border-2",
              inside
                ? "border-line bg-line"
                : "border-ahead bg-background group-hover:border-line",
            )}
          />
        )}
      </Link>
      {inside && item.stops ? (
        <div className="pb-1">
          {item.stops.map((stop) => {
            const current = position.stop?.href === stop.href
            return (
              <Link
                key={stop.href}
                href={stop.href}
                prefetch={false}
                aria-current={current ? "page" : undefined}
                onClick={onNavigate}
                className={cn(
                  "relative flex items-center pr-[42px] pl-[38px] text-[13.5px] leading-[18px] hover:text-foreground hover:no-underline",
                  roomy ? "min-h-11" : "h-5",
                  current
                    ? "font-semibold text-foreground"
                    : "font-medium text-muted-foreground",
                )}
              >
                {stop.label}
                {notes[stop.href] ? (
                  <span className="ml-auto pl-2 text-meta font-medium text-status-failed-text">
                    {notes[stop.href]}
                  </span>
                ) : null}
                {current ? (
                  <CurrentStop desktop={!roomy} />
                ) : (
                  <i
                    aria-hidden="true"
                    className="absolute right-5 size-1.5 rounded-full bg-ahead"
                  />
                )}
              </Link>
            )
          })}
        </div>
      ) : null}
    </>
  )
}

/** Only the desktop menu's stop joins the page; the drawer covers the page. */
function CurrentStop({ desktop }: { desktop: boolean }) {
  return (
    <i
      aria-hidden="true"
      data-line-stop={desktop ? "" : undefined}
      className="absolute right-[14px] z-10 size-[18px] rounded-full bg-live shadow-[0_0_0_4px_var(--background)] motion-safe:animate-[station-live_2.8s_ease-in-out_infinite]"
    />
  )
}

function BrandLink() {
  return (
    <Link
      href="/dashboard/"
      className="flex min-h-11 items-center hover:no-underline"
      aria-label="Paprika operations overview"
    >
      <BrandMark />
    </Link>
  )
}

function SidebarFootnote({ roomy }: { roomy?: boolean }) {
  const { user, isLoading, logout } = useAuth()
  const leave = useLeave()
  if (isLoading || !user) return null

  const name = user.name || user.email || "Signed in"
  return (
    <div className="flex flex-none items-center gap-2.5 px-6 pt-3 pb-5">
      <span
        aria-hidden="true"
        className="flex size-[30px] flex-none items-center justify-center rounded-full bg-line text-label font-semibold text-background"
      >
        {name.slice(0, 1).toUpperCase()}
      </span>
      <div className="min-w-0 flex-1">
        <p className="truncate text-label leading-[18px] font-semibold">{name}</p>
        {user.email && user.email !== name ? (
          <p className="truncate text-meta text-muted-foreground" title={user.email}>
            {user.email}
          </p>
        ) : null}
      </div>
      <button
        type="button"
        className={cn(
          "inline-flex flex-none cursor-pointer items-center justify-center rounded-[4px] text-foreground hover:bg-inset",
          roomy ? "size-11" : "size-[30px]",
        )}
        aria-label="Sign out"
        title="Sign out"
        onClick={() => leave("/login/", logout)}
      >
        <LogOut className="size-4" strokeWidth={1.75} aria-hidden="true" />
      </button>
    </div>
  )
}
