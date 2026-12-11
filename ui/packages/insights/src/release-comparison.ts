/**
 * Pure analytical model and eligibility engine for #218 (F02 Release comparison).
 *
 * Guarantees:
 * - Error ratios are computed strictly from aggregated numerators / denominators
 *   (e.g. 400 / 100,000 = 0.4%, 6,200 / 100,000 = 6.2%, delta = +5.8 percentage points).
 * - p95 latency values must come from compatible distributions or explicitly scoped
 *   source summaries and are NEVER averaged across instances.
 * - Explicit eligibility checks inspect time window, route, region, version identity,
 *   units, percentile aggregation semantics, instrumentation/sampling, and population
 *   completeness before interpreting any delta.
 * - Partial or unmatched cohorts stay inspectable and can never appear fully eligible.
 * - Observed cohort differences remain strictly distinct from causal attribution or
 *   rollout promotion approval.
 */

export type CohortRole = "control" | "canary";

export type PercentileProvenance =
  | "compatible_histogram_distribution"
  | "scoped_source_summary"
  | "averaged_instance_p95"
  | "unknown";

export type CohortPopulationCompleteness = "complete" | "partial" | "unmatched" | "missing";

export interface ReleaseComparisonScope {
  service: string;
  environment: string;
  region: string;
  route: string;
  source?: string;
}

export interface ReleaseComparisonWindow {
  /** UTC half-open bounds [start, endExclusive), e.g. "09:41" to "09:53". */
  start: string;
  endExclusive: string;
  timeZone?: string;
}

export interface ReleaseCohortInput {
  role: CohortRole;
  label?: string;
  version: string;
  /** Optional cohort-specific scope overrides to detect mismatches explicitly. */
  route?: string;
  region?: string;
  windowStart?: string;
  windowEndExclusive?: string;
  requests: number | null;
  errors: number | null;
  p95Ms: number | null;
  latencyUnit?: string;
  p95Provenance?: PercentileProvenance;
  instrumentationStatus?: "verified" | "review" | "mismatch";
  instrumentationDetail?: string;
  samplingRate?: number;
  completeness?: CohortPopulationCompleteness;
  completenessDetail?: string;
}

export interface RankedEndpointEvidence {
  endpoint: string;
  controlErrorPct: number | null;
  canaryErrorPct: number | null;
  controlP95Ms: number | null;
  canaryP95Ms: number | null;
  sampleNote?: string;
}

export interface ReleaseComparisonInput {
  scope: ReleaseComparisonScope;
  window: ReleaseComparisonWindow;
  control: ReleaseCohortInput;
  canary: ReleaseCohortInput;
  /** Optional illustrative endpoint breakdown rows (explicitly not a partition of the route total). */
  endpointEvidence?: readonly RankedEndpointEvidence[];
}

export type EligibilityCheckStatus = "pass" | "review" | "fail";

export interface EligibilityCheckItem {
  id:
    | "time_window"
    | "route"
    | "region"
    | "version_identity"
    | "units"
    | "percentile_aggregation"
    | "instrumentation"
    | "population_completeness";
  label: string;
  status: EligibilityCheckStatus;
  value: string;
  reason?: string;
}

export type OverallEligibilityStatus = "eligible" | "review_required" | "partial" | "ineligible";

export interface EvaluatedCohort {
  role: CohortRole;
  label: string;
  version: string;
  requests: number | null;
  errors: number | null;
  /** Computed strictly as (errors / requests) * 100 when requests > 0; null otherwise. */
  errorPercent: number | null;
  p95Ms: number | null;
  latencyUnit: string;
  p95Provenance: PercentileProvenance;
  completeness: CohortPopulationCompleteness;
  completenessDetail?: string;
  /** Stable visual cohort identity token (blue for control, coral for canary). */
  colorToken: string;
}

export interface CohortDeltaSummary {
  errorsDelta: number | null;
  /** Difference in percentage points (canary.errorPercent - control.errorPercent), never relative %. */
  errorPercentagePoints: number | null;
  p95DeltaMs: number | null;
  /** True only when both cohorts have compatible latency units and valid non-averaged p95 provenance. */
  p95Comparable: boolean;
  /** True only when both cohorts have valid positive request counts and compatible scope/window. */
  errorRatioComparable: boolean;
}

export interface ReleaseComparisonDrilldownContext {
  scope: ReleaseComparisonScope;
  window: ReleaseComparisonWindow;
  selectedRole: CohortRole;
  controlVersion: string;
  canaryVersion: string;
  eligibilityStatus: OverallEligibilityStatus;
}

export interface ReleaseComparisonResult {
  scope: ReleaseComparisonScope;
  window: ReleaseComparisonWindow;
  windowLabel: string;
  control: EvaluatedCohort;
  canary: EvaluatedCohort;
  delta: CohortDeltaSummary;
  checks: EligibilityCheckItem[];
  eligibilityStatus: OverallEligibilityStatus;
  eligibilitySummary: string;
  endpointEvidence: RankedEndpointEvidence[];
  /** Explicit analytical guardrail distinguishing correlation from causation. */
  nonCausalNotice: string;
}

function roundTo(value: number, decimals: number): number {
  const factor = 10 ** decimals;
  return Math.round(value * factor) / factor;
}

function evaluateCohort(input: ReleaseCohortInput): EvaluatedCohort {
  const requests =
    typeof input.requests === "number" && Number.isFinite(input.requests) && input.requests >= 0
      ? input.requests
      : null;
  const errors =
    typeof input.errors === "number" && Number.isFinite(input.errors) && input.errors >= 0
      ? input.errors
      : null;

  let errorPercent: number | null = null;
  if (requests !== null && requests > 0 && errors !== null) {
    errorPercent = roundTo((errors / requests) * 100, 4);
  }

  const p95Provenance = input.p95Provenance ?? "scoped_source_summary";
  const p95Ms =
    typeof input.p95Ms === "number" && Number.isFinite(input.p95Ms) && input.p95Ms >= 0
      ? input.p95Ms
      : null;

  return {
    role: input.role,
    label: input.label ?? (input.role === "control" ? "Control" : "Canary"),
    version: input.version.trim(),
    requests,
    errors,
    errorPercent,
    p95Ms,
    latencyUnit: input.latencyUnit ?? "ms",
    p95Provenance,
    completeness: input.completeness ?? (requests === null ? "missing" : "complete"),
    completenessDetail: input.completenessDetail,
    colorToken:
      input.role === "control"
        ? "var(--gamma-chart-1, #2563eb)"
        : "var(--gamma-chart-2, #e16a54)",
  };
}

export function formatCohortCount(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return "Unavailable";
  return Math.round(value).toLocaleString("en-US");
}

export function formatSignedCount(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return "Unavailable";
  const rounded = Math.round(value);
  const sign = rounded > 0 ? "+" : "";
  return `${sign}${rounded.toLocaleString("en-US")}`;
}

export function formatErrorPercent(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return "Unavailable";
  return `${Number(value.toFixed(2))}%`;
}

export function formatPercentagePoints(value: number | null, verbose = false): string {
  if (value === null || !Number.isFinite(value)) return "Unavailable";
  const rounded = Number(value.toFixed(2));
  const sign = rounded > 0 ? "+" : "";
  return verbose ? `${sign}${rounded} percentage points` : `${sign}${rounded} pp`;
}

export function formatLatencyMsValue(value: number | null, unit = "ms"): string {
  if (value === null || !Number.isFinite(value)) return "Unavailable";
  return `${Math.round(value).toLocaleString("en-US")} ${unit}`;
}

export function formatSignedLatencyMs(value: number | null, unit = "ms"): string {
  if (value === null || !Number.isFinite(value)) return "Unavailable";
  const rounded = Math.round(value);
  const sign = rounded > 0 ? "+" : "";
  return `${sign}${rounded.toLocaleString("en-US")} ${unit}`;
}

/**
 * Evaluates a concurrent control/canary release comparison with explicit eligibility checks.
 */
export function evaluateReleaseComparison(input: ReleaseComparisonInput): ReleaseComparisonResult {
  const tz = input.window.timeZone ?? "UTC";
  const windowLabel = `[${input.window.start}, ${input.window.endExclusive}) ${tz}`;
  const control = evaluateCohort(input.control);
  const canary = evaluateCohort(input.canary);

  const checks: EligibilityCheckItem[] = [];

  // 1. Time window match
  const controlStart = input.control.windowStart ?? input.window.start;
  const controlEnd = input.control.windowEndExclusive ?? input.window.endExclusive;
  const canaryStart = input.canary.windowStart ?? input.window.start;
  const canaryEnd = input.canary.windowEndExclusive ?? input.window.endExclusive;
  const windowMatched = controlStart === canaryStart && controlEnd === canaryEnd;
  checks.push({
    id: "time_window",
    label: "Time window matched",
    status: windowMatched ? "pass" : "fail",
    value: windowMatched ? windowLabel : `[${controlStart}, ${controlEnd}) vs [${canaryStart}, ${canaryEnd})`,
    reason: windowMatched
      ? undefined
      : "Control and canary series do not cover the same concurrent interval.",
  });

  // 2. Route match
  const controlRoute = input.control.route ?? input.scope.route;
  const canaryRoute = input.canary.route ?? input.scope.route;
  const routeMatched = controlRoute === canaryRoute;
  checks.push({
    id: "route",
    label: "Route matched",
    status: routeMatched ? "pass" : "fail",
    value: routeMatched ? controlRoute : `${controlRoute} vs ${canaryRoute}`,
    reason: routeMatched ? undefined : "Cohorts were queried for different routes.",
  });

  // 3. Region match
  const controlRegion = input.control.region ?? input.scope.region;
  const canaryRegion = input.canary.region ?? input.scope.region;
  const regionMatched = controlRegion === canaryRegion;
  checks.push({
    id: "region",
    label: "Region matched",
    status: regionMatched ? "pass" : "fail",
    value: regionMatched ? controlRegion : `${controlRegion} vs ${canaryRegion}`,
    reason: regionMatched ? undefined : "Cohorts were queried across different regions.",
  });

  // 4. Explicit version identity
  const versionsAssigned =
    control.version.length > 0 && canary.version.length > 0 && control.version !== canary.version;
  checks.push({
    id: "version_identity",
    label: "Version assigned",
    status: versionsAssigned ? "pass" : "fail",
    value:
      control.version && canary.version
        ? `${control.version} vs ${canary.version}`
        : "Missing cohort version label",
    reason: versionsAssigned
      ? undefined
      : "Both cohorts require explicit, distinct version identities.",
  });

  // 5. Compatible units
  const unitsMatched = control.latencyUnit === canary.latencyUnit;
  checks.push({
    id: "units",
    label: "Units compatible",
    status: unitsMatched ? "pass" : "fail",
    value: unitsMatched
      ? control.latencyUnit
      : `${control.latencyUnit} vs ${canary.latencyUnit}`,
    reason: unitsMatched
      ? undefined
      : "Latency units differ between cohorts and cannot be compared without conversion.",
  });

  // 6. Percentile aggregation validity (never average instance p95s)
  const averagedDetected =
    control.p95Provenance === "averaged_instance_p95" ||
    canary.p95Provenance === "averaged_instance_p95";
  const provenanceUnknown =
    control.p95Provenance === "unknown" || canary.p95Provenance === "unknown";
  const provenanceMatched = control.p95Provenance === canary.p95Provenance;
  checks.push({
    id: "percentile_aggregation",
    label: "p95 aggregation check",
    status: averagedDetected ? "fail" : !provenanceMatched || provenanceUnknown ? "review" : "pass",
    value: averagedDetected
      ? "Invalid (averaged across instances)"
      : provenanceUnknown
        ? "Review (unverified summary source)"
        : control.p95Provenance === "compatible_histogram_distribution"
          ? "Compatible histogram distribution"
          : "Independent scoped summaries",
    reason: averagedDetected
      ? "Instance-level p95 values must never be averaged across instances."
      : !provenanceMatched
        ? "Control and canary p95 values use different aggregation methods."
        : undefined,
  });

  // 7. Instrumentation & sampling check
  const instStatus =
    input.control.instrumentationStatus === "mismatch" ||
    input.canary.instrumentationStatus === "mismatch" ||
    (typeof input.control.samplingRate === "number" &&
      typeof input.canary.samplingRate === "number" &&
      input.control.samplingRate !== input.canary.samplingRate)
      ? "fail"
      : input.control.instrumentationStatus === "review" ||
          input.canary.instrumentationStatus === "review"
        ? "review"
        : "pass";
  checks.push({
    id: "instrumentation",
    label: "Instrumentation check",
    status: instStatus,
    value:
      instStatus === "pass"
        ? "Verified"
        : instStatus === "review"
          ? "Review"
          : "Mismatch",
    reason:
      input.canary.instrumentationDetail ??
      input.control.instrumentationDetail ??
      (instStatus === "review"
        ? "Confirm telemetry labels and sampling policy stayed consistent between releases."
        : instStatus === "fail"
          ? "Sampling or instrumentation differs between cohorts."
          : undefined),
  });

  // 8. Population completeness & balance
  const hasUnmatchedOrMissing =
    control.completeness === "unmatched" ||
    control.completeness === "missing" ||
    canary.completeness === "unmatched" ||
    canary.completeness === "missing" ||
    control.requests === null ||
    canary.requests === null ||
    control.requests === 0 ||
    canary.requests === 0;
  const hasPartial = control.completeness === "partial" || canary.completeness === "partial";

  checks.push({
    id: "population_completeness",
    label: "Population balance check",
    status: hasUnmatchedOrMissing ? "fail" : hasPartial ? "review" : "pass",
    value: hasUnmatchedOrMissing
      ? "Unmatched / missing population"
      : hasPartial
        ? "Partial population"
        : "Pass",
    reason: hasUnmatchedOrMissing
      ? "A missing, unmatched, or zero-request cohort cannot produce a valid comparison."
      : hasPartial
        ? canary.completenessDetail ??
          control.completenessDetail ??
          "At least one cohort has partial sample coverage."
        : "Equal request counts alone do not establish comparability or causality.",
  });

  const anyFail = checks.some((c) => c.status === "fail");
  const anyReview = checks.some((c) => c.status === "review");

  let eligibilityStatus: OverallEligibilityStatus;
  let eligibilitySummary: string;
  if (anyFail) {
    eligibilityStatus = "ineligible";
    eligibilitySummary = "Ineligible for direct delta — inspect mismatched or missing cohort constraints";
  } else if (hasPartial) {
    eligibilityStatus = "partial";
    eligibilitySummary = "Partial cohort coverage — inspectable, not fully eligible";
  } else if (anyReview) {
    eligibilityStatus = "review_required";
    eligibilitySummary = "Matched cohorts — review instrumentation assumptions before attributing cause";
  } else {
    eligibilityStatus = "eligible";
    eligibilitySummary = "Eligible matched cohorts";
  }

  const scopeMatched = windowMatched && routeMatched && regionMatched;
  const errorRatioComparable =
    scopeMatched &&
    control.errorPercent !== null &&
    canary.errorPercent !== null &&
    control.completeness !== "unmatched" &&
    canary.completeness !== "unmatched";

  const p95Comparable =
    scopeMatched &&
    unitsMatched &&
    !averagedDetected &&
    control.p95Ms !== null &&
    canary.p95Ms !== null &&
    control.completeness !== "unmatched" &&
    canary.completeness !== "unmatched";

  const errorsDelta =
    errorRatioComparable && control.errors !== null && canary.errors !== null
      ? canary.errors - control.errors
      : null;

  const errorPercentagePoints =
    errorRatioComparable && control.errorPercent !== null && canary.errorPercent !== null
      ? roundTo(canary.errorPercent - control.errorPercent, 4)
      : null;

  const p95DeltaMs =
    p95Comparable && control.p95Ms !== null && canary.p95Ms !== null
      ? roundTo(canary.p95Ms - control.p95Ms, 2)
      : null;

  return {
    scope: input.scope,
    window: input.window,
    windowLabel,
    control,
    canary,
    delta: {
      errorsDelta,
      errorPercentagePoints,
      p95DeltaMs,
      p95Comparable,
      errorRatioComparable,
    },
    checks,
    eligibilityStatus,
    eligibilitySummary,
    endpointEvidence: [...(input.endpointEvidence ?? [])],
    nonCausalNotice:
      "Observed cohort difference only. Equal request counts do not establish causal attribution, and inspection does not approve or promote a release.",
  };
}

/**
 * Exact canonical F02 fixture from docs/design/feature-catalogue/fixtures/f02.json:
 * checkout-api / production / eu-west-1 / /checkout over [09:41, 09:53) UTC.
 * Control v2.8.0: 100,000 requests, 400 errors (0.4%), p95 210 ms.
 * Canary v2.8.1: 100,000 requests, 6,200 errors (6.2%), p95 940 ms.
 * Error-ratio delta: +5.8 percentage points; p95 delta: +730 ms.
 */
export function createF02ReleaseComparisonFixture(): ReleaseComparisonInput {
  return {
    scope: {
      service: "checkout-api",
      environment: "production",
      region: "eu-west-1",
      route: "/checkout",
      source: "prometheus:prod-eu-west-1",
    },
    window: {
      start: "09:41",
      endExclusive: "09:53",
      timeZone: "UTC",
    },
    control: {
      role: "control",
      version: "v2.8.0",
      requests: 100_000,
      errors: 400,
      p95Ms: 210,
      latencyUnit: "ms",
      p95Provenance: "scoped_source_summary",
      instrumentationStatus: "verified",
      completeness: "complete",
    },
    canary: {
      role: "canary",
      version: "v2.8.1",
      requests: 100_000,
      errors: 6_200,
      p95Ms: 940,
      latencyUnit: "ms",
      p95Provenance: "scoped_source_summary",
      instrumentationStatus: "review",
      instrumentationDetail: "Verify release v2.8.1 error-classification labels match v2.8.0.",
      completeness: "complete",
    },
  };
}
