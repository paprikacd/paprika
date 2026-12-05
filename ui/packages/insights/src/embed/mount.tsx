import { Component, type ErrorInfo, type ReactNode } from "react"
import { createRoot, type Root } from "react-dom/client"
import { PortalContainerProvider } from "../platform/portal-container"
import { INSIGHTS_MFE_MANIFEST } from "./manifest"
import { InsightsViewer, type InsightsEmbedProps } from "./viewer"

// Adapted from paprika-charts' mount.tsx. The embed renders the read-only viewer inside an open shadow root, so the
// host's CSS and the embed's CSS do not reach each other, and nothing it opens (menus, tooltips, dialogs) lands in the
// host page.

interface ErrorBoundaryState {
  error: Error | null
}

class EmbedErrorBoundary extends Component<{ children: ReactNode }, ErrorBoundaryState> {
  state: ErrorBoundaryState = { error: null }

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return { error }
  }

  componentDidCatch(error: Error, info: ErrorInfo): void {
    console.error("[Paprika Insights embed] Boundary caught error:", error, info.componentStack)
  }

  render() {
    if (this.state.error) {
      return (
        <div role="alert" className="flex h-full min-h-[200px] flex-col items-center justify-center gap-3 p-8 text-center">
          <p className="text-sm font-semibold">Insights could not render this view.</p>
          <p className="max-w-md font-mono text-xs">{this.state.error.message}</p>
          <button type="button" onClick={() => this.setState({ error: null })} className="rounded border px-4 py-2 text-xs font-medium">
            Try again
          </button>
        </div>
      )
    }
    return this.props.children
  }
}

// The stylesheet the bundle compiles (embed.css). The bundle entry registers it; a host that imports the source entry
// instead brings its own styles.
let embedStyles: { css: string; fonts: string } = { css: "", fonts: "" }
let adoptedSheet: CSSStyleSheet | null = null

// Rules that only take effect at document level: font faces, and the custom properties Tailwind registers with
// @property (its shadows, rings and transforms). Neither works from inside a shadow root.
const DOCUMENT_RULES = /@(?:font-face|property\s+--[\w-]+)\s*\{[^}]*\}/g

/** Sets the CSS each embed's shadow root takes. @font-face and @property rules go to the document instead, once. */
export function registerEmbedStyles(css: string): void {
  const documentRules = css.match(DOCUMENT_RULES) ?? []
  embedStyles = { css: css.replace(DOCUMENT_RULES, ""), fonts: documentRules.join("\n") }
  adoptedSheet = null
}

const FONT_MARKER = "data-paprika-insights-fonts"

/** Declares the document-level rules in the host document, once per document, keyed by a data attribute. */
function declareFonts(document: Document) {
  if (!embedStyles.fonts || document.head.querySelector(`style[${FONT_MARKER}]`)) return
  const style = document.createElement("style")
  style.setAttribute(FONT_MARKER, INSIGHTS_MFE_MANIFEST.version)
  style.textContent = embedStyles.fonts
  document.head.appendChild(style)
}

/** Gives the shadow root the embed's stylesheet: a shared constructable sheet where supported, a <style> otherwise. */
function adoptStyles(shadow: ShadowRoot) {
  if (!embedStyles.css) return
  if ("adoptedStyleSheets" in shadow && typeof CSSStyleSheet !== "undefined" && "replaceSync" in CSSStyleSheet.prototype) {
    try {
      if (!adoptedSheet) {
        adoptedSheet = new CSSStyleSheet()
        adoptedSheet.replaceSync(embedStyles.css)
      }
      if (!shadow.adoptedStyleSheets.includes(adoptedSheet)) shadow.adoptedStyleSheets = [...shadow.adoptedStyleSheets, adoptedSheet]
      return
    } catch {
      // Fall through to a <style> element.
    }
  }
  if (shadow.querySelector("style[data-insights-embed-styles]")) return
  const style = document.createElement("style")
  style.setAttribute("data-insights-embed-styles", "")
  style.textContent = embedStyles.css
  shadow.prepend(style)
}

export interface MountedInsightsEmbed {
  /** Updates the props of the live viewer without tearing it down. */
  update(next: Partial<InsightsEmbedProps>): void
  /** Unmounts the React root and removes what this mount added to the shadow root, in a microtask (safe in an effect cleanup). */
  unmount(): void
}

function applyTheme(container: HTMLElement, theme: "light" | "dark") {
  // The theme belongs to this container, never to the host's <html>.
  container.classList.toggle("dark", theme === "dark")
  container.classList.toggle("light", theme === "light")
  container.dataset.insightsTheme = theme
}

/**
 * The props as the bundle path renders them. A host bridge's LinkComponent is dropped: the prebuilt bundle carries its
 * own React, so a component from the host's React would crash it. Links go out through onNavigate instead.
 */
function bundleProps(props: InsightsEmbedProps): InsightsEmbedProps {
  if (!props.hostBridge?.LinkComponent) return props
  const { LinkComponent: _dropped, ...hostBridge } = props.hostBridge
  void _dropped
  return { ...props, hostBridge }
}

/**
 * Mounts the viewer into `host`'s open shadow root, attaching one if the host has none. It renders into a container
 * inside that root, with a sibling portal node for menus, tooltips and floating panels.
 */
export function mountInsightsEmbed(host: HTMLElement, props: InsightsEmbedProps): MountedInsightsEmbed {
  const shadow = host.shadowRoot ?? host.attachShadow({ mode: "open" })
  adoptStyles(shadow)
  declareFonts(host.ownerDocument)
  const document = host.ownerDocument
  const container = document.createElement("div")
  container.setAttribute("data-insights-embed-root", "")
  container.setAttribute("data-mfe-name", INSIGHTS_MFE_MANIFEST.name)
  container.setAttribute("data-mfe-version", INSIGHTS_MFE_MANIFEST.version)
  container.style.height = "100%"
  const portal = document.createElement("div")
  portal.setAttribute("data-insights-embed-portal", "")
  shadow.append(container, portal)

  let current: InsightsEmbedProps = bundleProps({ ...props })
  const root: Root = createRoot(container)
  const render = () => {
    const theme = current.theme ?? "light"
    applyTheme(container, theme)
    // Portaled panels read the theme from their own scope, so the portal node carries it too.
    applyTheme(portal, theme)
    root.render(
      <EmbedErrorBoundary>
        <PortalContainerProvider container={portal}>
          <InsightsViewer {...current} />
        </PortalContainerProvider>
      </EmbedErrorBoundary>,
    )
  }
  render()

  let mounted = true
  return {
    update(next) {
      if (!mounted) return
      current = bundleProps({ ...current, ...next } as InsightsEmbedProps)
      render()
    },
    unmount() {
      if (!mounted) return
      mounted = false
      // A React host calls this from an effect cleanup, while React is committing; unmounting another root then would
      // race that commit. The teardown runs in a microtask, right after the current task.
      queueMicrotask(() => {
        root.unmount()
        container.remove()
        portal.remove()
      })
    },
  }
}

export interface PaprikaInsightsElement extends HTMLElement {
  props: InsightsEmbedProps | null
}

/**
 * Registers `<paprika-insights>` (or `tag`). Safe to call more than once. Set `element.props` before or after the
 * element connects. SPA hosts that move the element (remove, then re-insert in the same task) keep one React root:
 * the viewer unmounts only when the element is still detached a microtask later, and props set while it was out of the
 * document apply when it is re-inserted. A host bridge's LinkComponent is ignored (see bundleProps).
 */
export function defineInsightsElement(tag: string = INSIGHTS_MFE_MANIFEST.customElementTag): void {
  if (typeof window === "undefined" || typeof customElements === "undefined") return
  if (customElements.get(tag)) return

  class PaprikaInsightsHTMLElement extends HTMLElement implements PaprikaInsightsElement {
    #props: InsightsEmbedProps | null = null
    #handle: MountedInsightsEmbed | null = null
    #detachCheck = 0

    get props(): InsightsEmbedProps | null {
      return this.#props
    }

    set props(next: InsightsEmbedProps | null) {
      this.#props = next
      if (!next) {
        this.#teardown()
        return
      }
      if (!this.isConnected) return
      if (this.#handle) this.#handle.update(next)
      else this.#handle = mountInsightsEmbed(this, next)
    }

    connectedCallback(): void {
      // A host may have set props on the element before this class was defined: take that own property over.
      if (Object.prototype.hasOwnProperty.call(this, "props")) {
        const early = (this as unknown as { props: InsightsEmbedProps | null }).props
        delete (this as unknown as { props?: unknown }).props
        this.props = early
      }
      this.#detachCheck++
      if (!this.style.display) this.style.display = "block"
      this.setAttribute("data-mfe-version", INSIGHTS_MFE_MANIFEST.version)
      if (this.#props && !this.#handle) this.#handle = mountInsightsEmbed(this, this.#props)
      // Moved with a live viewer: props set while it was out of the document have not reached it yet.
      else if (this.#props && this.#handle) this.#handle.update(this.#props)
    }

    disconnectedCallback(): void {
      const check = ++this.#detachCheck
      queueMicrotask(() => {
        if (check === this.#detachCheck && !this.isConnected) this.#teardown()
      })
    }

    #teardown() {
      this.#handle?.unmount()
      this.#handle = null
    }
  }

  customElements.define(tag, PaprikaInsightsHTMLElement)
}
