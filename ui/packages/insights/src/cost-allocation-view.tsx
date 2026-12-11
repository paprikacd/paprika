"use client";

import { useMemo, useState } from "react";
import {
  evaluateCostAllocationLedger,
  formatCostIncreasePct,
  formatCurrencyWhole,
  formatUnitCost,
  type CostAllocationLedgerInput,
  type CostColumnKey,
  type CostDenominatorMode,
} from "./cost-allocation";
import styles from "./cost-allocation-view.module.css";

export interface CostAllocationViewProps {
  input: CostAllocationLedgerInput;
  initialDenominator?: CostDenominatorMode;
}

export function CostAllocationView({
  input,
  initialDenominator = "completions",
}: CostAllocationViewProps) {
  const ledger = useMemo(() => evaluateCostAllocationLedger(input), [input]);
  const [denominator, setDenominator] = useState<CostDenominatorMode>(initialDenominator);
  const [selectedCell, setSelectedCell] = useState<{
    category: string;
    column: CostColumnKey;
  }>(() => ({
    category: ledger.rows[1]?.category ?? ledger.rows[0]?.category ?? "",
    column: "canary",
  }));

  const sym = ledger.currencySymbol;
  const activeRow =
    ledger.rows.find((r) => r.category === selectedCell.category) ?? ledger.rows[0] ?? null;
  const activeCellCost = activeRow ? activeRow[selectedCell.column] : null;

  const basisLabel =
    ledger.basis === "list_price_allocation"
      ? "List-price allocation (OpenCost)"
      : ledger.basis === "provider_billing"
        ? "Provider billing"
        : "Synthetic allocation";

  return (
    <section
      className={styles.workbench}
      aria-label="Cost allocation and release economics"
      data-interval-hours={ledger.intervalHours}
      data-currency={ledger.currency}
      data-unallocated-excluded="true"
    >
      <header className={styles.headerRow}>
        <div className={styles.titleGroup}>
          <h2 className={styles.title}>Cost allocation and release economics</h2>
          <span className={styles.badge} data-testid="cost-window-badge">
            {ledger.windowLabel}
          </span>
        </div>
      </header>

      <div className={styles.poolBanner} data-testid="unallocated-policy-banner">
        Separate {ledger.intervalHours}-hour allocation pool in {ledger.currency} ({basisLabel}).{" "}
        Unallocated {formatCurrencyWhole(ledger.totals.unallocated, sym)} is excluded from both
        cohort unit-cost ratios.
      </div>

      <div className={styles.layoutGrid}>
        <div className={styles.mainColumn}>
          {/* Reconciled category × cohort ledger */}
          <section className={styles.card} aria-label="Reconciled cost ledger">
            <h3 className={styles.cardTitle}>
              Reconciled ledger ({ledger.intervalHours} hours, {ledger.currency})
            </h3>
            <div className={styles.tableWrap}>
              <table className={styles.table}>
                <thead>
                  <tr>
                    <th scope="col">Resource</th>
                    <th scope="col" className={styles.numCell}>Control</th>
                    <th scope="col" className={styles.numCell}>Canary</th>
                    <th scope="col" className={styles.numCell}>Unallocated</th>
                    <th scope="col" className={styles.numCell}>Total</th>
                  </tr>
                </thead>
                <tbody>
                  {ledger.rows.map((row) => (
                    <tr key={row.category}>
                      <td>{row.category}</td>
                      {(["control", "canary", "unallocated"] as const).map((col) => {
                        const pressed =
                          selectedCell.category === row.category && selectedCell.column === col;
                        return (
                          <td key={col} className={styles.numCell}>
                            <button
                              type="button"
                              className={styles.cellBtn}
                              aria-pressed={pressed}
                              aria-label={`${row.category} ${col}: ${formatCurrencyWhole(row[col], sym)}`}
                              onClick={() => setSelectedCell({ category: row.category, column: col })}
                            >
                              {formatCurrencyWhole(row[col], sym)}
                            </button>
                          </td>
                        );
                      })}
                      <td className={styles.numCell}>{formatCurrencyWhole(row.total, sym)}</td>
                    </tr>
                  ))}
                  <tr className={styles.totalRow} data-testid="cost-ledger-totals">
                    <td>Total</td>
                    <td className={styles.numCell}>
                      {formatCurrencyWhole(ledger.totals.control, sym)}
                    </td>
                    <td className={styles.numCell}>
                      {formatCurrencyWhole(ledger.totals.canary, sym)}
                    </td>
                    <td className={styles.numCell}>
                      {formatCurrencyWhole(ledger.totals.unallocated, sym)}
                    </td>
                    <td className={styles.numCell}>
                      {formatCurrencyWhole(ledger.totals.total, sym)}
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </section>

          {/* Cohort unit economics table */}
          <section className={styles.card} aria-label="Cohort economics" data-testid="cohort-economics-table">
            <h3 className={styles.cardTitle}>Cohort economics</h3>
            <div className={styles.tableWrap}>
              <table className={styles.table}>
                <thead>
                  <tr>
                    <th scope="col">Cohort</th>
                    <th scope="col" className={styles.numCell}>Unique attempts</th>
                    <th scope="col" className={styles.numCell}>Completions</th>
                    <th scope="col" className={styles.numCell}>Cost per 1,000 attempts</th>
                    <th scope="col" className={styles.numCell}>Per 1,000 completions</th>
                  </tr>
                </thead>
                <tbody>
                  <tr>
                    <td>Control</td>
                    <td className={styles.numCell}>
                      {ledger.outcomes.controlAttempts !== null
                        ? ledger.outcomes.controlAttempts.toLocaleString("en-US")
                        : "Unavailable"}
                    </td>
                    <td className={styles.numCell}>
                      {ledger.outcomes.controlCompletions !== null
                        ? ledger.outcomes.controlCompletions.toLocaleString("en-US")
                        : "Unavailable"}
                    </td>
                    <td className={styles.numCell} data-testid="control-per-1000-attempts">
                      {formatUnitCost(ledger.per1000Attempts.controlPer1000, sym, 2)}
                    </td>
                    <td
                      className={styles.numCell}
                      data-testid="control-per-1000-completions"
                      title={
                        ledger.per1000Completions.controlPer1000 !== null
                          ? formatUnitCost(ledger.per1000Completions.controlPer1000, sym, 6)
                          : undefined
                      }
                    >
                      {formatUnitCost(ledger.per1000Completions.controlPer1000, sym, 3)}
                    </td>
                  </tr>
                  <tr>
                    <td>Canary</td>
                    <td className={styles.numCell}>
                      {ledger.outcomes.canaryAttempts !== null
                        ? ledger.outcomes.canaryAttempts.toLocaleString("en-US")
                        : "Unavailable"}
                    </td>
                    <td className={styles.numCell}>
                      {ledger.outcomes.canaryCompletions !== null
                        ? ledger.outcomes.canaryCompletions.toLocaleString("en-US")
                        : "Unavailable"}
                    </td>
                    <td className={styles.numCell} data-testid="canary-per-1000-attempts">
                      {ledger.per1000Attempts.available
                        ? `${formatUnitCost(ledger.per1000Attempts.canaryPer1000, sym, 2)} (${formatCostIncreasePct(ledger.per1000Attempts.increasePercent, 1)})`
                        : "Unavailable"}
                    </td>
                    <td
                      className={styles.numCell}
                      data-testid="canary-per-1000-completions"
                      title={
                        ledger.per1000Completions.canaryPer1000 !== null
                          ? `${formatUnitCost(ledger.per1000Completions.canaryPer1000, sym, 6)} (${formatCostIncreasePct(ledger.per1000Completions.increasePercent, 4)})`
                          : undefined
                      }
                    >
                      {ledger.per1000Completions.available
                        ? `${formatUnitCost(ledger.per1000Completions.canaryPer1000, sym, 3)} (${formatCostIncreasePct(ledger.per1000Completions.increasePercent, 1)})`
                        : "Unavailable"}
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </section>
        </div>

        {/* Right rail: Selected cell allocation rule + denominator selector */}
        <aside className={styles.railColumn} role="region" aria-label="Allocation and basis inspector">
          <section className={styles.card} data-testid="allocation-basis-inspector">
            <h3 className={styles.cardTitle}>
              Allocation and basis · {selectedCell.category} ({selectedCell.column})
            </h3>
            <dl className={styles.kvList}>
              <dt>Selected cell</dt>
              <dd>
                {activeCellCost !== null ? formatCurrencyWhole(activeCellCost, sym) : "—"}
              </dd>
              <dt>Unallocated pool</dt>
              <dd>{formatCurrencyWhole(ledger.totals.unallocated, sym)} (excluded from ratios)</dd>
              <dt>Interval / Currency</dt>
              <dd>
                {ledger.intervalHours}h · {ledger.currency} (no monthly rescaling)
              </dd>
              <dt>Retries</dt>
              <dd>{ledger.outcomes.retries}</dd>
            </dl>

            <fieldset style={{ border: 0, padding: 0, margin: 0 }}>
              <legend className={styles.cardTitle} style={{ marginBottom: 4 }}>
                Denominator
              </legend>
              <div className={styles.radioGroup}>
                <label className={styles.radioLabel}>
                  <input
                    type="radio"
                    name="cost-denominator"
                    checked={denominator === "attempts"}
                    onChange={() => setDenominator("attempts")}
                  />
                  <span>Attempts</span>
                </label>
                <label className={styles.radioLabel}>
                  <input
                    type="radio"
                    name="cost-denominator"
                    checked={denominator === "completions"}
                    onChange={() => setDenominator("completions")}
                  />
                  <span>Completions</span>
                </label>
              </div>
            </fieldset>

            <div
              className={`${styles.unitBox} ${denominator === "attempts" ? styles.unitBoxActive : ""}`}
              data-testid="unit-box-attempts"
            >
              <strong>Per 1,000 attempts</strong>
              <span>
                {ledger.per1000Attempts.available
                  ? `${formatUnitCost(ledger.per1000Attempts.controlPer1000, sym, 2)} → ${formatUnitCost(ledger.per1000Attempts.canaryPer1000, sym, 2)} (${formatCostIncreasePct(ledger.per1000Attempts.increasePercent, 1)})`
                  : ledger.per1000Attempts.unavailableReason ?? "Unavailable"}
              </span>
            </div>

            <div
              className={`${styles.unitBox} ${denominator === "completions" ? styles.unitBoxActive : ""}`}
              data-testid="unit-box-completions"
            >
              <strong>Per 1,000 completions</strong>
              <span>
                {ledger.per1000Completions.available
                  ? `${formatUnitCost(ledger.per1000Completions.controlPer1000, sym, 3)} → ${formatUnitCost(ledger.per1000Completions.canaryPer1000, sym, 3)} (${formatCostIncreasePct(ledger.per1000Completions.increasePercent, 1)})`
                  : ledger.per1000Completions.unavailableReason ?? "Unavailable"}
              </span>
            </div>

            {activeRow?.allocationRule && (
              <p className={styles.notice} data-testid="selected-allocation-rule">
                <strong>Rule:</strong> {activeRow.allocationRule}
              </p>
            )}
            <p className={styles.notice}>
              Inspecting a cell never silently reallocates unallocated spend. Allocation estimates
              are distinct from provider billing and are never rescaled into monthly totals.
            </p>
          </section>
        </aside>
      </div>
    </section>
  );
}
