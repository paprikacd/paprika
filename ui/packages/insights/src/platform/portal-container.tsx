import { createContext, useContext, type ReactNode } from "react"

/**
 * Where Insights renders what sits outside its own tree: menus, tooltips and floating panels, and the element a modal
 * locks scrolling on. The console leaves it at document.body. The embed passes a node inside its shadow root, so
 * nothing it opens lands in the host page and no host stylesheet reaches it.
 */
const PortalContainerContext = createContext<HTMLElement | null>(null)

export function PortalContainerProvider({ container, children }: { container: HTMLElement | null; children?: ReactNode }) {
  return <PortalContainerContext.Provider value={container}>{children}</PortalContainerContext.Provider>
}

/**
 * The portal container, or document.body when no provider names one. Without a DOM (server rendering, node tests) it is
 * undefined; every caller uses it in an effect or behind a document check, which do not run there.
 */
export function usePortalContainer(): HTMLElement {
  const container = useContext(PortalContainerContext)
  return container ?? (typeof document === "undefined" ? (undefined as unknown as HTMLElement) : document.body)
}

/**
 * Where keyboard listeners that would otherwise listen on document listen: the shadow root that holds the portal
 * container, so an embed's shortcuts see only keys pressed inside it, or document otherwise.
 */
export function useShortcutTarget(): EventTarget {
  const container = useContext(PortalContainerContext)
  const root = container?.getRootNode()
  if (typeof ShadowRoot !== "undefined" && root instanceof ShadowRoot) return root
  return typeof document === "undefined" ? (undefined as unknown as EventTarget) : document
}

/**
 * The node an event started on. A document listener sees an event from inside a shadow root retargeted to its host,
 * so an "outside this panel" test must read the composed path instead.
 */
export function composedTarget(event: Event): EventTarget | null {
  return event.composedPath?.()[0] ?? event.target
}
