"use client"

import { useCallback, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type { MissionDashboardPlan } from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { PageHead } from "@/components/line/page-head"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"

import { FlowTrack, type FlowStop } from "./flow-track"
import { Code, Id, Notice, plainFacts, plainWords } from "./page-bits"
import { ReadState, useRead } from "./use-read"
import { ViewTabs } from "./view-tabs"

type Tab = "repairs" | "charts" | "fields"

const FIRST_QUESTION = "Investigate service latency and release health"
const CAPABILITIES = ["timeseries", "trace_waterfall", "diff_ledger"]

const count = (many: number, one: string, more = `${one}s`) => `${many} ${many === 1 ? one : more}`

/** "Request latency p95 — checkout" says the application on every chart. */
const chartName = (title: string) => title.split(" — ")[0]

const FIELD_ID = "field:"
const CHART_ID = "chart:"

/** What was looked for, and the charts each source gives. A source that is not there leads nowhere. */
export function missionStops(plan: MissionDashboardPlan): FlowStop[] {
  return [
    ...plan.discoveredFields.map((field): FlowStop => ({
      id: FIELD_ID + field.fieldName,
      label: field.fieldName,
      after: [],
      state: field.available ? "done" : "fail",
      stateLabel: field.available ? "found" : "not there",
      note: field.available ? field.provider : "Not there",
    })),
    ...plan.widgets.map((chart): FlowStop => ({
      id: CHART_ID + chart.widgetId,
      label: chartName(chart.title),
      after: plan.discoveredFields
        .filter((field) => field.available && field.provider === chart.provenance)
        .map((field) => FIELD_ID + field.fieldName),
      state: "next",
      stateLabel: "draft",
      note: chart.population,
    })),
  ]
}

/** A question in, a dashboard out: a draft, and nothing is saved. */
export function MissionDashboardWorkbench({ namespace, project }: { namespace: string; project: string }) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const [objective, setObjective] = useState(FIRST_QUESTION)
  const [tab, setTab] = useState<Tab>("repairs")
  const [picked, setPicked] = useState("")
  const [busy, setBusy] = useState(false)

  const compile = useCallback(
    async (question: string) =>
      (
        await client.compileMissionDashboard({
          namespace,
          project,
          objective: question,
          requestedCapabilities: CAPABILITIES,
        })
      ).plan,
    [client, namespace, project]
  )
  const first = useCallback(() => compile(FIRST_QUESTION), [compile])
  const { value: plan, setValue: setPlan, loading, error, setError, reload } = useRead(
    first,
    "Failed to compile mission dashboard"
  )

  const draft = async () => {
    setBusy(true)
    try {
      const next = await compile(objective)
      if (next) setPlan(next)
      setPicked("")
      setError(null)
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to compile mission dashboard")
    } finally {
      setBusy(false)
    }
  }

  const found = plan?.discoveredFields.filter((field) => field.available).length ?? 0
  const say = plan
    ? `${found} of ${count(plan.discoveredFields.length, "source")} found, ${count(plan.repairs.length, "thing")} to put right, ${count(plan.widgets.length, "chart")}. ${plainFacts(plan.windowSummary)}.`
    : undefined
  const chosen = plan?.widgets.find((chart) => CHART_ID + chart.widgetId === picked)

  return (
    <div>
      <PageHead title="Ask, and get a dashboard" say={say} line={false} />
      <form
        className="flex flex-wrap items-end gap-3 pt-6"
        onSubmit={(event) => {
          event.preventDefault()
          void draft()
        }}
      >
        <label className="grid min-w-0 flex-1 basis-72 gap-1 text-note text-muted-foreground">
          What do you want to find out?
          {/* The hidden copy of the question gives the field its height, so a long one wraps and is never cut off.
              A field clips at its own edge, so a line is tall enough for the tail of a g: 32px would shave it. */}
          <span
            data-question={objective}
            className="grid min-w-0 border-b-2 border-rule-strong py-1 font-cond text-stat leading-9 font-semibold text-foreground after:invisible after:col-start-1 after:row-start-1 after:break-words after:whitespace-pre-wrap after:content-[attr(data-question)_'_'] focus-within:border-line"
          >
            <textarea
              rows={1}
              value={objective}
              onChange={(event) => setObjective(event.target.value.replace(/\n+/g, " "))}
              onKeyDown={(event) => {
                if (event.key !== "Enter" || event.nativeEvent.isComposing) return
                event.preventDefault()
                event.currentTarget.form?.requestSubmit()
              }}
              className="col-start-1 row-start-1 block w-full min-w-0 resize-none overflow-hidden border-0 bg-transparent p-0 break-words outline-none"
            />
          </span>
        </label>
        <ConsoleButton type="submit" tone="primary" disabled={busy || objective.trim() === ""}>
          {busy ? "Drafting it" : "Draft it"}
        </ConsoleButton>
      </form>
      {error && plan ? (
        <Notice tone="fail" className="pt-3">
          {error}
        </Notice>
      ) : null}

      {plan ? (
        <>
          <FlowTrack
            stops={missionStops(plan)}
            tieOf={(from, to) => {
              if (from !== null) return "solid"
              const field = plan.discoveredFields.find((item) => FIELD_ID + item.fieldName === to)
              return field && !field.available ? "dotted" : "solid"
            }}
            selected={picked || null}
            onSelect={(id) => {
              setPicked(id)
              setTab(id.startsWith(CHART_ID) ? "charts" : "fields")
            }}
            label="From the sources to the charts"
            className="mt-6"
          />

          <div className="mt-6 grid items-start gap-x-10 gap-y-9 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
            <section aria-label="The draft" className="min-w-0 border-t-2 border-line pt-1">
              <ViewTabs
                label="The draft"
                tabs={[
                  { value: "repairs" as const, label: "To put right", count: plan.repairs.length },
                  { value: "charts" as const, label: "Charts", count: plan.widgets.length },
                  { value: "fields" as const, label: "Sources", count: plan.discoveredFields.length },
                ]}
                value={tab}
                onValueChange={setTab}
                className="mb-1"
              />
              {tab === "repairs" ? <Repairs plan={plan} /> : null}
              {tab === "charts" ? <Charts plan={plan} picked={chosen?.widgetId ?? ""} /> : null}
              {tab === "fields" ? <Fields plan={plan} /> : null}
            </section>

            <section aria-label="How good is the draft" className="min-w-0 border-t-2 border-line pt-3">
              <h2 className="pb-1 font-cond text-board leading-7 font-semibold">How good it is</h2>
              <Score label="Sources there" value={plan.evaluation?.completenessScore} />
              <Score label="Charts tied to the right source" value={plan.evaluation?.bindingCorrectnessScore} />
              <p className="flex gap-4 border-b border-rule py-2">
                <span className="mr-auto">Changes it still needs</span>
                <b className="font-medium tabular-nums">
                  {plan.evaluation ? plan.evaluation.correctionEffortEdits : "Not scored"}
                </b>
              </p>
              <p className="pt-3 text-(--text-secondary)">
                {plan.draftOnly && !plan.autoSaved
                  ? "This is only a draft. Nothing is saved until a person saves it."
                  : "This one was saved."}
              </p>
              <p className="pt-2 text-note text-muted-foreground">{plan.applySaveNotice}</p>
            </section>
          </div>
        </>
      ) : (
        <ReadState what="the sources" loading={loading} error={error} onRetry={() => void reload()} />
      )}
    </div>
  )
}

function Score({ label, value }: { label: string; value: number | undefined }) {
  return (
    <p className="flex gap-4 border-b border-rule py-2">
      <span className="mr-auto">{label}</span>
      <b className="font-medium tabular-nums">
        {value === undefined ? "Not scored" : `${Math.round(value * 100)}%`}
      </b>
    </p>
  )
}

const ROW = "border-b border-rule py-2.5 last:border-b-0"
const NAME = "mr-auto min-w-0 font-cond text-count leading-6 font-semibold break-words"

const SEVERITY: Record<string, { tone: "degraded" | "failed" | "pending"; label: string }> = {
  warning: { tone: "degraded", label: "Goes without" },
  blocker: { tone: "failed", label: "In the way" },
  error: { tone: "failed", label: "In the way" },
}

function Repairs({ plan }: { plan: MissionDashboardPlan }) {
  if (plan.repairs.length === 0) {
    return <p className="pt-2 text-(--text-secondary)">Nothing. Every source it asked for is there.</p>
  }
  return (
    <ul>
      {plan.repairs.map((repair) => {
        const words = SEVERITY[repair.severity] ?? { tone: "pending" as const, label: plainWords(repair.severity) }
        return (
          <li key={`${repair.issueCode}-${repair.summary}`} className={ROW}>
            <div className="flex items-baseline gap-4">
              <b className={NAME}>{repair.summary}</b>
              <StatusPill tone={words.tone} label={words.label} />
            </div>
            <p className="text-(--text-secondary)">{repair.repair}</p>
          </li>
        )
      })}
    </ul>
  )
}

function Charts({ plan, picked }: { plan: MissionDashboardPlan; picked: string }) {
  return (
    <ul>
      {plan.widgets.map((chart) => (
        <li key={chart.widgetId} className={ROW}>
          <div className="flex items-baseline gap-4">
            <b className={`${NAME} ${picked === chart.widgetId ? "underline decoration-[3px] underline-offset-4" : ""}`}>
              {chartName(chart.title)}
            </b>
            <span className="flex-none text-note text-muted-foreground">
              {plainWords(chart.rendererCapability)}, {chart.unit}
            </span>
          </div>
          <p className="pb-2 text-note text-(--text-secondary)">
            {chart.population}, from <Id>{chart.provenance}</Id>
            {chart.responsivePriority === "primary" ? ", shown first on a small screen" : ""}
          </p>
          <Code>{chart.queryBinding}</Code>
          {chart.assumptions.map((item) => (
            <p key={item} className="pt-1.5 text-note text-muted-foreground">
              {item}
            </p>
          ))}
        </li>
      ))}
    </ul>
  )
}

function Fields({ plan }: { plan: MissionDashboardPlan }) {
  return (
    <ul>
      {plan.discoveredFields.map((field) => (
        <li key={`${field.provider}-${field.fieldName}`} className={ROW}>
          <div className="flex items-baseline gap-4">
            <b className={NAME}>{field.fieldName}</b>
            <StatusPill
              tone={field.available ? "healthy" : "missing"}
              label={field.available ? "There" : "Not there"}
            />
          </div>
          <p className="text-note text-(--text-secondary)">
            {[field.available ? field.provider : "", field.unit ? `in ${field.unit}` : "", field.population, field.note]
              .filter(Boolean)
              .join(", ")}
          </p>
        </li>
      ))}
    </ul>
  )
}
