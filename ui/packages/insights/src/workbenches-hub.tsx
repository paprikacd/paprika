"use client"

import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react"
import type { InsightsClient } from "./client"
import { GammaButton } from "./gamma/button"
import { LineState, PageHead } from "./page/page"
import { isBuiltInSample, isSampleWorkspace } from "./sample-workspace"
import type { Provider } from "./schema"
import type { Query } from "./workbenches/bench-data"
import { InvestigateBench } from "./workbenches/investigate-bench"
import type { LiveId } from "./workbenches/live-views"
import { Questions, type BenchId, type ViewId } from "./workbenches/questions"
import { SignalsBench } from "./workbenches/signals-bench"
import type { UnreadId } from "./workbenches/unread-view"
import { SampleOperationsProvider } from "./workspace-events-context"

// Each view opens on request, so its code and styles load then.
const LiveView = lazy(() => import("./workbenches/live-views"))
const UnreadView = lazy(() => import("./workbenches/unread-view"))

const LIVE: ReadonlySet<ViewId> = new Set<LiveId>(["profiles", "costs", "journey"])
const UNREAD: ReadonlySet<ViewId> = new Set<UnreadId>(["service", "depends", "coverage", "labels", "releases"])
const NONE: ReadonlySet<ViewId> = new Set()

const sampleQuery: Query = async (request, signal) => (await import("./repository-workspace")).repositoryWorkspaceQuery(request, signal)

const slowestOf = (service: string) => `histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service="${service}"}[5m]))) * 1000`

export interface WorkbenchesHubProps {
  client: InsightsClient
  providers: Provider[]
  onClose?: () => void
}

export function WorkbenchesHub(props: WorkbenchesHubProps) {
  if (!isBuiltInSample(props.providers)) return <Workbenches {...props} />
  return (
    <SampleOperationsProvider>
      <Workbenches {...props} />
    </SampleOperationsProvider>
  )
}

/** Which of the questions nothing connected can answer. */
function sentence(missing: readonly string[]): string {
  if (missing.length === 0) return "Five kinds of question, each with a source to answer it. Pick one."
  const list = missing.length === 1 ? missing[0] : `${missing.slice(0, -1).join(", ")} and ${missing.at(-1)}`
  return `Five kinds of question. Nothing is connected yet that knows about ${list}.`
}

function Workbenches({ client, providers, onClose }: WorkbenchesHubProps) {
  const sample = isSampleWorkspace(providers)
  const builtIn = isBuiltInSample(providers)
  const [bench, setBench] = useState<BenchId>("why")
  const [view, setView] = useState<ViewId | null>(null)
  const top = useRef<HTMLDivElement>(null)
  const moved = useRef(false)

  const live = client.query
  const query = useCallback<Query>((...asked) => (builtIn ? sampleQuery(...asked) : live(...asked)), [builtIn, live])
  const ofType = (type: string) => providers.find((provider) => provider.type === type)
  const [metrics, profiles, costs, uptime] = [providers.find((provider) => provider.capabilities.includes("metrics")), ofType("pyroscope"), ofType("opencost"), ofType("uptime")]
  const service = sample ? "payments" : ""

  const open = (target: BenchId | ViewId) => {
    if (target === "why" || target === "together") return setBench(target)
    moved.current = true
    setView(target)
  }
  const back = () => {
    moved.current = true
    setView(null)
  }
  // A change of page starts at its top, for the eye and for a screen reader.
  useEffect(() => {
    if (!moved.current) return
    moved.current = false
    top.current?.focus({ preventScroll: true })
    top.current?.scrollIntoView?.({ block: "start" })
  }, [view])

  const from = (provider: Provider | undefined, words: string, none: string) => (sample ? "An example of what it shows." : provider ? `${words} ${provider.name}.` : none)
  const missing = sample
    ? []
    : [
        [metrics, "metrics"],
        [profiles, "processor time"],
        [costs, "cost"],
        [uptime, "getting through"],
      ].flatMap(([provider, name]) => (provider ? [] : [name as string]))

  return (
    <div ref={top} tabIndex={-1} style={{ outline: "none" }} data-view={view ?? "workbenches"}>
      {view ? (
        <Suspense fallback={<LineState kind="loading" title="Opening" />}>
          {LIVE.has(view) ? (
            <LiveView
              key={view}
              view={view as LiveId}
              sample={sample}
              onBack={back}
              client={client}
              query={query}
              provider={view === "profiles" ? profiles : view === "costs" ? costs : uptime}
              service={service}
            />
          ) : (
            <UnreadView key={view} view={view as UnreadId} sample={sample} onBack={back} />
          )}
        </Suspense>
      ) : (
        <section aria-label="Workbenches">
          <PageHead
            line={false}
            title="Workbenches"
            say={sample ? "Five kinds of question. Pick one and it opens here." : sentence(missing)}
            actions={
              onClose ? (
                <GammaButton variant="quiet" onClick={onClose}>
                  Dashboards
                </GammaButton>
              ) : undefined
            }
          />
          <Questions
            open={bench}
            onOpen={open}
            unread={sample ? NONE : UNREAD}
            notes={[
              "Every signal of one service, in the order it happened.",
              "Divide them, or see how far apart they are.",
              from(profiles, "Read from", "No profile source is connected."),
              from(costs, "Spending, read from", "No cost source is connected."),
              from(uptime, "Checks, read from", "No uptime source is connected."),
            ]}
          />
          {bench === "why" ? (
            <InvestigateBench providers={providers} query={query} queryLogs={builtIn ? undefined : client.queryLogs} initialService={service} />
          ) : (
            <SignalsBench providers={providers} query={query} first={sample ? slowestOf("payments") : "up"} second={sample ? slowestOf("checkout") : "up"} />
          )}
        </section>
      )}
    </div>
  )
}
