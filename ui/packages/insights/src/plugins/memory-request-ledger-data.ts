import type { QueryResult, Widget } from "../schema";
import type { WidgetInputIssue } from "../widget-registry";
import { validTimestamp } from "../widget-context";
import { isKubernetesSignal, KUBERNETES_SIGNALS, type KubernetesSignal } from "./kubernetes-queries";

type Series = NonNullable<QueryResult["series"]>[number];
type Config = Widget["config"];

export const MEMORY_REQUEST_STATES = [
  "above_request",
  "within_request",
  "observed_zero",
  "request_absent",
  "zero_request",
  "usage_unavailable",
] as const;

export type MemoryRequestState = (typeof MEMORY_REQUEST_STATES)[number];

export type MemoryLedgerSort = "ratio_desc" | "used_desc" | "request_desc" | "pod_asc";

export const MEMORY_REQUEST_STATE_LABELS: Record<MemoryRequestState, string> = {
  above_request: "Above request",
  within_request: "Within request",
  observed_zero: "Observed zero",
  request_absent: "Request absent",
  zero_request: "Zero request",
  usage_unavailable: "Usage unavailable",
};

export const MEMORY_REQUEST_LIMIT_SHORT_NOTICE = "Request is not a memory limit";

export const MEMORY_REQUEST_LIMIT_NOTICE =
  "A memory request is a scheduling reservation, not a memory limit. Usage above 100% of request alone is not an out-of-memory verdict.";

const UNAVAILABLE_STATE_ORDER: Record<MemoryRequestState, number> = {
  above_request: 0,
  within_request: 1,
  observed_zero: 2,
  request_absent: 3,
  zero_request: 4,
  usage_unavailable: 5,
};

const BYTES_PER_MIB = 1024 * 1024;
const DEFAULT_SCALE_MAX_PERCENT = 500;
const MEMORY_SIGNALS = new Set<KubernetesSignal>(["memory-usage", "memory-request", "memory-limit"]);

export interface MemoryHistoryPoint {
  timestamp: number;
  usedMiB: number | null;
  requestMiB: number | null;
}

export interface MemoryHistoryGap {
  startMs: number;
  endMs: number;
}

export interface MemoryRequestLedgerRow {
  /** Stable pod identity: namespace/pod when namespace is present, else pod. */
  id: string;
  /** Full Kubernetes pod name, never truncated in data. */
  pod: string;
  namespace: string | null;
  node: string | null;
  usedMiB: number | null;
  requestMiB: number | null;
  limitMiB: number | null;
  /** (usedMiB / requestMiB) * 100 when usedMiB >= 0 and requestMiB > 0; otherwise null. */
  ratioPercent: number | null;
  state: MemoryRequestState;
  stateLabel: string;
  lastObservedMs: number | null;
  history: MemoryHistoryPoint[];
  gaps: MemoryHistoryGap[];
}

export interface MemoryRequestLedgerModel {
  rows: MemoryRequestLedgerRow[];
  validRows: MemoryRequestLedgerRow[];
  unavailableRows: MemoryRequestLedgerRow[];
  totalPods: number;
  aboveRequestCount: number;
  unavailableRatioCount: number;
  /** Linear shared scale upper bound (always >= 100 and >= max observed valid ratio). */
  scaleMaxPercent: number;
  referencePercent: 100;
  /** Position of the 100% reference line as a percentage of track width (e.g. 20 for 0-500%). */
  referencePositionPercent: number;
  ticks: number[];
  rangeStartMs: number | null;
  rangeEndMs: number | null;
  excludedAggregates: number;
}

function nonNegativeFinite(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : null;
}

/**
 * Convert a compatible memory measurement to binary MiB.
 * Rejects non-memory units (such as cores, ms, %) rather than computing invalid ratios.
 */
export function toMiB(value: number, unit?: string): { mib: number | null; error?: string } {
  if (!Number.isFinite(value) || value < 0) {
    return { mib: null, error: "Memory values must be finite and non-negative." };
  }
  const normalized = (unit ?? "").trim();
  switch (normalized) {
    case "":
    case "B":
    case "b":
    case "byte":
    case "bytes":
    case "decbytes":
      return { mib: value / BYTES_PER_MIB };
    case "KiB":
    case "kib":
      return { mib: value / 1024 };
    case "MiB":
    case "mib":
      return { mib: value };
    case "GiB":
    case "gib":
      return { mib: value * 1024 };
    case "TiB":
    case "tib":
      return { mib: value * 1024 * 1024 };
    case "KB":
    case "kB":
      return { mib: (value * 1_000) / BYTES_PER_MIB };
    case "MB":
      return { mib: (value * 1_000_000) / BYTES_PER_MIB };
    case "GB":
      return { mib: (value * 1_000_000_000) / BYTES_PER_MIB };
    case "TB":
      return { mib: (value * 1_000_000_000_000) / BYTES_PER_MIB };
    default:
      return { mib: null, error: `Unit "${normalized}" is not compatible with MiB memory comparison.` };
  }
}

function medianPositiveStep(sortedTimes: number[]): number {
  const diffs: number[] = [];
  for (let i = 1; i < sortedTimes.length; i++) {
    const d = sortedTimes[i] - sortedTimes[i - 1];
    if (d > 0) diffs.push(d);
  }
  if (!diffs.length) return 0;
  diffs.sort((a, b) => a - b);
  return diffs[Math.floor(diffs.length / 2)];
}

function latestPoint(series: Series): { timestamp: number; value: number | null } | null {
  let best: { timestamp: number; value: number | null } | null = null;
  for (const pt of series.points) {
    if (!validTimestamp(pt.timestamp)) continue;
    if (!best || pt.timestamp >= best.timestamp) {
      best = { timestamp: pt.timestamp, value: pt.value };
    }
  }
  return best;
}

function computeScaleTicks(scaleMaxPercent: number): number[] {
  if (scaleMaxPercent === 500) return [0, 100, 250, 500];
  if (scaleMaxPercent <= 150) return [0, 50, 100, scaleMaxPercent].filter((v, i, a) => a.indexOf(v) === i);
  const mid = Math.round(scaleMaxPercent / 2);
  const ticks = [0, 100, mid, scaleMaxPercent].filter((v, i, a) => v <= scaleMaxPercent && a.indexOf(v) === i);
  return ticks.sort((a, b) => a - b);
}

function detectHistoryGaps(points: MemoryHistoryPoint[], stepMs: number): MemoryHistoryGap[] {
  if (points.length < 2) return [];
  const gaps: MemoryHistoryGap[] = [];
  let nullRunStart: number | null = null;
  let lastValidMs: number | null = null;
  for (let i = 0; i < points.length; i++) {
    const pt = points[i];
    if (pt.usedMiB === null) {
      if (nullRunStart === null) nullRunStart = pt.timestamp;
    } else {
      if (nullRunStart !== null) {
        gaps.push({ startMs: nullRunStart, endMs: points[i - 1].timestamp });
        nullRunStart = null;
      } else if (lastValidMs !== null && stepMs > 0 && pt.timestamp - lastValidMs > stepMs * 1.5) {
        gaps.push({ startMs: lastValidMs + stepMs, endMs: pt.timestamp - stepMs });
      }
      lastValidMs = pt.timestamp;
    }
  }
  if (nullRunStart !== null) {
    gaps.push({ startMs: nullRunStart, endMs: points[points.length - 1].timestamp });
  }
  return gaps;
}

function formatMiBCount(value: number): string {
  if (Math.abs(value - Math.round(value)) < 0.05) return String(Math.round(value));
  return value.toFixed(1);
}

export function formatMemoryMiB(value: number | null, emptyLabel: string): string {
  if (value === null) return emptyLabel;
  return formatMiBCount(value);
}

export function formatRatioPercent(ratioPercent: number | null): string {
  if (ratioPercent === null) return "—";
  return `${ratioPercent.toFixed(1)}%`;
}

export function sortMemoryLedgerRows(rows: readonly MemoryRequestLedgerRow[], sort: MemoryLedgerSort): MemoryRequestLedgerRow[] {
  const copy = [...rows];
  copy.sort((a, b) => {
    switch (sort) {
      case "ratio_desc": {
        if (a.ratioPercent !== null && b.ratioPercent !== null) {
          if (a.ratioPercent !== b.ratioPercent) return b.ratioPercent - a.ratioPercent;
          if ((a.usedMiB ?? -1) !== (b.usedMiB ?? -1)) return (b.usedMiB ?? -1) - (a.usedMiB ?? -1);
          return a.pod.localeCompare(b.pod);
        }
        if (a.ratioPercent !== null) return -1;
        if (b.ratioPercent !== null) return 1;
        const orderDiff = UNAVAILABLE_STATE_ORDER[a.state] - UNAVAILABLE_STATE_ORDER[b.state];
        return orderDiff !== 0 ? orderDiff : a.pod.localeCompare(b.pod);
      }
      case "used_desc": {
        if (a.usedMiB !== null && b.usedMiB !== null && a.usedMiB !== b.usedMiB) return b.usedMiB - a.usedMiB;
        if (a.usedMiB !== null && b.usedMiB === null) return -1;
        if (a.usedMiB === null && b.usedMiB !== null) return 1;
        return a.pod.localeCompare(b.pod);
      }
      case "request_desc": {
        if (a.requestMiB !== null && b.requestMiB !== null && a.requestMiB !== b.requestMiB) return b.requestMiB - a.requestMiB;
        if (a.requestMiB !== null && b.requestMiB === null) return -1;
        if (a.requestMiB === null && b.requestMiB !== null) return 1;
        return a.pod.localeCompare(b.pod);
      }
      case "pod_asc":
        return a.pod.localeCompare(b.pod);
    }
  });
  return copy;
}

/**
 * Pure pod-grain memory request comparison adapter (Study 07 / #261).
 * Never mixes pod and workload aggregates, rejects incompatible units, preserves full pod identity,
 * and distinguishes observed zero, request absent, explicit zero request, and usage unavailable.
 */
export function memoryRequestLedger(
  result: QueryResult,
  config?: Config,
  fallbackUnit?: string,
): { model: MemoryRequestLedgerModel; issues: WidgetInputIssue[] } {
  const issues: WidgetInputIssue[] = [];
  const rawScaleMax = typeof config?.scaleMaxPercent === "number" && Number.isFinite(config.scaleMaxPercent)
    ? Math.max(100, Math.min(2000, config.scaleMaxPercent))
    : DEFAULT_SCALE_MAX_PERCENT;

  const seriesList = result.series ?? [];
  interface PodBucket {
    id: string;
    pod: string;
    namespace: string | null;
    node: string | null;
    usageSeries?: Series;
    usageUnit: string;
    requestSeries?: Series;
    requestUnit: string;
    limitSeries?: Series;
    limitUnit: string;
  }

  const pods = new Map<string, PodBucket>();
  const allTimestamps = new Set<number>();
  let excludedAggregates = 0;

  for (const series of seriesList) {
    const signal = series.labels?.signal;
    if (!signal) {
      issues.push({ message: "Each series needs a signal label such as memory-usage or memory-request." });
      continue;
    }
    if (!isKubernetesSignal(signal) || !(KUBERNETES_SIGNALS[signal].families as readonly string[]).includes("bars")) {
      issues.push({ message: `Signal "${signal}" is not used by this widget.` });
      continue;
    }
    // Shared Kubernetes bar queries include CPU signals alongside memory signals; ignore CPU here cleanly.
    if (!MEMORY_SIGNALS.has(signal)) continue;

    const pod = series.labels?.pod?.trim() ?? "";
    if (!pod) {
      excludedAggregates++;
      issues.push({
        message: `Series ${signal} has no pod label; memory request comparison is pod-grain only and does not mix workload aggregates.`,
      });
      continue;
    }

    const namespace = series.labels?.namespace?.trim() || null;
    const node = series.labels?.node?.trim() || null;
    const id = namespace ? `${namespace}/${pod}` : pod;

    const unit = series.labels?.unit ?? fallbackUnit ?? "B";
    for (const pt of series.points) {
      if (validTimestamp(pt.timestamp)) allTimestamps.add(pt.timestamp);
      if (pt.value !== null && nonNegativeFinite(pt.value) === null) {
        issues.push({ message: `Signal ${signal} for ${id} has a negative or non-finite value.` });
      }
    }

    let bucket = pods.get(id);
    if (!bucket) {
      bucket = { id, pod, namespace, node, usageUnit: "B", requestUnit: "B", limitUnit: "B" };
      pods.set(id, bucket);
    } else if (!bucket.node && node) {
      bucket.node = node;
    }

    if (signal === "memory-usage") {
      if (bucket.usageSeries) {
        issues.push({ message: `Duplicate memory-usage series for ${id}.` });
      } else {
        bucket.usageSeries = series;
        bucket.usageUnit = unit;
      }
    } else if (signal === "memory-request") {
      if (bucket.requestSeries) {
        issues.push({ message: `Duplicate memory-request series for ${id}.` });
      } else {
        bucket.requestSeries = series;
        bucket.requestUnit = unit;
      }
    } else if (signal === "memory-limit") {
      if (bucket.limitSeries) {
        issues.push({ message: `Duplicate memory-limit series for ${id}.` });
      } else {
        bucket.limitSeries = series;
        bucket.limitUnit = unit;
      }
    }
  }

  const sortedAllTimes = [...allTimestamps].sort((a, b) => a - b);
  const stepMs = medianPositiveStep(sortedAllTimes);
  const rangeStartMs = sortedAllTimes.length ? sortedAllTimes[0] : null;
  const rangeEndMs = sortedAllTimes.length ? sortedAllTimes[sortedAllTimes.length - 1] : null;

  const convertLatest = (
    series: Series | undefined,
    unit: string,
    signalName: string,
    podId: string,
    staleCutoffMs: number | null,
  ): { mib: number | null; timestamp: number | null } => {
    if (!series) return { mib: null, timestamp: null };
    const latest = latestPoint(series);
    if (!latest) return { mib: null, timestamp: null };
    if (staleCutoffMs !== null && latest.timestamp < staleCutoffMs) {
      return { mib: null, timestamp: latest.timestamp };
    }
    if (latest.value === null) return { mib: null, timestamp: latest.timestamp };
    const clean = nonNegativeFinite(latest.value);
    if (clean === null) return { mib: null, timestamp: latest.timestamp };
    const converted = toMiB(clean, unit);
    if (converted.mib === null) {
      issues.push({ message: `${signalName} for ${podId}: ${converted.error}` });
      return { mib: null, timestamp: latest.timestamp };
    }
    return { mib: converted.mib, timestamp: latest.timestamp };
  };

  const staleCutoffMs = rangeEndMs !== null && stepMs > 0 ? rangeEndMs - stepMs : null;
  const rawRows: MemoryRequestLedgerRow[] = [];

  for (const bucket of pods.values()) {
    const usage = convertLatest(bucket.usageSeries, bucket.usageUnit, "memory-usage", bucket.id, staleCutoffMs);
    const request = convertLatest(bucket.requestSeries, bucket.requestUnit, "memory-request", bucket.id, null);
    const limit = convertLatest(bucket.limitSeries, bucket.limitUnit, "memory-limit", bucket.id, null);

    let state: MemoryRequestState;
    let ratioPercent: number | null = null;
    if (usage.mib === null) {
      state = "usage_unavailable";
    } else if (request.mib === null) {
      state = "request_absent";
    } else if (request.mib === 0) {
      state = "zero_request";
    } else {
      ratioPercent = (usage.mib / request.mib) * 100;
      if (usage.mib === 0) {
        state = "observed_zero";
      } else if (ratioPercent > 100) {
        state = "above_request";
      } else {
        state = "within_request";
      }
    }

    // Build per-pod history series (breaking across missing or null usage observations).
    const usageByTime = new Map<number, number | null>();
    const requestByTime = new Map<number, number | null>();
    const podTimes = new Set<number>();

    if (bucket.usageSeries) {
      for (const pt of bucket.usageSeries.points) {
        if (!validTimestamp(pt.timestamp)) continue;
        podTimes.add(pt.timestamp);
        if (pt.value === null) {
          usageByTime.set(pt.timestamp, null);
        } else {
          const clean = nonNegativeFinite(pt.value);
          const conv = clean !== null ? toMiB(clean, bucket.usageUnit) : { mib: null };
          usageByTime.set(pt.timestamp, conv.mib);
        }
      }
    }
    if (bucket.requestSeries) {
      for (const pt of bucket.requestSeries.points) {
        if (!validTimestamp(pt.timestamp)) continue;
        podTimes.add(pt.timestamp);
        if (pt.value === null) {
          requestByTime.set(pt.timestamp, null);
        } else {
          const clean = nonNegativeFinite(pt.value);
          const conv = clean !== null ? toMiB(clean, bucket.requestUnit) : { mib: null };
          requestByTime.set(pt.timestamp, conv.mib);
        }
      }
    }

    const sortedPodTimes = [...podTimes].sort((a, b) => a - b);
    const podStep = medianPositiveStep(sortedPodTimes) || stepMs;
    const history: MemoryHistoryPoint[] = sortedPodTimes.map(timestamp => ({
      timestamp,
      usedMiB: usageByTime.has(timestamp) ? (usageByTime.get(timestamp) ?? null) : null,
      requestMiB: requestByTime.has(timestamp) ? (requestByTime.get(timestamp) ?? null) : request.mib,
    }));
    const gaps = detectHistoryGaps(history, podStep);

    const lastObservedMs =
      usage.timestamp !== null && request.timestamp !== null
        ? Math.max(usage.timestamp, request.timestamp)
        : (usage.timestamp ?? request.timestamp ?? limit.timestamp);

    rawRows.push({
      id: bucket.id,
      pod: bucket.pod,
      namespace: bucket.namespace,
      node: bucket.node,
      usedMiB: usage.mib,
      requestMiB: request.mib,
      limitMiB: limit.mib,
      ratioPercent,
      state,
      stateLabel: MEMORY_REQUEST_STATE_LABELS[state],
      lastObservedMs,
      history,
      gaps,
    });
  }

  const ordered = sortMemoryLedgerRows(rawRows, "ratio_desc");
  const validRows = ordered.filter(row => row.ratioPercent !== null);
  const unavailableRows = ordered.filter(row => row.ratioPercent === null);

  let scaleMaxPercent = rawScaleMax;
  for (const row of validRows) {
    if (row.ratioPercent !== null && row.ratioPercent > scaleMaxPercent) {
      scaleMaxPercent = Math.ceil(row.ratioPercent / 100) * 100;
    }
  }

  return {
    model: {
      rows: ordered,
      validRows,
      unavailableRows,
      totalPods: ordered.length,
      aboveRequestCount: validRows.filter(r => r.state === "above_request").length,
      unavailableRatioCount: unavailableRows.length,
      scaleMaxPercent,
      referencePercent: 100,
      referencePositionPercent: (100 / scaleMaxPercent) * 100,
      ticks: computeScaleTicks(scaleMaxPercent),
      rangeStartMs,
      rangeEndMs,
      excludedAggregates,
    },
    issues,
  };
}
