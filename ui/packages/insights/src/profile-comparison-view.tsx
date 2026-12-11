"use client";

import { useMemo, useState } from "react";
import { GammaButton } from "./gamma/button";
import {
  compareProfiles,
  formatCpuSeconds,
  formatMsPerRequest,
  formatSharePct,
  formatSignedCpuSeconds,
  formatSignedPercent,
  formatSignedPercentagePoints,
  type ProfileCaptureInput,
  type ProfileNormalizationMode,
} from "./profile-comparison";
import styles from "./profile-comparison-view.module.css";

export interface ProfileComparisonViewProps {
  control: ProfileCaptureInput;
  canary: ProfileCaptureInput;
  initialNormalization?: ProfileNormalizationMode;
  initialSelectedFrame?: string;
  /** Optional notice when live profiling failed and prior scoped or imported data is shown. */
  liveSourceStatus?: {
    state: "idle" | "loading" | "ready" | "stale_error" | "unavailable";
    message?: string;
  };
}

export function ProfileComparisonView({
  control,
  canary,
  initialNormalization = "cpu_time",
  initialSelectedFrame = "Decode",
  liveSourceStatus,
}: ProfileComparisonViewProps) {
  const result = useMemo(() => compareProfiles(control, canary), [control, canary]);
  const [mode, setMode] = useState<ProfileNormalizationMode>(initialNormalization);
  const [selectedFrameKey, setSelectedFrameKey] = useState<string>(
    () =>
      result.exclusiveRows.find((r) => r.frameKey === initialSelectedFrame)?.frameKey ??
      result.exclusiveRows[0]?.frameKey ??
      "",
  );

  const selectedRow =
    result.exclusiveRows.find((r) => r.frameKey === selectedFrameKey) ??
    result.exclusiveRows[0] ??
    null;

  const sourceBadgeText =
    result.sourceKind === "imported"
      ? "Imported captures (not live)"
      : result.sourceKind === "live"
        ? "Authorized live source"
        : "Mixed source (imported + live)";

  const measureLabel =
    mode === "cpu_time"
      ? "CPU time (seconds)"
      : mode === "per_request"
        ? "CPU per request (ms/request)"
        : "Share of exclusive samples (% / percentage points)";

  return (
    <section
      className={styles.workbench}
      aria-label="CPU profile comparison"
      data-compatible={result.compatible ? "true" : "false"}
      data-source-kind={result.sourceKind}
      data-normalization={mode}
    >
      <header className={styles.headerRow}>
        <div className={styles.titleGroup}>
          <h2 className={styles.title}>CPU profile comparison</h2>
          <span className={styles.sourceBadge} data-testid="profile-source-badge">
            {sourceBadgeText}
          </span>
        </div>
        <div className={styles.metricToggle} role="group" aria-label="Normalization basis">
          <GammaButton
            size="sm"
            variant={mode === "cpu_time" ? "primary" : "quiet"}
            aria-pressed={mode === "cpu_time"}
            onClick={() => setMode("cpu_time")}
          >
            CPU time
          </GammaButton>
          <GammaButton
            size="sm"
            variant={mode === "per_request" ? "primary" : "quiet"}
            aria-pressed={mode === "per_request"}
            disabled={!result.perRequestAvailable}
            onClick={() => setMode("per_request")}
          >
            Per request
          </GammaButton>
          <GammaButton
            size="sm"
            variant={mode === "share" ? "primary" : "quiet"}
            aria-pressed={mode === "share"}
            onClick={() => setMode("share")}
          >
            Share
          </GammaButton>
        </div>
      </header>

      {liveSourceStatus && (liveSourceStatus.state === "stale_error" || liveSourceStatus.state === "unavailable") && (
        <div
          role="alert"
          className={`${styles.issueBanner} ${styles.issueBannerBlocking}`}
          data-testid="live-source-status-banner"
        >
          {liveSourceStatus.message ??
            (liveSourceStatus.state === "stale_error"
              ? "Live profile query failed; displaying prior scoped result (stale)."
              : "Live profiling source is unavailable.")}
        </div>
      )}

      {result.issues.map((issue, idx) => (
        <div
          key={`${issue.code}-${idx}`}
          role={issue.severity === "blocking" ? "alert" : "status"}
          className={`${styles.issueBanner} ${
            issue.severity === "blocking" ? styles.issueBannerBlocking : ""
          }`}
          data-testid={`profile-issue-${issue.code}`}
        >
          {issue.message}
        </div>
      ))}

      <div className={styles.layoutGrid}>
        <div className={styles.mainColumn}>
          <section className={styles.card} aria-label="Capture context">
            <h3 className={styles.cardTitle}>Capture context</h3>
            <dl className={styles.kvList}>
              <dt>Source</dt>
              <dd>
                {control.sourceLabel} / {canary.sourceLabel}
              </dd>
              <dt>Normalization</dt>
              <dd data-testid="active-normalization-label">{measureLabel}</dd>
              <dt>Duration</dt>
              <dd>
                {control.captureDurationSeconds}s control · {canary.captureDurationSeconds}s canary
              </dd>
              <dt>Requests</dt>
              <dd>
                {control.requests?.toLocaleString("en-US") ?? "Unavailable"} control ·{" "}
                {canary.requests?.toLocaleString("en-US") ?? "Unavailable"} canary
              </dd>
              <dt>Sample weight</dt>
              <dd>
                {control.sampleWeightMs} ms/sample · {canary.sampleWeightMs} ms/sample
              </dd>
            </dl>
          </section>

          {result.compatible ? (
            <>
              <section className={styles.card} aria-label="Differential profile exclusive ledger">
                <h3 className={styles.cardTitle}>Differential profile (exclusive)</h3>
                <div className={styles.tableWrap}>
                  <table className={styles.table}>
                    <thead>
                      <tr>
                        <th scope="col">Frame</th>
                        <th scope="col" className={styles.numCell}>Control</th>
                        <th scope="col" className={styles.numCell}>Canary</th>
                        <th scope="col" className={styles.numCell}>Δ (Canary − Control)</th>
                        <th scope="col" className={styles.numCell}>
                          {mode === "share" ? "Δ (share)" : "Δ (%)"}
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {result.exclusiveRows.map((row) => {
                        const isSelected = row.frameKey === selectedRow?.frameKey;
                        const ctrlPrimary =
                          mode === "cpu_time"
                            ? `${row.controlExclusiveSamples} samples`
                            : mode === "per_request"
                              ? formatMsPerRequest(row.controlMsPerRequest)
                              : formatSharePct(row.controlSharePercent);
                        const ctrlSub =
                          mode === "cpu_time"
                            ? `= ${formatCpuSeconds(row.controlCpuSeconds)}`
                            : `${row.controlExclusiveSamples} samples`;
                        const canPrimary =
                          mode === "cpu_time"
                            ? `${row.canaryExclusiveSamples} samples`
                            : mode === "per_request"
                              ? formatMsPerRequest(row.canaryMsPerRequest)
                              : formatSharePct(row.canarySharePercent);
                        const canSub =
                          mode === "cpu_time"
                            ? `= ${formatCpuSeconds(row.canaryCpuSeconds)}`
                            : `${row.canaryExclusiveSamples} samples`;
                        const deltaPrimary =
                          mode === "cpu_time"
                            ? `${row.deltaExclusiveSamples >= 0 ? "+" : ""}${row.deltaExclusiveSamples} samples`
                            : mode === "per_request"
                              ? row.deltaMsPerRequest !== null
                                ? `${row.deltaMsPerRequest >= 0 ? "+" : ""}${row.deltaMsPerRequest} ms/request`
                                : "Unavailable"
                              : formatSignedPercentagePoints(row.deltaSharePercentagePoints, false);
                        const deltaSub =
                          mode === "cpu_time" ? `(${formatSignedCpuSeconds(row.deltaCpuSeconds)})` : null;
                        const deltaCol =
                          mode === "share"
                            ? formatSignedPercentagePoints(row.deltaSharePercentagePoints, true)
                            : formatSignedPercent(row.relativeCpuChangePercent);

                        return (
                          <tr
                            key={row.frameKey}
                            className={styles.frameRow}
                            data-selected={isSelected ? "true" : "false"}
                          >
                            <td>
                              <button
                                type="button"
                                className={styles.frameBtn}
                                aria-pressed={isSelected}
                                onClick={() => setSelectedFrameKey(row.frameKey)}
                              >
                                {row.frameLabel}
                                {row.rawAddress && (
                                  <span className={styles.subValue}>raw {row.rawAddress}</span>
                                )}
                                {row.unmatchedIn && (
                                  <span className={styles.subValue}>
                                    unmatched in {row.unmatchedIn}
                                  </span>
                                )}
                              </button>
                            </td>
                            <td className={styles.numCell}>
                              {ctrlPrimary}
                              <span className={styles.subValue}>{ctrlSub}</span>
                            </td>
                            <td className={styles.numCell}>
                              {canPrimary}
                              <span className={styles.subValue}>{canSub}</span>
                            </td>
                            <td className={styles.numCell}>
                              {deltaPrimary}
                              {deltaSub && <span className={styles.subValue}>{deltaSub}</span>}
                            </td>
                            <td className={styles.numCell}>{deltaCol}</td>
                          </tr>
                        );
                      })}

                      <tr className={styles.totalRow} data-testid="exclusive-totals-row">
                        <td>Total (exclusive reconciled)</td>
                        <td className={styles.numCell}>
                          {result.totals.controlExclusiveSamples} samples
                          <span className={styles.subValue}>
                            = {formatCpuSeconds(result.totals.controlCpuSeconds)}
                          </span>
                        </td>
                        <td className={styles.numCell}>
                          {result.totals.canaryExclusiveSamples} samples
                          <span className={styles.subValue}>
                            = {formatCpuSeconds(result.totals.canaryCpuSeconds)}
                          </span>
                        </td>
                        <td className={styles.numCell}>
                          {result.totals.deltaExclusiveSamples >= 0 ? "+" : ""}
                          {result.totals.deltaExclusiveSamples} samples
                          <span className={styles.subValue}>
                            ({formatSignedCpuSeconds(result.totals.deltaCpuSeconds)})
                          </span>
                        </td>
                        <td className={styles.numCell}>
                          {formatSignedPercent(result.totals.relativeCpuChangePercent)}
                        </td>
                      </tr>
                    </tbody>
                  </table>
                </div>
                <p className={styles.notice}>
                  Exclusive attribution totals reconcile across leaf/self samples; inclusive parent
                  frames are not summed as disjoint costs.
                </p>
              </section>

              <div className={styles.perRequestStrip} data-testid="estimated-cpu-per-request">
                <span className={styles.cardTitle}>Estimated CPU</span>
                <div className={styles.perReqMetric}>
                  <span className={styles.perReqLabel}>Control</span>
                  <span className={styles.perReqValue}>
                    {formatMsPerRequest(result.totals.controlMsPerRequest)}
                  </span>
                </div>
                <div className={styles.perReqMetric}>
                  <span className={styles.perReqLabel}>Canary</span>
                  <span className={styles.perReqValue}>
                    {formatMsPerRequest(result.totals.canaryMsPerRequest)}
                  </span>
                </div>
                <div className={styles.perReqMetric}>
                  <span className={styles.perReqLabel}>Change</span>
                  <span className={styles.perReqValue}>
                    {formatSignedPercent(result.totals.perRequestChangePercent)}
                  </span>
                </div>
              </div>
            </>
          ) : (
            <section className={styles.card} aria-label="Blocked comparison">
              <h3 className={styles.cardTitle}>Comparison blocked</h3>
              <p className={styles.notice}>
                Numerical differential accounting is withheld because the selected captures have
                incompatible profile types or units.
              </p>
            </section>
          )}
        </div>

        {/* Right rail: Selected call-path differential detail */}
        <aside className={styles.railColumn} role="region" aria-label="Selected frame inspector">
          {result.compatible && selectedRow ? (
            <section className={styles.card} data-testid="selected-frame-inspector">
              <h3 className={styles.cardTitle}>
                {selectedRow.frameLabel} · Differential detail (exclusive)
              </h3>
              <dl className={styles.kvList}>
                <dt>Control</dt>
                <dd>
                  {selectedRow.controlExclusiveSamples} samples ={" "}
                  {formatCpuSeconds(selectedRow.controlCpuSeconds)}
                </dd>
                <dt>Canary</dt>
                <dd>
                  {selectedRow.canaryExclusiveSamples} samples ={" "}
                  {formatCpuSeconds(selectedRow.canaryCpuSeconds)}
                </dd>
                <dt>Δ (samples)</dt>
                <dd>
                  {selectedRow.deltaExclusiveSamples >= 0 ? "+" : ""}
                  {selectedRow.deltaExclusiveSamples} samples
                </dd>
                <dt>Δ (CPU time)</dt>
                <dd>{formatSignedCpuSeconds(selectedRow.deltaCpuSeconds)}</dd>
                <dt>Δ (CPU %)</dt>
                <dd>{formatSignedPercent(selectedRow.relativeCpuChangePercent)}</dd>
                <dt>Share (control)</dt>
                <dd>{formatSharePct(selectedRow.controlSharePercent)}</dd>
                <dt>Share (canary)</dt>
                <dd>{formatSharePct(selectedRow.canarySharePercent)}</dd>
                <dt>Δ (share)</dt>
                <dd>{formatSignedPercentagePoints(selectedRow.deltaSharePercentagePoints, true)}</dd>
                <dt>Inclusive (with children)</dt>
                <dd>
                  {selectedRow.controlInclusiveSamples} → {selectedRow.canaryInclusiveSamples} samples
                </dd>
              </dl>

              <h4 className={styles.cardTitle}>Call path</h4>
              <div className={styles.callPath} data-testid="selected-call-path">
                {selectedRow.callPath.join(" → ")}
              </div>
            </section>
          ) : null}
        </aside>
      </div>
    </section>
  );
}
