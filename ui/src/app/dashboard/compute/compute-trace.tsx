"use client"

import { useQuery } from "@tanstack/react-query"
import { useCallback, useState } from "react"
import { TraceFetcherProvider, TraceWaterfall } from "@paprika/insights-ui/trace"

import { ConsoleButton } from "@/components/ui/console-button"
import { consoleInsightsClient } from "@/lib/insights-console-client"

/** A native choice, for a list too long to show side by side. */
export const selectClass = "h-[34px] max-w-full min-w-0 rounded-[4px] border border-rule-strong bg-card px-2 text-console text-foreground pointer-coarse:h-11"

export function ComputeTrace({ traceId, createdAt }: {traceId: string; createdAt: string}) {
  const catalogue = useQuery({
    queryKey: ["compute", "trace-providers"],
    queryFn: ({ signal }) => consoleInsightsClient.providers(signal),
    retry: false,
  })
  const sources = catalogue.data?.filter(provider => provider.capabilities.includes("traces")) ?? []
  const [chosen, setChosen] = useState("")
  const [revision, setRevision] = useState(0)
  const providerId = chosen || sources[0]?.id || ""
  return <>
    <p className="flex flex-wrap items-baseline gap-x-3"><span className="text-muted-foreground">Trace</span><span className="font-mono text-note break-all">{traceId}</span></p>
    {catalogue.isPending && <p role="status" className="text-muted-foreground">Reading the trace sources</p>}
    {catalogue.isError && <p role="alert" className="text-status-failed-text">{catalogue.error.message}</p>}
    {catalogue.isSuccess && !providerId && <p>Connect a trace source in Insights to open this waterfall.</p>}
    {providerId && <div className="flex flex-wrap items-center gap-3">
      {sources.length > 1 && <label className="flex items-center gap-2 text-muted-foreground">From
        <select className={selectClass} value={providerId} onChange={event => setChosen(event.target.value)} aria-label="Trace source">
          {sources.map(source => <option value={source.id} key={source.id}>{source.name}</option>)}
        </select>
      </label>}
      <ConsoleButton onClick={() => setRevision(value => value + 1)}>Refresh trace</ConsoleButton>
    </div>}
    {providerId && <ComputeTraceWaterfall key={revision} traceId={traceId} providerId={providerId} createdAt={createdAt}/>}
  </>
}

function ComputeTraceWaterfall({ traceId, providerId, createdAt }: {traceId: string; providerId: string; createdAt: string}) {
  const fetchTrace = useCallback((id: string, signal: AbortSignal) => {
    const end = Math.floor(Date.now() / 1000)
    const created = Math.floor(new Date(createdAt).getTime() / 1000)
    const start = Math.max(end - 30 * 86400, Math.min(end - 60, (Number.isFinite(created) ? created : end) - 60))
    return consoleInsightsClient.query({ providerId, kind: "traces", traceId: id, query: "{}", start, end, step: 60 }, signal)
  }, [providerId, createdAt])
  return <TraceFetcherProvider fetchTrace={fetchTrace}><TraceWaterfall traceId={traceId}/></TraceFetcherProvider>
}
