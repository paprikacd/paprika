// The entry of the prebuilt embed bundle (dist/embed/element.js): it registers <paprika-insights> and re-exports the
// embed API. embed.css and every CSS module the viewer imports compile into one sheet (dist/embed/insights-embed.css);
// the build writes that sheet's text in place of EMBED_CSS below (vite.config.ts), so each shadow root adopts it
// synchronously, with no second request.
import "./embed.css"
import { defineInsightsElement, registerEmbedStyles } from "./mount"

const EMBED_CSS = "__PAPRIKA_INSIGHTS_EMBED_CSS__"

// Outside the bundle (a test importing this file) the placeholder is left as it is, and no styles are registered.
if (!EMBED_CSS.startsWith("__PAPRIKA_INSIGHTS_EMBED_CSS")) registerEmbedStyles(EMBED_CSS)
defineInsightsElement()

export * from "./index"
