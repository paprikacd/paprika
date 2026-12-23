"use client"

import { useEffect, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"
import { createTransport } from "@/lib/transport"
import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import type { InvestigateResponse } from "@/gen/paprika/v1/api_pb"
import Link from "next/link"

import { CodeBlock, Fold, SMALL_BUTTON, Sheet, SheetTitle, TEXT_LINK } from "@/components/dashboard/application-parts"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import type { StatusTone } from "@/lib/status-tone"

const transport = createTransport()
const client = createPromiseClient(PaprikaService, transport)

type Severity = "CRITICAL" | "WARNING" | "INFO" | "UNSPECIFIED"

const severityTone: Record<Severity, StatusTone> = {
  CRITICAL: "failed",
  WARNING: "degraded",
  INFO: "progressing",
  UNSPECIFIED: "unknown",
}

const severityLabel: Record<Severity, string> = {
  CRITICAL: "Critical",
  WARNING: "Warning",
  INFO: "Info",
  UNSPECIFIED: "Unknown",
}

export function InvestigationPanel({
  applicationNamespace,
  applicationName,
  resource,
  onClose,
}: {
  applicationNamespace: string
  applicationName: string
  resource: { kind: string; name: string; namespace: string }
  onClose: () => void
}) {
  const [data, setData] = useState<InvestigateResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [plugins, setPlugins] = useState<string | null>(null)

  const run = async () => {
    setLoading(true)
    setError(null)
    try {
      const [res] = await Promise.all([
        client.investigate({
          applicationNamespace,
          applicationName,
          resourceKind: resource.kind,
          resourceName: resource.name,
          resourceNamespace: resource.namespace,
        }),
        client.listInvestigatorPlugins({}).then((p) => {
          const grouped: Record<string, string[]> = { source: [], detector: [], narrator: [] }
          for (const plug of p.plugins) {
            grouped[plug.type]?.push(plug.name)
          }
          setPlugins(`${grouped.detector?.length ?? 0} detectors, ${grouped.source?.length ?? 0} sources`)
        }),
      ])
      setData(res)
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to investigate")
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void run()
    }, 0)
    return () => window.clearTimeout(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [applicationNamespace, applicationName, resource.kind, resource.name, resource.namespace])

  const sorted = (data?.findings ?? []).slice().sort((a, b) => {
    return severityRank(severityKey(Number(a.severity))) - severityRank(severityKey(Number(b.severity)))
  })

  const page = `/dashboard/application/?namespace=${encodeURIComponent(applicationNamespace)}&name=${encodeURIComponent(applicationName)}`

  return (
    <Sheet
      above
      onClose={onClose}
      closeLabel="Close investigation"
      station={loading ? "live" : sorted.length ? "warn" : "done"}
      aria-label={`Investigation of ${resource.kind} ${resource.name}`}
      data-testid="investigation-panel"
      className="w-[640px]"
    >
      <SheetTitle>{resource.name}</SheetTitle>
      <p className="pt-1.5 text-(--text-secondary)">What stands out about this {resource.kind}</p>
      {data ? (
        <p className="pt-3 text-name leading-6">
          {data.summary}
          {data.narrator ? <span className="text-muted-foreground"> by {data.narrator}</span> : null}
        </p>
      ) : null}
      <div className="pt-3">
        <ConsoleButton className={SMALL_BUTTON} onClick={run} disabled={loading} data-testid="investigation-refresh">
          {loading ? "Looking" : "Look again"}
        </ConsoleButton>
      </div>

      {loading && !data ? (
        <p role="status" className="pt-5 text-(--text-secondary)">
          Reading events, logs and state.
        </p>
      ) : error ? (
        <p role="alert" className="pt-5 break-words text-status-failed-text">
          {error}
        </p>
      ) : sorted.length === 0 ? (
        <div data-testid="investigation-empty" className="pt-5">
          <p className="font-medium">No issues detected</p>
          {data?.generatedAtMs ? (
            <p className="text-note text-muted-foreground tabular-nums">
              {plugins ? `${plugins}, ` : ""}at {new Date(Number(data.generatedAtMs)).toLocaleString()}
            </p>
          ) : null}
        </div>
      ) : (
        <div className="mt-5 border-t-2 border-line">
          {sorted.map((finding, index) => {
            const severity = severityKey(Number(finding.severity))
            return (
              <article key={finding.id} data-testid={`finding-${finding.id}`} className="border-b border-rule py-3 last:border-b-0">
                <div className="flex items-start gap-3">
                  <h3 className="min-w-0 flex-1 font-cond text-count leading-6 font-semibold">{finding.title}</h3>
                  <StatusPill tone={severityTone[severity]} label={severityLabel[severity]} />
                </div>
                {finding.description ? <p className="text-(--text-secondary)">{finding.description}</p> : null}
                {finding.evidence?.length ? (
                  <Fold title={`What it is based on, ${finding.evidence.length}`} open={index === 0}>
                    <ul className="list-none">
                      {finding.evidence.map((evidence, j) => (
                        <li key={j} className="py-1 text-note">
                          <span className="text-muted-foreground">{evidence.source}</span> <span>{evidence.summary}</span>
                          {evidence.timestamp ? (
                            <span className="text-muted-foreground tabular-nums"> {evidence.timestamp}</span>
                          ) : null}
                        </li>
                      ))}
                    </ul>
                  </Fold>
                ) : null}
                {finding.playbook?.length ? (
                  <div className="pt-2">
                    <h4 className="font-medium">What to try</h4>
                    {finding.playbook.map((step, k) => (
                      <CodeBlock key={k} className="mt-1.5">
                        {step}
                      </CodeBlock>
                    ))}
                    <p className="flex flex-wrap gap-x-5 pt-2">
                      <Link href={`${page}&tab=casebook`} className={TEXT_LINK}>
                        Open the casebook
                      </Link>
                      <Link href={`${page}&tab=runbook`} className={TEXT_LINK}>
                        Track it in a runbook
                      </Link>
                    </p>
                  </div>
                ) : null}
              </article>
            )
          })}
        </div>
      )}

      {plugins && data && sorted.length > 0 ? (
        <p data-testid="investigation-footer" className="pt-4 text-note text-muted-foreground tabular-nums">
          {plugins}
          {data.narrator ? `, told by ${data.narrator}` : ""}
        </p>
      ) : null}
    </Sheet>
  )
}

function severityRank(sev: Severity): number {
  switch (sev) {
    case "CRITICAL":
      return 0
    case "WARNING":
      return 1
    case "INFO":
      return 2
    default:
      return 3
  }
}

// Severity is generated as a numeric enum from buf. Translate to our
// string-keys for clean switch/lookup semantics.
function severityKey(n: number): Severity {
  switch (n) {
    case 1:
      return "CRITICAL"
    case 2:
      return "WARNING"
    case 3:
      return "INFO"
    default:
      return "UNSPECIFIED"
  }
}
