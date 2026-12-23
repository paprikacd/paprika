import { useEffect, useState } from "react"
import { exampleObservations, pastObservations, ruleDryRunSpec } from "../alert-testing"
import { validateAlertRuleDraft, type AlertRule } from "../alerting"
import { GammaButton } from "../gamma/button"
import { LineState, PageHead } from "../page/page"
import { Segments } from "../page/parts"
import type { RuleDryRunObservation } from "../rule-dryrun"
import { RuleDryRunView } from "../rule-dryrun-view"
import type { Provider } from "../schema"
import { useWorkspaceOperations } from "../workspace-events-context"
import "../lazy-style-boundary.css?alerts"
import styles from "./alerts.module.css"

const SPANS = [
  { value: "6", label: "6 h", words: "6 hours" },
  { value: "24", label: "24 h", words: "24 hours" },
  { value: "168", label: "7 days", words: "7 days" },
] as const
type Span = (typeof SPANS)[number]["value"]

type Past =
  | { kind: "reading" }
  | { kind: "read"; observations: RuleDryRunObservation[]; stepSeconds: number }
  | { kind: "nothing" }
  | { kind: "failed"; reason: string }

/** The spacing of the readings, which is how often the trial can check. */
function stepOf(observations: readonly RuleDryRunObservation[]): number {
  const gaps = observations.slice(1).map((o, i) => o.timestampMs - observations[i]!.timestampMs).filter((gap) => gap > 0)
  return gaps.length ? Math.max(1, Math.round(Math.min(...gaps) / 1000)) : 60
}

/** Plays a rule back over what its source really read. Without readings it says so, and offers an example. */
export function AlertPastView({ ruleId, providers, onBack }: { ruleId?: string; providers: readonly Provider[]; onBack: () => void }) {
  const { alertRules, readAlertRulePast, saveAlertRule } = useWorkspaceOperations()
  const [chosen, setChosen] = useState(ruleId ?? alertRules[0]?.id)
  const rule = alertRules.find((item) => item.id === chosen) ?? alertRules[0]
  const [span, setSpan] = useState<Span>("24")
  const [attempt, setAttempt] = useState(0)
  const [past, setPast] = useState<Past>({ kind: "reading" })
  const [example, setExample] = useState(false)
  const [asked, setAsked] = useState("")
  const ask = `${rule?.id}/${span}/${attempt}`
  if (asked !== ask) {
    setAsked(ask)
    setPast({ kind: "reading" })
    setExample(false)
  }
  const { id, query, providerId, kind, operator } = rule ?? {}
  useEffect(() => {
    if (!id || !query || !providerId || !kind || !operator) return
    const controller = new AbortController()
    readAlertRulePast({ query, providerId, kind } as AlertRule, Number(span), controller.signal).then(
      (result) => {
        if (controller.signal.aborted) return
        const observations = pastObservations({ operator }, result)
        setPast(observations.length > 1 ? { kind: "read", observations, stepSeconds: stepOf(observations) } : { kind: "nothing" })
      },
      (error: unknown) => {
        if (!controller.signal.aborted) setPast({ kind: "failed", reason: error instanceof Error ? error.message : "" })
      },
    )
    return () => controller.abort()
  }, [attempt, id, kind, operator, providerId, query, readAlertRulePast, span])

  const back = <GammaButton variant="quiet" onClick={onBack}>Back to alerts</GammaButton>
  if (!rule) {
    return (
      <>
        <PageHead title="Try a rule on the past" line={false} say="There is no rule to try yet." actions={back} />
        <div style={{ marginTop: 24 }}>
          <LineState kind="empty" entry title="No rules yet">Write a rule first, then play it back here before it wakes anyone.</LineState>
        </div>
      </>
    )
  }

  const source = providers.find((p) => p.id === rule.providerId)?.name ?? rule.providerId
  const spanWords = SPANS.find((item) => item.value === span)!.words
  const pickers = (
    <div className={styles.tools} style={{ marginLeft: 0 }}>
      <label>
        Rule
        <select aria-label="Select alert rule for historical dry run" value={rule.id} onChange={(e) => setChosen(e.target.value)}>
          {alertRules.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
        </select>
      </label>
      <Segments label="How far back" value={span} options={SPANS} onChange={setSpan} />
    </div>
  )
  const readings = example ? exampleObservations(rule) : past.kind === "read" ? past.observations : null
  if (readings) {
    const spec = ruleDryRunSpec(rule, example ? 60 : past.kind === "read" ? past.stepSeconds : 60)
    return (
      <RuleDryRunView
        key={`${ask}/${example}`}
        initialSpec={spec}
        baselineSpec={spec}
        observations={readings}
        over={example ? "half an hour of made-up readings" : `the last ${spanWords} from ${source}`}
        example={example ? () => setExample(false) : undefined}
        actions={
          <>
            {back}
            {example ? null : <GammaButton onClick={() => setAttempt((n) => n + 1)}>Run it again</GammaButton>}
          </>
        }
        pickers={pickers}
        onSave={
          example
            ? undefined
            : async (next) => {
                const changed: AlertRule = { ...rule, operator: next.operator, threshold: next.threshold, forMinutes: Math.round(next.holdSeconds / 60) }
                const invalid = validateAlertRuleDraft(changed)
                if (invalid) throw new Error(invalid)
                await saveAlertRule(changed)
              }
        }
      />
    )
  }

  const reading = past.kind === "reading"
  const offer = (
    <>
      <GammaButton onClick={() => setAttempt((n) => n + 1)}>Try again</GammaButton>
      <GammaButton variant="quiet" onClick={() => setExample(true)}>Show an example</GammaButton>
    </>
  )
  return (
    <>
      <PageHead
        title="Try a rule on the past"
        line={false}
        say={reading ? `Asking ${source} for the last ${spanWords}.` : `There is nothing from the last ${spanWords} to try ${rule.name} on.`}
        actions={back}
      />
      <div style={{ margin: "16px 0 24px" }}>{pickers}</div>
      {reading ? (
        <LineState kind="loading" entry title="Reading the past" />
      ) : past.kind === "failed" ? (
        <LineState kind="failed" entry title={`${source} did not answer`} actions={offer}>
          {past.reason} An example uses made-up readings, and says so.
        </LineState>
      ) : (
        <LineState kind="unknown" entry title="No readings over time" actions={offer}>
          {rule.kind === "records"
            ? "This rule reads a table, and its rows carry no times to play back."
            : "The query answered, but with nothing over time."}{" "}
          An example uses made-up readings, and says so.
        </LineState>
      )}
    </>
  )
}
