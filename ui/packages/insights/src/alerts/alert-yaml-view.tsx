import { useMemo, useState } from "react"
import { AlertVisualBadge } from "../alert-visual"
import { createAlertYamlTemplate, parseAlertRulesFromYaml, serializeAlertRulesToYaml, serializeAlertRuleToYaml } from "../alert-yaml"
import type { AlertRule } from "../alerting"
import { formatApplicationRef, type ApplicationRef } from "../application-unification"
import { GammaButton } from "../gamma/button"
import { PageBody, PageHead, Section } from "../page/page"
import { Columns, Segments } from "../page/parts"
import type { Dashboard, Provider } from "../schema"
import { useWorkspaceOperations } from "../workspace-events-context"
import { conditionWords, SEVERITY_WORDS } from "./alert-words"
import "../lazy-style-boundary.css?alerts"
import styles from "./alerts.module.css"

type Scope = "all" | "single" | "template"

/** Every rule, one rule or a new one, written as YAML. Applying it saves each rule and checks it once. */
export function AlertYamlView({
  ruleId,
  providers,
  dashboards,
  application,
  onBack,
}: {
  /** Opens on this rule alone. */
  ruleId?: string
  providers: readonly Provider[]
  dashboards: readonly Dashboard[]
  /** Application a new rule starts with. */
  application?: ApplicationRef
  onBack: () => void
}) {
  const { alertRules, saveAlertRule, evaluateAlertRule } = useWorkspaceOperations()
  const providerId = providers[0]?.id ?? ""
  const [chosen, setChosen] = useState(ruleId ?? alertRules[0]?.id ?? "")
  const [scope, setScope] = useState<Scope>(ruleId ? "single" : "all")
  const textFor = (next: Scope, id: string) => {
    const rule = alertRules.find((item) => item.id === id)
    if (next === "all") return serializeAlertRulesToYaml(alertRules)
    if (next === "single" && rule) return serializeAlertRuleToYaml(rule)
    return createAlertYamlTemplate({ providerId, application, dashboardId: dashboards[0]?.id })
  }
  const [text, setText] = useState(() => textFor(scope, chosen))
  const [applying, setApplying] = useState(false)
  const [notice, setNotice] = useState("")
  const [problem, setProblem] = useState("")
  const [copied, setCopied] = useState(false)

  const parsed = useMemo(() => {
    const result = parseAlertRulesFromYaml(text, { existingRules: alertRules, defaultProviderId: providerId })
    return result.ok ? { rules: result.rules, errors: [] as string[] } : { rules: [] as AlertRule[], errors: result.errors }
  }, [alertRules, providerId, text])

  function open(next: Scope, id = chosen) {
    setScope(next)
    setChosen(id)
    setText(textFor(next, id))
    setNotice("")
    setProblem("")
  }

  async function apply() {
    setApplying(true)
    setNotice("")
    setProblem("")
    let saved = 0
    try {
      for (const rule of parsed.rules) {
        const kept = await saveAlertRule(rule)
        saved += 1
        await evaluateAlertRule(kept)
      }
      setNotice(`Saved ${saved} ${saved === 1 ? "rule" : "rules"} and checked ${saved === 1 ? "it" : "each of them"} once.`)
    } catch (error) {
      const reason = error instanceof Error && error.message ? ` ${error.message}` : ""
      setProblem(`Stopped after ${saved} of ${parsed.rules.length} rules.${reason}`)
    } finally {
      setApplying(false)
    }
  }

  const count = parsed.rules.length
  return (
    <>
      <PageHead
        title="Rules as YAML"
        say={parsed.errors.length ? `This can't be read yet: ${parsed.errors.length === 1 ? "1 problem" : `${parsed.errors.length} problems`}.` : `${count} ${count === 1 ? "rule reads" : "rules read"} well. Nothing changes until you save.`}
        actions={
          <>
            <GammaButton variant="quiet" onClick={onBack}>Back to alerts</GammaButton>
            <GammaButton
              onClick={() => {
                void navigator.clipboard?.writeText(text).then(() => {
                  setCopied(true)
                  window.setTimeout(() => setCopied(false), 1600)
                })
              }}
            >
              {copied ? "Copied" : "Copy"}
            </GammaButton>
            <GammaButton variant="primary" loading={applying} disabled={count === 0} onClick={() => void apply()}>
              Save {count === 1 ? "1 rule" : `${count} rules`}
            </GammaButton>
          </>
        }
      />
      <PageBody>
        <Columns widths="minmax(0, 1.7fr) minmax(0, 1fr)">
          <div className={styles.stack}>
            <div className={styles.actions}>
              <Segments
                label="YAML document scope"
                value={scope}
                options={[{ value: "all", label: `All ${alertRules.length}` }, { value: "single", label: "One rule" }, { value: "template", label: "A new one" }]}
                onChange={(next) => open(next)}
              />
              {scope === "single" && alertRules.length > 0 ? (
                <span className={styles.tools} style={{ marginLeft: 0 }}>
                  <select aria-label="Select rule to edit as YAML" value={chosen} onChange={(e) => open("single", e.target.value)}>
                    {alertRules.map((rule) => <option key={rule.id} value={rule.id}>{rule.name}</option>)}
                  </select>
                </span>
              ) : null}
            </div>
            {notice ? <p className={styles.plain} role="status">{notice}</p> : null}
            {problem ? <p className={styles.problem} role="alert">{problem}</p> : null}
            <textarea
              className={styles.yaml}
              aria-label="Alert rule YAML manifest"
              spellCheck={false}
              value={text}
              onChange={(e) => {
                setText(e.target.value)
                setNotice("")
              }}
            />
          </div>
          <Section title="What it says" aria-label="What the YAML says">
            {parsed.errors.length > 0 ? (
              <ul className={styles.list} role="alert" aria-label="YAML validation errors">
                {parsed.errors.map((error, index) => <li key={`${index}-${error}`} className={styles.problem}>{error}</li>)}
              </ul>
            ) : (
              <ul className={styles.list}>
                {parsed.rules.map((rule) => (
                  <li key={rule.id}>
                    <div>
                      <strong>{rule.name}</strong>
                      <small>{SEVERITY_WORDS[rule.severity]}. {conditionWords(rule)}.</small>
                      <small>
                        {rule.application ? `For ${formatApplicationRef(rule.application)}` : "For no application"}
                        {rule.dashboardId ? `, on ${dashboards.find((d) => d.id === rule.dashboardId)?.title ?? rule.dashboardId}` : ""}
                        {rule.dashboardPanelId ? `, chart ${rule.dashboardPanelId}` : ""}
                        {rule.grouping?.groupBy.length ? `. One message for each ${rule.grouping.groupBy.join(", ")}` : ""}
                        {rule.tags?.length ? `. Tagged ${rule.tags.join(", ")}` : ""}.
                      </small>
                    </div>
                    <AlertVisualBadge visual={rule.visual} severity={rule.severity} state={rule.state} size="sm" />
                  </li>
                ))}
              </ul>
            )}
            <p className={styles.quiet} style={{ marginTop: 12 }}>
              You can also set <code>metadata.tags</code>, <code>spec.visual</code> (<code>emoji</code>, <code>icon</code> or <code>imageUrl</code>),{" "}
              <code>spec.grouping</code>, <code>spec.runbook</code> and <code>spec.links</code>.
            </p>
          </Section>
        </Columns>
      </PageBody>
    </>
  )
}
