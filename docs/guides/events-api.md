# Pushing Events into Paprika Insights

Paprika Insights overlays operational events — deployments, canary rollouts, incidents, alerts, maintenance windows, and operator annotations — directly onto time-based charts across dashboards.

You can push events from CI/CD pipelines, GitHub Actions, Alertmanager, PagerDuty, or custom automation using the signed webhook ingestion endpoint (`POST /api/events/ingest`), or manage them through the authenticated Insights API (`GET /api/events`, `PUT /api/events/{id}`, `DELETE /api/events/{id}`).

## 1. Configure the Webhook Shared Secret

External pushes to `POST /api/events/ingest` are authenticated with a shared HMAC-SHA256 secret loaded from the environment variable `PAPRIKA_EVENTS_WEBHOOK_SECRET` on the `paprika-insights` server.

Generate a 32-byte random secret:

```sh
openssl rand -hex 32
```

Store it in a Kubernetes Secret (never commit secrets to Git) and expose it to the Insights deployment:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: paprika-insights-webhook
  namespace: paprika
type: Opaque
stringData:
  events-webhook-secret: "<generated-32-byte-hex-secret>"
---
# In your paprika-insights container env:
env:
  - name: PAPRIKA_EVENTS_WEBHOOK_SECRET
    valueFrom:
      secretKeyRef:
        name: paprika-insights-webhook
        key: events-webhook-secret
```

> **Fail-closed behavior:** If `PAPRIKA_EVENTS_WEBHOOK_SECRET` is unset (outside `--dev` mode), `POST /api/events/ingest` rejects all requests with `503 Service Unavailable`.

## 2. Signing Webhook Requests (HMAC-SHA256)

Every request to `POST /api/events/ingest` must include two authentication headers:

| Header | Required | Description |
| --- | --- | --- |
| `X-Paprika-Timestamp` | Yes | Current Unix timestamp in **seconds** (UTC). Requests older or newer than **±5 minutes** are rejected to prevent replay attacks. |
| `X-Paprika-Signature-256` | Yes | `sha256=<lowercase-hex>` computed as `HMAC-SHA256(secret, "<timestamp>.<raw_request_body>")`. |
| `X-Paprika-Delivery` | Optional | Unique delivery ID (`1–80` alphanumeric, `.`, `_`, `-` chars) used as an idempotency key when `id` is omitted from the JSON body. |

Signature verification uses constant-time comparison (`crypto/hmac.Equal`) against the exact raw request bytes.

## 3. Event Payload Schema

Send either a **single event object** or a **batch object** (`{ "events": [ ... ] }`, up to 50 events per request; maximum request size is `32 KiB`). Unknown JSON fields are rejected.

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `title` | `string` | Yes | Short label displayed on charts and tooltips (`1–100` chars). |
| `category` | `string` | No | One of `deployment` (default), `release`, `incident`, `alert`, `maintenance`, `annotation`. |
| `severity` | `string` | No | One of `info`, `warning`, `critical`. Defaults to `critical` for `incident`, `warning` for `alert`, `info` otherwise. |
| `timestamp` | `string` | No | RFC3339 / ISO-8601 UTC start timestamp. Defaults to server receive time. |
| `endTimestamp` | `string` | No | Optional RFC3339 / ISO-8601 UTC end timestamp for **range events** (rendered as shaded spans on charts). Must be `>= timestamp`. |
| `description` | `string` | No | Extended context shown in hover tooltips and the Events drawer (`<= 500` chars). |
| `service` | `string` | No | Originating service name (`<= 80` chars), e.g. `checkout-api`. |
| `dashboardId` | `string` | No | Scope to one dashboard ID (`<= 80` chars). Omit for workspace-wide visibility across all dashboards. |
| `tags` | `string[]` | No | Up to 12 lowercase tags (`<= 40` chars each), e.g. `["deploy", "canary", "us-east"]`. |
| `author` | `string` | No | Actor or pipeline name (`<= 120` chars), e.g. `github-actions`. |
| `id` | `string` | No | Optional deterministic ID (`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,79}$`) for idempotent upserts. |
| `source` | `string` | No | Defaults to `webhook`. Allowed values: `webhook`, `deploy`, `alert`, `system`, `manual`. |

## 4. Examples

### cURL + OpenSSL (Single Deployment Event)

```sh
#!/usr/bin/env bash
set -euo pipefail

PAPRIKA_URL="https://paprika.example.com"
TS="$(date +%s)"
BODY='{"title":"Deploy checkout v2.19.0","category":"deployment","severity":"info","service":"checkout","tags":["deploy","prod"],"description":"Promoted commit 9f4c2a1 to us-east-1"}'
SIG="sha256=$(printf '%s.%s' "$TS" "$BODY" | openssl dgst -sha256 -hmac "$PAPRIKA_EVENTS_WEBHOOK_SECRET" | awk '{print $2}')"

curl --fail --silent --show-error -X POST "${PAPRIKA_URL}/api/events/ingest" \
  -H "Content-Type: application/json" \
  -H "X-Paprika-Timestamp: ${TS}" \
  -H "X-Paprika-Signature-256: ${SIG}" \
  -H "X-Paprika-Delivery: deploy-checkout-v2.19.0" \
  --data "$BODY"
```

### Batch Range Event (Maintenance / Incident Window)

```json
{
  "events": [
    {
      "id": "inc-2026-1042",
      "title": "Primary DB failover window",
      "category": "incident",
      "severity": "critical",
      "timestamp": "2026-12-14T18:10:00Z",
      "endTimestamp": "2026-12-14T18:22:00Z",
      "service": "payments-db",
      "tags": ["postgres", "failover"],
      "description": "Automatic Patroni failover completed after primary node restart."
    }
  ]
}
```

### GitHub Actions Step

Store `PAPRIKA_EVENTS_WEBHOOK_SECRET` in repository/environment secrets:

```yaml
- name: Record deployment in Paprika Insights
  env:
    PAPRIKA_URL: https://paprika.example.com
    PAPRIKA_EVENTS_WEBHOOK_SECRET: ${{ secrets.PAPRIKA_EVENTS_WEBHOOK_SECRET }}
  run: |
    TS="$(date +%s)"
    BODY=$(jq -nc \
      --arg title "Deploy ${{ github.event.repository.name }} ${GITHUB_SHA::7}" \
      --arg desc "Workflow ${{ github.workflow }} by ${{ github.actor }}" \
      --arg service "${{ github.event.repository.name }}" \
      '{title:$title, category:"deployment", severity:"info", service:$service, description:$desc, tags:["github-actions","deploy"], author:"github-actions"}')
    SIG="sha256=$(printf '%s.%s' "$TS" "$BODY" | openssl dgst -sha256 -hmac "$PAPRIKA_EVENTS_WEBHOOK_SECRET" | awk '{print $2}')"
    curl --fail --silent --show-error -X POST "${PAPRIKA_URL}/api/events/ingest" \
      -H "Content-Type: application/json" \
      -H "X-Paprika-Timestamp: ${TS}" \
      -H "X-Paprika-Signature-256: ${SIG}" \
      -H "X-Paprika-Delivery: gha-${GITHUB_RUN_ID}-${GITHUB_RUN_ATTEMPT}" \
      --data "$BODY"
```

### Node.js / TypeScript

```ts
import crypto from "node:crypto"

export async function pushPaprikaEvent(baseUrl: string, secret: string, event: Record<string, unknown>) {
  const timestamp = String(Math.floor(Date.now() / 1000))
  const body = JSON.stringify(event)
  const digest = crypto.createHmac("sha256", secret).update(`${timestamp}.${body}`).digest("hex")

  const res = await fetch(`${baseUrl.replace(/\/$/, "")}/api/events/ingest`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Paprika-Timestamp": timestamp,
      "X-Paprika-Signature-256": `sha256=${digest}`,
    },
    body,
  })
  if (!res.ok) throw new Error(`Paprika event ingest failed (${res.status}): ${await res.text()}`)
  return res.json()
}
```

### Go

```go
func PushPaprikaEvent(ctx context.Context, endpoint, secret string, payload []byte) error {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts))
	mac.Write([]byte("."))
	mac.Write(payload)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/api/events/ingest", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Paprika-Timestamp", ts)
	req.Header.Set("X-Paprika-Signature-256", sig)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	return nil
}
```

## 5. Authenticated CRUD API (Console & Service Token)

Services authenticating with the Insights bearer token (`Authorization: Bearer $PAPRIKA_INSIGHTS_TOKEN`) can also list, upsert, and delete stored events directly:

- `GET /api/events?dashboardId=<id>&category=<cat>&severity=<sev>&from=<rfc3339>&to=<rfc3339>&limit=200` — Returns `{ "events": [...] }` ordered newest first.
- `PUT /api/events/{id}` — Creates or replaces an event with the given ID.
- `DELETE /api/events/{id}` — Deletes a stored event (`204 No Content`).

## 6. Response Codes

| Status | Meaning |
| --- | --- |
| `201 Created` | Event(s) persisted (`{ "ingested": N, "events": [...] }`). |
| `400 Bad Request` | Malformed JSON, unknown fields, invalid RFC3339 timestamp, or validation error. |
| `401 Unauthorized` | Missing/invalid `X-Paprika-Signature-256` or `X-Paprika-Timestamp` outside the ±5 minute window. |
| `413 Payload Too Large` | Request body exceeded `32 KiB`. |
| `503 Service Unavailable` | `PAPRIKA_EVENTS_WEBHOOK_SECRET` is not configured on the Insights server. |
