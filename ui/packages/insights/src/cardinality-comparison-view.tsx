"use client";

import { useMemo, useRef, useState } from "react";
import { Search } from "lucide-react";
import { GammaButton } from "./gamma/button";
import {
  compareCardinalitySnapshots,
  projectLabelOmission,
  serializeSeriesIdentity,
  type CardinalityCaptureSnapshot,
} from "./cardinality-comparison";
import "./lazy-style-boundary.css?cardinality-comparison-view";
import styles from "./cardinality-comparison-view.module.css";

export interface CardinalityComparisonViewProps {
  before: CardinalityCaptureSnapshot;
  after: CardinalityCaptureSnapshot;
  initialOmittedLabel?: string;
}

export function CardinalityComparisonView({
  before,
  after,
  initialOmittedLabel = "request_id",
}: CardinalityComparisonViewProps) {
  const comparison = useMemo(() => compareCardinalitySnapshots(before, after), [before, after]);
  const [omittedLabel, setOmittedLabel] = useState<string>(() =>
    comparison.availableLabels.includes(initialOmittedLabel)
      ? initialOmittedLabel
      : comparison.availableLabels[0] ?? "",
  );
  const [selectedMetric, setSelectedMetric] = useState<string>(
    () => comparison.metricDiffs[0]?.metric ?? "",
  );
  const collisionInspectorRef = useRef<HTMLElement | null>(null);

  const projection = useMemo(
    () => projectLabelOmission(after, omittedLabel ? [omittedLabel] : []),
    [after, omittedLabel],
  );

  const activeMetricProjection =
    projection.perMetric.find((m) => m.metric === selectedMetric) ?? projection.perMetric[0] ?? null;

  const completenessLabel =
    comparison.eligibility === "eligible_exact"
      ? after.completeness === "exact_head_stats"
        ? "Exact head statistics"
        : "Complete captures"
      : comparison.eligibility === "lower_bound_only"
        ? "Bounded sample (lower bound only)"
        : "Ineligible (mismatched scopes)";

  return (
    <section
      className={styles.workbench}
      aria-label="Telemetry cardinality changes"
      data-eligibility={comparison.eligibility}
    >
      <header className={styles.headerRow}>
        <div className={styles.titleGroup}>
          <h2 className={styles.title}>Telemetry cardinality changes</h2>
          <span className={styles.badge} data-testid="cardinality-completeness-badge">
            {completenessLabel}
          </span>
        </div>
        <GammaButton
          size="sm"
          variant="primary"
          onClick={() => collisionInspectorRef.current?.focus()}
        >
          <Search size={13} aria-hidden="true" />
          <span>Inspect collisions</span>
        </GammaButton>
      </header>

      <div className={styles.layoutGrid}>
        <div className={styles.mainColumn}>
          {/* Inventory change ledger */}
          <section className={styles.card} aria-label="Inventory change">
            <h3 className={styles.cardTitle}>Inventory change</h3>
            <div className={styles.tableWrap}>
              <table className={styles.table}>
                <thead>
                  <tr>
                    <th scope="col">Metric identity</th>
                    <th scope="col" className={styles.numCell}>Before (series)</th>
                    <th scope="col" className={styles.numCell}>After (series)</th>
                    <th scope="col" className={styles.numCell}>Change</th>
                  </tr>
                </thead>
                <tbody>
                  {comparison.metricDiffs.map((row) => (
                    <tr key={row.metric}>
                      <td>
                        <code>{row.metric}</code>
                      </td>
                      <td className={styles.numCell}>
                        {row.beforeSeries.toLocaleString("en-US")} series
                      </td>
                      <td className={styles.numCell}>
                        {row.afterSeries.toLocaleString("en-US")} series
                      </td>
                      <td className={styles.numCell}>
                        {!row.exact
                          ? "Lower bound only"
                          : row.deltaSeries === 0
                            ? "No change"
                            : `${row.deltaSeries! > 0 ? "+" : ""}${row.deltaSeries!.toLocaleString("en-US")} series`}
                      </td>
                    </tr>
                  ))}
                  <tr className={styles.totalRow} data-testid="cardinality-total-row">
                    <td>Total</td>
                    <td className={styles.numCell}>
                      {comparison.beforeTotalSeries.toLocaleString("en-US")} series
                    </td>
                    <td className={styles.numCell}>
                      {comparison.afterTotalSeries.toLocaleString("en-US")} series
                    </td>
                    <td className={styles.numCell} data-testid="cardinality-growth">
                      {comparison.growthPercent !== null
                        ? `${comparison.growthPercent > 0 ? "+" : ""}${comparison.growthPercent}%`
                        : "Unavailable (lower bound / scope mismatch)"}
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </section>

          {/* Identity projection selector + collision results */}
          <section className={styles.card} aria-label="Identity projection">
            <h3 className={styles.cardTitle}>Identity projection (read-only preview)</h3>
            <div className={styles.controlRow}>
              <label htmlFor="omit-label-select">Omit label from key:</label>
              <select
                id="omit-label-select"
                className={styles.select}
                value={omittedLabel}
                onChange={(e) => setOmittedLabel(e.target.value)}
              >
                {comparison.availableLabels.map((lbl) => (
                  <option key={lbl} value={lbl}>
                    Omit {lbl}
                  </option>
                ))}
              </select>
            </div>

            <div className={styles.tableWrap}>
              <table className={styles.table}>
                <thead>
                  <tr>
                    <th scope="col">Source identities</th>
                    <th scope="col" className={styles.numCell}>Input rows</th>
                    <th scope="col" className={styles.numCell}>Projected keys</th>
                    <th scope="col" className={styles.numCell}>Collision groups</th>
                    <th scope="col" className={styles.numCell}>Excess rows</th>
                    <th scope="col">Status</th>
                  </tr>
                </thead>
                <tbody>
                  {projection.perMetric.map((m) => {
                    const isSelected = m.metric === activeMetricProjection?.metric;
                    return (
                      <tr
                        key={m.metric}
                        className={isSelected ? styles.rowSelected : undefined}
                      >
                        <td>
                          <button
                            type="button"
                            className={styles.metricBtn}
                            aria-pressed={isSelected}
                            onClick={() => setSelectedMetric(m.metric)}
                          >
                            {m.metric}
                          </button>
                        </td>
                        <td className={styles.numCell}>{m.inputRows.toLocaleString("en-US")}</td>
                        <td className={styles.numCell}>
                          {m.projectedKeys.toLocaleString("en-US")}
                        </td>
                        <td className={styles.numCell}>
                          {m.collisionGroupCount.toLocaleString("en-US")}
                        </td>
                        <td className={styles.numCell}>
                          {m.excessRows > 0 ? m.excessRows.toLocaleString("en-US") : "—"}
                        </td>
                        <td>{m.status === "excess" ? "Excess" : "Unchanged"}</td>
                      </tr>
                    );
                  })}
                  <tr className={styles.totalRow} data-testid="projection-total-row">
                    <td>All input (combined)</td>
                    <td className={styles.numCell}>
                      {projection.allInputRows.toLocaleString("en-US")}
                    </td>
                    <td className={styles.numCell}>
                      {projection.allProjectedKeys.toLocaleString("en-US")}
                    </td>
                    <td className={styles.numCell}>
                      {projection.totalCollisionGroups.toLocaleString("en-US")}
                    </td>
                    <td className={styles.numCell}>
                      {projection.totalExcessRows.toLocaleString("en-US")}
                    </td>
                    <td>Projected</td>
                  </tr>
                </tbody>
              </table>
            </div>
            <p className={styles.notice}>{comparison.readerBudgetNote}</p>
          </section>
        </div>

        {/* Right rail: Capture inventory & source identities inside collision groups */}
        <aside
          ref={collisionInspectorRef}
          tabIndex={-1}
          role="region"
          aria-label="Collision and source identity inspector"
          className={styles.railColumn}
        >
          <section className={styles.card}>
            <h3 className={styles.cardTitle}>Capture inventory</h3>
            <dl className={styles.kvList} data-testid="capture-inventory-details">
              <dt>Before (series)</dt>
              <dd>{comparison.beforeTotalSeries.toLocaleString("en-US")}</dd>
              <dt>After (series)</dt>
              <dd>{comparison.afterTotalSeries.toLocaleString("en-US")}</dd>
              <dt>Growth</dt>
              <dd>
                {comparison.growthPercent !== null ? `+${comparison.growthPercent}%` : "Unavailable"}
              </dd>
              <dt>Projection</dt>
              <dd>{omittedLabel ? `Omit ${omittedLabel}` : "None"}</dd>
              <dt>Output keys</dt>
              <dd>{projection.allProjectedKeys.toLocaleString("en-US")}</dd>
              <dt>Eligibility</dt>
              <dd>{comparison.eligibilityReason}</dd>
            </dl>
          </section>

          {activeMetricProjection && (
            <section className={styles.card} data-testid="collision-detail-inspector">
              <h3 className={styles.cardTitle}>
                Source identities · {activeMetricProjection.metric}
              </h3>
              {activeMetricProjection.collisionGroups.length === 0 ? (
                <p className={styles.notice}>
                  No collisions created for {activeMetricProjection.metric} when omitting{" "}
                  <code>{omittedLabel}</code>.
                </p>
              ) : (
                <>
                  <p className={styles.notice}>
                    Showing sample collision group (1 of{" "}
                    {activeMetricProjection.collisionGroupCount.toLocaleString("en-US")} groups;{" "}
                    {activeMetricProjection.excessRows.toLocaleString("en-US")} excess rows):
                  </p>
                  <div className={styles.identityItem}>
                    <strong>Projected key:</strong>{" "}
                    <code>{activeMetricProjection.collisionGroups[0]!.projectedKey}</code>
                  </div>
                  <ul className={styles.identityList} data-testid="colliding-source-identities">
                    {activeMetricProjection.collisionGroups[0]!.sourceIdentities.map((id, idx) => (
                      <li key={idx} className={styles.identityItem}>
                        {serializeSeriesIdentity(id)}
                      </li>
                    ))}
                  </ul>
                </>
              )}
              <p className={styles.notice}>{comparison.nonMutationNotice}</p>
            </section>
          )}
        </aside>
      </div>
    </section>
  );
}
