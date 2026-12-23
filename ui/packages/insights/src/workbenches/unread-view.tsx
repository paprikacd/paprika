import { useState, type ReactNode } from "react"
import { CardinalityComparisonView } from "../cardinality-comparison-view"
import { DependencyComparisonView } from "../dependency-comparison-view"
import { EvidenceCoverageView } from "../evidence-coverage-view"
import { GammaButton } from "../gamma/button"
import { LineState } from "../page/page"
import { ReleaseComparisonView } from "../release-comparison-view"
import { ServiceInvestigationView } from "../service-investigation-view"
import { BenchHead, type BenchFrame } from "./bench"
import { exampleCoverage, exampleDependencies, exampleLabels, exampleReleases, exampleService } from "./examples"
import type { ViewId } from "./questions"
import "../lazy-style-boundary.css?benches"
import styles from "./benches.module.css"

export type UnreadId = Extract<ViewId, "service" | "depends" | "coverage" | "labels" | "releases">

const VIEWS: Record<UnreadId, { title: string; say: string; why: ReactNode; about: string; show: (frame: BenchFrame) => ReactNode }> = {
  service: {
    title: "Why was it slow?",
    say: "One service over one hour: how slow, how busy, and how much failed at the minute you choose.",
    why: "Paprika does not gather these readings for one service yet. The first question on the Workbenches page reads what it can.",
    about: "checkout-api and every number here are made up.",
    show: (frame) => <ExampleService frame={frame} />,
  },
  depends: {
    title: "What it depends on",
    say: "Which services call which, before and after a change.",
    why: "Paprika reads single traces, and does not build a map of calls from them yet.",
    about: "These services and their times are made up.",
    show: (frame) => <DependencyComparisonView input={exampleDependencies()} frame={frame} />,
  },
  coverage: {
    title: "What do we actually know?",
    say: "Which signals came, which should have, and which nobody collects.",
    why: "Paprika does not keep a record of what each source should have sent, so it cannot say what is missing.",
    about: "These services and what they sent are made up.",
    show: (frame) => <EvidenceCoverageView matrix={exampleCoverage()} frame={frame} />,
  },
  labels: {
    title: "Which label makes the series?",
    say: "How many series a metric had and has, and which label makes them.",
    why: "Paprika counts one metric at a time, and only when you ask. Open a metric in the metric inspector and choose Compare snapshots to count it twice.",
    about: "The metrics and their counts are made up.",
    show: (frame) => <ExampleLabels frame={frame} />,
  },
  releases: {
    title: "Two releases compared",
    say: "Two releases under the same requests: how much more one fails, and whether it is fair to say so.",
    why: "Paprika does not split requests by release yet.",
    about: "The releases, their requests and their failures are made up.",
    show: (frame) => <ReleaseComparisonView input={exampleReleases()} frame={frame} />,
  },
}

/** These build large inputs, so they build them once. */
function ExampleLabels({ frame }: { frame: BenchFrame }) {
  const [pair] = useState(exampleLabels)
  return <CardinalityComparisonView {...pair} frame={frame} />
}
function ExampleService({ frame }: { frame: BenchFrame }) {
  const [input] = useState(exampleService)
  return <ServiceInvestigationView input={input} frame={frame} />
}

/** A view that no source feeds yet. It says so, and shows an example when asked, or at once in the sample workspace. */
export default function UnreadView({ view, sample, onBack }: { view: UnreadId; sample: boolean; onBack: () => void }) {
  const [shown, setShown] = useState(sample)
  const { title, say, why, about, show } = VIEWS[view]
  if (shown) return show({ onBack, example: { about, onClose: sample ? undefined : () => setShown(false) } })
  return (
    <section aria-label={title}>
      <BenchHead frame={{ onBack }} line={false} title={title} say={say} />
      <LineState entry kind="empty" title="Nothing to show yet" className={styles.apart} actions={<GammaButton onClick={() => setShown(true)}>Show an example</GammaButton>}>
        {why}
      </LineState>
    </section>
  )
}
