import { useState } from "react"
import { CostAllocationView } from "../cost-allocation-view"
import { formatCurrencyWhole } from "../cost-allocation"
import { GammaButton } from "../gamma/button"
import { PageBody, Section } from "../page/page"
import { Columns, Field, PlainTable, Segments } from "../page/parts"
import { BenchHead, Choices, Note, type BenchFrame } from "./bench"
import { compareOwners, type CostBy, type CostOwners } from "./bench-data"
import { MoneyFlow, type MoneyStrand } from "./money-flow"
import "../lazy-style-boundary.css?cost-bench"
import styles from "./cost-bench.module.css"

const BY: { value: CostBy; label: string; one: string }[] = [
  { value: "namespace", label: "Namespace", one: "namespace" },
  { value: "controller", label: "Workload", one: "workload" },
  { value: "label:version", label: "Version", one: "version" },
]
const MOST = 6
const cents = (amount: number) => Math.round(amount * 100) / 100

function strandsOf(costs: CostOwners): MoneyStrand[] {
  const money = (amount: number) => formatCurrencyWhole(cents(amount), costs.symbol)
  const shown = costs.owners.length > MOST ? costs.owners.slice(0, MOST - 1) : costs.owners
  const rest = costs.owners.slice(shown.length)
  const restTotal = rest.reduce((sum, owner) => sum + owner.total, 0)
  return [
    ...shown.map((owner) => ({ id: owner.name, name: owner.name, amount: owner.total, text: money(owner.total) })),
    ...(rest.length ? [{ id: "…rest", name: `${rest.length} others`, amount: restTotal, text: money(restTotal) }] : []),
    ...(costs.unclaimed.total > 0
      ? [{ id: "…unclaimed", name: "Unclaimed", note: "Idle, or nobody's", amount: costs.unclaimed.total, text: money(costs.unclaimed.total), unclaimed: true }]
      : []),
  ]
}

function sentence(costs: CostOwners): string {
  const spent = `${formatCurrencyWhole(cents(costs.total), costs.symbol)} in the last ${costs.hours === 24 ? "24 hours" : `${costs.hours / 24} days`}.`
  const share = Math.round((costs.unclaimed.total / costs.total) * 100)
  const top = costs.owners[0]
  if (!top) return `${spent} Nobody claims any of it.`
  return `${spent} ${top.name} costs the most${share > 0 ? `, and ${share}% is claimed by nobody` : ""}.`
}

/** Who the money goes to, as OpenCost shares it out, and any two of them side by side. */
export function CostBench({
  costs,
  hours,
  busy,
  frame,
  onBy,
  onHours,
  onReload,
}: {
  costs: CostOwners
  hours: number
  busy: boolean
  frame: BenchFrame
  onBy: (by: CostBy) => void
  onHours: (hours: number) => void
  onReload: () => void
}) {
  const [pair, setPair] = useState<{ control: string; canary: string } | null>(null)
  const [comparing, setComparing] = useState(false)
  const money = (amount: number) => formatCurrencyWhole(cents(amount), costs.symbol)
  const by = BY.find((item) => item.value === costs.by)!
  const names = costs.owners.map((owner) => owner.name)
  const control = pair && names.includes(pair.control) ? pair.control : names[0]
  const canary = pair && names.includes(pair.canary) ? pair.canary : names[1]

  if (comparing && control && canary)
    return (
      <CostAllocationView
        input={compareOwners(costs, control, canary)}
        names={{ control, canary }}
        frame={frame}
        actions={<GammaButton onClick={() => setComparing(false)}>Everyone</GammaButton>}
      />
    )

  return (
    <section aria-label="Who pays for what">
      <BenchHead
        frame={frame}
        line={costs.total <= 0}
        title="Where the money goes"
        say={sentence(costs)}
        actions={
          <GammaButton loading={busy} onClick={onReload}>
            Read it again
          </GammaButton>
        }
      />
      <Choices>
        <Segments label="Shared out by" value={costs.by} onChange={onBy} options={BY} />
        <Segments
          label="Over"
          value={String(hours)}
          onChange={(value) => onHours(Number(value))}
          options={[
            { value: "24", label: "24 hours" },
            { value: "168", label: "7 days" },
          ]}
        />
        <span>At list prices, not your bill</span>
      </Choices>
      <MoneyFlow total={money(costs.total)} strands={strandsOf(costs)} label={`Spending by ${by.one}`} />
      <PageBody>
        <Columns widths="minmax(0, 2fr) minmax(0, 1fr)">
          <Section title={`Every ${by.one}`} meta={costs.truncated ? "Only the first part came back" : undefined}>
            <PlainTable label={`Spending by ${by.one}`}>
              <thead>
                <tr>
                  <th scope="col">{by.label}</th>
                  {costs.kinds.map((kind) => (
                    <th key={kind.name} scope="col" data-num title={kind.rule}>
                      {kind.name}
                    </th>
                  ))}
                  <th scope="col" data-num>
                    All
                  </th>
                </tr>
              </thead>
              <tbody>
                {[...costs.owners, ...(costs.unclaimed.total > 0 ? [costs.unclaimed] : [])].map((owner) => (
                  <tr key={owner.name}>
                    <th scope="row">{owner.name}</th>
                    {costs.kinds.map((kind) => (
                      <td key={kind.name} data-num>
                        {money(owner.byKind[kind.name] ?? 0)}
                      </td>
                    ))}
                    <td data-num>
                      <b>{money(owner.total)}</b>
                    </td>
                  </tr>
                ))}
              </tbody>
            </PlainTable>
            {costs.kinds.some((kind) => kind.rule) ? (
              <Note>
                {costs.kinds
                  .filter((kind) => kind.rule)
                  .map((kind) => `${kind.name}: ${kind.rule}`)
                  .join(". ")}
                .
              </Note>
            ) : null}
          </Section>
          <Section title="Two side by side">
            {names.length < 2 ? (
              <Note>
                It takes two to compare. {costs.by === "label:version" ? "OpenCost names a version only for pods with a version label." : ""}
              </Note>
            ) : (
              <div className={styles.pair}>
                {(["control", "canary"] as const).map((side) => (
                  <Field key={side} label={side === "control" ? `This ${by.one}` : "Against"}>
                    <select value={side === "control" ? control : canary} onChange={(event) => setPair({ control: control!, canary: canary!, [side]: event.target.value })}>
                      {names.map((name) => (
                        <option key={name} value={name}>
                          {name}
                        </option>
                      ))}
                    </select>
                  </Field>
                ))}
                <GammaButton disabled={control === canary} onClick={() => setComparing(true)}>
                  Compare them
                </GammaButton>
              </div>
            )}
          </Section>
        </Columns>
      </PageBody>
    </section>
  )
}
