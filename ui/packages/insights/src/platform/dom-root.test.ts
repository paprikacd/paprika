import { afterEach, describe, expect, it } from "vitest"
import { activeElementFrom, focusLeftWith, rootOf } from "./dom-root"

afterEach(() => { document.body.replaceChildren() })

describe("rootOf and activeElementFrom (findings 7, 8)", () => {
  it("reads a shadow root's own focus and elements, and the document's outside one", () => {
    const host = document.createElement("div")
    document.body.appendChild(host)
    const shadow = host.attachShadow({ mode: "open" })
    const inner = document.createElement("button")
    shadow.appendChild(inner)
    const outer = document.createElement("button")
    document.body.appendChild(outer)

    expect(rootOf(inner)).toBe(shadow)
    expect(rootOf(outer)).toBe(document)
    expect(rootOf(document.createElement("div"))).toBe(document)

    inner.focus()
    expect(activeElementFrom(inner)).toBe(inner)
    expect(document.activeElement).toBe(host)
    outer.focus()
    expect(activeElementFrom(outer)).toBe(outer)
    expect(activeElementFrom(inner)).toBeNull()
  })

  it("counts focus as gone with a dialog when nothing in its shadow root holds it, but not when the user moved it", () => {
    const host = document.createElement("div")
    document.body.appendChild(host)
    const shadow = host.attachShadow({ mode: "open" })
    const dialog = document.createElement("div")
    const inside = document.createElement("button")
    dialog.appendChild(inside)
    const beside = document.createElement("button")
    shadow.append(dialog, beside)
    const page = document.createElement("button")
    document.body.appendChild(page)

    inside.focus()
    expect(focusLeftWith(dialog)).toBe(true)
    beside.focus()
    expect(focusLeftWith(dialog)).toBe(false)
    page.focus()
    expect(focusLeftWith(dialog)).toBe(false)
    page.blur()
    expect(focusLeftWith(dialog)).toBe(true)
  })
})
