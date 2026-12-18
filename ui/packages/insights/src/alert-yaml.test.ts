import { describe, expect, it } from "vitest"
import { createDefaultAlertRules } from "./alerting"
import {
  createAlertYamlTemplate,
  parseAlertRulesFromYaml,
  serializeAlertRuleToYaml,
  serializeAlertRulesToYaml,
} from "./alert-yaml"

describe("alert-yaml", () => {
  it("round-trips a single AlertRule with tags, visual badge, runbook, grouping, and links losslessly", () => {
    const [paymentsRule] = createDefaultAlertRules(Date.UTC(2026, 11, 14, 12, 0, 0))
    const yaml = serializeAlertRuleToYaml({
      ...paymentsRule,
      dashboardPanelId: "p95-latency",
    })

    expect(yaml).toContain("apiVersion: insights.paprika.io/v1alpha1")
    expect(yaml).toContain("kind: AlertRule")
    expect(yaml).toContain("application: paprika-prod/payments")
    expect(yaml).toContain("dashboard: service-overview")
    expect(yaml).toContain("panel: p95-latency")
    expect(yaml).toContain("emoji: 💳")
    expect(yaml).toContain("tags:")
    expect(yaml).toContain("runbook:")
    expect(yaml).toContain("grouping:")

    const parsed = parseAlertRulesFromYaml(yaml, { existingRules: [paymentsRule] })
    expect(parsed.ok).toBe(true)
    if (!parsed.ok) return
    expect(parsed.rules).toHaveLength(1)
    expect(parsed.rules[0].id).toBe(paymentsRule.id)
    expect(parsed.rules[0].name).toBe(paymentsRule.name)
    expect(parsed.rules[0].application).toEqual({ namespace: "paprika-prod", name: "payments" })
    expect(parsed.rules[0].dashboardId).toBe("service-overview")
    expect(parsed.rules[0].dashboardPanelId).toBe("p95-latency")
    expect(parsed.rules[0].tags).toEqual(paymentsRule.tags)
    expect(parsed.rules[0].visual).toEqual({ emoji: "💳" })
    expect(parsed.rules[0].runbookUrl).toBe(paymentsRule.runbookUrl)
    expect(parsed.rules[0].runbookSteps).toEqual(paymentsRule.runbookSteps)
    expect(parsed.rules[0].grouping).toEqual(paymentsRule.grouping)
    expect(parsed.rules[0].threshold).toBe(paymentsRule.threshold)
    expect(parsed.rules[0].state).toBe(paymentsRule.state)
  })

  it("round-trips a multi-rule AlertRuleList manifest", () => {
    const rules = createDefaultAlertRules(Date.UTC(2026, 11, 14, 12, 0, 0))
    const yaml = serializeAlertRulesToYaml(rules)
    expect(yaml).toContain("kind: AlertRuleList")

    const parsed = parseAlertRulesFromYaml(yaml, { existingRules: rules })
    expect(parsed.ok).toBe(true)
    if (!parsed.ok) return
    expect(parsed.rules).toHaveLength(rules.length)
    expect(parsed.rules.map((r) => r.id)).toEqual(rules.map((r) => r.id))
    expect(parsed.rules.every((r) => Boolean(r.application && r.dashboardId))).toBe(true)
  })

  it("parses concise flat shorthand with emoji/icon/imageUrl, tags, runbook, and grouping", () => {
    const multiDoc = `
name: Auth Token Failure Spike
providerId: example-prometheus
query: sum(rate(auth_token_failures_total[5m]))
operator: ">"
threshold: 15
unit: /s
severity: critical
emoji: "🛡️"
tags: [security, oidc, tier-1]
groupBy: [service, az]
runbookUrl: https://runbooks.paprika.internal/auth/spike
application: security-core/auth-service
dashboard: service-overview
channels: [pagerduty, slack]
---
apiVersion: insights.paprika.io/v1alpha1
kind: AlertRule
metadata:
  name: ClickHouse Merge Queue Backlog
  tags: [clickhouse, storage]
spec:
  providerId: mock-postgres-analytics
  kind: records
  query: SELECT count() FROM system.merges WHERE elapsed > 60
  visual:
    icon: database
    imageUrl: https://cdn.paprika.internal/icons/clickhouse.svg
  grouping:
    groupBy: [service, shard]
    groupWaitSeconds: 45
    repeatIntervalMinutes: 60
    deduplicate: true
  runbook:
    url: https://runbooks.paprika.internal/clickhouse/merges
    steps:
      - Inspect system.merges
      - Throttle micro-batch flushes
  condition:
    operator: ">="
    threshold: 5
    forMinutes: 3
  severity: warning
  links:
    application: data-infra/clickhouse-analytics
    dashboard: example-paprika-postgres-analytics
`
    const parsed = parseAlertRulesFromYaml(multiDoc)
    expect(parsed.ok).toBe(true)
    if (!parsed.ok) return
    expect(parsed.rules).toHaveLength(2)
    expect(parsed.rules[0].visual).toEqual({ emoji: "🛡️" })
    expect(parsed.rules[0].tags).toEqual(["security", "oidc", "tier-1"])
    expect(parsed.rules[0].grouping?.groupBy).toEqual(["service", "az"])
    expect(parsed.rules[0].runbookUrl).toBe("https://runbooks.paprika.internal/auth/spike")
    expect(parsed.rules[1].visual).toEqual({
      icon: "database",
      imageUrl: "https://cdn.paprika.internal/icons/clickhouse.svg",
    })
    expect(parsed.rules[1].runbookSteps).toEqual([
      "Inspect system.merges",
      "Throttle micro-batch flushes",
    ])
    expect(parsed.rules[1].grouping).toEqual({
      groupBy: ["service", "shard"],
      groupWaitSeconds: 45,
      repeatIntervalMinutes: 60,
      deduplicate: true,
    })
  })

  it("rejects malformed application refs, bad operators, invalid icons, and unsafe image URLs", () => {
    const bad = `
kind: AlertRule
metadata:
  name: Broken Alert
spec:
  query: up
  visual:
    icon: unknown-icon-name
    imageUrl: javascript:alert(1)
  condition:
    operator: "=="
    threshold: not-a-number
  links:
    application: missing-namespace
`
    const parsed = parseAlertRulesFromYaml(bad)
    expect(parsed.ok).toBe(false)
    if (parsed.ok) return
    expect(parsed.errors.some((e) => e.includes('operator "=="'))).toBe(true)
    expect(parsed.errors.some((e) => e.includes("threshold"))).toBe(true)
    expect(parsed.errors.some((e) => e.includes("namespace/name"))).toBe(true)
    expect(parsed.errors.some((e) => e.includes("visual.icon"))).toBe(true)
    expect(parsed.errors.some((e) => e.includes("visual.imageUrl"))).toBe(true)
  })

  it("creates a valid parseable template scoped to an application and dashboard", () => {
    const template = createAlertYamlTemplate({
      application: { namespace: "paprika-prod", name: "orders-worker" },
      dashboardId: "example-paprika-storefront-reliability",
    })
    const parsed = parseAlertRulesFromYaml(template)
    expect(parsed.ok).toBe(true)
    if (!parsed.ok) return
    expect(parsed.rules[0].application).toEqual({
      namespace: "paprika-prod",
      name: "orders-worker",
    })
    expect(parsed.rules[0].dashboardId).toBe("example-paprika-storefront-reliability")
    expect(parsed.rules[0].tags?.length).toBeGreaterThan(0)
    expect(parsed.rules[0].visual?.emoji).toBeTruthy()
    expect(parsed.rules[0].grouping?.groupBy.length).toBeGreaterThan(0)
    expect(parsed.rules[0].runbookSteps?.length).toBeGreaterThan(0)
  })
})
