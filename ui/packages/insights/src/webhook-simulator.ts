import {
  normalizeStoredEvent,
  validateStoredEventDraft,
  type StoredEvent,
  type StoredEventDraft,
  type WorkspaceEventCategory,
  type WorkspaceEventSeverity,
} from "./workspace-events"

export const WEBHOOK_MAX_BODY_BYTES = 32 * 1024
export const WEBHOOK_MAX_BATCH_EVENTS = 50
export const WEBHOOK_REPLAY_WINDOW_SECONDS = 300

export type WebhookSimulationMode =
  | "valid"
  | "invalid_signature"
  | "expired_timestamp"
  | "duplicate_delivery"

export interface WebhookTestPreset {
  id: string
  label: string
  description: string
  buildBody: (dashboardId: string, nowMs?: number) => string
}

export interface SignedWebhookHeaders {
  "Content-Type": "application/json"
  "X-Paprika-Timestamp": string
  "X-Paprika-Signature-256": string
  "X-Paprika-Delivery": string
}

export interface WebhookSimulationResponse {
  status: number
  statusText: string
  ok: boolean
  durationMs: number
  bodyBytes: number
  headers: SignedWebhookHeaders
  acceptedEvents: StoredEvent[]
  deduplicatedCount: number
  responseBody: Record<string, unknown>
}

export function buildWebhookTestPresets(): WebhookTestPreset[] {
  return [
    {
      id: "deploy",
      label: "Deploy rollout",
      description: "Point deployment marker for checkout v2.19.0",
      buildBody: (dashboardId, nowMs = Date.now()) =>
        JSON.stringify(
          {
            title: "Deploy checkout v2.19.0",
            category: "deployment",
            severity: "info",
            timestamp: new Date(nowMs - 4 * 60_000).toISOString(),
            service: "checkout",
            dashboardId: dashboardId || undefined,
            tags: ["deploy", "canary", "prod"],
            description: "Rolling update pushed via CI/CD webhook.",
          },
          null,
          2,
        ),
    },
    {
      id: "incident",
      label: "Incident window",
      description: "Time-range critical incident band across charts",
      buildBody: (dashboardId, nowMs = Date.now()) =>
        JSON.stringify(
          {
            title: "Elevated 5xx spike in us-east",
            category: "incident",
            severity: "critical",
            timestamp: new Date(nowMs - 16 * 60_000).toISOString(),
            endTimestamp: new Date(nowMs - 8 * 60_000).toISOString(),
            service: "api-gateway",
            dashboardId: dashboardId || undefined,
            tags: ["incident", "sev1", "us-east"],
            description: "Upstream TLS handshake retries spiked during failover.",
          },
          null,
          2,
        ),
    },
    {
      id: "maintenance",
      label: "DB failover",
      description: "Scheduled maintenance range event for PostgreSQL",
      buildBody: (dashboardId, nowMs = Date.now()) =>
        JSON.stringify(
          {
            title: "PostgreSQL primary minor upgrade",
            category: "maintenance",
            severity: "warning",
            timestamp: new Date(nowMs - 22 * 60_000).toISOString(),
            endTimestamp: new Date(nowMs - 18 * 60_000).toISOString(),
            service: "postgres-primary",
            dashboardId: dashboardId || undefined,
            tags: ["database", "maintenance"],
            description: "Zero-downtime blue/green failover completed.",
          },
          null,
          2,
        ),
    },
    {
      id: "batch",
      label: "Batch (3 events)",
      description: "Multi-event batch ingestion envelope",
      buildBody: (dashboardId, nowMs = Date.now()) =>
        JSON.stringify(
          {
            events: [
              {
                title: "Canary 10% traffic shift",
                category: "release",
                severity: "info",
                timestamp: new Date(nowMs - 14 * 60_000).toISOString(),
                service: "checkout",
                dashboardId: dashboardId || undefined,
                tags: ["canary", "10pct"],
              },
              {
                title: "Canary 50% traffic shift",
                category: "release",
                severity: "info",
                timestamp: new Date(nowMs - 9 * 60_000).toISOString(),
                service: "checkout",
                dashboardId: dashboardId || undefined,
                tags: ["canary", "50pct"],
              },
              {
                title: "Full rollout promoted",
                category: "deployment",
                severity: "info",
                timestamp: new Date(nowMs - 3 * 60_000).toISOString(),
                service: "checkout",
                dashboardId: dashboardId || undefined,
                tags: ["rollout", "complete"],
              },
            ],
          },
          null,
          2,
        ),
    },
  ]
}

function bytesToHex(bytes: Uint8Array): string {
  let out = ""
  for (let i = 0; i < bytes.length; i++) {
    out += bytes[i].toString(16).padStart(2, "0")
  }
  return out
}

/**
 * Computes HMAC-SHA256("<unix_ts>.<raw_body>", secret) matching the Go server's
 * SignEventsWebhookPayload implementation in internal/insights/events.go.
 */
export async function signWebhookPayload(
  secret: string,
  timestampSec: number,
  rawBody: string,
): Promise<string> {
  const message = `${timestampSec}.${rawBody}`
  const encoder = new TextEncoder()
  const subtle = typeof globalThis !== "undefined" ? globalThis.crypto?.subtle : undefined

  if (subtle) {
    const key = await subtle.importKey(
      "raw",
      encoder.encode(secret),
      { name: "HMAC", hash: "SHA-256" },
      false,
      ["sign"],
    )
    const sigBuffer = await subtle.sign("HMAC", key, encoder.encode(message))
    return `sha256=${bytesToHex(new Uint8Array(sigBuffer))}`
  }

  // Deterministic non-crypto fallback only when Web Crypto is unavailable in bare test environments.
  let h1 = 0x811c9dc5
  let h2 = 0x9e3779b9
  const combined = `${secret}|${message}`
  for (let i = 0; i < combined.length; i++) {
    const c = combined.charCodeAt(i)
    h1 = Math.imul(h1 ^ c, 0x01000193) >>> 0
    h2 = Math.imul(h2 ^ (c + i), 0x85ebca6b) >>> 0
  }
  const chunk = `${h1.toString(16).padStart(8, "0")}${h2.toString(16).padStart(8, "0")}`
  return `sha256=${chunk.repeat(4)}`
}

export function constantTimeEqual(a: string, b: string): boolean {
  if (a.length !== b.length) return false
  let diff = 0
  for (let i = 0; i < a.length; i++) {
    diff |= a.charCodeAt(i) ^ b.charCodeAt(i)
  }
  return diff === 0
}

const ALLOWED_KEYS = new Set([
  "id",
  "title",
  "description",
  "category",
  "severity",
  "timestamp",
  "endTimestamp",
  "tags",
  "dashboardId",
  "service",
  "author",
])

function validateRawEventObject(
  raw: unknown,
  fallbackTimestamp: string,
): { draft?: StoredEventDraft; error?: string } {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
    return { error: "Each event payload must be a JSON object." }
  }
  const obj = raw as Record<string, unknown>
  for (const key of Object.keys(obj)) {
    if (!ALLOWED_KEYS.has(key)) {
      return { error: `Unknown field "${key}" rejected by strict schema validator.` }
    }
  }
  const draft: StoredEventDraft = {
    id: typeof obj.id === "string" ? obj.id : undefined,
    title: typeof obj.title === "string" ? obj.title : "",
    description: typeof obj.description === "string" ? obj.description : undefined,
    category: (typeof obj.category === "string" ? obj.category : "deployment") as WorkspaceEventCategory,
    severity: (typeof obj.severity === "string" ? obj.severity : "info") as WorkspaceEventSeverity,
    timestamp: typeof obj.timestamp === "string" && obj.timestamp.trim() ? obj.timestamp : fallbackTimestamp,
    endTimestamp: typeof obj.endTimestamp === "string" ? obj.endTimestamp : undefined,
    tags: Array.isArray(obj.tags) ? obj.tags.map(String) : [],
    dashboardId: typeof obj.dashboardId === "string" ? obj.dashboardId : undefined,
    service: typeof obj.service === "string" ? obj.service : undefined,
    author: typeof obj.author === "string" ? obj.author : "webhook-simulator",
    source: "webhook",
  }
  const invalid = validateStoredEventDraft(draft)
  if (invalid) return { error: invalid }
  return { draft }
}

/**
 * Verifies a signed webhook request using the exact same contract as Go's
 * POST /api/events/ingest handler: 32 KiB limit, ±5m timestamp replay window,
 * constant-time HMAC-SHA256 verification, strict JSON schema, and X-Paprika-Delivery deduplication.
 */
export async function verifySimulatedWebhookRequest(params: {
  rawBody: string
  serverSecret: string
  mode: WebhookSimulationMode
  deliveryId: string
  seenDeliveryIds: ReadonlySet<string>
  nowMs?: number
}): Promise<WebhookSimulationResponse> {
  const started = typeof performance !== "undefined" ? performance.now() : 0
  const nowMs = params.nowMs ?? Date.now()
  const nowSec = Math.floor(nowMs / 1000)
  const sentTimestampSec = params.mode === "expired_timestamp" ? nowSec - 600 : nowSec
  const bodyBytes = new TextEncoder().encode(params.rawBody).byteLength

  const expectedSig = await signWebhookPayload(params.serverSecret, sentTimestampSec, params.rawBody)
  const sentSig =
    params.mode === "invalid_signature"
      ? `sha256=${"0".repeat(64)}`
      : expectedSig

  const headers: SignedWebhookHeaders = {
    "Content-Type": "application/json",
    "X-Paprika-Timestamp": String(sentTimestampSec),
    "X-Paprika-Signature-256": sentSig,
    "X-Paprika-Delivery": params.deliveryId,
  }

  const finish = (
    status: number,
    statusText: string,
    responseBody: Record<string, unknown>,
    acceptedEvents: StoredEvent[] = [],
    deduplicatedCount = 0,
  ): WebhookSimulationResponse => {
    const elapsed = typeof performance !== "undefined" ? performance.now() - started : 4
    return {
      status,
      statusText,
      ok: status >= 200 && status < 300,
      durationMs: Math.max(2, Math.round(elapsed + 6)),
      bodyBytes,
      headers,
      acceptedEvents,
      deduplicatedCount,
      responseBody,
    }
  }

  if (!params.serverSecret.trim()) {
    return finish(503, "Service Unavailable", {
      error: "PAPRIKA_EVENTS_WEBHOOK_SECRET is not configured on the server.",
    })
  }

  if (bodyBytes > WEBHOOK_MAX_BODY_BYTES) {
    return finish(413, "Payload Too Large", {
      error: `Request body (${bodyBytes} bytes) exceeds ${WEBHOOK_MAX_BODY_BYTES} byte limit.`,
    })
  }

  if (Math.abs(nowSec - sentTimestampSec) > WEBHOOK_REPLAY_WINDOW_SECONDS) {
    return finish(401, "Unauthorized", {
      error: `X-Paprika-Timestamp drift (${nowSec - sentTimestampSec}s) exceeds ±${WEBHOOK_REPLAY_WINDOW_SECONDS}s replay window.`,
    })
  }

  if (!constantTimeEqual(sentSig, expectedSig)) {
    return finish(401, "Unauthorized", {
      error: "X-Paprika-Signature-256 HMAC-SHA256 verification failed.",
    })
  }

  let parsed: unknown
  try {
    parsed = JSON.parse(params.rawBody)
  } catch {
    return finish(400, "Bad Request", { error: "Invalid JSON payload." })
  }

  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    return finish(400, "Bad Request", { error: "Body must be an event object or {\"events\":[...]}." })
  }

  const fallbackIso = new Date(nowMs).toISOString()
  const rawItems: unknown[] =
    "events" in (parsed as Record<string, unknown>) && Array.isArray((parsed as Record<string, unknown>).events)
      ? ((parsed as Record<string, unknown>).events as unknown[])
      : [parsed]

  if (rawItems.length === 0) {
    return finish(400, "Bad Request", { error: "Batch events array must contain at least one event." })
  }
  if (rawItems.length > WEBHOOK_MAX_BATCH_EVENTS) {
    return finish(400, "Bad Request", {
      error: `Batch contains ${rawItems.length} events; maximum is ${WEBHOOK_MAX_BATCH_EVENTS}.`,
    })
  }

  if (params.deliveryId && params.seenDeliveryIds.has(params.deliveryId)) {
    return finish(
      200,
      "OK",
      {
        accepted: 0,
        deduplicated: rawItems.length,
        deliveryId: params.deliveryId,
        message: "Duplicate X-Paprika-Delivery ignored idempotently.",
      },
      [],
      rawItems.length,
    )
  }

  const accepted: StoredEvent[] = []
  for (let i = 0; i < rawItems.length; i++) {
    const validated = validateRawEventObject(rawItems[i], fallbackIso)
    if (validated.error || !validated.draft) {
      return finish(400, "Bad Request", {
        error: rawItems.length > 1 ? `events[${i}]: ${validated.error}` : validated.error,
      })
    }
    const normalized = normalizeStoredEvent({
      ...validated.draft,
      id: validated.draft.id ?? `evt-wh-${params.deliveryId}-${i + 1}`,
      source: "webhook",
    })
    accepted.push(normalized)
  }

  return finish(
    201,
    "Created",
    {
      accepted: accepted.length,
      deduplicated: 0,
      deliveryId: params.deliveryId,
      events: accepted.map((e) => ({ id: e.id, title: e.title, category: e.category, severity: e.severity })),
    },
    accepted,
    0,
  )
}
