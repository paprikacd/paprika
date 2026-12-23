import { StreamSeverity } from "@/gen/paprika/stream/v1/stream_pb"

export interface TriggerPreset {
  label: string
  name: string
  description: string
  expression: string
  severity: StreamSeverity
}

/** Rules people start from. The words fill the form and can be changed. */
export const TRIGGER_PRESETS: readonly TriggerPreset[] = [
  {
    label: "Slow trace",
    name: "A trace takes over 500 ms",
    description: "Any step of a trace that takes longer than half a second.",
    expression: 'signal == "trace" && span_duration_ms >= 500.0',
    severity: StreamSeverity.WARNING,
  },
  {
    label: "Server errors in logs",
    name: "Server errors in the logs",
    description: "Error logs that mention a 503 or a database pool with no room.",
    expression: 'signal == "log" && severity_level >= 3 && (summary.contains("503") || summary.contains("pgxpool"))',
    severity: StreamSeverity.ERROR,
  },
  {
    label: "Out of memory or crash loop",
    name: "A pod runs out of memory or keeps crashing",
    description: "Keeps the events and the state of the containers around it.",
    expression: '(signal == "k8s_event" || signal == "k8s_resource") && (reason == "OOMKilled" || summary.contains("CrashLoopBackOff"))',
    severity: StreamSeverity.CRITICAL,
  },
  {
    label: "5% of requests fail",
    name: "5% of requests fail",
    description: "When http_5xx_ratio reaches 5%.",
    expression: 'signal == "metric" && metric.name == "http_5xx_ratio" && metric.value >= 5.0',
    severity: StreamSeverity.ERROR,
  },
  {
    label: "Critical alert",
    name: "A critical alert fires",
    description: "Any critical alert, anywhere in the fleet.",
    expression: 'signal == "alert" && severity == "critical"',
    severity: StreamSeverity.CRITICAL,
  },
  {
    label: "Certificate trouble",
    name: "A certificate cannot renew",
    description: "Watches cert-manager certificates on every cluster.",
    expression: 'kind == "Certificate" && api_version == "cert-manager.io/v1" && severity_level >= 2',
    severity: StreamSeverity.WARNING,
  },
  {
    label: "Rollout trouble",
    name: "A rollout has trouble",
    description: "Watches Paprika rollouts that slow down, stop or go back.",
    expression: 'kind == "Rollout" && api_version == "rollouts.paprika.io/v1" && severity_level >= 2',
    severity: StreamSeverity.WARNING,
  },
]
