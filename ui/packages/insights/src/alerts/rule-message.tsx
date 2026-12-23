import { useState } from "react"
import { buildAlertMessage } from "../alert-testing"
import type { AlertChannel, AlertRule } from "../alerting"
import { GammaButton } from "../gamma/button"
import { Segments } from "../page/parts"
import { useWorkspaceOperations } from "../workspace-events-context"
import { CHANNEL_WORDS, DELIVERED_CHANNELS } from "./alert-words"
import "../lazy-style-boundary.css?alerts"
import styles from "./alerts.module.css"

const CHANNELS = Object.entries(CHANNEL_WORDS).map(([value, label]) => ({ value: value as AlertChannel, label }))

/** What the rule would send when it fires, word for word. Reading it sends nothing. */
export function RuleMessage({ rule }: { rule: AlertRule }) {
  const [channel, setChannel] = useState<AlertChannel>(rule.channels.find((c) => DELIVERED_CHANNELS.includes(c)) ?? rule.channels[0] ?? "slack")
  const message = buildAlertMessage(rule, channel)
  return (
    <div className={styles.stack}>
      <div>
        <Segments label="Message for" value={channel} options={CHANNELS} onChange={setChannel} />
      </div>
      {message ? (
        <>
          <p className={styles.quiet}>This is what {CHANNEL_WORDS[channel]} gets when the rule fires. Nothing is sent from here.</p>
          <pre className={styles.codeBlock}>{JSON.stringify(message, null, 2)}</pre>
        </>
      ) : (
        <p className={styles.quiet}>Paprika does not send to {CHANNEL_WORDS[channel]}. The rule only notes it.</p>
      )}
    </div>
  )
}

/** Puts a mark for the rule on the charts, now. */
export function MarkOnCharts({ rule }: { rule: AlertRule }) {
  const { saveEvent } = useWorkspaceOperations()
  const [marked, setMarked] = useState(false)
  return (
    <GammaButton
      disabled={marked}
      onClick={() =>
        void saveEvent({
          title: `Alert marker: ${rule.name}`,
          description: `Marked by hand from the alert (${rule.operator} ${rule.threshold}${rule.unit ? ` ${rule.unit}` : ""}).`,
          category: "alert",
          severity: rule.severity,
          timestamp: new Date().toISOString(),
          application: rule.application,
          dashboardId: rule.dashboardId,
          service: rule.service,
          tags: ["alert-detail", rule.severity, ...(rule.tags ?? [])],
          source: "alert",
        }).then(() => setMarked(true))
      }
    >
      {marked ? "Marked on the charts" : "Mark it on the charts"}
    </GammaButton>
  )
}
