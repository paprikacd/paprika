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

import type { ProfileCaptureInput } from "./profile-comparison";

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
