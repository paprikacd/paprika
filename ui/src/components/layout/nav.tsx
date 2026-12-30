"use client"

import Link from "next/link"
import { LogOut, User } from "lucide-react"
import { useAuth } from "@/lib/auth-context"

/**
 * The brand bar of a page that has no frame of its own. Every page of the console brings one, so today that is only
 * the page for an address nothing answers to. It reads no address: that page is one file served at any of them, so
 * what it drew at build time has to match what the browser draws.
 */
export function Nav() {
  const { user, isLoading, logout } = useAuth()

  return (
    <header className="sticky top-0 z-50 border-b border-rule bg-card">
      <div className="mx-auto flex h-12 max-w-7xl items-center justify-between px-4 sm:px-6">
        <Link href="/" className="flex min-h-11 items-center gap-2.5" aria-label="Paprika">
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img src="/brand/paprika-mark.png" alt="" className="size-6 object-contain" />
          <span className="font-cond text-[19px] leading-none font-bold">
            Paprika
          </span>
        </Link>

        <div className="flex items-center gap-2">
          {isLoading ? null : user ? (
            <div className="flex items-center gap-2">
              <Link
                href="/login"
                className="flex min-h-11 items-center gap-1.5 px-2 text-meta text-neutral-600 transition-colors hover:text-foreground"
              >
                <User className="size-3.5" aria-hidden="true" />
                <span className="hidden sm:inline">{user.name}</span>
              </Link>
              <button
                type="button"
                onClick={logout}
                className="inline-flex size-11 items-center justify-center text-neutral-600 transition-colors hover:bg-inset hover:text-foreground active:bg-muted"
                aria-label="Sign out"
                title="Sign out"
              >
                <LogOut className="size-3.5" aria-hidden="true" />
              </button>
            </div>
          ) : null}
        </div>
      </div>
    </header>
  )
}
