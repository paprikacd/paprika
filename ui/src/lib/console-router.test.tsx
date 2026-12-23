import { fireEvent, render, renderHook, screen } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { useRouter, useSamePageLinks } from "@/lib/console-router"

const next = vi.hoisted(() => ({ push: vi.fn(), replace: vi.fn(), prefetch: vi.fn() }))
vi.mock("next/navigation", () => ({ useRouter: () => next }))

const here = () => `${window.location.pathname}${window.location.search}`

beforeEach(() => {
  vi.clearAllMocks()
  window.history.replaceState(null, "", "/dashboard/insights/?panel=alerts")
})

describe("useRouter", () => {
  it("writes the address itself when only the query of the open page changes", () => {
    const { result } = renderHook(() => useRouter())
    const entries = window.history.length
    const followed = vi.fn()
    window.addEventListener("popstate", followed)
    result.current.push("/dashboard/insights/?panel=explore")
    expect(here()).toBe("/dashboard/insights/?panel=explore")
    expect(window.history.length).toBe(entries + 1)
    expect(followed).toHaveBeenCalledOnce()
    window.removeEventListener("popstate", followed)
    result.current.replace("/dashboard/insights", { scroll: false })
    expect(here()).toBe("/dashboard/insights")
    expect(window.history.length).toBe(entries + 1)
    expect(next.push).not.toHaveBeenCalled()
    expect(next.replace).not.toHaveBeenCalled()
  })

  it("leaves other pages and places inside the page to Next", () => {
    const { result } = renderHook(() => useRouter())
    result.current.push("/dashboard/rollouts/?namespace=team-00")
    result.current.replace("/dashboard/insights/#top", { scroll: false })
    expect(next.push).toHaveBeenCalledWith("/dashboard/rollouts/?namespace=team-00")
    expect(next.replace).toHaveBeenCalledWith("/dashboard/insights/#top", { scroll: false })
    expect(here()).toBe("/dashboard/insights/?panel=alerts")
  })
})

function Links({ onPress }: { onPress: () => void }) {
  useSamePageLinks()
  return (
    <>
      <a href="/dashboard/insights/?panel=explore" onClick={onPress}>Explore</a>
      <a href="/dashboard/insights/?panel=logs" target="_blank" rel="noreferrer">Logs</a>
      <a href="/dashboard/rollouts/">Rollouts</a>
    </>
  )
}

describe("useSamePageLinks", () => {
  it("moves a link to the open page, and still runs the link's own handler", () => {
    const onPress = vi.fn()
    render(<Links onPress={onPress} />)
    // False: the press was taken over, so neither the browser nor Next follows the link again.
    expect(fireEvent.click(screen.getByRole("link", { name: "Explore" }))).toBe(false)
    expect(onPress).toHaveBeenCalledOnce()
    expect(here()).toBe("/dashboard/insights/?panel=explore")
  })

  it("leaves other pages, new tabs and modified presses alone", () => {
    render(<Links onPress={() => {}} />)
    const stop = (event: Event) => event.preventDefault()
    document.addEventListener("click", stop)
    fireEvent.click(screen.getByRole("link", { name: "Rollouts" }))
    fireEvent.click(screen.getByRole("link", { name: "Logs" }))
    fireEvent.click(screen.getByRole("link", { name: "Explore" }), { metaKey: true })
    document.removeEventListener("click", stop)
    expect(here()).toBe("/dashboard/insights/?panel=alerts")
  })
})
