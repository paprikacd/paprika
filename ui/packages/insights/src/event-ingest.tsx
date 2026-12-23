import { useMemo, useRef, useState } from "react"
import { GammaButton } from "./gamma/button"
import { GammaInput, GammaTextarea } from "./gamma/input"
import { FormField } from "./event-parts"
import { Mark, Seg } from "./page/controls"
import { Section } from "./page/page"
import { copyToClipboard } from "./platform/clipboard"
import { buildWebhookTestPresets, verifySimulatedWebhookRequest, WEBHOOK_MAX_BODY_BYTES, type WebhookSimulationMode, type WebhookSimulationResponse } from "./webhook-simulator"
import type { StoredEventDraft } from "./workspace-events"
import "./lazy-style-boundary.css?event-parts"
import styles from "./event-parts.module.css"

const LOCAL_SIMULATOR_KEY = "paprika-local-webhook-simulator-test-key"

const MODES: { value: WebhookSimulationMode; label: string }[] = [
  { value: "valid", label: "A good signature" },
  { value: "invalid_signature", label: "A wrong one" },
  { value: "expired_timestamp", label: "An old time" },
  { value: "duplicate_delivery", label: "Been sent before" },
]

const newDeliveryId = (prefix: string) => `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`

/** How to send events in from elsewhere, and a place to try it. The try-out signs with a key of its own. */
export function EventIngest({ dashboardId, onEvent }: { dashboardId: string; onEvent: (draft: StoredEventDraft) => Promise<void> }) {
  const presets = useMemo(() => buildWebhookTestPresets(), [])
  const [presetId, setPresetId] = useState(presets[0].id)
  const [body, setBody] = useState(() => presets[0].buildBody(dashboardId))
  const [mode, setMode] = useState<WebhookSimulationMode>("valid")
  const [deliveryId, setDeliveryId] = useState(() => newDeliveryId(presets[0].id))
  const [running, setRunning] = useState(false)
  const [response, setResponse] = useState<WebhookSimulationResponse | null>(null)
  const [copied, setCopied] = useState(false)
  const seen = useRef<Set<string>>(new Set())
  const bytes = useMemo(() => new TextEncoder().encode(body).byteLength, [body])

  const snippet = useMemo(() => {
    const board = dashboardId.replace(/[^a-zA-Z0-9._-]/g, "")
    return [
      `TS="$(date +%s)"`,
      `BODY='{"title":"Deploy payments v4.13.0","category":"deployment","severity":"info","service":"payments","dashboardIds":["${board}"],"tags":["deploy","payments","canary"]}'`,
      `SIG="sha256=$(printf '%s.%s' "$TS" "$BODY" | openssl dgst -sha256 -hmac "$PAPRIKA_EVENTS_WEBHOOK_SECRET" | awk '{print $2}')"`,
      ``,
      `curl --fail -X POST "https://paprika.example.com/api/events/ingest" \\`,
      `  -H "Content-Type: application/json" \\`,
      `  -H "X-Paprika-Timestamp: $TS" \\`,
      `  -H "X-Paprika-Signature-256: $SIG" \\`,
      `  -H "X-Paprika-Delivery: deploy-payments-v4.13.0" \\`,
      `  --data "$BODY"`,
    ].join("\n")
  }, [dashboardId])

  async function copy() {
    try {
      await copyToClipboard(snippet)
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1800)
    } catch {
      // A browser that refuses the clipboard still shows the text to select.
    }
  }

  async function send() {
    if (running) return
    setRunning(true)
    try {
      const id = deliveryId.trim()
      const seenIds = new Set(seen.current)
      if (mode === "duplicate_delivery" && id) seenIds.add(id)
      const result = await verifySimulatedWebhookRequest({
        rawBody: body,
        serverSecret: LOCAL_SIMULATOR_KEY,
        mode,
        deliveryId: id || newDeliveryId("sim"),
        seenDeliveryIds: seenIds,
      })
      setResponse(result)
      if (result.status !== 201) return
      if (id) seen.current.add(id)
      for (const event of result.acceptedEvents) {
        await onEvent({
          id: event.id,
          title: event.title,
          description: event.description,
          category: event.category,
          severity: event.severity,
          timestamp: event.timestamp,
          endTimestamp: event.endTimestamp,
          tags: event.tags,
          dashboardId: event.dashboardId,
          dashboardIds: event.dashboardId ? [event.dashboardId] : undefined,
          service: event.service,
          author: event.author,
          source: "webhook",
        })
      }
    } finally {
      setRunning(false)
    }
  }

  return (
    <div className={styles.ingest} data-event-ingest="">
      <Section title="Send one from anywhere" actions={<GammaButton size="sm" onClick={() => void copy()}>{copied ? "Copied" : "Copy"}</GammaButton>}>
        <p className={styles.hint}>
          Sign the time and the body, as <code>&lt;unix_ts&gt;.&lt;raw_body&gt;</code>, with HMAC-SHA256 and{" "}
          <code>PAPRIKA_EVENTS_WEBHOOK_SECRET</code>. The time may be five minutes out. Name dashboards with{" "}
          <code>dashboardIds</code>, and a service and tags so that it finds its alerts. Several at once go in{" "}
          <code>{`{"events":[...]}`}</code>.
        </p>
        <pre className={styles.code} tabIndex={0} aria-label="Example request">{snippet}</pre>
      </Section>
      <Section title="Try it here" meta={`POST /api/events/ingest, ${bytes} of ${Math.round(WEBHOOK_MAX_BODY_BYTES / 1024)}K bytes`}>
        <div className={styles.form} data-compact="">
          <FormField label="Send" wide>
            <Seg
              label="Webhook payload presets"
              value={presetId}
              options={presets.map((preset) => ({ value: preset.id, label: preset.label, title: preset.description }))}
              onChange={(id) => {
                const preset = presets.find((candidate) => candidate.id === id) ?? presets[0]
                setPresetId(preset.id)
                setBody(preset.buildBody(dashboardId))
                setDeliveryId(newDeliveryId(preset.id))
                setResponse(null)
              }}
            />
          </FormField>
          <FormField label="Pretend it has" wide>
            <Seg label="Webhook verification mode" value={mode} options={MODES} onChange={setMode} />
          </FormField>
          <FormField label="Delivery" wide>
            <span className={styles.delivery}>
              <GammaInput className={styles.mono} aria-label="Webhook delivery ID" value={deliveryId} onChange={(e) => setDeliveryId(e.target.value)} />
              <GammaButton size="sm" variant="quiet" aria-label="Generate new delivery ID" onClick={() => setDeliveryId(newDeliveryId(presetId))}>New ID</GammaButton>
            </span>
          </FormField>
          <FormField label="What to send" wide>
            <GammaTextarea className={styles.payload} aria-label="Webhook JSON payload" spellCheck={false} value={body} onChange={(e) => setBody(e.target.value)} />
          </FormField>
          <div className={styles.formActs} data-wide="">
            <GammaButton loading={running} onClick={() => void send()}>Send a test</GammaButton>
            <span className={styles.hint}>One that is accepted joins the events here. It is signed in this browser with a test key.</span>
          </div>
        </div>
        {response ? (
          <div role="status" aria-label="Webhook simulation response" className={styles.response}>
            <Mark kind={response.ok ? "ok" : "critical"}>
              HTTP {response.status} {response.statusText}, {response.bodyBytes} bytes in {response.durationMs} ms
            </Mark>
            <pre className={styles.code}>
              {[
                `X-Paprika-Timestamp: ${response.headers["X-Paprika-Timestamp"]}`,
                `X-Paprika-Signature-256: ${response.headers["X-Paprika-Signature-256"].slice(0, 26)}…`,
                `X-Paprika-Delivery: ${response.headers["X-Paprika-Delivery"]}`,
                "",
                JSON.stringify(response.responseBody, null, 2),
              ].join("\n")}
            </pre>
          </div>
        ) : null}
      </Section>
    </div>
  )
}
