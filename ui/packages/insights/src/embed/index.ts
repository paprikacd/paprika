// The ./embed entry: the read-only dashboard viewer, its imperative mount and the <paprika-insights> element.
// The prebuilt bundle (dist/embed, built from element.ts) registers the element itself.
export { InsightsViewer, type InsightsEmbedProps } from "./viewer"
export {
  defineInsightsElement,
  mountInsightsEmbed,
  registerEmbedStyles,
  type MountedInsightsEmbed,
  type PaprikaInsightsElement,
} from "./mount"
export { INSIGHTS_MFE_MANIFEST, type InsightsMFEManifest } from "./manifest"
export type { InsightsHostBridge, InsightsHostEvent, HostLinkProps } from "../platform/host-bridge"
export type { InsightsClient } from "../client"
