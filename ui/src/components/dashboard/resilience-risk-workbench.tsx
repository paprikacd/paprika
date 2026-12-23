"use client"

import Link from "next/link"
import { useCallback, useMemo, useRef, useState, type CSSProperties } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type {
  ResilienceRiskConcern,
  ResilienceRiskWorkspace,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { useLineEntry } from "@/components/line/line-link"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

import { Id, plainFacts, plainWords } from "./page-bits"
import { ReadState, useRead } from "./use-read"

/** As many as fit beside each other with their names. */
const DRAWN = 5
const LINE_Y = 214

const isSeen = (risk: ResilienceRiskConcern) => risk.epistemicKind === "observed_degradation"

/** The kind stands in the line under it already. */
const shortTitle = (title: string) => title.replace(/^(Application|Cluster|Rollout) /, "")

const age = (seconds: number) =>
  seconds < 120 ? `${seconds} seconds ago` : `${Math.round(seconds / 60)} minutes ago`

export function riskSentence(risks: readonly ResilienceRiskConcern[]): string {
  const seen = risks.filter(isSeen).length
  const shows =
    seen === 0
      ? "None of them shows in the data yet."
      : seen === risks.length
        ? risks.length === 1
          ? "It shows in the data already."
          : "All of them show in the data already."
        : `${seen} of them ${seen === 1 ? "shows" : "show"} in the data already.`
  return `${risks.length} ${risks.length === 1 ? "risk" : "risks"}. ${shows} Paprika only suggests. A person starts everything.`
}

/**
 * How its warnings have done so far. The server sends zeros until a warning has
 * been followed up, and nothing measured is not the same as never wrong.
 */
export function trackRecord(workspace: ResilienceRiskWorkspace): string {
  const found = workspace.evaluation
  if (!found) return ""
  const looked = `${found.evaluatedScenarios} ${found.evaluatedScenarios === 1 ? "thing was" : "things were"} looked at.`
  if (found.verifiedExperimentsCount === 0) {
    return `${looked} No warning has been followed up yet, so nobody knows how often they are right.`
  }
  return `${looked} So far warnings came ${found.usefulLeadTimeMinutes} minutes early, ${Math.round(found.falseAlarmRate * 100)}% were false alarms, and ${found.verifiedExperimentsCount} tries proved something.`
}

/** What may break next, what speaks for it and against it, and a safe way to find out. */
export function ResilienceRiskWorkbench({ namespace, project }: { namespace: string; project: string }) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const read = useCallback(
    async () => (await client.getResilienceRiskWorkspace({ namespace, project })).workspace,
    [client, namespace, project]
  )
  const { value: workspace, loading, error, reload } = useRead(read, "Failed to load resilience workspace")
  const [picked, setPicked] = useState("")

  if (!workspace) {
    return (
      <>
        <PageHead title="What may break next" line={false} />
        <ReadState what="the risks" loading={loading} error={error} onRetry={() => void reload()} />
      </>
    )
  }

  const risks = workspace.concerns
  const again = <ConsoleButton onClick={() => void reload()}>Look again</ConsoleButton>

  if (risks.length === 0) {
    const looked = workspace.evaluation?.evaluatedScenarios ?? 0
    return (
      <>
        <PageHead
          title="What may break next"
          say={looked > 0 ? "Nothing stands out." : "There was nothing to look at."}
          line={false}
          actions={again}
        />
        <LineState
          kind="empty"
          title={looked > 0 ? "No risk was found" : "Nothing to look at yet"}
          className="mt-6"
        >
          {looked > 0
            ? `Paprika looked at ${looked} applications, clusters and rollouts and found nothing that is unwell, has drifted or has no way back. That is what it can see, not a promise.`
            : "Once there are applications, clusters or rollouts here, Paprika looks for what is unwell, has drifted or has no way back."}
        </LineState>
      </>
    )
  }

  const risk = risks.find((item) => item.concernId === picked) ?? risks[0]

  return (
    <div>
      <PageHead title="What may break next" say={riskSentence(risks)} line={false} actions={again} />
      <RiskLine risks={risks.slice(0, DRAWN)} selected={risk.concernId} onSelect={setPicked} />

      <div className="mt-6 grid items-start gap-x-10 gap-y-9 lg:grid-cols-2 xl:grid-cols-[minmax(0,5fr)_minmax(0,4fr)_minmax(0,4fr)]">
        <Section
          title="Why it may happen"
          actions={
            <StatusPill
              tone={isSeen(risk) ? "degraded" : "pending"}
              label={isSeen(risk) ? "Seen in the data" : "Worked out"}
            />
          }
        >
          <p className="text-[17px] leading-[25px] text-pretty">{plainFacts(risk.rankingRationale)}</p>
          <Points items={risk.supportingEvidence} />
        </Section>
        <Section title="Why it may not">
          <Points items={risk.contradictingEvidence} none="Nothing speaks against it." />
          <Facts
            className="mt-2 border-t border-rule pt-3 text-note"
            items={[
              { label: "About", value: <Id>{risk.targetResource}</Id> },
              { label: "Kind", value: plainWords(risk.riskClass) },
              { label: "Read from", value: risk.sourceOwner.replace(/^#\d+\s*/, "") },
              { label: "Covers", value: risk.coverageSummary },
              { label: "Measured", value: age(risk.freshnessSeconds) },
            ].filter((item) => item.value)}
          />
        </Section>
        <Section title="A safe way to find out" className="lg:max-xl:col-span-2">
          <p className="text-[17px] leading-[25px] text-pretty">{risk.proposedExperiment}</p>
          <p className="pt-2 text-note text-(--text-secondary)">{plainFacts(risk.autonomousActionPolicy)}</p>
          <p className="pt-1 text-note text-muted-foreground">
            <Id>{risk.targetBoundPlanRef.replace(/^#\d+\//, "")}</Id>
          </p>
          <div className="pt-4">
            <Link href="/dashboard/pipelines/intelligence/recovery/" className={consoleButtonClass()}>
              See the ways out
            </Link>
          </div>
        </Section>
      </div>

      {risks.length > DRAWN ? (
        <Section title={`All ${risks.length}`} className="mt-9">
          <ol>
            {risks.map((item) => (
              <li key={item.concernId} className="border-b border-rule last:border-b-0">
                <button
                  type="button"
                  aria-pressed={item.concernId === risk.concernId}
                  onClick={() => setPicked(item.concernId)}
                  className="group flex min-h-11 w-full cursor-pointer flex-wrap items-baseline gap-x-4 py-2 text-left"
                >
                  <span className="w-6 flex-none text-muted-foreground tabular-nums">{item.rank}</span>
                  <b
                    className={cn(
                      "mr-auto min-w-0 flex-1 basis-60 font-medium underline-offset-4 group-hover:underline",
                      item.concernId === risk.concernId && "underline decoration-2",
                    )}
                  >
                    {item.title}
                  </b>
                  <span className="text-note text-(--text-secondary)">
                    {isSeen(item) ? "Seen in the data" : "Worked out"}
                  </span>
                </button>
              </li>
            ))}
          </ol>
        </Section>
      ) : null}

      <p className="pt-8 text-note text-muted-foreground">
        {trackRecord(workspace)} {workspace.noAutoRemediationNotice}
      </p>
    </div>
  )
}

function Points({ items, none = "Nothing was written down." }: { items: readonly string[]; none?: string }) {
  if (items.length === 0) return <p className="pt-1 text-(--text-secondary)">{none}</p>
  return (
    <ul>
      {items.map((item) => (
        <li key={item} className="border-b border-rule py-2 last:border-b-0">
          {plainFacts(item)}
        </li>
      ))}
    </ul>
  )
}

/**
 * The first risks, most pressing first. One that shows in the data stands high
 * on a solid stem; one that was only worked out stays low, on dots.
 */
function RiskLine({
  risks,
  selected,
  onSelect,
}: {
  risks: readonly ResilienceRiskConcern[]
  selected: string
  onSelect: (id: string) => void
}) {
  const ref = useRef<HTMLDivElement>(null)
  useLineEntry(ref)
  return (
    <div className="relative mt-5 sm:h-[232px] lg:-ml-2">
      <div
        ref={ref}
        aria-hidden="true"
        data-line-entry
        className="absolute inset-x-0 hidden h-[5px] bg-line sm:block"
        style={{ top: LINE_Y - 2.5 }}
      />
      <div aria-hidden="true" className="absolute inset-x-0 top-[112px] hidden border-t border-dotted border-rule-strong text-note text-muted-foreground sm:block lg:pl-2">
        <span className="absolute -top-6">Seen in the data</span>
        <span className="absolute top-1.5">Worked out, not seen</span>
      </div>
      <ol aria-label="The first risks, most pressing first">
        {risks.map((risk, index) => {
          const seen = isSeen(risk)
          const top = seen ? 18 : 138
          return (
            <li
              key={risk.concernId}
              style={
                {
                  "--at": `${14 + (index * 86) / risks.length}%`,
                  "--wide": `${Math.max(12, 86 / risks.length - 2)}%`,
                  "--top": `${top}px`,
                } as CSSProperties
              }
              className="relative max-sm:border-b max-sm:border-rule sm:absolute sm:inset-y-0 sm:left-(--at) sm:w-(--wide)"
            >
              <span
                aria-hidden="true"
                className={cn(
                  "absolute left-[13px] hidden sm:block",
                  seen
                    ? index === 0
                      ? "w-[5px] bg-live"
                      : "w-[5px] bg-line"
                    : "border-l-[5px] border-dotted border-line",
                )}
                style={{ top, height: LINE_Y - top }}
              />
              <span
                aria-hidden="true"
                className="absolute left-[7px] hidden size-[18px] rounded-full bg-line sm:block"
                style={{ top: LINE_Y - 9 }}
              />
              <button
                type="button"
                aria-pressed={risk.concernId === selected}
                onClick={() => onSelect(risk.concernId)}
                className="group flex min-h-11 w-full cursor-pointer items-start gap-3 text-left max-sm:py-2 sm:absolute sm:top-(--top) sm:left-0"
              >
                <span
                  className={cn(
                    "flex size-[31px] flex-none items-center justify-center rounded-full font-cond text-[18px] font-semibold",
                    seen
                      ? index === 0
                        ? "bg-live text-primary-foreground"
                        : "bg-inverse text-on-inverse"
                      : "border-[4px] border-line bg-background",
                  )}
                >
                  {risk.rank}
                </span>
                <span className="min-w-0">
                  <b
                    className={cn(
                      "font-cond text-count leading-[22px] font-semibold break-words underline-offset-[3px] group-hover:underline",
                      seen ? "line-clamp-3" : "line-clamp-2",
                      risk.concernId === selected && "underline decoration-2",
                    )}
                  >
                    {shortTitle(risk.title)}
                  </b>
                  <span className="block truncate text-note text-(--text-secondary) max-sm:whitespace-normal">
                    {seen ? "" : "Worked out. "}
                    {risk.targetResource}
                  </span>
                </span>
              </button>
            </li>
          )
        })}
      </ol>
    </div>
  )
}
