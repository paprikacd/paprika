"use client";

import { useMemo, useState } from "react";
import { FlaskConical, GitCompare, Play } from "lucide-react";
import { GammaButton } from "./gamma/button";
import {
  compareRuleDryRunRevisions,
  evaluateHistoricalRuleDryRun,
  formatHalfOpenIntervalUTC,
  formatRuleExpression,
  formatRuleTimeUTC,
  type RuleComparisonOp,
  type RuleDryRunObservation,
  type RuleDryRunSpec,
  type RuleEvaluationState,
  type RuleNoDataPolicy,
} from "./rule-dryrun";
import "./lazy-style-boundary.css?rule-dryrun-view";
import styles from "./rule-dryrun-view.module.css";

export interface RuleDryRunViewProps {
  initialSpec: RuleDryRunSpec;
  observations: readonly RuleDryRunObservation[];
  /** Optional baseline spec to compare candidate rule revisions over identical observations. */
  baselineSpec?: RuleDryRunSpec;
}

function stateLabel(state: RuleEvaluationState): string {
  switch (state) {
    case "warmup":
      return "Warm-up";
    case "normal":
      return "Normal";
    case "pending":
      return "Pending";
    case "firing":
      return "Firing";
    case "unknown":
      return "Unknown";
  }
}

export function RuleDryRunView({
  initialSpec,
  observations,
  baselineSpec,
}: RuleDryRunViewProps) {
  const [draftSpec, setDraftSpec] = useState<RuleDryRunSpec>(initialSpec);
  const [evaluatedSpec, setEvaluatedSpec] = useState<RuleDryRunSpec>(initialSpec);
  const [showRevisionDiff, setShowRevisionDiff] = useState(Boolean(baselineSpec));

  const receipt = useMemo(
    () => evaluateHistoricalRuleDryRun(evaluatedSpec, observations),
    [evaluatedSpec, observations],
  );

  const baselineReceipt = useMemo(
    () => (baselineSpec ? evaluateHistoricalRuleDryRun(baselineSpec, observations) : null),
    [baselineSpec, observations],
  );

  const revisionDiff = useMemo(() => {
    if (!baselineReceipt) return null;
    try {
      return compareRuleDryRunRevisions(baselineReceipt, receipt);
    } catch {
      return null;
    }
  }, [baselineReceipt, receipt]);

  const [selectedStepMs, setSelectedStepMs] = useState<number | null>(
    () => receipt.firingEpisodes[0]?.startMs ?? receipt.steps[0]?.timestampMs ?? null,
  );

  const selectedStep =
    receipt.steps.find((s) => s.timestampMs === selectedStepMs) ?? receipt.steps[0] ?? null;

  const selectedEpisode = receipt.firingEpisodes[0] ?? null;

  const transitionSummary = useMemo(() => {
    const parts: string[] = [];
    for (const ep of receipt.pendingEpisodes) {
      parts.push(`Pending ${formatHalfOpenIntervalUTC(ep.startMs, ep.endExclusiveMs)}`);
    }
    for (const ep of receipt.firingEpisodes) {
      parts.push(`Firing ${formatHalfOpenIntervalUTC(ep.startMs, ep.endExclusiveMs)}`);
    }
    if (parts.length === 0) return "No pending or firing transitions in evaluated window.";
    return `${parts.join(", ")}, then Normal.`;
  }, [receipt.pendingEpisodes, receipt.firingEpisodes]);

  return (
    <section
      className={styles.workbench}
      aria-label="Historical rule dry run"
      data-run-mode={receipt.runMode}
    >
      <header className={styles.headerRow}>
        <div className={styles.titleGroup}>
          <h2 className={styles.title}>Historical rule dry run</h2>
          <span className={styles.simulatedBadge} data-testid="simulated-badge">
            <FlaskConical size={12} aria-hidden="true" />
            <span>Simulated</span>
          </span>
        </div>
        <div className={styles.headerActions}>
          <GammaButton
            size="sm"
            variant="primary"
            onClick={() =>
              setEvaluatedSpec({
                ...draftSpec,
                ruleRevision:
                  draftSpec === evaluatedSpec
                    ? draftSpec.ruleRevision
                    : `${draftSpec.ruleRevision}-candidate`,
              })
            }
          >
            <Play size={13} aria-hidden="true" />
            <span>Run historical evaluation</span>
          </GammaButton>
          {baselineReceipt && (
            <GammaButton
              size="sm"
              variant="quiet"
              aria-pressed={showRevisionDiff}
              onClick={() => setShowRevisionDiff((v) => !v)}
            >
              <GitCompare size={13} aria-hidden="true" />
              <span>Compare rule revisions</span>
            </GammaButton>
          )}
        </div>
      </header>

      <div className={styles.layoutGrid}>
        <div className={styles.mainColumn}>
          {/* Compact rule definition */}
          <section className={styles.card} aria-label="Rule definition">
            <h3 className={styles.cardTitle}>Rule definition</h3>
            <div className={styles.ruleControls}>
              <label className={styles.field}>
                <span>Operator</span>
                <select
                  className={styles.input}
                  aria-label="Rule operator"
                  value={draftSpec.operator}
                  onChange={(e) =>
                    setDraftSpec((prev) => ({
                      ...prev,
                      operator: e.target.value as RuleComparisonOp,
                    }))
                  }
                >
                  <option value=">">&gt;</option>
                  <option value=">=">&gt;=</option>
                  <option value="<">&lt;</option>
                  <option value="<=">&lt;=</option>
                </select>
              </label>

              <label className={styles.field}>
                <span>Threshold ({draftSpec.unit})</span>
                <input
                  type="number"
                  step="0.1"
                  className={styles.input}
                  aria-label="Threshold"
                  value={draftSpec.threshold}
                  onChange={(e) =>
                    setDraftSpec((prev) => ({
                      ...prev,
                      threshold: Number(e.target.value),
                    }))
                  }
                />
              </label>

              <label className={styles.field}>
                <span>Hold (seconds)</span>
                <input
                  type="number"
                  min={0}
                  step={30}
                  className={styles.input}
                  aria-label="Hold seconds"
                  value={draftSpec.holdSeconds}
                  onChange={(e) =>
                    setDraftSpec((prev) => ({
                      ...prev,
                      holdSeconds: Math.max(0, Number(e.target.value)),
                    }))
                  }
                />
              </label>

              <label className={styles.field}>
                <span>Evaluate every (seconds)</span>
                <input
                  type="number"
                  min={1}
                  step={10}
                  className={styles.input}
                  aria-label="Cadence seconds"
                  value={draftSpec.cadenceSeconds}
                  onChange={(e) =>
                    setDraftSpec((prev) => ({
                      ...prev,
                      cadenceSeconds: Math.max(1, Number(e.target.value)),
                    }))
                  }
                />
              </label>

              <label className={styles.field}>
                <span>No-data policy</span>
                <select
                  className={styles.input}
                  aria-label="No-data policy"
                  value={draftSpec.noDataPolicy ?? "unspecified"}
                  onChange={(e) =>
                    setDraftSpec((prev) => ({
                      ...prev,
                      noDataPolicy: e.target.value as RuleNoDataPolicy,
                    }))
                  }
                >
                  <option value="unspecified">Unspecified</option>
                  <option value="mark_unknown">Mark unknown</option>
                  <option value="reset_to_normal">Reset to normal</option>
                  <option value="keep_last_state">Keep last state</option>
                </select>
              </label>
            </div>
          </section>

          {/* Aligned Observation / Predicate / Evaluation State tracks */}
          <section className={styles.card} aria-label="Dry run result">
            <h3 className={styles.cardTitle}>Dry run result</h3>
            <div data-testid="transition-summary">{transitionSummary}</div>

            <div className={styles.trackGrid}>
              <span className={styles.trackLabel}>Observation ({receipt.spec.metricLabel})</span>
              <div className={styles.stepRow}>
                {receipt.steps.map((step) => (
                  <span key={`obs-${step.timestampMs}`}>
                    {step.obsStatus === "observed" && step.value !== null
                      ? `${step.value}${receipt.spec.unit}`
                      : step.obsStatus}
                  </span>
                ))}
              </div>

              <span className={styles.trackLabel}>
                Predicate ({formatRuleExpression(receipt.spec)})
              </span>
              <div className={styles.stepRow}>
                {receipt.steps.map((step) => (
                  <span key={`pred-${step.timestampMs}`}>
                    {step.predicate === null ? "Unknown" : step.predicate ? "True" : "False"}
                  </span>
                ))}
              </div>

              <span className={styles.trackLabel}>State</span>
              <div className={styles.stepRow}>
                {receipt.steps.map((step) => (
                  <span
                    key={`st-${step.timestampMs}`}
                    className={styles.statePill}
                    data-state={step.state}
                  >
                    {stateLabel(step.state)}
                  </span>
                ))}
              </div>

              <span className={styles.trackLabel}>Time (UTC)</span>
              <div className={styles.stepRow}>
                {receipt.steps.map((step) => (
                  <span key={`ts-${step.timestampMs}`}>{formatRuleTimeUTC(step.timestampMs)}</span>
                ))}
              </div>
            </div>
          </section>

          {/* Exact observations table */}
          <section className={styles.card} aria-label="Evaluated observations">
            <h3 className={styles.cardTitle}>Observations ({receipt.steps.length})</h3>
            <div className={styles.tableWrap}>
              <table className={styles.table}>
                <thead>
                  <tr>
                    <th scope="col">Time (UTC)</th>
                    <th scope="col">{receipt.spec.metricLabel}</th>
                    <th scope="col">Predicate</th>
                    <th scope="col">Hold elapsed</th>
                    <th scope="col">State</th>
                  </tr>
                </thead>
                <tbody>
                  {receipt.steps.map((step) => {
                    const isSelected = step.timestampMs === selectedStep?.timestampMs;
                    return (
                      <tr
                        key={step.timestampMs}
                        data-selected={isSelected ? "true" : "false"}
                      >
                        <td>
                          <button
                            type="button"
                            className={styles.selectBtn}
                            onClick={() => setSelectedStepMs(step.timestampMs)}
                          >
                            {formatRuleTimeUTC(step.timestampMs)}
                          </button>
                        </td>
                        <td>
                          {step.obsStatus === "observed" && step.value !== null
                            ? `${step.value}${receipt.spec.unit}`
                            : step.obsStatus}
                        </td>
                        <td>
                          {step.predicate === null ? "Unknown" : step.predicate ? "True" : "False"}
                        </td>
                        <td>{Math.round(step.holdElapsedMs / 1000)}s</td>
                        <td>{stateLabel(step.state)}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </section>

          {showRevisionDiff && revisionDiff && (
            <section className={styles.card} aria-label="Rule revision comparison" data-testid="revision-diff-panel">
              <h3 className={styles.cardTitle}>
                Revision diff: {revisionDiff.baselineRevision} → {revisionDiff.candidateRevision}
              </h3>
              <p className={styles.notice}>
                Evaluated on unchanged observations ({revisionDiff.inputIdentity}). Changed evaluations:{" "}
                {revisionDiff.changedSteps.length}. Firing episode delta:{" "}
                {revisionDiff.firingEpisodeDelta > 0
                  ? `+${revisionDiff.firingEpisodeDelta}`
                  : revisionDiff.firingEpisodeDelta}
                .
              </p>
              {revisionDiff.changedSteps.length > 0 && (
                <div className={styles.tableWrap}>
                  <table className={styles.table}>
                    <thead>
                      <tr>
                        <th scope="col">Time (UTC)</th>
                        <th scope="col">Baseline</th>
                        <th scope="col">Candidate</th>
                      </tr>
                    </thead>
                    <tbody>
                      {revisionDiff.changedSteps.map((change) => (
                        <tr key={change.timestampMs}>
                          <td>{formatRuleTimeUTC(change.timestampMs)}</td>
                          <td>{stateLabel(change.baselineState)}</td>
                          <td>{stateLabel(change.candidateState)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </section>
          )}
        </div>

        {/* Right rail: Firing episode + persisted versioned evaluator receipt */}
        <aside className={styles.railColumn} role="region" aria-label="Dry run receipt">
          <section className={styles.card}>
            <h3 className={styles.cardTitle}>
              {selectedEpisode ? "Firing episode" : "No firing episodes"}
            </h3>
            {selectedEpisode ? (
              <dl className={styles.kvList} data-testid="firing-episode-details">
                <dt>Episode</dt>
                <dd>
                  Firing {formatHalfOpenIntervalUTC(selectedEpisode.startMs, selectedEpisode.endExclusiveMs)}
                </dd>
                <dt>Reason</dt>
                <dd>{formatRuleExpression(receipt.spec)}</dd>
                <dt>Peak observed</dt>
                <dd>
                  {selectedEpisode.peakValue !== null
                    ? `${selectedEpisode.peakValue}${receipt.spec.unit}`
                    : "Unavailable"}
                </dd>
                <dt>Total duration</dt>
                <dd>{selectedEpisode.durationSeconds} seconds</dd>
                <dt>Firing episodes</dt>
                <dd>{receipt.totalFiringEpisodes}</dd>
              </dl>
            ) : (
              <p className={styles.notice}>
                Zero firing episodes occurred under the evaluated rule and no-data policy.
              </p>
            )}
          </section>

          <section className={styles.card}>
            <h3 className={styles.cardTitle}>Receipt</h3>
            <dl className={styles.kvList} data-testid="dryrun-receipt">
              <dt>Run mode</dt>
              <dd>Simulated (read-only)</dd>
              <dt>Engine</dt>
              <dd>
                {receipt.engine}@{receipt.engineVersion}
              </dd>
              <dt>External parity</dt>
              <dd>Not claimed</dd>
              <dt>Rule revision</dt>
              <dd>{receipt.spec.ruleRevision}</dd>
              <dt>Query revision</dt>
              <dd>{receipt.spec.queryRevision}</dd>
              <dt>Input identity</dt>
              <dd>{receipt.spec.inputIdentity}</dd>
              <dt>Cadence</dt>
              <dd>{receipt.spec.cadenceSeconds} seconds</dd>
              <dt>Hold</dt>
              <dd>{receipt.spec.holdSeconds} seconds</dd>
              <dt>Warm-up</dt>
              <dd>{receipt.spec.warmupSeconds} seconds</dd>
              <dt>Recovery</dt>
              <dd>{receipt.spec.recoverySeconds} seconds</dd>
              <dt>Initial state</dt>
              <dd>{stateLabel(receipt.spec.initialState)}</dd>
              <dt>No-data policy</dt>
              <dd>{receipt.spec.noDataPolicy}</dd>
            </dl>
            <p className={styles.notice}>
              Missing input requires a defined no-data policy. Simulation cannot enable a policy,
              dispatch notifications, or invoke operational actions.
            </p>
          </section>
        </aside>
      </div>
    </section>
  );
}
