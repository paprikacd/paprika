import { act, fireEvent, render, screen } from "@testing-library/react"
import { useEffect } from "react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

const push = vi.hoisted(() => vi.fn())
vi.mock("next/navigation", () => ({ useRouter: () => ({ push }) }))

import { LeaveGuardProvider, useLeave, useRegisterLeaveGuard } from "./leave-guard"

const mayLeave = vi.fn<() => Promise<boolean>>()

function Guarded() {
  const register = useRegisterLeaveGuard()
  useEffect(() => register({ mayLeave, stays: (url) => url.pathname.startsWith("/dashboard/insights") }), [register])
  return null
}
function SignOut({ go }: { go: () => void }) {
  const leave = useLeave()
  return <button type="button" onClick={() => leave("/login", go)}>Sign out</button>
}
// jsdom cannot navigate; what matters is whether the press was left to the link.
function press(name: string, init?: MouseEventInit) {
  const event = new MouseEvent("click", { bubbles: true, cancelable: true, ...init })
  let taken = false
  const seen = (click: Event) => { taken = click.defaultPrevented; click.preventDefault() }
  window.addEventListener("click", seen, { once: true })
  fireEvent(screen.getByText(name), event)
  return taken
}
const settle = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 5)) })

function Console({ guarded = true, go = () => {} }: { guarded?: boolean; go?: () => void }) {
  return (
    <LeaveGuardProvider>
      {guarded && <Guarded />}
      <a href="/dashboard/rollouts/?state=waiting">Rollouts</a>
      <a href="/dashboard/insights/?panel=logs">Logs</a>
      <a href="/dashboard/rollouts/" target="_blank" rel="noreferrer">Rollouts in a tab</a>
      <SignOut go={go} />
    </LeaveGuardProvider>
  )
}

describe("leaving a page with unsaved work", () => {
  beforeEach(() => { push.mockReset(); mayLeave.mockReset() })
  afterEach(() => vi.unstubAllEnvs())

  it("asks before any link of the console leaves, and goes there on a yes", async () => {
    mayLeave.mockResolvedValue(true)
    render(<Console />)
    expect(press("Rollouts")).toBe(true)
    await settle()
    expect(mayLeave).toHaveBeenCalledOnce()
    expect(push).toHaveBeenCalledExactlyOnceWith("/dashboard/rollouts/?state=waiting")
  })

  it("stays on a no", async () => {
    mayLeave.mockResolvedValue(false)
    render(<Console />)
    press("Rollouts")
    await settle()
    expect(push).not.toHaveBeenCalled()
  })

  it("hands the router the path without the build's base path", async () => {
    vi.stubEnv("NEXT_PUBLIC_BASE_PATH", "/dashboard")
    mayLeave.mockResolvedValue(true)
    render(<Console />)
    press("Rollouts")
    await settle()
    expect(push).toHaveBeenCalledWith("/rollouts/?state=waiting")
  })

  it("does not ask inside the page, for a new tab, or with nothing to lose", async () => {
    const { rerender } = render(<Console />)
    expect(press("Logs")).toBe(false)
    expect(press("Rollouts in a tab")).toBe(false)
    expect(press("Rollouts", { metaKey: true })).toBe(false)
    rerender(<Console guarded={false} />)
    expect(press("Rollouts")).toBe(false)
    await settle()
    expect(mayLeave).not.toHaveBeenCalled()
  })

  it("asks for a navigation started in code too", async () => {
    const go = vi.fn()
    mayLeave.mockResolvedValueOnce(false).mockResolvedValueOnce(true)
    render(<Console go={go} />)
    press("Sign out")
    await settle()
    expect(go).not.toHaveBeenCalled()
    press("Sign out")
    await settle()
    expect(go).toHaveBeenCalledOnce()
  })
})
