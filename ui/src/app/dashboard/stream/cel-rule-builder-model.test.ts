import { describe, expect, it } from "vitest"

import {
  TriggerSchemaField,
  TriggerSchemaRuntimeValues,
  TriggerSchemaType,
} from "@/gen/paprika/stream/v1/stream_pb"
import {
  buildCELExpression,
  getCELCompletions,
  suggestValuesForField,
} from "./cel-rule-builder-model"

const ROLLOUT_CRD = new TriggerSchemaType({
  id: "crd:rollouts.paprika.io/v1/Rollout",
  kind: "Rollout",
  apiVersion: "rollouts.paprika.io/v1",
  group: "rollouts.paprika.io",
  version: "v1",
  resource: "rollouts",
  category: "cluster_crd",
  namespaced: true,
  signalHint: "rollout",
  fields: [
    new TriggerSchemaField({
      path: "status.phase",
      celExpr: "status.phase",
      valueType: "string",
      description: "Current rollout phase",
      enumValues: ["Healthy", "Progressing", "Degraded", "Paused"],
      requiresHasCheck: true,
      source: "openapi",
    }),
    new TriggerSchemaField({
      path: "status.currentStepWeight",
      celExpr: "status.currentStepWeight",
      valueType: "int",
      description: "Current canary traffic weight",
      requiresHasCheck: true,
      source: "openapi",
    }),
    new TriggerSchemaField({
      path: "status.conditions",
      celExpr: "status.conditions",
      valueType: "list",
      arrayItemType: "object",
      description: "Rollout status conditions",
      requiresHasCheck: true,
      source: "openapi",
    }),
    new TriggerSchemaField({
      path: "status.conditions[].type",
      celExpr: "status.conditions[].type",
      valueType: "string",
      enumValues: ["Healthy", "Progressing", "Paused"],
      requiresHasCheck: true,
      source: "openapi",
    }),
    new TriggerSchemaField({
      path: "status.conditions[].status",
      celExpr: "status.conditions[].status",
      valueType: "string",
      enumValues: ["True", "False", "Unknown"],
      requiresHasCheck: true,
      source: "openapi",
    }),
    new TriggerSchemaField({
      path: "ns",
      celExpr: "ns",
      valueType: "string",
      description: "Kubernetes namespace",
    }),
    new TriggerSchemaField({
      path: "annotations",
      celExpr: "annotations",
      valueType: "map",
      description: "Annotations map",
    }),
    new TriggerSchemaField({
      path: "labels",
      celExpr: "labels",
      valueType: "map",
      description: "Labels map",
    }),
  ],
})

const METRIC_SIGNAL = new TriggerSchemaType({
  id: "signal:metric",
  kind: "Metric Sample",
  category: "stream_signal",
  signalHint: "metric",
  fields: [
    new TriggerSchemaField({ path: "metric.name", celExpr: "metric.name", valueType: "string" }),
    new TriggerSchemaField({ path: "metric.value", celExpr: "metric.value", valueType: "double" }),
  ],
})

const RUNTIME_VALUES = new TriggerSchemaRuntimeValues({
  clusters: ["local-k8s", "prod-eu-west"],
  namespaces: ["commerce", "payments"],
  applications: ["checkout-api", "payments-ledger"],
  metricNames: ["http_5xx_ratio", "http_request_duration_p99_ms"],
  reasons: ["OOMKilled", "Unhealthy"],
  labelKeys: ["role", "revision"],
  annotationKeys: ["owner", "paprika.io/tier"],
})

describe("cel-rule-builder-model", () => {
  it("generates null-safe CEL expressions with has() guards for cluster CRD fields", () => {
    const cel = buildCELExpression(
      {
        targetTypeId: ROLLOUT_CRD.id,
        logic: "and",
        conditions: [
          { id: "c1", fieldExpr: "status.phase", operator: "==", value: "Paused" },
          { id: "c2", fieldExpr: "status.currentStepWeight", operator: ">=", value: "25" },
          { id: "c3", fieldExpr: "ns", operator: "==", value: "commerce" },
        ],
      },
      [ROLLOUT_CRD, METRIC_SIGNAL],
    )
    expect(cel).toBe(
      'kind == "Rollout" && has(status.phase) && status.phase == "Paused" && has(status.currentStepWeight) && status.currentStepWeight >= 25 && ns == "commerce"',
    )
  })

  it("groups multiple conditions on the same CRD array into a single exists(item, ...) predicate", () => {
    const cel = buildCELExpression(
      {
        targetTypeId: ROLLOUT_CRD.id,
        logic: "and",
        conditions: [
          { id: "c1", fieldExpr: "status.conditions[].type", operator: "==", value: "Healthy" },
          { id: "c2", fieldExpr: "status.conditions[].status", operator: "==", value: "False" },
        ],
      },
      [ROLLOUT_CRD],
    )
    expect(cel).toBe(
      'kind == "Rollout" && has(status.conditions) && status.conditions.exists(item, has(item.type) && item.type == "Healthy" && has(item.status) && item.status == "False")',
    )
  })

  it("supports custom CRD kinds, custom nested field paths, and annotations", () => {
    const cel = buildCELExpression(
      {
        targetTypeId: "custom:crd",
        customKind: "Certificate",
        customApiVersion: "cert-manager.io/v1",
        logic: "and",
        conditions: [
          {
            id: "c1",
            fieldExpr: "spec.customPolicy.minDays",
            operator: "<=",
            value: "14",
            customValueType: "int",
          },
          {
            id: "c2",
            fieldExpr: "annotations",
            operator: "map_eq",
            mapKey: "owner",
            value: "payments-core",
            customValueType: "map",
          },
        ],
      },
      [ROLLOUT_CRD],
    )
    expect(cel).toBe(
      'kind == "Certificate" && api_version == "cert-manager.io/v1" && has(spec.customPolicy) && has(spec.customPolicy.minDays) && spec.customPolicy.minDays <= 14 && "owner" in annotations && annotations["owner"] == "payments-core"',
    )
  })

  it("formats double thresholds and OR grouping cleanly", () => {
    const cel = buildCELExpression(
      {
        targetTypeId: METRIC_SIGNAL.id,
        logic: "or",
        conditions: [
          { id: "c1", fieldExpr: "metric.name", operator: "==", value: "http_5xx_ratio" },
          { id: "c2", fieldExpr: "metric.value", operator: ">=", value: "5" },
        ],
      },
      [ROLLOUT_CRD, METRIC_SIGNAL],
    )
    expect(cel).toBe(
      'signal == "metric" && (metric.name == "http_5xx_ratio" || metric.value >= 5.0)',
    )
  })

  it("autocompletes dot-path CRD fields, array exists macros, array item subfields, enums, labels, and annotations", () => {
    const dotRes = getCELCompletions('kind == "Rollout" && status.', 28, ROLLOUT_CRD, [ROLLOUT_CRD], RUNTIME_VALUES)
    expect(dotRes.items.map((i) => i.label)).toContain("status.phase")
    expect(dotRes.items.map((i) => i.label)).toContain("status.conditions")

    // Array macro completion on status.conditions.
    const arrRes = getCELCompletions("status.conditions.", 18, ROLLOUT_CRD, [ROLLOUT_CRD], RUNTIME_VALUES)
    expect(arrRes.items.map((i) => i.label)).toContain("exists(item, …)")

    // Array item subfield completion inside status.conditions.exists(c, c.
    const itemRes = getCELCompletions("status.conditions.exists(c, c.", 30, ROLLOUT_CRD, [ROLLOUT_CRD], RUNTIME_VALUES)
    expect(itemRes.items.map((i) => i.label)).toContain("c.type")
    expect(itemRes.items.map((i) => i.label)).toContain("c.status")

    // Enum completion inside exists item comparison
    const itemEnumRes = getCELCompletions(
      'status.conditions.exists(c, c.status == "Fa',
      43,
      ROLLOUT_CRD,
      [ROLLOUT_CRD],
      RUNTIME_VALUES,
    )
    expect(itemEnumRes.items.map((i) => i.insertText)).toContain("False")

    // Annotation key completion
    const annRes = getCELCompletions('annotations["ow', 15, ROLLOUT_CRD, [ROLLOUT_CRD], RUNTIME_VALUES)
    expect(annRes.items.map((i) => i.insertText)).toContain("owner")

    // Combined suggestions for metric.name include live Prometheus metric names
    const metricVals = suggestValuesForField(METRIC_SIGNAL.fields[0], RUNTIME_VALUES, [METRIC_SIGNAL])
    expect(metricVals).toContain("http_5xx_ratio")
  })

  it("safely brackets hyphenated fields, CEL reserved keyword segments like namespace, and numeric in-lists", () => {
    const cel = buildCELExpression(
      {
        targetTypeId: "custom:crd",
        customKind: "GatewayPolicy",
        logic: "and",
        conditions: [
          {
            id: "c1",
            fieldExpr: "spec.rate-limit.max-rps",
            operator: ">=",
            value: "100",
            customValueType: "int",
          },
          {
            id: "c2",
            fieldExpr: "spec.destination.namespace",
            operator: "==",
            value: "commerce",
            customValueType: "string",
          },
          {
            id: "c3",
            fieldExpr: "status.code",
            operator: "in",
            value: "500, 502, 503",
            customValueType: "int",
          },
        ],
      },
      [ROLLOUT_CRD],
    )
    expect(cel).toBe(
      'kind == "GatewayPolicy" && "rate-limit" in spec && "max-rps" in spec["rate-limit"] && spec["rate-limit"]["max-rps"] >= 100 && has(spec.destination) && "namespace" in spec.destination && spec.destination["namespace"] == "commerce" && has(status.code) && status.code in [500, 502, 503]',
    )
  })
})
