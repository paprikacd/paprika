import { act, waitFor } from "@testing-library/react"
import { useEffect } from "react"
import { createRoot } from "react-dom/client"
import { afterEach, describe, expect, it, vi } from "vitest"
import { createMockInsightsEngine } from "../mock"
import { INSIGHTS_MFE_MANIFEST } from "./manifest"

// Count the React roots the embed creates, without changing what they do.
const roots = vi.hoisted(() => ({ created: 0 }))
vi.mock("react-dom/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("react-dom/client")>()
  return { ...actual, createRoot: (...args: Parameters<typeof actual.createRoot>) => { roots.created++; return actual.createRoot(...args) } }
})

const { defineInsightsElement, mountInsightsEmbed } = await import("./mount")

/** The document listeners added and not yet removed, keyed by type, listener and capture. */
function trackDocumentListeners() {
  const live = new Map<string, number>()
  const key = (type: string, listener: unknown, options?: boolean | EventListenerOptions) =>
    JSON.stringify([type, typeof options === "boolean" ? options : !!options?.capture]) + String(listenerIds.get(listener) ?? remember(listener))
  const listenerIds = new Map<unknown, number>()
  const remember = (listener: unknown) => { listenerIds.set(listener, listenerIds.size); return listenerIds.size - 1 }
  const add = document.addEventListener.bind(document)
  const remove = document.removeEventListener.bind(document)
  vi.spyOn(document, "addEventListener").mockImplementation((type, listener, options) => {
    const id = key(type, listener, options as boolean | EventListenerOptions)
    if (!(typeof options === "object" && options?.once)) live.set(id, (live.get(id) ?? 0) + 1)
    add(type, listener, options)
  })
  vi.spyOn(document, "removeEventListener").mockImplementation((type, listener, options) => {
    const id = key(type, listener, options as boolean | EventListenerOptions)
    const count = live.get(id) ?? 0
    if (count <= 1) live.delete(id)
    else live.set(id, count - 1)
    remove(type, listener, options)
  })
  return () => [...live.keys()]
}

const microtask = () => new Promise<void>((settle) => queueMicrotask(settle))

afterEach(() => {
  vi.restoreAllMocks()
  document.body.innerHTML = ""
})

describe("mountInsightsEmbed", () => {
  it("renders into an open shadow root, with the theme on its own container", async () => {
    const host = document.createElement("div")
    document.body.appendChild(host)
    document.documentElement.classList.add("dark")
    const { client } = createMockInsightsEngine({ initialConfig: { latencyMs: 0, jitterMs: 0 }, storage: null })
    let handle!: ReturnType<typeof mountInsightsEmbed>
    await act(async () => { handle = mountInsightsEmbed(host, { client, view: "dashboard", dashboardId: "service-overview", theme: "light" }) })
    const container = host.shadowRoot!.querySelector<HTMLElement>("[data-insights-embed-root]")!
    expect(host.shadowRoot!.mode).toBe("open")
    expect(container.classList.contains("light")).toBe(true)
    expect(container.getAttribute("data-mfe-version")).toBe(INSIGHTS_MFE_MANIFEST.version)
    expect(host.shadowRoot!.querySelector("[data-insights-embed-portal]")).not.toBeNull()
    await act(async () => handle.update({ theme: "dark" }))
    expect(container.classList.contains("dark")).toBe(true)
    // The host page's own theme is never read or written.
    expect(document.documentElement.className).toBe("dark")
    // From an effect cleanup, as a React host unmounts it: no warning about unmounting a root during a render.
    const error = vi.spyOn(console, "error")
    function Host() {
      useEffect(() => () => handle.unmount(), [])
      return null
    }
    const outer = createRoot(document.createElement("div"))
    await act(async () => outer.render(<Host />))
    await act(async () => outer.unmount())
    expect(error.mock.calls.flat().join(" ")).not.toMatch(/synchronously unmount a root/)
    expect(host.shadowRoot!.childElementCount).toBe(0)
    document.documentElement.classList.remove("dark")
   }, 30_000)
})

describe("mountInsightsEmbed and the host's LinkComponent (finding 13)", () => {
  it("ignores a LinkComponent, which would be another React's component in the prebuilt bundle, and links through onNavigate", async () => {
    const host = document.createElement("div")
    host.style.height = "400px"
    document.body.appendChild(host)
    const { client } = createMockInsightsEngine({ initialConfig: { latencyMs: 0, jitterMs: 0 }, storage: null })
    const LinkComponent = vi.fn(() => <a href="/framework">framework</a>)
    const onNavigate = vi.fn()
    let handle!: ReturnType<typeof mountInsightsEmbed>
    await act(async () => {
      handle = mountInsightsEmbed(host, { client, view: "widget", dashboardId: "service-overview", widgetId: "traffic", hostBridge: { basePath: "/ops/", LinkComponent, onNavigate } })
    })
    const link = await waitFor(() => {
      const found = [...host.shadowRoot!.querySelectorAll("a")].find((anchor) => anchor.textContent === "Open dashboard")
      expect(found).toBeDefined()
      return found!
    }, { timeout: 15_000 })
    expect(link.getAttribute("href")).toMatch(/^\/ops\/\?dashboard=service-overview/)
    await act(async () => handle.update({ hostBridge: { basePath: "/ops/", LinkComponent, onNavigate } }))
    expect(LinkComponent).not.toHaveBeenCalled()
    await act(async () => { link.click() })
    expect(onNavigate).toHaveBeenCalledOnce()
    await act(async () => { handle.unmount(); await microtask() })
  }, 30_000)
})

describe("<paprika-insights> props set while detached (finding 5)", () => {
  it("applies props set between a removal and a re-insert in the same task", async () => {
    defineInsightsElement("paprika-insights-detached")
    const { client } = createMockInsightsEngine({ initialConfig: { latencyMs: 0, jitterMs: 0 }, storage: null })
    const element = document.createElement("paprika-insights-detached") as HTMLElement & { props: unknown }
    element.props = { client, view: "dashboard", dashboardId: "service-overview", theme: "light" }
    await act(async () => { document.body.appendChild(element) })
    await waitFor(() => expect(element.shadowRoot?.querySelector("[data-insights-viewer]")).not.toBeNull(), { timeout: 15_000 })
    // A move, with new props set while the element is out of the document and its viewer is still live.
    await act(async () => {
      element.remove()
      element.props = { client, view: "dashboard", dashboardId: "service-overview", theme: "dark" }
      document.body.appendChild(element)
      await microtask()
    })
    await waitFor(() => expect(element.shadowRoot?.querySelector("[data-insights-embed-root]")?.classList.contains("dark")).toBe(true))
    await act(async () => { element.remove(); await microtask(); await microtask() })
  }, 30_000)
})

describe("<paprika-insights> (Review Focus 5)", () => {
  it("keeps one shadow root and one React root across props-before-connect, a move and a props change, and leaves no document listener", async () => {
    // React registers its document-wide listeners once per document. Warm it up so the baseline counts only the embed.
    const warm = document.createElement("div")
    const warmRoot = createRoot(warm)
    await act(async () => warmRoot.render(<span />))
    await act(async () => warmRoot.unmount())
    roots.created = 0

    defineInsightsElement("paprika-insights-test")
    const liveListeners = trackDocumentListeners()
    const attach = vi.spyOn(HTMLElement.prototype, "attachShadow")
    const { client } = createMockInsightsEngine({ initialConfig: { latencyMs: 0, jitterMs: 0 }, storage: null })

    const element = document.createElement("paprika-insights-test") as HTMLElement & { props: unknown }
    element.props = { client, view: "dashboard", dashboardId: "service-overview" }
    const parent = document.createElement("section")
    document.body.appendChild(parent)
    await act(async () => { parent.appendChild(element) })
    await waitFor(() => expect(element.shadowRoot?.querySelector("[data-insights-viewer]")).not.toBeNull(), { timeout: 15_000 })
    const shadow = element.shadowRoot

    // A move: remove and re-insert in the same task.
    await act(async () => {
      element.remove()
      document.body.appendChild(element)
      await microtask()
    })
    await act(async () => { element.props = { client, view: "widget", dashboardId: "service-overview", widgetId: "traffic", theme: "dark" } })
    await waitFor(() => expect(element.shadowRoot?.querySelector("[data-insights-embed-root].dark")).not.toBeNull())

    expect(element.shadowRoot).toBe(shadow)
    expect(attach).toHaveBeenCalledTimes(1)
    expect(roots.created).toBe(1)
    expect(element.shadowRoot!.querySelectorAll("[data-insights-embed-root]")).toHaveLength(1)
    expect(element.getAttribute("data-mfe-version")).toBe(INSIGHTS_MFE_MANIFEST.version)

    await act(async () => {
      element.remove()
      await microtask()
      await microtask()
    })
    expect(element.shadowRoot!.querySelector("[data-insights-embed-root]")).toBeNull()
    expect(liveListeners()).toEqual([])
  }, 40_000)
})
