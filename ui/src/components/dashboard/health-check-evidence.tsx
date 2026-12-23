import { CodeBlock, Fold, Row } from "@/components/dashboard/application-parts"
import { StatusPill } from "@/components/ui/status-chip"
import type { Application } from "@/gen/paprika/v1/api_pb"

const reasons: Record<string, string> = {
  Timeout: "Probe timed out", DNSFailure: "DNS lookup failed", TLSFailure: "TLS verification failed",
  ConnectionRefused: "Connection refused", RequestFailed: "Request failed", Canceled: "Probe canceled",
  InvalidRequest: "Invalid request", ResponseTooLarge: "Response too large", ResponseReadError: "Incomplete response",
  UnexpectedStatus: "Unexpected HTTP status", ExpressionFailed: "Health assertion failed", EvaluationError: "Check could not be evaluated",
}
export function failureReason(reason: string) { return reasons[reason] || reason || "Check did not pass" }
function observedTime(seconds: bigint) { return new Date(Number(seconds) * 1000).toLocaleString() }

type Dependency = { name: string; ok: boolean; latency?: string; error?: string }
export function responseEvidence(body: string): { formatted: string; checks: Dependency[] } {
  try {
    const json: unknown = JSON.parse(body)
    const candidates = json && typeof json === "object" && "checks" in json ? json.checks : undefined
    const checks = Array.isArray(candidates) ? candidates.filter((check): check is Dependency =>
      !!check && typeof check === "object" && typeof check.name === "string" && typeof check.ok === "boolean"
    ).slice(0, 32).map((check) => ({ name: check.name, ok: check.ok,
      latency: typeof check.latency === "string" ? check.latency : undefined,
      error: typeof check.error === "string" ? check.error : undefined })) : []
    return { formatted: JSON.stringify(json, null, 2), checks }
  } catch { return { formatted: body, checks: [] } }
}

export function ProbeResponse({ body, truncated }: { body: string; truncated?: boolean }) {
  if (!body) return <p className="text-note text-muted-foreground">No response body was captured.</p>
  const { formatted, checks } = responseEvidence(body)
  return (
    <div className="min-w-0">
      {checks.length ? (
        <div aria-label="Dependency check results" className="border-t border-rule">
          {checks.map((check, index) => (
            <Row
              key={`${check.name}/${index}`}
              title={<span className="font-mono text-note font-medium break-all">{check.name}</span>}
              detail={check.error}
              end={
                <>
                  {check.latency ? <span className="text-note text-muted-foreground tabular-nums">{check.latency}</span> : null}
                  <StatusPill tone={check.ok ? "healthy" : "failed"} label={check.ok ? "Passed" : "Failed"} />
                </>
              }
            />
          ))}
        </div>
      ) : null}
      <details>
        <summary className="cursor-pointer py-2 text-note font-medium">Captured response{truncated ? ", first part" : ""}</summary>
        <CodeBlock className="max-h-72">{formatted}</CodeBlock>
      </details>
      {truncated ? (
        <p className="pt-2 text-note text-muted-foreground">Cut to the length that is kept. The whole response is not stored.</p>
      ) : null}
    </div>
  )
}

/** Failures that were kept with their evidence, also after the check recovered. */
export function RecentCheckIssues({ application }: { application: Application }) {
  const failures = application.healthChecks
    .flatMap((check) => (check.recentFailures ?? []).map((failure) => ({ check, failure })))
    .sort((a, b) => Number(b.failure.checkedAt - a.failure.checkedAt))
  const historicalFailures = application.healthChecks.some((check) => Number(check.slo?.unhealthy ?? 0) > 0)
  if (!failures.length && !historicalFailures) return null
  return (
    <div className="pt-4">
      <h3 className="font-cond text-count leading-6 font-semibold">Failed lately</h3>
      {failures.map(({ check, failure }) => (
        <Fold
          key={`${check.name}/${failure.checkedAt}`}
          title={failureReason(failure.reason)}
          detail={[
            check.name,
            observedTime(failure.checkedAt),
            failure.httpStatusCode ? `HTTP ${failure.httpStatusCode}` : "no HTTP response",
            `${failure.durationMillis} ms`,
          ].join(", ")}
          end={
            <StatusPill
              tone={failure.status === "Unknown" ? "unknown" : failure.status === "Progressing" ? "progressing" : "failed"}
              label={failure.status === "Degraded" ? "Failed" : failure.status || "Unknown"}
            />
          }
        >
          <p className="break-words text-(--text-secondary)">{failure.message || "No message was captured."}</p>
          <ProbeResponse body={failure.httpBody} truncated={failure.bodyTruncated} />
        </Fold>
      ))}
      <p className="pt-2.5 text-note text-muted-foreground">
        {failures.length
          ? "The last 5 failures of each check are kept for up to 30 days, also after it recovers. Changing the check clears them. This is a sample, not the count behind the uptime figure."
          : "Earlier failures were only counted. New ones are kept with their evidence; past responses cannot be reconstructed."}
      </p>
    </div>
  )
}
