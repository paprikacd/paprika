export { default as InsightsApp, type InsightsAppProps } from "./insights-app"
// The client, embed reader, host bridge and snapshot deletion are also the ./core entry, which a host page can
// import statically without loading the workspace.
export {
  createInsightsClient,
  InsightsHTTPError,
  InsightsManagedError,
  InsightsQueryError,
  type CostAllocationAPIRequest,
  type CostAllocationAPIResponse,
  type InsightsClient,
  type ManagedRecord,
  type ProviderCatalog,
  type ProviderConfig,
  type ProviderMetadata,
  type ObserveConnection,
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
export { deleteInsightsSnapshots, snapshotRevocation } from "./platform/insights-storage"
// The dashboard link format, which the console's own link builders (ui/src/lib/insights-link.ts) and its sign-in
// return path must match.
export { buildDashboardURL, parseDashboardLink, parseDashboardURL, type DashboardNavigation } from "./drilldown"
export {
  dashboardSchema,
  variableNameSchema,
  parseDashboard,
  serializeDashboard,
  type Dashboard,
  type Widget,
  type Provider,
  type QueryRequest,
  type QueryResult,
  type WidgetOptions,
  type TooltipView,
  type TooltipSource,
  type TooltipQuerySource,
  type TooltipBinding,
  savedQuerySchema,
  type SavedQuery,
  type SavedQueryEntry,
  type SavedQueryParameter,
  type SavedQueryReference,
  type SavedQueryBinding,
  type DashboardQueryReference,
} from "./schema"
export {
  registerWidgetPlugin,
  getWidgetDefinition,
  getWidgetPlugins,
  type WidgetPlugin,
  type WidgetRendererProps,
} from "./widget-registry"
export {
  registerTooltipRenderer,
  getTooltipRenderer,
  getTooltipRenderers,
  TooltipSubWidget,
  type TooltipRendererContext,
  type TooltipRendererProps,
  type TooltipRendererDefinition,
} from "./tooltip-widgets"
export { TooltipQueryProvider, type TooltipQueryEnvironment } from "./tooltip-query"
export { TooltipWidgetDataProvider } from "./tooltip-widget-data"
export { SavedQueryLibraryProvider, useSavedQueryLibrary } from "./saved-query-context"
export { resolveSavedQueryReference, resolveSavedQueryTemplate, validateSavedQueryTemplate } from "./saved-queries"
export {
  buildDashboardBundle, parseDashboardBundle, serializeDashboardBundle,
  requiredBundleProviders, remapBundleProviders,
  type DashboardBundle, type SavedQueryConflictAction,
} from "./workspace-transfer"
export {
  createBundleImporter,
  type BundleImportRequest, type BundleImportResult, type BundleImportEnvironment,
} from "./bundle-import"
export {
  createGatewayProfileFetcher,
  decodePyroscopeRecordFrame,
  profileRequestKey,
  type LiveProfileFetcher,
  type LiveProfilePairRequest,
  type LiveProfilePairResponse,
  type LiveSourceState,
} from "./profile-source"
export {
  decodeOpenCostRecordFrame,
  evaluateCostAllocationLedger,
  type CostAllocationBasis,
  type CostAllocationLedgerInput,
  type CostAllocationLedgerResult,
  type CostCategoryRowInput,
  type CostDenominatorMode,
  type CostOutcomePopulationsInput,
  type DecodedOpenCostFrame,
} from "./cost-allocation"
export {
  ALERT_YAML_API_VERSION,
  alertRuleToManifest,
  createAlertYamlTemplate,
  parseAlertRulesFromYaml,
  serializeAlertRulesToYaml,
  serializeAlertRuleToYaml,
  type AlertYamlManifest,
  type AlertYamlParseFailure,
  type AlertYamlParseResult,
  type AlertYamlParseSuccess,
} from "./alert-yaml"
export {
  collectAlertTagCounts,
  computeFleetRollupSummary,
  computeRuleRollupStats,
  getEffectiveAlertState,
  groupAlertRules,
  type AlertGroupByMode,
  type AlertRuleGroup,
  type AlertRuleRollupStats,
  type AlertTagCount,
  type FleetAlertRollupSummary,
} from "./alert-grouping"
