// The ./mock entry: an in-memory InsightsClient with seeded data, scenarios, fault injection and a trace log, for
// the dev host, the embed sandbox and tests. It is what paprika-charts' index exported from mock/*.
export {
  MockInsightsEngine,
  createMockInsightsEngine,
  type MockInsightsEngineOptions,
} from "./mock-engine"

export {
  DEFAULT_MOCK_CONFIG,
  MOCK_SCENARIOS,
  type MockCatalogMode,
  type MockEngineConfig,
  type MockFaultMode,
  type MockQueryOverride,
  type MockScenarioDescriptor,
  type MockScenarioId,
  type MockTraceEntry,
} from "./types"

export {
  MOCK_DEGRADED_PROVIDER,
  MOCK_PROVIDER_SAVED_QUERIES,
  MOCK_SHARED_PROVIDERS,
} from "./providers"
