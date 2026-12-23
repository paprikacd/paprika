// The host-facing part of the public API that a page can import statically: the HTTP client, the embed address reader,
// the host bridge and snapshot deletion. It must not import the workspace (insights-app), the canvas, the editors or
// any stylesheet, so a host's first view does not grow when it imports this entry. InsightsApp is in the root entry,
// for a dynamic import.
export {
  createInsightsClient,
  InsightsHTTPError,
  InsightsManagedError,
  InsightsQueryError,
  type CostAllocationAPIRequest,
  type CostAllocationAPIResponse,
  type InsightsClient,
  type ManagedRecord,
  type ObserveConnection,
  type ProviderCatalog,
  type ProviderConfig,
  type ProviderMetadata,
  type QueryCallOptions,
  type RelatedLogQueryRequest,
  type RuleDryRunAPIRequest,
  type RuleDryRunAPIResponse,
  type StarterSummary,
  type SyntheticJourneyAPIRequest,
  type SyntheticJourneyAPIResponse,
} from "./client"
export { readEmbedRequest, type EmbedRequest } from "./embed-request"
export {
  HostBridgeProvider,
  HostLink,
  useHostBridge,
  type HostLinkProps,
  type InsightsHostBridge,
  type InsightsHostEvent,
} from "./platform/host-bridge"
export { isInsightsPanel, readInsightsPanel, type InsightsPanel, type InsightsPlace } from "./places"
export { deleteInsightsSnapshots, snapshotRevocation } from "./platform/insights-storage"
