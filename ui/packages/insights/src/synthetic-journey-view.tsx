"use client";

import { useMemo, useRef, useState } from "react";
import { ExternalLink, Search } from "lucide-react";
import { GammaButton } from "./gamma/button";
import {
  evaluateJourneyComparisonEligibility,
  formatStepDuration,
  getAuthorizedSanitizedArtifacts,
  getVerifiedTraceLink,
  reconcileJourneyStepDurations,
  summarizeSyntheticJourneys,
  type JourneyScheduleManifest,
  type JourneyTraceLink,
  type RecordedJourneyRun,
} from "./synthetic-journey";
import styles from "./synthetic-journey-view.module.css";

export interface SyntheticJourneyViewProps {
  runs: readonly RecordedJourneyRun[];
  scheduleManifest?: JourneyScheduleManifest | null;
  locationOrder?: readonly string[];
  initialSelectedRunId?: string;
  onOpenVerifiedTrace?: (traceLink: JourneyTraceLink, run: RecordedJourneyRun) => void;
}

export function SyntheticJourneyView({
  runs,
  scheduleManifest,
  locationOrder = [],
  initialSelectedRunId,
  onOpenVerifiedTrace,
}: SyntheticJourneyViewProps) {
  const ledger = useMemo(
    () => summarizeSyntheticJourneys(runs, scheduleManifest, locationOrder),
    [runs, scheduleManifest, locationOrder],
  );

  const [selectedLocation, setSelectedLocation] = useState<string>(
    () =>
      runs.find((r) => r.outcome === "failed")?.location ??
      ledger.locations[0]?.location ??
      "",
  );
  const [selectedRunId, setSelectedRunId] = useState<string>(
    () =>
      initialSelectedRunId ??
      runs.find((r) => r.outcome === "failed")?.runId ??
      runs[0]?.runId ??
      "",
  );

  const evidenceRef = useRef<HTMLElement | null>(null);

  const locationRuns = useMemo(
    () => runs.filter((r) => !selectedLocation || r.location === selectedLocation),
    [runs, selectedLocation],
  );

  const selectedRun =
    runs.find((r) => r.runId === selectedRunId) ?? locationRuns[0] ?? runs[0] ?? null;

  const healthyBaseline = useMemo(
    () =>
      selectedRun
        ? runs.find(
            (r) =>
              r.outcome === "passed" &&
              r.location === selectedRun.location &&
              r.runId !== selectedRun.runId,
          ) ?? null
        : null,
    [runs, selectedRun],
  );

  const comparisonEligibility = useMemo(
    () =>
      selectedRun && healthyBaseline
        ? evaluateJourneyComparisonEligibility(healthyBaseline, selectedRun)
        : null,
    [healthyBaseline, selectedRun],
  );

  const reconciliation = useMemo(
    () => (selectedRun ? reconcileJourneyStepDurations(selectedRun) : null),
    [selectedRun],
  );

  const failedStep = selectedRun?.steps.find((s) => s.status === "failed") ?? null;
  const artifacts = selectedRun ? getAuthorizedSanitizedArtifacts(selectedRun) : [];
  const verifiedTrace = selectedRun ? getVerifiedTraceLink(selectedRun) : null;
  const maxTimelineMs = Math.max(1, selectedRun?.elapsedMs ?? 1);

  return (
    <section
      className={styles.workbench}
      aria-label="Synthetic journey monitoring"
      data-traffic-class={ledger.trafficClass}
      data-schedule-coverage-known={ledger.scheduleCoverageKnown ? "true" : "false"}
    >
      <header className={styles.headerRow}>
        <div className={styles.titleGroup}>
          <h2 className={styles.title}>Synthetic journey monitoring</h2>
          <span className={styles.badge}>Imported recorded runs</span>
          <span
            className={`${styles.badge} ${styles.testTrafficBadge}`}
            data-testid="test-traffic-badge"
          >
            Test traffic
          </span>
        </div>
        <GammaButton
          size="sm"
          variant="primary"
          onClick={() => evidenceRef.current?.focus()}
        >
          <Search size={13} aria-hidden="true" />
          <span>Inspect failed step</span>
        </GammaButton>
      </header>

      <div className={styles.layoutGrid}>
        <div className={styles.mainColumn}>
          <div className={styles.topCards}>
            <section className={styles.card} aria-label="Location ledger">
              <h3 className={styles.cardTitle}>Location ledger</h3>
              <div className={styles.tableWrap}>
                <table className={styles.table}>
                  <thead>
                    <tr>
                      <th scope="col">Location</th>
                      <th scope="col" className={styles.numCell}>Passed</th>
                      <th scope="col" className={styles.numCell}>Failed</th>
                      <th scope="col" className={styles.numCell}>Missing</th>
                    </tr>
                  </thead>
                  <tbody>
                    {ledger.locations.map((loc) => (
                      <tr
                        key={loc.location}
                        className={loc.location === selectedLocation ? styles.rowSelected : undefined}
                      >
                        <td>
                          <button
                            type="button"
                            className={styles.selectBtn}
                            onClick={() => {
                              setSelectedLocation(loc.location);
                              const firstInLoc =
                                runs.find((r) => r.location === loc.location && r.outcome === "failed") ??
                                runs.find((r) => r.location === loc.location);
                              if (firstInLoc) setSelectedRunId(firstInLoc.runId);
                            }}
                          >
                            {loc.location}
                          </button>
                        </td>
                        <td className={styles.numCell}>{loc.passed}</td>
                        <td className={styles.numCell}>{loc.failed > 0 ? loc.failed : "—"}</td>
                        <td className={styles.numCell}>
                          {loc.missing === null ? "Unknown" : loc.missing > 0 ? loc.missing : "—"}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </section>

            <section className={styles.card} aria-label="Run totals" data-testid="journey-totals">
              <h3 className={styles.cardTitle}>Totals</h3>
              <dl className={styles.kvList}>
                <dt>Scheduled</dt>
                <dd>{ledger.scheduledRuns !== null ? ledger.scheduledRuns : "Unknown"}</dd>
                <dt>Executed</dt>
                <dd>{ledger.executedRuns}</dd>
                <dt>Passed</dt>
                <dd>{ledger.passedRuns}</dd>
                <dt>Failed</dt>
                <dd>{ledger.failedRuns}</dd>
                <dt>Missing</dt>
                <dd>{ledger.missingRuns !== null ? ledger.missingRuns : "Coverage unknown"}</dd>
              </dl>
              {!ledger.scheduleCoverageKnown && (
                <p className={styles.notice} data-testid="missing-schedule-notice">
                  No schedule manifest supplied; missing-run coverage is unknown.
                </p>
              )}
            </section>
          </div>

          {/* Recorded runs in selected location */}
          <section className={styles.card} aria-label="Recorded runs">
            <h3 className={styles.cardTitle}>
              Recorded runs ({selectedLocation || "All locations"})
            </h3>
            <div className={styles.tableWrap}>
              <table className={styles.table}>
                <thead>
                  <tr>
                    <th scope="col">Run ID</th>
                    <th scope="col">Status</th>
                    <th scope="col" className={styles.numCell}>Total time</th>
                    <th scope="col">Key outcome</th>
                  </tr>
                </thead>
                <tbody>
                  {locationRuns.slice(0, 8).map((run) => {
                    const isSelected = run.runId === selectedRun?.runId;
                    return (
                      <tr
                        key={run.runId}
                        className={isSelected ? styles.rowSelected : undefined}
                      >
                        <td>
                          <button
                            type="button"
                            className={styles.selectBtn}
                            aria-pressed={isSelected}
                            onClick={() => setSelectedRunId(run.runId)}
                          >
                            {run.runId}
                          </button>
                        </td>
                        <td>{run.outcome === "passed" ? "Passed" : "Failed"}</td>
                        <td className={styles.numCell}>
                          {run.elapsedMs.toLocaleString("en-US")} ms
                        </td>
                        <td>{run.keyOutcome}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </section>

          {/* Execution timeline (step waterfall) */}
          {selectedRun && (
            <section
              className={styles.card}
              aria-label="Execution timeline"
              data-testid="journey-step-waterfall"
            >
              <h3 className={styles.cardTitle}>
                Execution timeline (selected run: {selectedRun.runId})
              </h3>
              <div>
                {selectedRun.steps.map((step) => {
                  const leftPct =
                    step.offsetMs !== null ? (step.offsetMs / maxTimelineMs) * 100 : 0;
                  const widthPct =
                    step.durationMs !== null ? (step.durationMs / maxTimelineMs) * 100 : 0;
                  return (
                    <div key={`${selectedRun.runId}-${step.order}`} className={styles.waterfallRow}>
                      <span>
                        {step.order}. {step.name}
                      </span>
                      <span>{formatStepDuration(step)}</span>
                      <div className={styles.waterfallTrack}>
                        {step.status === "not_run" ? (
                          <div className={styles.notRunBar} data-testid={`step-not-run-${step.name}`}>
                            Not run
                          </div>
                        ) : (
                          <div
                            className={styles.waterfallBar}
                            data-status={step.status}
                            style={{
                              left: `${leftPct.toFixed(2)}%`,
                              width: `${Math.max(2, widthPct).toFixed(2)}%`,
                            }}
                          />
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
              <div data-testid="selected-run-elapsed">
                Total elapsed time: <strong>{selectedRun.elapsedMs.toLocaleString("en-US")} ms</strong>
                {reconciliation && !reconciliation.reconciles && ` (${reconciliation.error})`}
              </div>
            </section>
          )}
        </div>

        {/* Right rail: Selected failed-step inspector & sanitized retained evidence */}
        <aside
          ref={evidenceRef}
          tabIndex={-1}
          role="region"
          aria-label="Failed step and retained evidence inspector"
          className={styles.railColumn}
        >
          {selectedRun && (
            <>
              <section className={styles.card} data-testid="selected-step-inspector">
                <h3 className={styles.cardTitle}>
                  {failedStep ? `Failed step: ${failedStep.name}` : `Run ${selectedRun.runId}`}
                </h3>
                <dl className={styles.kvList}>
                  <dt>Run ID</dt>
                  <dd>{selectedRun.runId}</dd>
                  <dt>Location</dt>
                  <dd>{selectedRun.location}</dd>
                  <dt>Status</dt>
                  <dd>{selectedRun.outcome === "passed" ? "Passed" : "Failed"}</dd>
                  <dt>Outcome</dt>
                  <dd>{selectedRun.keyOutcome}</dd>
                  <dt>Journey / Runner</dt>
                  <dd>
                    {selectedRun.journeyVersion} · {selectedRun.runnerVersion} ·{" "}
                    {selectedRun.browserVersion}
                  </dd>
                  <dt>Assertions</dt>
                  <dd>{selectedRun.assertionRevision}</dd>
                  {failedStep && (
                    <>
                      <dt>Step time</dt>
                      <dd>{formatStepDuration(failedStep)}</dd>
                    </>
                  )}
                  <dt>Total elapsed</dt>
                  <dd>{selectedRun.elapsedMs.toLocaleString("en-US")} ms</dd>
                </dl>

                {verifiedTrace && (
                  <GammaButton
                    size="sm"
                    variant="quiet"
                    onClick={() => onOpenVerifiedTrace?.(verifiedTrace, selectedRun)}
                  >
                    <ExternalLink size={13} aria-hidden="true" />
                    <span>Verified trace {verifiedTrace.traceId}</span>
                  </GammaButton>
                )}
              </section>

              {healthyBaseline && (
                <section className={styles.card} data-testid="healthy-run-comparison">
                  <h3 className={styles.cardTitle}>
                    Successful-run comparison ({healthyBaseline.location})
                  </h3>
                  <p className={styles.notice}>
                    Example completed total:{" "}
                    <strong>{healthyBaseline.elapsedMs.toLocaleString("en-US")} ms</strong> (
                    {healthyBaseline.steps.map((s) => formatStepDuration(s)).join(" + ")})
                  </p>
                  {comparisonEligibility && !comparisonEligibility.eligible && (
                    <p className={styles.notice}>
                      Comparison eligibility warning: {comparisonEligibility.mismatches.join(" ")}
                    </p>
                  )}
                </section>
              )}

              <section className={styles.card} data-testid="retained-evidence-panel">
                <h3 className={styles.cardTitle}>Retained evidence (sanitized)</h3>
                {artifacts.length > 0 ? (
                  artifacts.map((art) => (
                    <div key={art.id}>
                      <p className={styles.notice} style={{ marginBottom: 6 }}>
                        {art.label}
                      </p>
                      {art.sanitizedPayload && (
                        <pre className={styles.codeBlock}>
                          {JSON.stringify(art.sanitizedPayload, null, 2)}
                        </pre>
                      )}
                    </div>
                  ))
                ) : (
                  <p className={styles.notice}>No authorized sanitized artifacts retained for this run.</p>
                )}
                <p className={styles.notice}>
                  Read-only recorded run inspection (Test traffic). Runner provisioning and native
                  browser execution are outside this slice.
                </p>
              </section>
            </>
          )}
        </aside>
      </div>
    </section>
  );
}
