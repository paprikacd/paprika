/**
 * Deterministic versioned historical rule dry-run evaluator for #227 (F11).
 * 1:1 parity with internal/insights/rule_dryrun.go.
 *
 * Guarantees:
 * - Persists engine name/version, cadence, warm-up, boundary initialState, holdSeconds,
 *   recoverySeconds, noDataPolicy, rule/query revisions, and inputIdentity on every receipt.
 * - Elapsed hold duration determines transitions (two positive samples alone never prove 120s).
 * - Missing, stale, invalid, and counter_reset observations have explicit semantics;
 *   an unknown 09:02 observation cannot imply firing at 09:03 when noDataPolicy is unspecified.
 * - Revision comparison operates over unchanged retained observations.
 * - Strictly simulated / read-only: cannot enable a policy, dispatch notifications,
 *   or invoke operational actions, and makes no external-engine parity claim.
 */

export const RULE_DRY_RUN_ENGINE = "paprika-historical-dryrun";
export const RULE_DRY_RUN_ENGINE_VERSION = "1.0.0";
export const MAX_RULE_DRY_RUN_SAMPLES = 10_000;

export type RuleComparisonOp = ">" | ">=" | "<" | "<=";
export type RuleNoDataPolicy =
  | "unspecified"
  | "mark_unknown"
  | "reset_to_normal"
  | "keep_last_state";
export type RuleEvaluationState = "warmup" | "normal" | "pending" | "firing" | "unknown";
export type RuleObservationStatus =
  | "observed"
  | "missing"
  | "stale"
  | "invalid"
  | "counter_reset";

export interface RuleDryRunObservation {
  timestampMs: number;
  value: number | null;
  status: RuleObservationStatus;
}

export interface RuleDryRunSpec {
  ruleRevision: string;
  queryRevision: string;
  inputIdentity: string;
  metricLabel: string;
  unit: string;
  operator: RuleComparisonOp;
  threshold: number;
  cadenceSeconds: number;
  holdSeconds: number;
  warmupSeconds?: number;
  recoverySeconds?: number;
  initialState?: RuleEvaluationState;
  noDataPolicy?: RuleNoDataPolicy;
}

export interface RuleDryRunStep {
  timestampMs: number;
  value: number | null;
  obsStatus: RuleObservationStatus;
  predicate: boolean | null;
  state: RuleEvaluationState;
  holdElapsedMs: number;
  reason?: string;
}

export interface RuleDryRunEpisode {
  state: "pending" | "firing";
  startMs: number;
  endExclusiveMs: number;
  durationSeconds: number;
  peakValue: number | null;
}

export interface RuleDryRunReceipt {
  engine: string;
  engineVersion: string;
  runMode: "simulated";
  externalEngineParityClaim: false;
  spec: Required<RuleDryRunSpec>;
  steps: RuleDryRunStep[];
  pendingEpisodes: RuleDryRunEpisode[];
  firingEpisodes: RuleDryRunEpisode[];
  totalFiringEpisodes: number;
}

export interface RuleRevisionChange {
  timestampMs: number;
  baselineState: RuleEvaluationState;
  candidateState: RuleEvaluationState;
}

export interface RuleRevisionDiff {
  inputIdentity: string;
  baselineRevision: string;
  candidateRevision: string;
  changedSteps: RuleRevisionChange[];
  firingEpisodeDelta: number;
}

export function formatRuleTimeUTC(timestampMs: number): string {
  return new Intl.DateTimeFormat("en", {
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
    timeZone: "UTC",
  }).format(new Date(timestampMs));
}

export function formatHalfOpenIntervalUTC(startMs: number, endExclusiveMs: number): string {
  return `[${formatRuleTimeUTC(startMs)}, ${formatRuleTimeUTC(endExclusiveMs)})`;
}

export function formatRuleExpression(spec: Pick<RuleDryRunSpec, "metricLabel" | "operator" | "threshold" | "unit">): string {
  return `${spec.metricLabel} ${spec.operator} ${spec.threshold}${spec.unit}`;
}

function evalPredicate(op: RuleComparisonOp, value: number, threshold: number): boolean {
  switch (op) {
    case ">":
      return value > threshold;
    case ">=":
      return value >= threshold;
    case "<":
      return value < threshold;
    case "<=":
      return value <= threshold;
  }
}

function collectEpisodes(
  steps: readonly RuleDryRunStep[],
  target: "pending" | "firing",
  cadenceMs: number,
): RuleDryRunEpisode[] {
  const episodes: RuleDryRunEpisode[] = [];
  let current: RuleDryRunEpisode | null = null;

  for (let i = 0; i < steps.length; i += 1) {
    const step = steps[i]!;
    if (step.state === target) {
      if (!current) {
        current = {
          state: target,
          startMs: step.timestampMs,
          endExclusiveMs: step.timestampMs + cadenceMs,
          durationSeconds: Math.round(cadenceMs / 1000),
          peakValue: step.value,
        };
      } else if (
        step.value !== null &&
        (current.peakValue === null || step.value > current.peakValue)
      ) {
        current.peakValue = step.value;
      }
      const nextEnd = i + 1 < steps.length ? steps[i + 1]!.timestampMs : step.timestampMs + cadenceMs;
      current.endExclusiveMs = nextEnd;
      current.durationSeconds = Math.round((current.endExclusiveMs - current.startMs) / 1000);
    } else if (current) {
      current.endExclusiveMs = step.timestampMs;
      current.durationSeconds = Math.round((current.endExclusiveMs - current.startMs) / 1000);
      episodes.push(current);
      current = null;
    }
  }
  if (current) episodes.push(current);
  return episodes;
}

export function evaluateHistoricalRuleDryRun(
  rawSpec: RuleDryRunSpec,
  observations: readonly RuleDryRunObservation[],
): RuleDryRunReceipt {
  if (observations.length === 0) {
    throw new Error("observations must not be empty");
  }
  if (observations.length > MAX_RULE_DRY_RUN_SAMPLES) {
    throw new Error(
      `observations exceed bounded limit (${observations.length} > ${MAX_RULE_DRY_RUN_SAMPLES})`,
    );
  }
  if (!Number.isFinite(rawSpec.cadenceSeconds) || rawSpec.cadenceSeconds <= 0) {
    throw new Error("cadenceSeconds must be positive");
  }
  if (!Number.isFinite(rawSpec.holdSeconds) || rawSpec.holdSeconds < 0) {
    throw new Error("holdSeconds must be non-negative");
  }

  const spec: Required<RuleDryRunSpec> = {
    ...rawSpec,
    warmupSeconds: Math.max(0, rawSpec.warmupSeconds ?? 0),
    recoverySeconds: Math.max(0, rawSpec.recoverySeconds ?? 0),
    initialState: rawSpec.initialState ?? "normal",
    noDataPolicy: rawSpec.noDataPolicy ?? "unspecified",
  };

  const sorted = [...observations].sort((a, b) => a.timestampMs - b.timestampMs);
  const firstMs = sorted[0]!.timestampMs;
  const cadenceMs = spec.cadenceSeconds * 1000;
  const holdMs = spec.holdSeconds * 1000;
  const warmupMs = spec.warmupSeconds * 1000;
  const recoveryMs = spec.recoverySeconds * 1000;

  let state: RuleEvaluationState = spec.initialState;
  let pendingSinceMs: number | null = null;
  let recoverySinceMs: number | null = null;

  const steps: RuleDryRunStep[] = [];
  for (const obs of sorted) {
    const ts = obs.timestampMs;

    if (warmupMs > 0 && ts - firstMs < warmupMs) {
      steps.push({
        timestampMs: ts,
        value: obs.value,
        obsStatus: obs.status,
        predicate: null,
        state: "warmup",
        holdElapsedMs: 0,
        reason: "Within rule warm-up window",
      });
      continue;
    }

    const validObserved =
      obs.status === "observed" && obs.value !== null && Number.isFinite(obs.value);
    if (!validObserved) {
      recoverySinceMs = null;
      let reason = `Observation status: ${obs.status}`;
      switch (spec.noDataPolicy) {
        case "reset_to_normal":
          pendingSinceMs = null;
          state = "normal";
          break;
        case "keep_last_state":
          if (state === "pending") pendingSinceMs = null;
          break;
        default:
          pendingSinceMs = null;
          state = "unknown";
          if (spec.noDataPolicy === "unspecified") {
            reason = `Missing/non-observed input (${obs.status}) with unspecified no-data policy`;
          }
          break;
      }
      steps.push({
        timestampMs: ts,
        value: obs.value,
        obsStatus: obs.status,
        predicate: null,
        state,
        holdElapsedMs: 0,
        reason,
      });
      continue;
    }

    const pred = evalPredicate(spec.operator, obs.value!, spec.threshold);
    let holdElapsedMs = 0;

    if (pred) {
      recoverySinceMs = null;
      if (pendingSinceMs === null) {
        pendingSinceMs = ts;
      }
      holdElapsedMs = ts - pendingSinceMs;
      state = holdElapsedMs >= holdMs ? "firing" : "pending";
    } else {
      pendingSinceMs = null;
      if (state === "firing" && recoveryMs > 0) {
        if (recoverySinceMs === null) recoverySinceMs = ts;
        if (ts - recoverySinceMs >= recoveryMs) {
          state = "normal";
          recoverySinceMs = null;
        }
      } else {
        recoverySinceMs = null;
        state = "normal";
      }
    }

    steps.push({
      timestampMs: ts,
      value: obs.value,
      obsStatus: obs.status,
      predicate: pred,
      state,
      holdElapsedMs,
    });
  }

  const pendingEpisodes = collectEpisodes(steps, "pending", cadenceMs);
  const firingEpisodes = collectEpisodes(steps, "firing", cadenceMs);

  return {
    engine: RULE_DRY_RUN_ENGINE,
    engineVersion: RULE_DRY_RUN_ENGINE_VERSION,
    runMode: "simulated",
    externalEngineParityClaim: false,
    spec,
    steps,
    pendingEpisodes,
    firingEpisodes,
    totalFiringEpisodes: firingEpisodes.length,
  };
}

export function compareRuleDryRunRevisions(
  baseline: RuleDryRunReceipt,
  candidate: RuleDryRunReceipt,
): RuleRevisionDiff {
  if (baseline.spec.inputIdentity !== candidate.spec.inputIdentity) {
    throw new Error(
      `Cannot compare rule revisions across different inputs (${baseline.spec.inputIdentity} vs ${candidate.spec.inputIdentity})`,
    );
  }
  if (baseline.steps.length !== candidate.steps.length) {
    throw new Error("Receipts do not have matching observation counts");
  }

  const changedSteps: RuleRevisionChange[] = [];
  for (let i = 0; i < baseline.steps.length; i += 1) {
    const b = baseline.steps[i]!;
    const c = candidate.steps[i]!;
    if (b.timestampMs !== c.timestampMs) {
      throw new Error(`Observation timestamp mismatch at index ${i}`);
    }
    if (b.state !== c.state) {
      changedSteps.push({
        timestampMs: b.timestampMs,
        baselineState: b.state,
        candidateState: c.state,
      });
    }
  }

  return {
    inputIdentity: baseline.spec.inputIdentity,
    baselineRevision: baseline.spec.ruleRevision,
    candidateRevision: candidate.spec.ruleRevision,
    changedSteps,
    firingEpisodeDelta: candidate.totalFiringEpisodes - baseline.totalFiringEpisodes,
  };
}

/**
 * Exact canonical F11 fixture from docs/design/feature-catalogue/fixtures/f11.json:
 * 09:00–09:05 UTC: [0.5%, 1.2%, 1.3%, 1.4%, 0.8%, 0.6%], rule > 1%, hold 120s, cadence 60s.
 * Pending [09:01, 09:03), Firing [09:03, 09:04), Normal thereafter; 1 firing episode.
 */
export function createF11RuleDryRunFixture(): {
  spec: RuleDryRunSpec;
  observations: RuleDryRunObservation[];
} {
  const baseMs = Date.UTC(2026, 10, 11, 9, 0, 0);
  const values = [0.5, 1.2, 1.3, 1.4, 0.8, 0.6];
  return {
    spec: {
      ruleRevision: "rule-rev-1",
      queryRevision: "query-rev-1",
      inputIdentity: "checkout-api:error-ratio:2026-11-11T09:00Z/09:05Z",
      metricLabel: "error ratio",
      unit: "%",
      operator: ">",
      threshold: 1,
      cadenceSeconds: 60,
      holdSeconds: 120,
      warmupSeconds: 0,
      recoverySeconds: 0,
      initialState: "normal",
      noDataPolicy: "unspecified",
    },
    observations: values.map((value, idx) => ({
      timestampMs: baseMs + idx * 60_000,
      value,
      status: "observed",
    })),
  };
}
