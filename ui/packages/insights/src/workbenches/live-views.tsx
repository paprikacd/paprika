import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import type { InsightsClient } from "../client"
import { CostAllocationView } from "../cost-allocation-view"
import { GammaButton } from "../gamma/button"
import { LineState, Section, type LineStateKind } from "../page/page"
import { Field, Fields } from "../page/parts"
import { ProfileComparisonView } from "../profile-comparison-view"
import { createGatewayProfileFetcher, type LiveProfileFetcher, type LiveProfilePairRequest } from "../profile-source"
import { ProfileSourceWorkbench } from "../profile-source-workbench"
import type { Provider } from "../schema"
import { SyntheticJourneyView } from "../synthetic-journey-view"
import { BenchHead, type BenchFrame } from "./bench"
import { messageOf, readCostOwners, readUptimeChecks, type CostBy, type Query } from "./bench-data"
import { CostBench } from "./cost-bench"
import { exampleCosts, exampleJourney, exampleProfiles } from "./examples"
import { UptimeBench } from "./uptime-bench"
import "../lazy-style-boundary.css?benches"
import styles from "./benches.module.css"

export type LiveId = "profiles" | "costs" | "journey"

interface LiveViewProps {
  client: InsightsClient
  query: Query
  provider: Provider | undefined
  service: string
  frame: BenchFrame
  onExample: () => void
}

/** Reads once on opening and again on request. Only the newest answer counts, and an old one stays while a new one is read. */
function useReading<T>(read: (signal: AbortSignal) => Promise<T>) {
  const [state, setState] = useState<{ data?: T; error?: string; busy: boolean }>({ busy: true })
  const running = useRef<AbortController | null>(null)
  const reload = useCallback(async () => {
    running.current?.abort()
    const controller = new AbortController()
    running.current = controller
    setState((held) => ({ ...held, error: undefined, busy: true }))
    try {
      const data = await read(controller.signal)
      if (!controller.signal.aborted) setState({ data, busy: false })
    } catch (error) {
      if (!controller.signal.aborted) setState((held) => ({ data: held.data, error: messageOf(error, "The source gave no reason."), busy: false }))
    }
  }, [read])
  useEffect(() => {
    void Promise.resolve().then(reload)
    return () => running.current?.abort()
  }, [reload])
  return { ...state, reload: () => void reload() }
}

function Waiting({ frame, name, kind, title, actions, children }: { frame: BenchFrame; name: string; kind: LineStateKind; title: string; actions?: ReactNode; children?: ReactNode }) {
  return (
    <section aria-label={name}>
      <BenchHead frame={frame} line={false} title={name} />
      <LineState entry kind={kind} title={title} className={styles.apart} actions={actions}>
        {children}
      </LineState>
    </section>
  )
}

const example = (onExample: () => void) => <GammaButton onClick={onExample}>Show an example</GammaButton>

function Costs({ query, provider, frame, onExample }: LiveViewProps & { provider: Provider }) {
  const [by, setBy] = useState<CostBy>("namespace")
  const [hours, setHours] = useState(24)
  const read = useCallback((signal: AbortSignal) => readCostOwners(query, provider, by, hours, signal), [query, provider, by, hours])
  const { data, error, busy, reload } = useReading(read)
  const name = "Where the money goes"
  const again = <GammaButton onClick={reload}>Try again</GammaButton>
  if (error)
    return (
      <Waiting frame={frame} name={name} kind="failed" title={`${provider.name} could not be read`} actions={again}>
        {error}
      </Waiting>
    )
  if (!data) return <Waiting frame={frame} name={name} kind="loading" title={`Reading ${provider.name}`} />
  if (data.total <= 0)
    return (
      <Waiting
        frame={frame}
        name={name}
        kind="empty"
        title={`${provider.name} counted no spending`}
        actions={
          <>
            {again}
            {example(onExample)}
          </>
        }
      >
        It answered for the last {hours} hours without any cost in it. A new install takes a while to have some.
      </Waiting>
    )
  return <CostBench costs={data} hours={hours} busy={busy} frame={frame} onBy={setBy} onHours={setHours} onReload={reload} />
}

function Checks({ query, provider, frame, onExample }: LiveViewProps & { provider: Provider }) {
  const read = useCallback((signal: AbortSignal) => readUptimeChecks(query, provider, signal), [query, provider])
  const { data, error, busy, reload } = useReading(read)
  const name = "Can a person get through?"
  const again = <GammaButton onClick={reload}>Try again</GammaButton>
  if (error)
    return (
      <Waiting frame={frame} name={name} kind="failed" title={`${provider.name} could not be read`} actions={again}>
        {error}
      </Waiting>
    )
  if (!data) return <Waiting frame={frame} name={name} kind="loading" title={`Reading ${provider.name}`} />
  if (data.length === 0)
    return (
      <Waiting
        frame={frame}
        name={name}
        kind="empty"
        title={`${provider.name} has no checks`}
        actions={
          <>
            {again}
            {example(onExample)}
          </>
        }
      >
        Once it does, their last results show here.
      </Waiting>
    )
  return <UptimeBench checks={data} source={provider.name} frame={frame} busy={busy} onReload={reload} onExample={onExample} />
}

function Profiles({ client, query, provider, service, frame }: LiveViewProps & { provider: Provider }) {
  const [control, setControl] = useState('process_cpu:cpu:nanoseconds:cpu:nanoseconds{cohort="control"}')
  const [canary, setCanary] = useState('process_cpu:cpu:nanoseconds:cpu:nanoseconds{cohort="canary"}')
  const fetcher = useMemo<LiveProfileFetcher>(() => {
    const compare = client.compareProfiles
    if (!compare) return createGatewayProfileFetcher({ query })
    return async (request, signal) => {
      const answer = await compare(request, signal)
      return { control: answer.control, canary: answer.canary }
    }
  }, [client, query])
  const request = useMemo<LiveProfilePairRequest>(() => {
    const end = new Date()
    return {
      providerId: provider.id,
      service: service.trim() || provider.name,
      environment: "live",
      controlSelector: control,
      canarySelector: canary,
      rangeStartIso: new Date(end.getTime() - 15 * 60_000).toISOString(),
      rangeEndIso: end.toISOString(),
    }
  }, [provider, service, control, canary])
  return (
    <ProfileSourceWorkbench
      frame={frame}
      liveFetcher={fetcher}
      liveRequest={request}
      initialMode="live"
      settings={
        <Section title="What is compared" meta={`from ${provider.name}`}>
          <Fields className={styles.selectors}>
            <Field label="Before">
              <input spellCheck={false} value={control} onChange={(event) => setControl(event.target.value)} />
            </Field>
            <Field label="After">
              <input spellCheck={false} value={canary} onChange={(event) => setCanary(event.target.value)} />
            </Field>
          </Fields>
        </Section>
      }
    />
  )
}

const VIEWS: Record<LiveId, { name: string; needs: string; why: string; about: string; Live: (props: LiveViewProps & { provider: Provider }) => ReactNode; show: (frame: BenchFrame) => ReactNode }> = {
  profiles: {
    name: "Where processor time goes",
    needs: "No profile source is connected",
    why: "Connect Pyroscope under Sources to compare where two versions spend their time.",
    about: "The releases, functions and samples are made up.",
    Live: Profiles,
    show: (frame) => <ProfileComparisonView {...exampleProfiles()} frame={frame} />,
  },
  costs: {
    name: "Where the money goes",
    needs: "No cost source is connected",
    why: "Connect OpenCost under Sources to see who the money goes to.",
    about: "The amounts and the requests are made up.",
    Live: Costs,
    show: (frame) => <CostAllocationView input={exampleCosts()} frame={frame} />,
  },
  journey: {
    name: "Can a person get through?",
    needs: "No uptime source is connected",
    why: "Connect an uptime source under Sources to see whether its checks get through.",
    about: "The journey, its places and its tries are made up.",
    Live: Checks,
    show: (frame) => <ExampleJourney frame={frame} />,
  },
}

function ExampleJourney({ frame }: { frame: BenchFrame }) {
  const [journey] = useState(exampleJourney)
  return <SyntheticJourneyView {...journey} frame={frame} />
}

/** A view with a real source. Without one it says which to connect, and shows an example only when asked or in the sample workspace. */
export default function LiveView({ view, sample, onBack, ...props }: Omit<LiveViewProps, "frame" | "onExample"> & { view: LiveId; sample: boolean; onBack: () => void }) {
  const [shown, setShown] = useState(sample)
  const { name, needs, why, about, Live, show } = VIEWS[view]
  const onExample = () => setShown(true)
  if (shown) return show({ onBack, example: { about, onClose: sample ? undefined : () => setShown(false) } })
  if (!props.provider)
    return (
      <Waiting frame={{ onBack }} name={name} kind="empty" title={needs} actions={example(onExample)}>
        {why}
      </Waiting>
    )
  return <Live {...props} provider={props.provider} frame={{ onBack }} onExample={onExample} />
}
