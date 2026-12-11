/**
 * Pure analytical model and label-collision projection engine for #229
 * (F14 Telemetry cardinality changes).
 *
 * Guarantees:
 * - Keeps series identity count, distinct label values, projected keys,
 *   collision-group count, and excess rows as distinct named quantities.
 * - Two truncated lower bounds ("bounded_sample_lower_bound") NEVER yield
 *   an exact growth percentage; unmatched scopes are explicitly ineligible.
 * - Explicit reader budget (1,000-series bounded live reader cap) is disclosed;
 *   complete synthetic/imported 14,000-row captures never silently bypass it.
 * - Collision groups retain full original source identities.
 * - Strictly read-only: never drops labels, mutates collectors, or claims savings.
 */

export const LIVE_BOUNDED_READER_SERIES_CAP = 1_000;

export type CaptureCompleteness =
  | "complete_capture"
  | "exact_head_stats"
  | "bounded_sample_lower_bound";

export interface CardinalityScope {
  provider: string;
  environment: string;
  matcher: string;
}

export interface SeriesIdentityRecord {
  metric: string;
  labels: Record<string, string>;
}

export interface MetricCardinalitySnapshot {
  metric: string;
  seriesCount: number;
  distinctLabelValues: Record<string, number>;
  /** Exact captured series identities used for lossless collision projection. */
  identities: readonly SeriesIdentityRecord[];
}

export interface CardinalityCaptureSnapshot {
  id: string;
  label: string;
  capturedAtUTC: string;
  scope: CardinalityScope;
  completeness: CaptureCompleteness;
  /** Live reader cap applied when completeness is bounded_sample_lower_bound. */
  readerCapApplied?: number;
  metrics: readonly MetricCardinalitySnapshot[];
}

export interface CardinalityMetricDiff {
  metric: string;
  beforeSeries: number;
  afterSeries: number;
  deltaSeries: number | null;
  growthPercent: number | null;
  exact: boolean;
}

export interface CollisionGroup {
  metric: string;
  projectedKey: string;
  projectedLabels: Record<string, string>;
  /** Full original source identities that collapsed into this projected key. */
  sourceIdentities: SeriesIdentityRecord[];
  excessRows: number;
}

export interface MetricProjectionResult {
  metric: string;
  omittedLabels: string[];
  inputRows: number;
  projectedKeys: number;
  collisionGroupCount: number;
  excessRows: number;
  status: "excess" | "unchanged";
  collisionGroups: CollisionGroup[];
}

export interface LabelCollisionProjection {
  omittedLabels: string[];
  perMetric: MetricProjectionResult[];
  allInputRows: number;
  allProjectedKeys: number;
  totalCollisionGroups: number;
  totalExcessRows: number;
}

export type CardinalityEligibility = "eligible_exact" | "lower_bound_only" | "ineligible_scope";

export interface CardinalityComparisonResult {
  eligibility: CardinalityEligibility;
  eligibilityReason: string;
  before: CardinalityCaptureSnapshot;
  after: CardinalityCaptureSnapshot;
  beforeTotalSeries: number;
  afterTotalSeries: number;
  /** Exact growth percentage only when both captures are complete/exact and scopes match. */
  growthPercent: number | null;
  metricDiffs: CardinalityMetricDiff[];
  availableLabels: string[];
  readerBudgetNote: string;
  nonMutationNotice: string;
}

export function serializeSeriesIdentity(record: SeriesIdentityRecord): string {
  const entries = Object.entries(record.labels).sort(([a], [b]) => a.localeCompare(b));
  const body = entries.map(([k, v]) => `${k}="${v}"`).join(",");
  return `${record.metric}{${body}}`;
}

export function compareCardinalitySnapshots(
  before: CardinalityCaptureSnapshot,
  after: CardinalityCaptureSnapshot,
): CardinalityComparisonResult {
  const scopeMatches =
    before.scope.provider === after.scope.provider &&
    before.scope.environment === after.scope.environment &&
    before.scope.matcher === after.scope.matcher;

  const beforeLowerBound = before.completeness === "bounded_sample_lower_bound";
  const afterLowerBound = after.completeness === "bounded_sample_lower_bound";

  let eligibility: CardinalityEligibility;
  let eligibilityReason: string;
  if (!scopeMatches) {
    eligibility = "ineligible_scope";
    eligibilityReason = `Capture scopes differ (${before.scope.provider}/${before.scope.environment}/${before.scope.matcher} vs ${after.scope.provider}/${after.scope.environment}/${after.scope.matcher}).`;
  } else if (beforeLowerBound || afterLowerBound) {
    eligibility = "lower_bound_only";
    eligibilityReason =
      "At least one snapshot is a truncated bounded sample (lower bound); exact growth percentage is unavailable.";
  } else {
    eligibility = "eligible_exact";
    eligibilityReason =
      before.completeness === "exact_head_stats" && after.completeness === "exact_head_stats"
        ? "Matched exact backend head statistics."
        : "Matched complete captures.";
  }

  const metricNames: string[] = [];
  const beforeMap = new Map<string, MetricCardinalitySnapshot>();
  const afterMap = new Map<string, MetricCardinalitySnapshot>();
  const labelSet = new Set<string>();

  for (const m of before.metrics) {
    beforeMap.set(m.metric, m);
    metricNames.push(m.metric);
    for (const k of Object.keys(m.distinctLabelValues)) labelSet.add(k);
  }
  for (const m of after.metrics) {
    afterMap.set(m.metric, m);
    if (!beforeMap.has(m.metric)) metricNames.push(m.metric);
    for (const k of Object.keys(m.distinctLabelValues)) labelSet.add(k);
  }

  const exact = eligibility === "eligible_exact";
  const metricDiffs: CardinalityMetricDiff[] = metricNames.map((metric) => {
    const b = beforeMap.get(metric)?.seriesCount ?? 0;
    const a = afterMap.get(metric)?.seriesCount ?? 0;
    const delta = exact ? a - b : null;
    const growth = exact && b > 0 ? Math.round(((a - b) / b) * 10000) / 100 : null;
    return {
      metric,
      beforeSeries: b,
      afterSeries: a,
      deltaSeries: delta,
      growthPercent: growth,
      exact,
    };
  });

  const beforeTotalSeries = before.metrics.reduce((s, m) => s + m.seriesCount, 0);
  const afterTotalSeries = after.metrics.reduce((s, m) => s + m.seriesCount, 0);
  const growthPercent =
    exact && beforeTotalSeries > 0
      ? Math.round(((afterTotalSeries - beforeTotalSeries) / beforeTotalSeries) * 10000) / 100
      : null;

  return {
    eligibility,
    eligibilityReason,
    before,
    after,
    beforeTotalSeries,
    afterTotalSeries,
    growthPercent,
    metricDiffs,
    availableLabels: [...labelSet].sort(),
    readerBudgetNote: `Live Metric Inspector queries remain bounded to ${LIVE_BOUNDED_READER_SERIES_CAP.toLocaleString("en-US")} returned series; complete imported captures are analyzed offline without bypassing the live reader cap.`,
    nonMutationNotice:
      "Captured identity counts only. Label omission preview does not drop labels, mutate collectors, establish semantic validity, or predict cost savings.",
  };
}

/**
 * Projects a capture snapshot with one or more labels omitted, retaining full
 * original source identities inside every collision group.
 */
export function projectLabelOmission(
  snapshot: CardinalityCaptureSnapshot,
  omittedLabels: readonly string[],
): LabelCollisionProjection {
  const omitSet = new Set(omittedLabels.filter((l) => l.trim().length > 0));
  const perMetric: MetricProjectionResult[] = [];

  for (const metricSnap of snapshot.metrics) {
    const groups = new Map<
      string,
      { projectedLabels: Record<string, string>; identities: SeriesIdentityRecord[] }
    >();

    for (const identity of metricSnap.identities) {
      const projectedLabels: Record<string, string> = {};
      for (const [k, v] of Object.entries(identity.labels)) {
        if (!omitSet.has(k)) projectedLabels[k] = v;
      }
      const key = serializeSeriesIdentity({ metric: identity.metric, labels: projectedLabels });
      const existing = groups.get(key);
      if (existing) {
        existing.identities.push(identity);
      } else {
        groups.set(key, { projectedLabels, identities: [identity] });
      }
    }

    const inputRows = metricSnap.identities.length;
    const projectedKeys = groups.size;
    const collisionGroups: CollisionGroup[] = [];
    let excessRows = 0;

    for (const [projectedKey, group] of groups.entries()) {
      if (group.identities.length > 1) {
        const excess = group.identities.length - 1;
        excessRows += excess;
        collisionGroups.push({
          metric: metricSnap.metric,
          projectedKey,
          projectedLabels: group.projectedLabels,
          sourceIdentities: group.identities,
          excessRows: excess,
        });
      }
    }

    perMetric.push({
      metric: metricSnap.metric,
      omittedLabels: [...omitSet],
      inputRows,
      projectedKeys,
      collisionGroupCount: collisionGroups.length,
      excessRows,
      status: excessRows > 0 ? "excess" : "unchanged",
      collisionGroups,
    });
  }

  return {
    omittedLabels: [...omitSet],
    perMetric,
    allInputRows: perMetric.reduce((s, m) => s + m.inputRows, 0),
    allProjectedKeys: perMetric.reduce((s, m) => s + m.projectedKeys, 0),
    totalCollisionGroups: perMetric.reduce((s, m) => s + m.collisionGroupCount, 0),
    totalExcessRows: perMetric.reduce((s, m) => s + m.excessRows, 0),
  };
}

/**
 * Exact canonical F14 fixture from docs/design/feature-catalogue/fixtures/f14.json:
 * Complete synthetic captures:
 * - Before: 10,000 series (requests_total 6,000, duration_bucket 4,000)
 * - After: 14,000 series (requests_total 10,000, duration_bucket 4,000) -> +40% exact growth
 * - Projecting after without request_id:
 *   - requests_total: 10,000 input rows -> 2,000 projected keys, 2,000 collision groups, 8,000 excess rows
 *   - duration_bucket: 4,000 input rows -> 4,000 projected keys, 0 excess rows
 *   - Combined: 14,000 input rows -> 6,000 projected keys, 8,000 excess rows
 */
export function createF14CardinalityFixture(): {
  before: CardinalityCaptureSnapshot;
  after: CardinalityCaptureSnapshot;
} {
  const scope: CardinalityScope = {
    provider: "prometheus:prod-eu-west-1",
    environment: "production",
    matcher: '{service="checkout-api"}',
  };

  const buildRequestIdentities = (perBaseKey: number): SeriesIdentityRecord[] => {
    const out: SeriesIdentityRecord[] = [];
    // 2,000 base keys (20 routes × 100 pods) × perBaseKey distinct request_ids
    for (let keyIdx = 0; keyIdx < 2000; keyIdx += 1) {
      const route = `/route-${keyIdx % 20}`;
      const pod = `checkout-${Math.floor(keyIdx / 20)}`;
      for (let reqIdx = 0; reqIdx < perBaseKey; reqIdx += 1) {
        out.push({
          metric: "requests_total",
          labels: {
            service: "checkout-api",
            route,
            pod,
            request_id: `req-${keyIdx}-${reqIdx}`,
          },
        });
      }
    }
    return out;
  };

  const buildBucketIdentities = (): SeriesIdentityRecord[] => {
    const out: SeriesIdentityRecord[] = [];
    // 4,000 distinct histogram identities (10 le buckets × 20 routes × 20 pods) — no request_id label
    for (let i = 0; i < 4000; i += 1) {
      const leIdx = i % 10;
      const routeIdx = Math.floor(i / 10) % 20;
      const podIdx = Math.floor(i / 200);
      out.push({
        metric: "duration_bucket",
        labels: {
          service: "checkout-api",
          route: `/route-${routeIdx}`,
          pod: `checkout-${podIdx}`,
          le: `${((leIdx + 1) * 0.1).toFixed(1)}`,
        },
      });
    }
    return out;
  };

  const beforeReqs = buildRequestIdentities(3); // 2,000 × 3 = 6,000
  const afterReqs = buildRequestIdentities(5); // 2,000 × 5 = 10,000
  const buckets = buildBucketIdentities(); // 4,000

  return {
    before: {
      id: "capture-before-0900",
      label: "Before (09:00 UTC)",
      capturedAtUTC: "2026-11-11T09:00:00Z",
      scope,
      completeness: "complete_capture",
      metrics: [
        {
          metric: "requests_total",
          seriesCount: beforeReqs.length,
          distinctLabelValues: { service: 1, route: 20, pod: 100, request_id: beforeReqs.length },
          identities: beforeReqs,
        },
        {
          metric: "duration_bucket",
          seriesCount: buckets.length,
          distinctLabelValues: { service: 1, route: 20, pod: 20, le: 10 },
          identities: buckets,
        },
      ],
    },
    after: {
      id: "capture-after-0930",
      label: "After (09:30 UTC)",
      capturedAtUTC: "2026-11-11T09:30:00Z",
      scope,
      completeness: "complete_capture",
      metrics: [
        {
          metric: "requests_total",
          seriesCount: afterReqs.length,
          distinctLabelValues: { service: 1, route: 20, pod: 100, request_id: afterReqs.length },
          identities: afterReqs,
        },
        {
          metric: "duration_bucket",
          seriesCount: buckets.length,
          distinctLabelValues: { service: 1, route: 20, pod: 20, le: 10 },
          identities: buckets,
        },
      ],
    },
  };
}
