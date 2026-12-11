/**
 * Pure analytical model for #237 (F13 Recorded synthetic journey monitoring).
 * 1:1 parity with internal/insights/synthetic_journey.go.
 *
 * Guarantees:
 * - Journey, runner, browser versions, location, and assertion definitions govern comparison eligibility.
 * - Missing scheduled runs require an explicit scheduleManifest; without one, coverage is unknown.
 * - Not-run steps have status "not_run" and durationMs === null (strictly distinct from 0 ms pass).
 * - Executed step intervals and nested sub-steps reconcile to total elapsed time.
 * - Retained artifacts must be sanitized & authorized; trace links require verified correlation.
 * - All observations are explicitly labeled "Test traffic" and read-only (no runner provisioning/execution).
 */

export type JourneyRunOutcome = "passed" | "failed" | "missing";
export type JourneyStepStatus = "passed" | "failed" | "not_run";

export interface JourneyArtifactRef {
  id: string;
  kind: string;
  label: string;
  sanitized: boolean;
  authorized: boolean;
  sanitizedPayload?: Record<string, string | number | boolean>;
}

export interface JourneyTraceLink {
  traceId: string;
  providerId: string;
  correlationVerified: boolean;
}

export interface JourneyStepRecord {
  order: number;
  name: string;
  status: JourneyStepStatus;
  /** Elapsed offset from run start (ms), null when not_run. */
  offsetMs: number | null;
  /** Executed duration (ms), strictly null when not_run (never 0). */
  durationMs: number | null;
  assertion?: string;
  errorCode?: string;
  errorMessage?: string;
  subSteps?: readonly JourneyStepRecord[];
}

export interface RecordedJourneyRun {
  runId: string;
  trafficClass: "test_traffic";
  journeyId: string;
  journeyVersion: string;
  runnerVersion: string;
  browserVersion: string;
  assertionRevision: string;
  location: string;
  scheduleId?: string;
  startTimeUTC: string;
  outcome: JourneyRunOutcome;
  keyOutcome: string;
  elapsedMs: number;
  steps: readonly JourneyStepRecord[];
  artifacts?: readonly JourneyArtifactRef[];
  traceLink?: JourneyTraceLink | null;
}

export interface JourneyScheduleManifest {
  scheduleId: string;
  expectedByLocation: Record<string, number>;
}

export interface JourneyLocationRow {
  location: string;
  scheduled: number | null;
  executed: number;
  passed: number;
  failed: number;
  missing: number | null;
}

export interface JourneyLedgerResult {
  trafficClass: "test_traffic";
  scheduleCoverageKnown: boolean;
  scheduledRuns: number | null;
  executedRuns: number;
  passedRuns: number;
  failedRuns: number;
  missingRuns: number | null;
  locations: JourneyLocationRow[];
}

export interface JourneyComparisonEligibility {
  eligible: boolean;
  mismatches: string[];
}

export function reconcileJourneyStepDurations(run: RecordedJourneyRun): {
  reconciles: boolean;
  executedStepSumMs: number;
  error?: string;
} {
  let sum = 0;
  for (const step of run.steps) {
    if (step.status === "not_run") {
      if (step.durationMs !== null) {
        return {
          reconciles: false,
          executedStepSumMs: sum,
          error: `Step "${step.name}" is not_run and must not carry a duration.`,
        };
      }
      continue;
    }
    if (step.durationMs === null || !Number.isFinite(step.durationMs) || step.durationMs < 0) {
      return {
        reconciles: false,
        executedStepSumMs: sum,
        error: `Executed step "${step.name}" requires a valid duration.`,
      };
    }
    if (step.subSteps && step.subSteps.length > 0) {
      const subSum = step.subSteps.reduce(
        (s, sub) => (sub.status !== "not_run" && sub.durationMs !== null ? s + sub.durationMs : s),
        0,
      );
      if (subSum > step.durationMs) {
        return {
          reconciles: false,
          executedStepSumMs: sum,
          error: `Nested steps (${subSum} ms) exceed parent "${step.name}" (${step.durationMs} ms).`,
        };
      }
    }
    sum += step.durationMs;
  }

  return {
    reconciles: sum === run.elapsedMs,
    executedStepSumMs: sum,
    error:
      sum === run.elapsedMs
        ? undefined
        : `Run elapsed ${run.elapsedMs} ms does not equal executed step sum ${sum} ms.`,
  };
}

export function evaluateJourneyComparisonEligibility(
  runA: RecordedJourneyRun,
  runB: RecordedJourneyRun,
): JourneyComparisonEligibility {
  const mismatches: string[] = [];
  if (runA.journeyId !== runB.journeyId || runA.journeyVersion !== runB.journeyVersion) {
    mismatches.push(
      `Journey version differs (${runA.journeyId}@${runA.journeyVersion} vs ${runB.journeyId}@${runB.journeyVersion}).`,
    );
  }
  if (runA.runnerVersion !== runB.runnerVersion) {
    mismatches.push(`Runner version differs (${runA.runnerVersion} vs ${runB.runnerVersion}).`);
  }
  if (runA.browserVersion !== runB.browserVersion) {
    mismatches.push(`Browser version differs (${runA.browserVersion} vs ${runB.browserVersion}).`);
  }
  if (runA.location !== runB.location) {
    mismatches.push(`Location differs (${runA.location} vs ${runB.location}).`);
  }
  if (runA.assertionRevision !== runB.assertionRevision) {
    mismatches.push(
      `Assertion definition differs (${runA.assertionRevision} vs ${runB.assertionRevision}).`,
    );
  }
  return { eligible: mismatches.length === 0, mismatches };
}

export function summarizeSyntheticJourneys(
  runs: readonly RecordedJourneyRun[],
  scheduleManifest?: JourneyScheduleManifest | null,
  locationOrder: readonly string[] = [],
): JourneyLedgerResult {
  const byLoc = new Map<string, { executed: number; passed: number; failed: number }>();
  const orderedLocs: string[] = [];
  const touch = (loc: string) => {
    if (!byLoc.has(loc)) {
      byLoc.set(loc, { executed: 0, passed: 0, failed: 0 });
      orderedLocs.push(loc);
    }
    return byLoc.get(loc)!;
  };

  for (const loc of locationOrder) touch(loc);
  if (scheduleManifest) {
    for (const loc of Object.keys(scheduleManifest.expectedByLocation)) touch(loc);
  }

  let executedRuns = 0;
  let passedRuns = 0;
  let failedRuns = 0;
  for (const run of runs) {
    if (run.outcome === "missing") continue;
    const rec = touch(run.location);
    rec.executed += 1;
    executedRuns += 1;
    if (run.outcome === "passed") {
      rec.passed += 1;
      passedRuns += 1;
    } else if (run.outcome === "failed") {
      rec.failed += 1;
      failedRuns += 1;
    }
  }

  let totalScheduled = 0;
  let totalMissing = 0;
  const locations: JourneyLocationRow[] = orderedLocs.map((location) => {
    const rec = byLoc.get(location)!;
    if (scheduleManifest) {
      const scheduled = scheduleManifest.expectedByLocation[location] ?? 0;
      const missing = Math.max(0, scheduled - rec.executed);
      totalScheduled += scheduled;
      totalMissing += missing;
      return {
        location,
        scheduled,
        executed: rec.executed,
        passed: rec.passed,
        failed: rec.failed,
        missing,
      };
    }
    return {
      location,
      scheduled: null,
      executed: rec.executed,
      passed: rec.passed,
      failed: rec.failed,
      missing: null,
    };
  });

  return {
    trafficClass: "test_traffic",
    scheduleCoverageKnown: Boolean(scheduleManifest),
    scheduledRuns: scheduleManifest ? totalScheduled : null,
    executedRuns,
    passedRuns,
    failedRuns,
    missingRuns: scheduleManifest ? totalMissing : null,
    locations,
  };
}

export function formatStepDuration(step: JourneyStepRecord): string {
  if (step.status === "not_run" || step.durationMs === null) return "Not run";
  return `${step.durationMs.toLocaleString("en-US")} ms`;
}

export function getAuthorizedSanitizedArtifacts(
  run: RecordedJourneyRun,
): JourneyArtifactRef[] {
  return (run.artifacts ?? []).filter((a) => a.sanitized && a.authorized);
}

export function getVerifiedTraceLink(run: RecordedJourneyRun): JourneyTraceLink | null {
  return run.traceLink && run.traceLink.correlationVerified ? run.traceLink : null;
}

/**
 * Exact canonical F13 fixture from docs/design/feature-catalogue/fixtures/f13.json:
 * 60 scheduled runs (Melbourne 20 pass, Frankfurt 18 pass / 2 fail, Singapore 19 pass / 1 missing):
 * Totals: 60 scheduled, 59 executed, 57 passed, 2 failed, 1 missing.
 * Healthy run: 180 + 240 + 310 + 780 + 190 = 1,700 ms.
 * Selected failure (frk-002): first 3 steps = 730 ms, Payment timeout = 1,500 ms -> 2,230 ms elapsed; Confirmation = Not run.
 */
export function createF13SyntheticJourneyFixture(): {
  runs: RecordedJourneyRun[];
  scheduleManifest: JourneyScheduleManifest;
  locationOrder: string[];
} {
  const makeHealthySteps = (): JourneyStepRecord[] => [
    { order: 1, name: "Search", status: "passed", offsetMs: 0, durationMs: 180 },
    { order: 2, name: "Select", status: "passed", offsetMs: 180, durationMs: 240 },
    { order: 3, name: "Review", status: "passed", offsetMs: 420, durationMs: 310 },
    { order: 4, name: "Payment", status: "passed", offsetMs: 730, durationMs: 780 },
    { order: 5, name: "Confirmation", status: "passed", offsetMs: 1510, durationMs: 190 },
  ];

  const makeFailedSteps = (): JourneyStepRecord[] => [
    { order: 1, name: "Search", status: "passed", offsetMs: 0, durationMs: 180 },
    { order: 2, name: "Select", status: "passed", offsetMs: 180, durationMs: 240 },
    { order: 3, name: "Review", status: "passed", offsetMs: 420, durationMs: 310 },
    {
      order: 4,
      name: "Payment",
      status: "failed",
      offsetMs: 730,
      durationMs: 1500,
      errorCode: "TIMEOUT",
      errorMessage: "Payment timeout after 1,500 ms",
    },
    { order: 5, name: "Confirmation", status: "not_run", offsetMs: null, durationMs: null },
  ];

  const baseMeta = {
    trafficClass: "test_traffic" as const,
    journeyId: "checkout-e2e",
    journeyVersion: "v3.2",
    runnerVersion: "k6-browser-0.54",
    browserVersion: "chromium-131",
    assertionRevision: "assert-v4",
    scheduleId: "sched-checkout-1m",
  };

  const runs: RecordedJourneyRun[] = [];
  // Melbourne: 20 passes
  for (let i = 1; i <= 20; i += 1) {
    runs.push({
      ...baseMeta,
      runId: `mel-${String(i).padStart(3, "0")}`,
      location: "Melbourne",
      startTimeUTC: `09:${String(20 + i).padStart(2, "0")}:00 UTC`,
      outcome: "passed",
      keyOutcome: "Completed",
      elapsedMs: 1700,
      steps: makeHealthySteps(),
    });
  }
  // Frankfurt: 18 passes + 2 failures (frk-002 and frk-004)
  for (let i = 1; i <= 20; i += 1) {
    const isFail = i === 2 || i === 4;
    runs.push({
      ...baseMeta,
      runId: `frk-${String(i).padStart(3, "0")}`,
      location: "Frankfurt",
      startTimeUTC: `09:${String(20 + i).padStart(2, "0")}:00 UTC`,
      outcome: isFail ? "failed" : "passed",
      keyOutcome: isFail ? "Payment timeout" : "Completed",
      elapsedMs: isFail ? 2230 : 1700,
      steps: isFail ? makeFailedSteps() : makeHealthySteps(),
      artifacts: isFail
        ? [
            {
              id: `art-frk-${i}`,
              kind: "error-json",
              label: "Retained step failure payload (sanitized)",
              sanitized: true,
              authorized: true,
              sanitizedPayload: {
                step: "payment",
                result: "timeout",
                elapsed_ms: 1500,
                code: "TIMEOUT",
                details: "sanitized",
              },
            },
          ]
        : undefined,
      traceLink: isFail
        ? {
            traceId: "7f9a2e6d6b0a",
            providerId: "tempo:prod-eu-west-1",
            correlationVerified: true,
          }
        : undefined,
    });
  }
  // Singapore: 19 passes (1 missing relative to 20 scheduled)
  for (let i = 1; i <= 19; i += 1) {
    runs.push({
      ...baseMeta,
      runId: `sgp-${String(i).padStart(3, "0")}`,
      location: "Singapore",
      startTimeUTC: `09:${String(20 + i).padStart(2, "0")}:00 UTC`,
      outcome: "passed",
      keyOutcome: "Completed",
      elapsedMs: 1700,
      steps: makeHealthySteps(),
    });
  }

  return {
    runs,
    scheduleManifest: {
      scheduleId: "sched-checkout-1m",
      expectedByLocation: {
        Melbourne: 20,
        Frankfurt: 20,
        Singapore: 20,
      },
    },
    locationOrder: ["Melbourne", "Frankfurt", "Singapore"],
  };
}
