/**
 * Made-up data for the workbenches. A view shows it only when someone asks for an example, or in the sample workspace,
 * and says so for as long as it is on screen.
 */
import { createF14CardinalityFixture } from "../cardinality-comparison"
import { createF08CostAllocationFixture } from "../cost-allocation"
import { createF12DependencyComparisonFixture, type DependencyComparisonInput, type ObservedDependencyEdgeInput } from "../dependency-comparison"
import { buildEvidenceCoverageMatrix, type EvidenceCoverageMatrix } from "../evidence-coverage"
import type { ProfileCaptureInput } from "../profile-comparison"
import { createF02ReleaseComparisonFixture, type ReleaseComparisonInput } from "../release-comparison"
import { createStudy05ServiceInvestigationFixture } from "../service-investigation-data"
import { createF13SyntheticJourneyFixture } from "../synthetic-journey"

export const exampleService = createStudy05ServiceInvestigationFixture
export const exampleLabels = createF14CardinalityFixture
export const exampleJourney = createF13SyntheticJourneyFixture

export const exampleCosts = () => ({ ...createF08CostAllocationFixture(), windowLabel: "24 hours, in AUD" })

export function exampleReleases(): ReleaseComparisonInput {
  return {
    ...createF02ReleaseComparisonFixture(),
    endpointEvidence: [
      { endpoint: "POST /checkout", controlErrorPct: 0.6, canaryErrorPct: 11.4, controlP95Ms: 260, canaryP95Ms: 1180 },
      { endpoint: "GET /checkout", controlErrorPct: 0.2, canaryErrorPct: 0.9, controlP95Ms: 140, canaryP95Ms: 220 },
      { endpoint: "GET /checkout/quote", controlErrorPct: 0.1, canaryErrorPct: 0.1, controlP95Ms: 90, canaryP95Ms: 95 },
    ],
  }
}

export function exampleDependencies(): DependencyComparisonInput {
  const input = createF12DependencyComparisonFixture()
  const slowest: Record<string, [number, number]> = {
    "checkout payment": [186, 401],
    "checkout inventory": [12, 12],
    "checkout orders": [41, 44],
    "payment bank": [38, 0],
    "orders fulfilment": [22, 22],
    "payment risk": [0, 212],
    "risk bank": [0, 41],
  }
  const measured = (edge: ObservedDependencyEdgeInput, side: 0 | 1): ObservedDependencyEdgeInput => ({
    ...edge,
    metric: { definition: "slowest 5% of calls", unit: "ms", population: "all calls", value: slowest[`${edge.source.service} ${edge.target.service}`]![side] },
  })
  return { ...input, beforeEdges: input.beforeEdges.map((edge) => measured(edge, 0)), afterEdges: input.afterEdges.map((edge) => measured(edge, 1)) }
}

export function exampleCoverage(): EvidenceCoverageMatrix {
  const minute = 60_000
  const at = (clock: string) => Date.parse(`2026-11-11T${clock}:00Z`)
  const [from, to] = [at("09:41"), at("09:53")]
  const [holeFrom, holeTo] = [at("09:47"), at("09:50")]
  const hole = { trackId: "payment-heartbeat", highlightStartMs: holeFrom, highlightEndMs: holeTo }
  return buildEvidenceCoverageMatrix({
    scope: { service: "checkout-api", environment: "production", region: "eu-west-1", route: "/checkout" },
    windowStartMs: from,
    windowEndMs: to,
    binMs: minute,
    tracks: [
      {
        id: "checkout-metrics",
        service: "checkout-api",
        signal: "metrics",
        providerId: "prometheus",
        query: 'rate(http_requests_total{service="checkout-api"}[1m])',
        expectation: { kind: "expected_bins", binSeconds: 60, expectedBins: 12 },
        receivedIntervals: [{ startMs: from, endMs: to }],
      },
      {
        id: "checkout-traces",
        service: "checkout-api",
        signal: "traces",
        providerId: "tempo",
        query: '{resource.service.name="checkout-api"}',
        expectation: { kind: "none" },
        sampling: { configuredPercent: 10, basis: "configured", collectionCoverage: "unknown" },
      },
      {
        id: "payment-heartbeat",
        service: "payment",
        signal: "heartbeat",
        providerId: "loki",
        query: '{service="payment"} |= "heartbeat"',
        expectation: { kind: "expected_heartbeat", binSeconds: 60 },
        receivedIntervals: [
          { startMs: from, endMs: holeFrom },
          { startMs: holeTo, endMs: to },
        ],
        absentIntervals: [{ startMs: holeFrom, endMs: holeTo }],
      },
      {
        id: "payment-errors",
        service: "payment",
        signal: "error logs",
        providerId: "loki",
        query: '{service="payment", level="error"}',
        expectation: { kind: "event_driven" },
        absentIntervals: [{ startMs: from, endMs: to }],
      },
      { id: "bank-requests", service: "bank", signal: "requests", instrumentation: "uninstrumented", expectation: { kind: "none" } },
    ],
    conclusions: [
      { id: "seen", kind: "observed", text: "No heartbeat came from payment between 09:47 and 09:50.", ...hole },
      { id: "cause", kind: "candidate_explanation", text: "Payment may have stopped sending heartbeats for those three minutes.", ...hole },
      { id: "missing", kind: "missing_evidence", text: "Whether payment itself was running then. Nothing here says so.", ...hole },
    ],
  })
}

export function exampleProfiles(): { control: ProfileCaptureInput; canary: ProfileCaptureInput } {
  const handler = ["main", "http.Serve", "checkout.HandleOrder"]
  const capture = (role: "control" | "canary", label: string, requests: number, samples: readonly number[]): ProfileCaptureInput => ({
    id: `example-${role}`,
    role,
    label,
    sourceKind: "imported",
    sourceLabel: "example",
    profileType: "cpu",
    unit: "samples",
    sampleWeightMs: 10,
    captureDurationSeconds: 600,
    requests,
    symbolStatus: "symbolized",
    stacks: [
      { stack: [...handler, "pgx.QueryRow"], exclusiveSamples: samples[0]! },
      { stack: [...handler, "json.Marshal"], exclusiveSamples: samples[1]! },
      { stack: [...handler, "stripe.Authorize"], exclusiveSamples: samples[2]! },
      { stack: handler, exclusiveSamples: samples[3]! },
      { stack: ["main", "runtime.gcBgMarkWorker"], exclusiveSamples: samples[4]! },
      { stack: ["main", "http.Serve", "auth.VerifyJWT"], exclusiveSamples: samples[5]! },
    ],
  })
  return {
    control: capture("control", "Release 2.17.9", 42_000, [210, 145, 190, 60, 95, 110]),
    canary: capture("canary", "Release 2.18.4", 42_600, [385, 168, 185, 62, 112, 92]),
  }
}
