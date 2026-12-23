"use client"

import { useMemo, useState } from "react"
import {
  compareDependencyWindows,
  type CanonicalServiceIdentity,
  type ComparedDependencyEdge,
  type DependencyComparisonInput,
  type DependencyComparisonResult,
  type EdgeChangeStatus,
} from "./dependency-comparison"
import { Facts, PageBody, Section } from "./page/page"
import { Columns, PlainTable, Segments, StateMark, TabbedSection, type MarkKind } from "./page/parts"
import { BenchHead, Caution, Choices, Note, SubHead, type BenchFrame } from "./workbenches/bench"
import { ConnectionMap, type MapSide } from "./workbenches/connection-map"
import "./lazy-style-boundary.css?dependency-comparison-view"
import styles from "./dependency-comparison-view.module.css"

export interface DependencyComparisonViewProps {
  input: DependencyComparisonInput
  frame?: BenchFrame
}

const STATUS: Record<EdgeChangeStatus, { kind: MarkKind; words: string }> = {
  persisting: { kind: "ok", words: "As before" },
  changed: { kind: "warn", words: "Changed" },
  newly_observed: { kind: "live", words: "New" },
  no_longer_observed: { kind: "gone", words: "Not seen now" },
}

const nameOf = (edge: ComparedDependencyEdge) => `${edge.source.service} to ${edge.target.service}`
const placeOf = (identity: CanonicalServiceIdentity) => `${identity.environment}, ${identity.provider}`
const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

function sentence(result: DependencyComparisonResult): string {
  const { counts, defaultPath: path } = result
  const first = path?.labels[0]
  const last = path?.labels.at(-1)
  const between = path?.labels.slice(1, -1).join(" and ")
  if (path?.summaryStatus === "newly_observed" && between && path.relatedNoLongerObserved.some((edge) => edge.source.service === first && edge.target.service === last)) {
    return `${first} now reaches ${last} through ${between}, and was not seen calling it directly again.`
  }
  const parts = [
    counts.newlyObserved ? `${count(counts.newlyObserved, "connection is", "connections are")} new` : "",
    counts.noLongerObserved ? `${count(counts.noLongerObserved, "was", "were")} not seen again` : "",
    counts.changed ? `${counts.changed} changed` : "",
  ].filter(Boolean)
  return parts.length ? `${parts.join(", ")}.` : "The same connections were seen in both windows."
}

function titleOf(result: DependencyComparisonResult): string {
  const callers = result.nodes.filter((node) => node.layer === 0)
  return callers.length === 1 ? `What ${callers[0]!.identity.service} talks to` : "Who talks to whom"
}

function Connections({
  edges,
  chosen,
  onChoose,
}: {
  edges: readonly ComparedDependencyEdge[]
  chosen: string | null
  onChoose: (key: string) => void
}) {
  const measured = edges.some((edge) => edge.metricDelta !== null)
  const places = new Set(edges.flatMap((edge) => [placeOf(edge.source), placeOf(edge.target)]))
  return (
    <PlainTable label="Every connection">
      <thead>
        <tr>
          <th scope="col">Who calls whom</th>
          <th scope="col">State</th>
          <th scope="col">Before</th>
          <th scope="col">After</th>
          {measured ? (
            <th scope="col" data-num>
              Difference
            </th>
          ) : null}
        </tr>
      </thead>
      <tbody>
        {edges.map((edge) => {
          const metric = edge.metricDelta
          const seen = (present: boolean, value?: number) =>
            present ? (value === undefined ? "Seen" : `${value} ${metric?.unit ?? ""}`) : "Not seen"
          return (
            <tr key={edge.canonicalKey} data-chosen={edge.canonicalKey === chosen}>
              <td>
                <button type="button" className={styles.name} aria-pressed={edge.canonicalKey === chosen} onClick={() => onChoose(edge.canonicalKey)}>
                  {edge.source.service} <i>to</i> {edge.target.service}
                </button>
                {places.size > 1 ? <small className={styles.place}>{placeOf(edge.source)}</small> : null}
              </td>
              <td>
                <StateMark kind={STATUS[edge.status].kind}>{STATUS[edge.status].words}</StateMark>
              </td>
              <td data-quiet>{seen(edge.presentBefore, metric?.beforeValue)}</td>
              <td>{seen(edge.presentAfter, metric?.afterValue)}</td>
              {measured ? (
                <td data-num>
                  {metric === null || edge.presentBefore !== edge.presentAfter ? "" : metric.compatible ? `${metric.delta! > 0 ? "+" : ""}${metric.delta} ${metric.unit}` : "Not comparable"}
                </td>
              ) : null}
            </tr>
          )
        })}
      </tbody>
    </PlainTable>
  )
}

/** Which services were seen calling which, before and after. */
export function DependencyComparisonView({ input, frame }: DependencyComparisonViewProps) {
  const result = useMemo(() => compareDependencyWindows(input), [input])
  const { counts, limits, defaultPath: path } = result
  const [side, setSide] = useState<MapSide>("changed")
  const [scope, setScope] = useState<"all" | "differs">("all")
  const [picked, setPicked] = useState<string | null>(null)
  const chosen =
    result.edges.find((edge) => edge.canonicalKey === picked) ??
    path?.edges[0] ??
    result.edges.find((edge) => edge.status === "newly_observed") ??
    result.edges[0] ??
    null
  const rows = scope === "all" ? result.edges : result.edges.filter((edge) => edge.status !== "persisting")
  const onPath = path && chosen && path.edges.some((edge) => edge.canonicalKey === chosen.canonicalKey)

  return (
    <section aria-label="What talks to what" data-window-eligible={result.windowEligible ? "true" : "false"}>
      <BenchHead frame={frame} line={false} title={titleOf(result)} say={sentence(result)} />
      <Choices>
        <Segments<MapSide>
          label="Which window"
          value={side}
          onChange={setSide}
          options={[
            { value: "changed", label: "What changed" },
            { value: "before", label: "Before" },
            { value: "after", label: "After" },
          ]}
        />
        <span>Before is {result.beforeWindow.label}</span>
        <span>After is {result.afterWindow.label}</span>
      </Choices>
      {result.windowEligible ? null : <Caution>The two windows were not read the same way, so take the differences with care.</Caution>}
      {limits.collapsedNodes > 0 || limits.collapsedEdges > 0 ? (
        <Caution data-testid="graph-limit-disclosure">
          The map holds {limits.maxNodes} services and {limits.maxEdges} connections. {count(limits.collapsedNodes, "service", "services")} and{" "}
          {count(limits.collapsedEdges, "connection", "connections")} are left out.
        </Caution>
      ) : null}
      <ConnectionMap nodes={result.nodes} edges={result.edges} path={path?.nodeIds ?? []} side={side} chosen={chosen?.canonicalKey ?? null} onChoose={setPicked} />
      <PageBody>
        <Columns widths="minmax(0, 2.4fr) minmax(0, 1fr)">
          <Section
            title="Every connection"
            actions={
              <Segments
                label="Which connections"
                value={scope}
                onChange={setScope}
                options={[
                  { value: "all", label: "All" },
                  { value: "differs", label: "Only what differs" },
                ]}
              />
            }
          >
            <p className={styles.counts} data-testid="dependency-ledger-counts">
              <span data-testid="count-before">{counts.before} before</span>, <span data-testid="count-after">{counts.after} after</span>.{" "}
              <span data-testid="count-newly-observed">{counts.newlyObserved} new</span>,{" "}
              <span data-testid="count-no-longer-observed">{counts.noLongerObserved} not seen now</span>,{" "}
              {counts.changed > 0 ? (
                <>
                  <span data-testid="count-changed">{counts.changed} changed</span>,{" "}
                </>
              ) : null}
              <span data-testid="count-persisting">{counts.persisting} as before</span>.
            </p>
            <Connections edges={rows} chosen={chosen?.canonicalKey ?? null} onChoose={setPicked} />
          </Section>
          <TabbedSection
            label="About the chosen connection"
            tabs={[
              {
                id: "means",
                label: "This connection",
                content: chosen ? (
                  <>
                    <SubHead>{nameOf(chosen)}</SubHead>
                    <Facts
                      items={[
                        { label: "State", value: STATUS[chosen.status].words },
                        { label: "Caller", value: placeOf(chosen.source) },
                        { label: "Called", value: placeOf(chosen.target) },
                        ...(chosen.metricDelta?.definition ? [{ label: "Measured", value: chosen.metricDelta.definition }] : []),
                        ...(chosen.metricDelta?.incompatibilityReason && chosen.presentBefore === chosen.presentAfter ? [{ label: "Not compared", value: chosen.metricDelta.incompatibilityReason }] : []),
                        ...(onPath ? [{ label: "On the way", value: <code data-testid="selected-path-chain">{path.labels.join(" / ")}</code> }] : []),
                      ]}
                    />
                    {path && path.relatedNoLongerObserved.length > 0 ? (
                      <p className={styles.gone} data-testid="related-no-longer-observed">
                        {path.relatedNoLongerObserved.map(nameOf).join(", ")} {path.relatedNoLongerObserved.length === 1 ? "was" : "were"} not seen in the window after.
                      </p>
                    ) : null}
                    <Note>Not seen now does not mean removed, and it does not mean no traffic. It was only not seen in that window.</Note>
                  </>
                ) : (
                  <Note>No connection was seen in either window.</Note>
                ),
              },
              {
                id: "know",
                label: "How we know",
                content: (
                  <>
                    <Facts
                      items={[
                        { label: "Traces kept before", value: result.beforeWindow.samplingPolicy ?? "Not reported" },
                        { label: "Traces kept after", value: result.afterWindow.samplingPolicy ?? "Not reported" },
                        {
                          label: "Calls that could not be paired",
                          value: `${result.beforeWindow.pairingFailures ?? "Not reported"} before, ${result.afterWindow.pairingFailures ?? "not reported"} after`,
                        },
                      ]}
                    />
                    {result.eligibilityNotes.map((note) => (
                      <Note key={note}>{note}</Note>
                    ))}
                    <Note>A window says what was seen in it, not when a connection first appeared.</Note>
                  </>
                ),
              },
            ]}
          />
        </Columns>
      </PageBody>
    </section>
  )
}
