/**
 * Host-owned cancellable live profile source contract for #224 (F07 live).
 *
 * Guarantees:
 * - No chart renderer ever performs private network calls; all fetches go through
 *   an explicit authorized host fetcher with AbortSignal.
 * - Superseded or cancelled queries cannot overwrite a newer selection.
 * - On live provider failure, any prior scoped result is preserved and explicitly
 *   marked stale_error — never silently substituted with imported fixture data.
 * - Live sources and imported fixtures remain strictly distinguished.
 */

import type { InsightsClient } from "./client";
import type {
  ProfileCaptureInput,
  ProfileStackEntry,
  ProfileSymbolStatus,
  ProfileType,
  ProfileUnit,
} from "./profile-comparison";
import type { RecordFrame } from "./schema";

export interface LiveProfilePairRequest {
  providerId: string;
  service: string;
  environment: string;
  controlSelector: string;
  canarySelector: string;
  rangeStartIso: string;
  rangeEndIso: string;
  maxNodes?: number;
}

export interface LiveProfilePairResponse {
  control: ProfileCaptureInput;
  canary: ProfileCaptureInput;
}

export type LiveProfileFetcher = (
  request: LiveProfilePairRequest,
  signal: AbortSignal,
) => Promise<LiveProfilePairResponse>;

export type LiveSourceState =
  | { status: "idle"; pair: null; error: null; requestKey: null }
  | { status: "loading"; pair: LiveProfilePairResponse | null; error: null; requestKey: string }
  | { status: "ready"; pair: LiveProfilePairResponse; error: null; requestKey: string }
  | { status: "stale_error"; pair: LiveProfilePairResponse; error: string; requestKey: string }
  | { status: "unavailable"; pair: null; error: string; requestKey: string };

export function profileRequestKey(req: LiveProfilePairRequest): string {
  return JSON.stringify([
    req.providerId,
    req.service,
    req.environment,
    req.controlSelector,
    req.canarySelector,
    req.rangeStartIso,
    req.rangeEndIso,
    req.maxNodes ?? 1024,
  ]);
}

function asProfileType(raw: string): ProfileType {
  switch (raw) {
    case "alloc_space":
    case "alloc_objects":
    case "inuse_space":
    case "goroutines":
      return raw;
    default:
      return "cpu";
  }
}

function asProfileUnit(raw: string): ProfileUnit {
  switch (raw) {
    case "nanoseconds":
    case "milliseconds":
    case "bytes":
    case "objects":
      return raw;
    default:
      return "samples";
  }
}

function asSymbolStatus(raw: string): ProfileSymbolStatus {
  if (raw === "partial_symbols" || raw === "raw_addresses") return raw;
  return "symbolized";
}

/**
 * Decodes a bounded RecordFrame returned by the Observability Gateway Pyroscope
 * connector into a ProfileCaptureInput suitable for differential comparison.
 */
export function decodePyroscopeRecordFrame(
  frame: RecordFrame,
  meta: {
    id: string;
    role: "control" | "canary";
    label: string;
    sourceLabel: string;
    durationSeconds: number;
  },
): ProfileCaptureInput {
  const colIndex = new Map<string, number>();
  frame.columns.forEach((col, index) => colIndex.set(col.key, index));

  const strAt = (row: (string | number | boolean | null)[], key: string): string => {
    const idx = colIndex.get(key);
    if (idx === undefined) return "";
    const cell = row[idx];
    return typeof cell === "string" ? cell : "";
  };
  const numAt = (row: (string | number | boolean | null)[], key: string): number => {
    const idx = colIndex.get(key);
    if (idx === undefined) return 0;
    const cell = row[idx];
    return typeof cell === "number" && Number.isFinite(cell) ? cell : 0;
  };
  const boolAt = (row: (string | number | boolean | null)[], key: string): boolean => {
    const idx = colIndex.get(key);
    if (idx === undefined) return false;
    return row[idx] === true;
  };

  let profileType: ProfileType = "cpu";
  let unit: ProfileUnit = "samples";
  let sampleRateHz = 100;
  let buildId: string | undefined;
  let symbolStatus: ProfileSymbolStatus = "symbolized";
  let partial = Boolean(frame.truncated);
  let captureDurationSeconds = Math.max(1, meta.durationSeconds);

  const stacks: ProfileStackEntry[] = [];
  for (let i = 0; i < frame.rows.length; i++) {
    const row = frame.rows[i];
    if (i === 0) {
      const pt = strAt(row, "profile_type");
      if (pt) profileType = asProfileType(pt);
      const u = strAt(row, "unit");
      if (u) unit = asProfileUnit(u);
      const rate = numAt(row, "sample_rate_hz");
      if (rate > 0) sampleRateHz = rate;
      const b = strAt(row, "build_id");
      if (b) buildId = b;
      const sym = strAt(row, "symbol_status");
      if (sym) symbolStatus = asSymbolStatus(sym);
      const dur = numAt(row, "duration_seconds");
      if (dur > 0) captureDurationSeconds = dur;
    }
    if (boolAt(row, "partial")) partial = true;
    const callPath = strAt(row, "call_path");
    const exclusiveSamples = numAt(row, "exclusive_samples");
    if (!callPath || exclusiveSamples <= 0) continue;
    const rawAddress = strAt(row, "raw_address");
    stacks.push({
      stack: callPath.split(";").filter(Boolean),
      exclusiveSamples,
      ...(rawAddress ? { rawAddress } : {}),
    });
  }

  return {
    id: meta.id,
    role: meta.role,
    label: meta.label,
    sourceKind: "live",
    sourceLabel: meta.sourceLabel,
    profileType,
    unit,
    sampleWeightMs: sampleRateHz > 0 ? 1000 / sampleRateHz : 10,
    captureDurationSeconds,
    ...(buildId ? { buildId } : {}),
    symbolStatus,
    partial,
    ...(partial ? { partialReason: "Profile capture was truncated to bounded node limit." } : {}),
    stacks,
  };
}

/**
 * Builds an authorized LiveProfileFetcher backed by an Observability Gateway
 * Pyroscope provider queried through InsightsClient.query(kind: "records").
 */
export function createGatewayProfileFetcher(client: Pick<InsightsClient, "query">): LiveProfileFetcher {
  return async (request, signal) => {
    const startSec = Math.floor(Date.parse(request.rangeStartIso) / 1000);
    const endSec = Math.floor(Date.parse(request.rangeEndIso) / 1000);
    if (!Number.isFinite(startSec) || !Number.isFinite(endSec) || endSec <= startSec) {
      throw new Error("A valid start and end time range is required for live profile queries.");
    }
    const durationSeconds = endSec - startSec;
    const [controlResult, canaryResult] = await Promise.all([
      client.query(
        {
          providerId: request.providerId,
          kind: "records",
          query: request.controlSelector,
          start: startSec,
          end: endSec,
          step: 1,
        },
        signal,
      ),
      client.query(
        {
          providerId: request.providerId,
          kind: "records",
          query: request.canarySelector,
          start: startSec,
          end: endSec,
          step: 1,
        },
        signal,
      ),
    ]);
    if (!controlResult.records || !canaryResult.records) {
      throw new Error("Pyroscope provider did not return profile records.");
    }
    const sourceLabel = `Pyroscope (${request.providerId})`;
    return {
      control: decodePyroscopeRecordFrame(controlResult.records, {
        id: `${request.providerId}:control`,
        role: "control",
        label: `Control · ${request.service}`,
        sourceLabel,
        durationSeconds,
      }),
      canary: decodePyroscopeRecordFrame(canaryResult.records, {
        id: `${request.providerId}:canary`,
        role: "canary",
        label: `Canary · ${request.service}`,
        sourceLabel,
        durationSeconds,
      }),
    };
  };
}
