import { describe, expect, it } from "vitest"

import {
  StreamEntity,
  StreamRecord,
  StreamSeverity,
  StreamSignalKind,
} from "@/gen/paprika/stream/v1/stream_pb"
import { extractRecordMetadata } from "./stream-metadata"

describe("extractRecordMetadata", () => {
  it("extracts structured JSON fields, inline badges, groups, and clean summary", () => {
    const rec = new StreamRecord({
      sequence: 42n,
      signal: StreamSignalKind.LOG,
      severity: StreamSeverity.ERROR,
      entity: new StreamEntity({
        cluster: "local-k8s",
        namespace: "commerce",
        application: "checkout-api",
        kind: "Pod",
        name: "checkout-api-canary-1",
      }),
      summary:
        '{"ts":"2026-12-18T04:18:52Z","level":"error","method":"POST","path":"/api/v2/checkout","status":503,"latency_ms":640,"db_pool":"exhausted","msg":"pgxpool acquire timeout","trace_id":"4bf92f3577b34da6a3ce929d6b24b430"}',
      body: '{"ts":"2026-12-18T04:18:52Z","level":"error","method":"POST","path":"/api/v2/checkout","status":503,"latency_ms":640,"db_pool":"exhausted","msg":"pgxpool acquire timeout","trace_id":"4bf92f3577b34da6a3ce929d6b24b430"}',
      labels: { role: "canary", revision: "v2.15.0-rc2", dashboard_id: "checkout-api-overview" },
    })

    const meta = extractRecordMetadata(rec)
    expect(meta.cleanSummary).toBe("pgxpool acquire timeout")
    expect(meta.httpStatus).toBe(503)
    expect(meta.latencyMs).toBe(640)
    expect(meta.dashboardId).toBe("checkout-api-overview")
    expect(meta.parsedJSONEntries?.length).toBeGreaterThan(5)
    expect(meta.prettyJSON).toContain('"status": 503')

    const badgeLabels = meta.inlineBadges.map((b) => b.label)
    expect(badgeLabels).toContain("503 POST /api/v2/checkout")
    expect(badgeLabels).toContain("640ms")
    expect(badgeLabels).toContain("canary · v2.15.0-rc2")

    const groupTitles = meta.groups.map((g) => g.title)
    expect(groupTitles).toContain("HTTP & Network")
    expect(groupTitles).toContain("Kubernetes & Rollout")
    expect(groupTitles).toContain("Runtime & Pools")
    expect(groupTitles).toContain("Tracing & Correlation")
  })
})
