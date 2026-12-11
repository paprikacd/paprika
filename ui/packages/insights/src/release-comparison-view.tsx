"use client";

import { useMemo, useRef, useState } from "react";
import { ExternalLink, Search } from "lucide-react";
import { GammaButton } from "./gamma/button";
import {
  evaluateReleaseComparison,
  formatCohortCount,
  formatErrorPercent,
  formatLatencyMsValue,
  formatPercentagePoints,
  formatSignedCount,
  formatSignedLatencyMs,
  type CohortRole,
  type EvaluatedCohort,
  type ReleaseComparisonDrilldownContext,
  type ReleaseComparisonInput,
} from "./release-comparison";
import styles from "./release-comparison-view.module.css";

export interface ReleaseComparisonViewProps {
  input: ReleaseComparisonInput;
  initialSelectedRole?: CohortRole;
  /** Preserves full comparison context when opening related logs/traces/evidence. */
  onOpenRelatedEvidence?: (context: ReleaseComparisonDrilldownContext) => void;
  onInspectPopulation?: (context: ReleaseComparisonDrilldownContext) => void;
}

function CommonScaleBars({
  title,
  unitLabel,
  canaryValue,
  controlValue,
  canaryFormatted,
  controlFormatted,
  canaryColor,
  controlColor,
  scaleMax,
  ticks,
  formatTick,
}: {
  title: string;
  unitLabel: string;
  canaryValue: number | null;
  controlValue: number | null;
  canaryFormatted: string;
  controlFormatted: string;
  canaryColor: string;
  controlColor: string;
  scaleMax: number;
  ticks: number[];
  formatTick: (v: number) => string;
}) {
  const width = 360;
  const height = 104;
  const left = 64;
  const right = 304;
  const trackWidth = right - left;
  const safeMax = Math.max(1e-6, scaleMax);

  const barWidth = (value: number | null) =>
    value === null || !Number.isFinite(value)
      ? 0
      : Math.max(0, Math.min(1, value / safeMax)) * trackWidth;

  return (
    <svg
      className={styles.barSvg}
      viewBox={`0 0 ${width} ${height}`}
      role="img"
      aria-label={`${title} common-scale comparison (${unitLabel}): Canary ${canaryFormatted}, Control ${controlFormatted}`}
    >
      {ticks.map((tick) => {
        const x = left + (tick / safeMax) * trackWidth;
        return (
          <g key={`tick-${tick}`}>
            <line
              x1={x}
              y1={12}
              x2={x}
              y2={74}
              stroke="var(--gamma-border)"
              strokeOpacity="0.5"
            />
            <text
              x={x}
              y={88}
              textAnchor="middle"
              fontSize="9.5"
              fill="var(--gamma-muted)"
            >
              {formatTick(tick)}
            </text>
          </g>
        );
      })}

      {/* Zero baseline */}
      <line x1={left} y1={12} x2={left} y2={74} stroke="var(--gamma-muted)" strokeWidth="1" />

      {/* Canary bar */}
      <text x={left - 8} y={32} textAnchor="end" fontSize="10.5" fill="var(--gamma-ink)">
        Canary
      </text>
      {canaryValue !== null ? (
        <rect
          data-testid={`bar-${title}-canary`}
          x={left}
          y={20}
          width={barWidth(canaryValue)}
          height={18}
          rx={2}
          fill={canaryColor}
        />
      ) : null}
      <text
        x={left + barWidth(canaryValue) + 6}
        y={33}
        fontSize="10.5"
        fontWeight="700"
        fill="var(--gamma-ink)"
      >
        {canaryFormatted}
      </text>

      {/* Control bar */}
      <text x={left - 8} y={62} textAnchor="end" fontSize="10.5" fill="var(--gamma-ink)">
        Control
      </text>
      {controlValue !== null ? (
        <rect
          data-testid={`bar-${title}-control`}
          x={left}
          y={50}
          width={barWidth(controlValue)}
          height={18}
          rx={2}
          fill={controlColor}
        />
      ) : null}
      <text
        x={left + barWidth(controlValue) + 6}
        y={63}
        fontSize="10.5"
        fontWeight="700"
        fill="var(--gamma-ink)"
      >
        {controlFormatted}
      </text>
    </svg>
  );
}

function niceBarMax(a: number | null, b: number | null, step: number, floor: number): number {
  const max = Math.max(a ?? 0, b ?? 0);
  if (max <= 0) return floor;
  return Math.max(floor, Math.ceil(max / step) * step);
}

export function ReleaseComparisonView({
  input,
  initialSelectedRole = "canary",
  onOpenRelatedEvidence,
  onInspectPopulation,
}: ReleaseComparisonViewProps) {
  const result = useMemo(() => evaluateReleaseComparison(input), [input]);
  const [selectedRole, setSelectedRole] = useState<CohortRole>(initialSelectedRole);
  const inspectorRef = useRef<HTMLElement | null>(null);

  const selectedCohort: EvaluatedCohort =
    selectedRole === "control" ? result.control : result.canary;

  const drilldownContext: ReleaseComparisonDrilldownContext = {
    scope: result.scope,
    window: result.window,
    selectedRole,
    controlVersion: result.control.version,
    canaryVersion: result.canary.version,
    eligibilityStatus: result.eligibilityStatus,
  };

  const errorScaleMax = niceBarMax(result.control.errorPercent, result.canary.errorPercent, 1, 7);
  const errorTicks = Array.from({ length: 8 }, (_, idx) =>
    Number(((errorScaleMax / 7) * idx).toFixed(1)),
  );
  const latencyScaleMax = niceBarMax(result.control.p95Ms, result.canary.p95Ms, 200, 1000);
  const latencyTicks = Array.from({ length: 6 }, (_, idx) =>
    Math.round((latencyScaleMax / 5) * idx),
  );

  const eligibilityLabel =
    result.eligibilityStatus === "eligible"
      ? "Eligible"
      : result.eligibilityStatus === "review_required"
        ? "Review required"
        : result.eligibilityStatus === "partial"
          ? "Partial coverage"
          : "Ineligible";

  return (
    <section
      className={styles.workbench}
      aria-label={`Release comparison: ${result.scope.service}`}
      data-eligibility={result.eligibilityStatus}
    >
      <header className={styles.headerRow}>
        <div className={styles.titleGroup}>
          <h2 className={styles.title}>Release comparison</h2>
          <p className={styles.subtitle}>{result.eligibilitySummary}</p>
        </div>
        <div className={styles.headerActions}>
          <GammaButton
            size="sm"
            variant="primary"
            onClick={() => {
              inspectorRef.current?.focus();
              onInspectPopulation?.(drilldownContext);
            }}
          >
            <Search size={13} aria-hidden="true" />
            <span>Inspect population</span>
          </GammaButton>
          <GammaButton
            size="sm"
            variant="quiet"
            onClick={() => onOpenRelatedEvidence?.(drilldownContext)}
          >
            <ExternalLink size={13} aria-hidden="true" />
            <span>Open related evidence</span>
          </GammaButton>
        </div>
      </header>

      <div className={styles.scopeBar} data-testid="release-scope-bar">
        <span className={styles.scopeLabel}>Scope</span>
        <span className={styles.scopeItem}>{result.scope.service}</span>
        <span className={styles.scopeItem}>{result.scope.environment}</span>
        <span className={styles.scopeItem}>{result.scope.region}</span>
        <span className={styles.scopeItem}>{result.scope.route}</span>
        <span className={styles.scopeItem}>{result.windowLabel}</span>
        <span
          className={styles.eligibilityBadge}
          data-state={result.eligibilityStatus}
          data-testid="eligibility-status-badge"
        >
          {eligibilityLabel}
        </span>
      </div>

      <div className={styles.layoutGrid}>
        <div className={styles.mainColumn}>
          {/* Matched comparison ledger */}
          <section className={styles.card} aria-label="Matched comparison">
            <h3 className={styles.cardTitle}>Matched comparison</h3>
            <div className={styles.tableWrap}>
              <table className={styles.table}>
                <thead>
                  <tr>
                    <th scope="col">Population</th>
                    <th scope="col">Version</th>
                    <th scope="col" className={styles.numCell}>Requests</th>
                    <th scope="col" className={styles.numCell}>Errors</th>
                    <th scope="col" className={styles.numCell}>Error ratio</th>
                    <th scope="col" className={styles.numCell}>p95 latency</th>
                  </tr>
                </thead>
                <tbody>
                  <tr
                    className={styles.cohortRow}
                    data-selected={selectedRole === "control" ? "true" : "false"}
                  >
                    <td>
                      <button
                        type="button"
                        className={styles.cohortSelectBtn}
                        aria-pressed={selectedRole === "control"}
                        onClick={() => setSelectedRole("control")}
                      >
                        <span
                          aria-hidden="true"
                          className={styles.cohortSwatch}
                          style={{ background: result.control.colorToken }}
                        />
                        <span>{result.control.label}</span>
                      </button>
                    </td>
                    <td>{result.control.version || "—"}</td>
                    <td className={styles.numCell}>{formatCohortCount(result.control.requests)}</td>
                    <td className={styles.numCell}>{formatCohortCount(result.control.errors)}</td>
                    <td className={styles.numCell} data-testid="control-error-ratio">
                      {formatErrorPercent(result.control.errorPercent)}
                    </td>
                    <td className={styles.numCell} data-testid="control-p95">
                      {formatLatencyMsValue(result.control.p95Ms, result.control.latencyUnit)}
                    </td>
                  </tr>

                  <tr className={styles.deltaRow}>
                    <td>Delta (Canary − Control)</td>
                    <td>—</td>
                    <td className={styles.numCell}>—</td>
                    <td className={styles.numCell} data-testid="delta-errors">
                      {formatSignedCount(result.delta.errorsDelta)}
                    </td>
                    <td className={styles.numCell} data-testid="delta-error-pp">
                      {formatPercentagePoints(result.delta.errorPercentagePoints, false)}
                    </td>
                    <td className={styles.numCell} data-testid="delta-p95">
                      {formatSignedLatencyMs(result.delta.p95DeltaMs, result.control.latencyUnit)}
                    </td>
                  </tr>

                  <tr
                    className={styles.cohortRow}
                    data-selected={selectedRole === "canary" ? "true" : "false"}
                  >
                    <td>
                      <button
                        type="button"
                        className={styles.cohortSelectBtn}
                        aria-pressed={selectedRole === "canary"}
                        onClick={() => setSelectedRole("canary")}
                      >
                        <span
                          aria-hidden="true"
                          className={styles.cohortSwatch}
                          style={{ background: result.canary.colorToken }}
                        />
                        <span>{result.canary.label}</span>
                      </button>
                    </td>
                    <td>{result.canary.version || "—"}</td>
                    <td className={styles.numCell}>{formatCohortCount(result.canary.requests)}</td>
                    <td className={styles.numCell}>{formatCohortCount(result.canary.errors)}</td>
                    <td className={styles.numCell} data-testid="canary-error-ratio">
                      {formatErrorPercent(result.canary.errorPercent)}
                    </td>
                    <td className={styles.numCell} data-testid="canary-p95">
                      {formatLatencyMsValue(result.canary.p95Ms, result.canary.latencyUnit)}
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </section>

          {/* Error ratio paired common-scale comparison */}
          <section className={styles.card} aria-label="Error ratio (requests)">
            <h3 className={styles.cardTitle}>Error ratio (requests)</h3>
            <div className={styles.metricSplit}>
              <div className={styles.metricSummary}>
                <div className={styles.metricRow}>
                  <span>Canary</span>
                  <strong>{formatErrorPercent(result.canary.errorPercent)}</strong>
                </div>
                <div className={styles.metricRow}>
                  <span>Control</span>
                  <strong>{formatErrorPercent(result.control.errorPercent)}</strong>
                </div>
                <div className={styles.metricDelta}>
                  <span className={styles.deltaCaption}>Δ (Canary − Control)</span>
                  <span className={styles.deltaHighlight} data-testid="error-delta-verbose">
                    {formatPercentagePoints(result.delta.errorPercentagePoints, true)}
                  </span>
                </div>
              </div>
              <CommonScaleBars
                title="Error ratio"
                unitLabel="percent of requests"
                canaryValue={result.canary.errorPercent}
                controlValue={result.control.errorPercent}
                canaryFormatted={formatErrorPercent(result.canary.errorPercent)}
                controlFormatted={formatErrorPercent(result.control.errorPercent)}
                canaryColor={result.canary.colorToken}
                controlColor={result.control.colorToken}
                scaleMax={errorScaleMax}
                ticks={errorTicks}
                formatTick={(v) => `${v.toFixed(1)}%`}
              />
            </div>
          </section>

          {/* Latency p95 paired common-scale comparison */}
          <section className={styles.card} aria-label="Latency (p95)">
            <h3 className={styles.cardTitle}>Latency (p95)</h3>
            <div className={styles.metricSplit}>
              <div className={styles.metricSummary}>
                <div className={styles.metricRow}>
                  <span>Canary</span>
                  <strong>
                    {formatLatencyMsValue(result.canary.p95Ms, result.canary.latencyUnit)}
                  </strong>
                </div>
                <div className={styles.metricRow}>
                  <span>Control</span>
                  <strong>
                    {formatLatencyMsValue(result.control.p95Ms, result.control.latencyUnit)}
                  </strong>
                </div>
                <div className={styles.metricDelta}>
                  <span className={styles.deltaCaption}>Δ (Canary − Control)</span>
                  <span className={styles.deltaHighlight} data-testid="latency-delta-verbose">
                    {result.delta.p95Comparable
                      ? formatSignedLatencyMs(result.delta.p95DeltaMs, result.control.latencyUnit)
                      : "Unavailable (incompatible p95 aggregation or units)"}
                  </span>
                </div>
              </div>
              <CommonScaleBars
                title="Latency p95"
                unitLabel={result.control.latencyUnit}
                canaryValue={result.delta.p95Comparable ? result.canary.p95Ms : null}
                controlValue={result.delta.p95Comparable ? result.control.p95Ms : null}
                canaryFormatted={formatLatencyMsValue(result.canary.p95Ms, result.canary.latencyUnit)}
                controlFormatted={formatLatencyMsValue(result.control.p95Ms, result.control.latencyUnit)}
                canaryColor={result.canary.colorToken}
                controlColor={result.control.colorToken}
                scaleMax={latencyScaleMax}
                ticks={latencyTicks}
                formatTick={(v) => `${v} ${result.control.latencyUnit}`}
              />
            </div>
            <p className={styles.notice}>
              p95 summaries are independently scoped per cohort and never averaged across instances.
            </p>
          </section>

          {result.endpointEvidence.length > 0 && (
            <section className={styles.card} aria-label="Ranked endpoint evidence">
              <h3 className={styles.cardTitle}>Ranked endpoint evidence</h3>
              <div className={styles.tableWrap}>
                <table className={styles.table}>
                  <thead>
                    <tr>
                      <th scope="col">Endpoint</th>
                      <th scope="col" className={styles.numCell}>Control err</th>
                      <th scope="col" className={styles.numCell}>Canary err</th>
                      <th scope="col" className={styles.numCell}>Control p95</th>
                      <th scope="col" className={styles.numCell}>Canary p95</th>
                    </tr>
                  </thead>
                  <tbody>
                    {result.endpointEvidence.map((row) => (
                      <tr key={row.endpoint}>
                        <td>{row.endpoint}</td>
                        <td className={styles.numCell}>{formatErrorPercent(row.controlErrorPct)}</td>
                        <td className={styles.numCell}>{formatErrorPercent(row.canaryErrorPct)}</td>
                        <td className={styles.numCell}>{formatLatencyMsValue(row.controlP95Ms)}</td>
                        <td className={styles.numCell}>{formatLatencyMsValue(row.canaryP95Ms)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <p className={styles.notice}>
                Endpoint rows provide supporting evidence and are not a partition of the selected-route total.
              </p>
            </section>
          )}
        </div>

        {/* Right rail: Pinned population inspector + Explicit eligibility checklist */}
        <div className={styles.railColumn}>
          <aside
            ref={inspectorRef}
            tabIndex={-1}
            role="region"
            aria-label="Selected population inspector"
            className={styles.card}
          >
            <h3 className={styles.cardTitle}>
              Selected population · {selectedCohort.label} ({selectedCohort.version || "Unlabeled"})
            </h3>
            <dl className={styles.kvList} data-testid="selected-population-details">
              <dt>Artifact</dt>
              <dd>{result.scope.service}</dd>
              <dt>Environment</dt>
              <dd>{result.scope.environment}</dd>
              <dt>Region</dt>
              <dd>{result.scope.region}</dd>
              <dt>Route</dt>
              <dd>{result.scope.route}</dd>
              <dt>Time window</dt>
              <dd>{result.windowLabel}</dd>
              <dt>Version</dt>
              <dd>{selectedCohort.version || "Unavailable"}</dd>
              <dt>Requests</dt>
              <dd>{formatCohortCount(selectedCohort.requests)}</dd>
              <dt>Errors</dt>
              <dd>{formatCohortCount(selectedCohort.errors)}</dd>
              <dt>Error ratio</dt>
              <dd>{formatErrorPercent(selectedCohort.errorPercent)}</dd>
              <dt>p95 latency</dt>
              <dd>{formatLatencyMsValue(selectedCohort.p95Ms, selectedCohort.latencyUnit)}</dd>
              <dt>p95 source</dt>
              <dd>{selectedCohort.p95Provenance.replace(/_/g, " ")}</dd>
              <dt>Population</dt>
              <dd>{selectedCohort.completeness}</dd>
            </dl>
          </aside>

          <section
            role="region"
            aria-label="Eligibility (population match)"
            className={styles.card}
          >
            <h3 className={styles.cardTitle}>Eligibility (population match)</h3>
            <ul className={styles.checkList} data-testid="eligibility-checklist">
              {result.checks.map((check) => (
                <li key={check.id} className={styles.checkItem}>
                  <div className={styles.checkTop}>
                    <span>{check.label}</span>
                    <span className={styles.checkStatus} data-status={check.status}>
                      {check.status === "pass"
                        ? "Pass"
                        : check.status === "review"
                          ? "Review"
                          : "Fail"}
                    </span>
                  </div>
                  <span className={styles.checkValue}>{check.value}</span>
                  {check.reason && <span className={styles.checkReason}>{check.reason}</span>}
                </li>
              ))}
            </ul>
            <p className={styles.notice}>{result.nonCausalNotice}</p>
          </section>
        </div>
      </div>
    </section>
  );
}
