"use client"

import { useMemo, useState, type ReactNode } from "react"
import {
  evaluateCostAllocationLedger,
  formatCostIncreasePct,
  formatCurrencyWhole,
  formatUnitCost,
  type CostAllocationLedgerInput,
  type CostAllocationLedgerResult,
  type CostColumnKey,
  type CostDenominatorMode,
} from "./cost-allocation"
import { Facts, PageBody, Section } from "./page/page"
import { Columns, PlainTable, Segments } from "./page/parts"
import { BenchHead, Caution, Note, type BenchFrame } from "./workbenches/bench"
import { MoneyFlow } from "./workbenches/money-flow"
import "./lazy-style-boundary.css?cost-allocation-view"
import styles from "./cost-allocation-view.module.css"

export interface CostAllocationViewProps {
  input: CostAllocationLedgerInput
  initialDenominator?: CostDenominatorMode
  /** What the two sides are called. */
  names?: { control: string; canary: string }
  frame?: BenchFrame
  actions?: ReactNode
}

const BASIS: Record<CostAllocationLedgerResult["basis"], string> = {
  list_price_allocation: "List prices, shared out by OpenCost",
  provider_billing: "The provider's bill",
  synthetic_allocation: "Made up",
}

const DENOMINATORS: { value: CostDenominatorMode; label: string; words: string }[] = [
  { value: "attempts", label: "Tried", words: "tried" },
  { value: "completions", label: "Finished", words: "finished" },
]

function sentence(ledger: CostAllocationLedgerResult, names: { control: string; canary: string }): string {
  const spent = `${formatCurrencyWhole(ledger.totals.total, ledger.currencySymbol)} in ${ledger.intervalHours} hours.`
  const per = ledger.per1000Completions.available ? ledger.per1000Completions : ledger.per1000Attempts
  if (per.available && per.increasePercent !== null) {
    const size = Math.abs(per.increasePercent).toFixed(1).replace(/\.0$/, "")
    return `${spent} ${names.canary} costs ${size}% ${per.increasePercent < 0 ? "less" : "more"} than ${names.control} for every 1,000 requests${per === ledger.per1000Completions ? " that finished" : ""}.`
  }
  return `${spent} ${formatCurrencyWhole(ledger.totals.unallocated, ledger.currencySymbol)} of it belongs to neither ${names.control} nor ${names.canary}.`
}

/** What 1,000 requests cost on each side, tried or finished. Both are always written; the choice says which is drawn. */
function ThousandRequests({
  ledger,
  names,
  initial,
}: {
  ledger: CostAllocationLedgerResult
  names: { control: string; canary: string }
  initial: CostDenominatorMode
}) {
  const [by, setBy] = useState(initial)
  const symbol = ledger.currencySymbol
  const drawn = by === "attempts" ? ledger.per1000Attempts : ledger.per1000Completions
  const most = Math.max(drawn.controlPer1000 ?? 0, drawn.canaryPer1000 ?? 0)
  const count = (value: number | null) => (value === null || !ledger.outcomes.windowCompatible ? "Not reported" : value.toLocaleString("en-US"))
  const side = (key: "control" | "canary") => ({
    name: names[key],
    drawn: key === "control" ? drawn.controlPer1000 : drawn.canaryPer1000,
    attempts: count(key === "control" ? ledger.outcomes.controlAttempts : ledger.outcomes.canaryAttempts),
    completions: count(key === "control" ? ledger.outcomes.controlCompletions : ledger.outcomes.canaryCompletions),
    perAttempts: key === "control" ? ledger.per1000Attempts.controlPer1000 : ledger.per1000Attempts.canaryPer1000,
    perCompletions: key === "control" ? ledger.per1000Completions.controlPer1000 : ledger.per1000Completions.canaryPer1000,
  })
  const withChange = (key: "control" | "canary", amount: number | null, digits: 2 | 3, change: number | null) =>
    amount === null ? "Not known" : `${formatUnitCost(amount, symbol, digits)}${key === "canary" ? ` (${formatCostIncreasePct(change, 1)})` : ""}`

  return (
    <Section title="A thousand requests" actions={<Segments label="Requests that were" value={by} onChange={setBy} options={DENOMINATORS} />} data-testid="cohort-economics-table">
      {drawn.available ? (
        <div className={styles.bars}>
          {(["control", "canary"] as const).map((key) => {
            const row = side(key)
            return (
              <div key={key} data-side={key}>
                <span>{row.name}</span>
                <b>{formatUnitCost(row.drawn, symbol, by === "attempts" ? 2 : 3)}</b>
                <i style={{ width: `${((row.drawn ?? 0) / (most || 1)) * 100}%` }} />
              </div>
            )
          })}
        </div>
      ) : (
        <Note>How many requests each side had in this time is not reported, so the cost of one cannot be worked out.</Note>
      )}
      <PlainTable label="What a thousand requests cost">
        <thead>
          <tr>
            <th scope="col">Side</th>
            <th scope="col" data-num>
              Tried
            </th>
            <th scope="col" data-num>
              A thousand
            </th>
            <th scope="col" data-num>
              Finished
            </th>
            <th scope="col" data-num>
              A thousand
            </th>
          </tr>
        </thead>
        <tbody>
          {(["control", "canary"] as const).map((key) => {
            const row = side(key)
            return (
              <tr key={key}>
                <th scope="row">{row.name}</th>
                <td data-num>{row.attempts}</td>
                <td data-num data-testid={`${key}-per-1000-attempts`}>
                  {withChange(key, row.perAttempts, 2, ledger.per1000Attempts.increasePercent)}
                </td>
                <td data-num>{row.completions}</td>
                <td data-num data-testid={`${key}-per-1000-completions`}>
                  {withChange(key, row.perCompletions, 3, ledger.per1000Completions.increasePercent)}
                </td>
              </tr>
            )
          })}
        </tbody>
      </PlainTable>
      {drawn.available ? <Note>{ledger.outcomes.retries === 0 ? "None" : ledger.outcomes.retries.toLocaleString("en-US")} of them were tried again. What nobody claims is not in these figures.</Note> : null}
    </Section>
  )
}

/** What two sides of one service cost over the same hours, and what a thousand requests cost on each. */
export function CostAllocationView({ input, initialDenominator = "completions", names = { control: "Control", canary: "Canary" }, frame, actions }: CostAllocationViewProps) {
  const ledger = useMemo(() => evaluateCostAllocationLedger(input), [input])
  const [cell, setCell] = useState<{ category: string; column: CostColumnKey } | null>(null)
  const symbol = ledger.currencySymbol
  const money = (amount: number) => formatCurrencyWhole(amount, symbol)
  const columns: { key: CostColumnKey; name: string }[] = [
    { key: "control", name: names.control },
    { key: "canary", name: names.canary },
    { key: "unallocated", name: "Unclaimed" },
  ]
  const row = ledger.rows.find((item) => item.category === cell?.category) ?? ledger.rows[0] ?? null
  const column = columns.find((item) => item.key === (cell?.column ?? "canary"))!

  return (
    <section aria-label="What two sides cost" data-interval-hours={ledger.intervalHours} data-currency={ledger.currency} data-unallocated-excluded="true">
      <BenchHead frame={frame} line={ledger.totals.total <= 0} title="Where the money goes" say={sentence(ledger, names)} actions={actions} />
      {ledger.reconciles ? null : <Caution>These rows do not add up to the total, so take them with care.</Caution>}
      <MoneyFlow
        label={columns.map((item) => `${item.name} ${money(ledger.totals[item.key])}`).join(", ")}
        total={money(ledger.totals.total)}
        strands={columns.map((item) => ({
          id: item.key,
          name: item.name,
          amount: ledger.totals[item.key],
          text: money(ledger.totals[item.key]),
          unclaimed: item.key === "unallocated",
          note: item.key === "unallocated" ? "Idle, or shared by both" : undefined,
        }))}
      />
      <PageBody>
        <Columns widths="minmax(0, 1fr) minmax(0, 1.1fr)">
          <ThousandRequests ledger={ledger} names={names} initial={initialDenominator} />
          <Section title={`What those ${ledger.intervalHours} hours cost`} meta={<span data-testid="cost-window-badge">{ledger.windowLabel}</span>}>
            <PlainTable label="Cost by kind and side">
              <thead>
                <tr>
                  <th scope="col">Spent on</th>
                  {columns.map((item) => (
                    <th key={item.key} scope="col" data-num>
                      {item.name}
                    </th>
                  ))}
                  <th scope="col" data-num>
                    All
                  </th>
                </tr>
              </thead>
              <tbody>
                {ledger.rows.map((item) => (
                  <tr key={item.category}>
                    <th scope="row">{item.category}</th>
                    {columns.map(({ key, name }) => (
                      <td key={key} data-num>
                        <button
                          type="button"
                          className={styles.cell}
                          aria-pressed={item === row && key === column.key}
                          aria-label={`${item.category}, ${name}: ${money(item[key])}`}
                          onClick={() => setCell({ category: item.category, column: key })}
                        >
                          {money(item[key])}
                        </button>
                      </td>
                    ))}
                    <td data-num>{money(item.total)}</td>
                  </tr>
                ))}
              </tbody>
              <tfoot>
                <tr data-testid="cost-ledger-totals">
                  <th scope="row">All</th>
                  {columns.map(({ key }) => (
                    <td key={key} data-num>
                      {money(ledger.totals[key])}
                    </td>
                  ))}
                  <td data-num>{money(ledger.totals.total)}</td>
                </tr>
              </tfoot>
            </PlainTable>
            {row ? (
              <div className={styles.chosen} data-testid="allocation-basis-inspector">
                <Facts
                  items={[
                    { label: "Chosen", value: `${row.category}, ${column.name}, ${money(row[column.key])}` },
                    ...(row.allocationRule ? [{ label: "Shared out by", value: <span data-testid="selected-allocation-rule">{row.allocationRule}</span> }] : []),
                    ...(row.sourceRows?.length ? [{ label: "Read from", value: <code>{row.sourceRows.join(", ")}</code> }] : []),
                    { label: "Counted as", value: `${BASIS[ledger.basis]}, in ${ledger.currency}` },
                  ]}
                />
              </div>
            ) : null}
            <Note>This is a share of the cost over {ledger.intervalHours} hours. It is not a bill, and not a month.</Note>
          </Section>
        </Columns>
      </PageBody>
    </section>
  )
}
