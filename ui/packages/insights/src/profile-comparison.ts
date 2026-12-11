/**
 * Canonical differential CPU profile comparison model for #223 (F07 imported)
 * and shared target accounting contract for #224 (F07 live Pyroscope source).
 *
 * Guarantees:
 * - Exclusive sample totals reconcile across all frames; inclusive parent frames
 *   are accounted separately and NEVER summed as disjoint costs.
 * - Explicit normalization modes: "cpu_time" (s), "per_request" (ms/request),
 *   and "share" (% of total exclusive samples, with delta strictly in percentage points).
 * - Never confuses relative percentage change (+140%) with share difference (+20 percentage points).
 * - Rejects incompatible profile types (e.g. CPU vs memory allocation) or incompatible units.
 * - Preserves unmatched stacks and raw/unsymbolized frame addresses cleanly.
 * - Explicitly distinguishes imported captures ("imported") from authorized live sources ("live").
 */

export type ProfileSourceKind = "imported" | "live";
export type ProfileType = "cpu" | "alloc_space" | "alloc_objects" | "inuse_space" | "goroutines";
export type ProfileUnit = "samples" | "nanoseconds" | "milliseconds" | "bytes" | "objects";
export type ProfileNormalizationMode = "cpu_time" | "per_request" | "share";
export type ProfileSymbolStatus = "symbolized" | "partial_symbols" | "raw_addresses";

export interface ProfileStackEntry {
  /** Ordered call path from root to leaf frame, e.g. ["Request", "Decode"]. */
  stack: readonly string[];
  /** Exclusive (self) samples attributed to the leaf frame of this stack. */
  exclusiveSamples: number;
  /** Optional raw frame address when symbolication is absent. */
  rawAddress?: string;
}

export interface ProfileCaptureInput {
  id: string;
  role: "control" | "canary";
  label: string;
  sourceKind: ProfileSourceKind;
  sourceLabel: string;
  profileType: ProfileType;
  unit: ProfileUnit;
  /** Duration represented by one sample (e.g. 10 ms at 100 Hz CPU profiling). */
  sampleWeightMs: number;
  captureDurationSeconds: number;
  /** Optional workload denominator for ms/request normalization. */
  requests?: number | null;
  buildId?: string;
  symbolStatus?: ProfileSymbolStatus;
  partial?: boolean;
  partialReason?: string;
  stacks: readonly ProfileStackEntry[];
}

export interface ProfileCompatibilityIssue {
  code:
    | "profile_type_mismatch"
    | "unit_mismatch"
    | "sample_weight_mismatch"
    | "duration_mismatch"
    | "missing_workload_denominator"
    | "partial_capture"
    | "symbol_mismatch";
  severity: "blocking" | "warning";
  message: string;
}

export interface ProfileFrameComparisonRow {
  frameKey: string;
  frameLabel: string;
  callPath: string[];
  rawAddress?: string;
  unmatchedIn?: "control" | "canary";
  controlExclusiveSamples: number;
  canaryExclusiveSamples: number;
  deltaExclusiveSamples: number;
  controlInclusiveSamples: number;
  canaryInclusiveSamples: number;
  controlCpuSeconds: number;
  canaryCpuSeconds: number;
  deltaCpuSeconds: number;
  /** Relative change in CPU/samples (e.g. +140%), null when control is 0. */
  relativeCpuChangePercent: number | null;
  controlMsPerRequest: number | null;
  canaryMsPerRequest: number | null;
  deltaMsPerRequest: number | null;
  controlSharePercent: number;
  canarySharePercent: number;
  /** Absolute share change strictly in percentage points (canaryShare - controlShare). */
  deltaSharePercentagePoints: number;
}

export interface ProfileComparisonTotals {
  controlExclusiveSamples: number;
  canaryExclusiveSamples: number;
  deltaExclusiveSamples: number;
  controlCpuSeconds: number;
  canaryCpuSeconds: number;
  deltaCpuSeconds: number;
  relativeCpuChangePercent: number | null;
  controlMsPerRequest: number | null;
  canaryMsPerRequest: number | null;
  deltaMsPerRequest: number | null;
  perRequestChangePercent: number | null;
}

export interface ProfileComparisonResult {
  compatible: boolean;
  issues: ProfileCompatibilityIssue[];
  control: ProfileCaptureInput;
  canary: ProfileCaptureInput;
  sourceKind: ProfileSourceKind | "mixed";
  perRequestAvailable: boolean;
  /** Exclusive leaf/self attribution rows whose sample sums equal totals exactly. */
  exclusiveRows: ProfileFrameComparisonRow[];
  /** Inclusive-only ancestor frames (self=0 in both captures) kept strictly separate from disjoint totals. */
  inclusiveParentRows: ProfileFrameComparisonRow[];
  totals: ProfileComparisonTotals;
}

function roundTo(v: number, decimals: number): number {
  const f = 10 ** decimals;
  return Math.round(v * f) / f;
}

function samplesToCpuSeconds(samples: number, weightMs: number): number {
  return roundTo((samples * weightMs) / 1000, 4);
}

function samplesToMsPerRequest(
  samples: number,
  weightMs: number,
  requests?: number | null,
): number | null {
  if (typeof requests !== "number" || !Number.isFinite(requests) || requests <= 0) return null;
  return roundTo((samples * weightMs) / requests, 4);
}

interface FrameAccumulator {
  frameKey: string;
  frameLabel: string;
  callPath: string[];
  rawAddress?: string;
  exclusive: number;
  inclusive: number;
}

function accumulateCapture(capture: ProfileCaptureInput): {
  frames: Map<string, FrameAccumulator>;
  totalExclusive: number;
} {
  const frames = new Map<string, FrameAccumulator>();
  let totalExclusive = 0;

  for (const entry of capture.stacks) {
    if (!Number.isFinite(entry.exclusiveSamples) || entry.exclusiveSamples < 0) {
      throw new Error(`Invalid exclusive sample count for stack ${entry.stack.join(" > ")}`);
    }
    if (entry.stack.length === 0) continue;
    totalExclusive += entry.exclusiveSamples;

    // Add inclusive weight to every unique ancestor along the stack path, and exclusive weight
    // strictly to the leaf frame — guarantees sum(exclusive) === totalExclusive without double-counting parents.
    const seenInStack = new Set<string>();
    for (let i = 0; i < entry.stack.length; i += 1) {
      const label = entry.stack[i]!;
      const isLeaf = i === entry.stack.length - 1;
      const key = label;
      let acc = frames.get(key);
      if (!acc) {
        acc = {
          frameKey: key,
          frameLabel: label,
          callPath: [...entry.stack.slice(0, i + 1)],
          rawAddress: isLeaf ? entry.rawAddress : undefined,
          exclusive: 0,
          inclusive: 0,
        };
        frames.set(key, acc);
      } else if (isLeaf && entry.rawAddress && !acc.rawAddress) {
        acc.rawAddress = entry.rawAddress;
      }
      if (!seenInStack.has(key)) {
        acc.inclusive += entry.exclusiveSamples;
        seenInStack.add(key);
      }
      if (isLeaf) {
        acc.exclusive += entry.exclusiveSamples;
      }
    }
  }

  return { frames, totalExclusive };
}

export function formatCpuSeconds(value: number): string {
  return `${Number(value.toFixed(2))} s`;
}

export function formatSignedCpuSeconds(value: number): string {
  const rounded = Number(value.toFixed(2));
  const sign = rounded > 0 ? "+" : "";
  return `${sign}${rounded} s`;
}

export function formatSignedPercent(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return "Unavailable";
  const rounded = Number(value.toFixed(1));
  const sign = rounded > 0 ? "+" : "";
  return `${sign}${rounded}%`;
}

export function formatSharePct(value: number): string {
  return `${Number(value.toFixed(1))}%`;
}

export function formatSignedPercentagePoints(value: number, verbose = false): string {
  const rounded = Number(value.toFixed(1));
  const sign = rounded > 0 ? "+" : "";
  return verbose ? `${sign}${rounded} percentage points` : `${sign}${rounded} pp`;
}

export function formatMsPerRequest(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return "Unavailable";
  return `${Number(value.toFixed(2))} ms/request`;
}

export function compareProfiles(
  control: ProfileCaptureInput,
  canary: ProfileCaptureInput,
): ProfileComparisonResult {
  const issues: ProfileCompatibilityIssue[] = [];

  if (control.profileType !== canary.profileType) {
    issues.push({
      code: "profile_type_mismatch",
      severity: "blocking",
      message: `Incompatible profile types: control (${control.profileType}) vs canary (${canary.profileType}). CPU and allocation profiles cannot be numerically compared.`,
    });
  }

  if (control.unit !== canary.unit) {
    issues.push({
      code: "unit_mismatch",
      severity: "blocking",
      message: `Incompatible sample units: control (${control.unit}) vs canary (${canary.unit}).`,
    });
  }

  if (control.sampleWeightMs <= 0 || canary.sampleWeightMs <= 0) {
    issues.push({
      code: "sample_weight_mismatch",
      severity: "blocking",
      message: "Sample weight (ms/sample) must be positive for both captures.",
    });
  } else if (control.sampleWeightMs !== canary.sampleWeightMs) {
    issues.push({
      code: "sample_weight_mismatch",
      severity: "warning",
      message: `Sample weights differ (${control.sampleWeightMs} ms vs ${canary.sampleWeightMs} ms); CPU time accounts for each capture's sample weight.`,
    });
  }

  if (control.captureDurationSeconds !== canary.captureDurationSeconds) {
    issues.push({
      code: "duration_mismatch",
      severity: "warning",
      message: `Capture durations differ (${control.captureDurationSeconds}s vs ${canary.captureDurationSeconds}s); prefer per-request or share normalization.`,
    });
  }

  const perRequestAvailable =
    typeof control.requests === "number" &&
    control.requests > 0 &&
    typeof canary.requests === "number" &&
    canary.requests > 0;
  if (!perRequestAvailable) {
    issues.push({
      code: "missing_workload_denominator",
      severity: "warning",
      message: "Request count denominator is missing or zero; per-request normalization is unavailable.",
    });
  }

  if (control.partial || canary.partial) {
    issues.push({
      code: "partial_capture",
      severity: "warning",
      message:
        canary.partialReason ??
        control.partialReason ??
        "At least one capture is marked partial; totals reflect captured samples only.",
    });
  }

  if (
    control.symbolStatus === "raw_addresses" ||
    canary.symbolStatus === "raw_addresses" ||
    control.symbolStatus === "partial_symbols" ||
    canary.symbolStatus === "partial_symbols"
  ) {
    issues.push({
      code: "symbol_mismatch",
      severity: "warning",
      message: "Missing symbols remain visible using stable raw frame addresses.",
    });
  }

  const compatible = !issues.some((issue) => issue.severity === "blocking");
  const sourceKind =
    control.sourceKind === canary.sourceKind ? control.sourceKind : "mixed";

  const ctrlAcc = accumulateCapture(control);
  const canAcc = accumulateCapture(canary);

  const orderedKeys: string[] = [];
  for (const key of ctrlAcc.frames.keys()) orderedKeys.push(key);
  for (const key of canAcc.frames.keys()) {
    if (!ctrlAcc.frames.has(key)) orderedKeys.push(key);
  }

  const exclusiveRows: ProfileFrameComparisonRow[] = [];
  const inclusiveParentRows: ProfileFrameComparisonRow[] = [];

  for (const key of orderedKeys) {
    const c = ctrlAcc.frames.get(key);
    const k = canAcc.frames.get(key);
    const controlExclusive = c?.exclusive ?? 0;
    const canaryExclusive = k?.exclusive ?? 0;
    const controlInclusive = c?.inclusive ?? 0;
    const canaryInclusive = k?.inclusive ?? 0;

    const controlCpuSec = samplesToCpuSeconds(controlExclusive, control.sampleWeightMs);
    const canaryCpuSec = samplesToCpuSeconds(canaryExclusive, canary.sampleWeightMs);
    const deltaCpuSec = roundTo(canaryCpuSec - controlCpuSec, 4);
    const relPct =
      controlCpuSec > 0 ? roundTo(((canaryCpuSec - controlCpuSec) / controlCpuSec) * 100, 2) : null;

    const controlShare =
      ctrlAcc.totalExclusive > 0 ? roundTo((controlExclusive / ctrlAcc.totalExclusive) * 100, 2) : 0;
    const canaryShare =
      canAcc.totalExclusive > 0 ? roundTo((canaryExclusive / canAcc.totalExclusive) * 100, 2) : 0;
    const deltaSharePp = roundTo(canaryShare - controlShare, 2);

    const ctrlPerReq = samplesToMsPerRequest(
      controlExclusive,
      control.sampleWeightMs,
      control.requests,
    );
    const canPerReq = samplesToMsPerRequest(
      canaryExclusive,
      canary.sampleWeightMs,
      canary.requests,
    );
    const deltaPerReq =
      ctrlPerReq !== null && canPerReq !== null ? roundTo(canPerReq - ctrlPerReq, 4) : null;

    const row: ProfileFrameComparisonRow = {
      frameKey: key,
      frameLabel: (k ?? c)!.frameLabel,
      callPath: (k ?? c)!.callPath,
      rawAddress: k?.rawAddress ?? c?.rawAddress,
      unmatchedIn: !c ? "control" : !k ? "canary" : undefined,
      controlExclusiveSamples: controlExclusive,
      canaryExclusiveSamples: canaryExclusive,
      deltaExclusiveSamples: canaryExclusive - controlExclusive,
      controlInclusiveSamples: controlInclusive,
      canaryInclusiveSamples: canaryInclusive,
      controlCpuSeconds: controlCpuSec,
      canaryCpuSeconds: canaryCpuSec,
      deltaCpuSeconds: deltaCpuSec,
      relativeCpuChangePercent: relPct,
      controlMsPerRequest: ctrlPerReq,
      canaryMsPerRequest: canPerReq,
      deltaMsPerRequest: deltaPerReq,
      controlSharePercent: controlShare,
      canarySharePercent: canaryShare,
      deltaSharePercentagePoints: deltaSharePp,
    };

    if (controlExclusive > 0 || canaryExclusive > 0) {
      exclusiveRows.push(row);
    } else {
      inclusiveParentRows.push(row);
    }
  }

  const totalCtrlCpu = samplesToCpuSeconds(ctrlAcc.totalExclusive, control.sampleWeightMs);
  const totalCanCpu = samplesToCpuSeconds(canAcc.totalExclusive, canary.sampleWeightMs);
  const totalDeltaCpu = roundTo(totalCanCpu - totalCtrlCpu, 4);
  const totalRelPct =
    totalCtrlCpu > 0 ? roundTo(((totalCanCpu - totalCtrlCpu) / totalCtrlCpu) * 100, 2) : null;

  const totalCtrlPerReq = samplesToMsPerRequest(
    ctrlAcc.totalExclusive,
    control.sampleWeightMs,
    control.requests,
  );
  const totalCanPerReq = samplesToMsPerRequest(
    canAcc.totalExclusive,
    canary.sampleWeightMs,
    canary.requests,
  );
  const totalDeltaPerReq =
    totalCtrlPerReq !== null && totalCanPerReq !== null
      ? roundTo(totalCanPerReq - totalCtrlPerReq, 4)
      : null;
  const perReqPct =
    totalCtrlPerReq !== null && totalCtrlPerReq > 0 && totalCanPerReq !== null
      ? roundTo(((totalCanPerReq - totalCtrlPerReq) / totalCtrlPerReq) * 100, 2)
      : null;

  return {
    compatible,
    issues,
    control,
    canary,
    sourceKind,
    perRequestAvailable,
    exclusiveRows,
    inclusiveParentRows,
    totals: {
      controlExclusiveSamples: ctrlAcc.totalExclusive,
      canaryExclusiveSamples: canAcc.totalExclusive,
      deltaExclusiveSamples: canAcc.totalExclusive - ctrlAcc.totalExclusive,
      controlCpuSeconds: totalCtrlCpu,
      canaryCpuSeconds: totalCanCpu,
      deltaCpuSeconds: totalDeltaCpu,
      relativeCpuChangePercent: totalRelPct,
      controlMsPerRequest: totalCtrlPerReq,
      canaryMsPerRequest: totalCanPerReq,
      deltaMsPerRequest: totalDeltaPerReq,
      perRequestChangePercent: perReqPct,
    },
  };
}

/**
 * Exact canonical F07 fixture from docs/design/feature-catalogue/fixtures/f07.json:
 * Imported 60s / 1,000-request captures @ 10 ms/sample.
 * Exclusive samples: Parse 200→180, Decode 100→240, Serialize 150→120, Other 50→60.
 * Reconciled totals: 500→600 samples = 5.0→6.0 s CPU = 5.0→6.0 ms/request (+20%).
 * Decode: 1.0→2.4 s (+140%), share 20%→40% (+20 percentage points).
 * Parent frame "Request" is inclusive-only (self=0, inclusive=500→600) and never summed as disjoint.
 */
export function createF07ProfileComparisonFixture(): {
  control: ProfileCaptureInput;
  canary: ProfileCaptureInput;
} {
  return {
    control: {
      id: "imported-control-v2.8.0",
      role: "control",
      label: "Control (v2.8.0)",
      sourceKind: "imported",
      sourceLabel: "Imported capture (control)",
      profileType: "cpu",
      unit: "samples",
      sampleWeightMs: 10,
      captureDurationSeconds: 60,
      requests: 1_000,
      buildId: "checkout-api@v2.8.0",
      symbolStatus: "symbolized",
      stacks: [
        { stack: ["Request", "Parse"], exclusiveSamples: 200 },
        { stack: ["Request", "Decode"], exclusiveSamples: 100 },
        { stack: ["Request", "Serialize"], exclusiveSamples: 150 },
        { stack: ["Request", "Decode", "Other"], exclusiveSamples: 50 },
      ],
    },
    canary: {
      id: "imported-canary-v2.8.1",
      role: "canary",
      label: "Canary (v2.8.1)",
      sourceKind: "imported",
      sourceLabel: "Imported capture (canary)",
      profileType: "cpu",
      unit: "samples",
      sampleWeightMs: 10,
      captureDurationSeconds: 60,
      requests: 1_000,
      buildId: "checkout-api@v2.8.1",
      symbolStatus: "symbolized",
      stacks: [
        { stack: ["Request", "Parse"], exclusiveSamples: 180 },
        { stack: ["Request", "Decode"], exclusiveSamples: 240 },
        { stack: ["Request", "Serialize"], exclusiveSamples: 120 },
        { stack: ["Request", "Decode", "Other"], exclusiveSamples: 60 },
      ],
    },
  };
}
