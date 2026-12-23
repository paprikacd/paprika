"use client";

import { useMemo, useState, type ReactNode } from "react";
import { clock, durationWords, withUnit } from "./alerts/alert-words";
import { SignalLine } from "./alerts/signal-line";
import { GammaButton } from "./gamma/button";
import { Facts, PageBody, PageHead, Section } from "./page/page";
import { Columns, MadeUp, PlainTable, StateMark, TabbedSection, type MarkKind } from "./page/parts";
import {
  compareRuleDryRunRevisions,
  evaluateHistoricalRuleDryRun,
  formatRuleTimeUTC,
  type RuleComparisonOp,
  type RuleDryRunEpisode,
  type RuleDryRunObservation,
  type RuleDryRunReceipt,
  type RuleDryRunSpec,
  type RuleEvaluationState,
  type RuleNoDataPolicy,
} from "./rule-dryrun";
import "./lazy-style-boundary.css?rule-dryrun-view";
import styles from "./rule-dryrun-view.module.css";

export interface RuleDryRunViewProps {
  /** The rule to try. Its settings can be changed here without changing the rule. */
  initialSpec: RuleDryRunSpec;
  observations: readonly RuleDryRunObservation[];
  /** The rule as it is saved, to set the trial against. */
  baselineSpec?: RuleDryRunSpec;
  /** What the readings are, such as "the last 24 hours from omega-prometheus". */
  over?: string;
  /** Set when the readings are made up; closes the example. */
  example?: () => void;
  actions?: ReactNode;
  /** Choices that change which readings are shown. */
  pickers?: ReactNode;
  onSave?: (spec: RuleDryRunSpec) => Promise<void>;
}

const STATES: Record<RuleEvaluationState, { word: string; mark: MarkKind }> = {
  warmup: { word: "Warming up", mark: "wait" },
  normal: { word: "Fine", mark: "ok" },
  pending: { word: "Over, waiting", mark: "warn" },
  firing: { word: "Firing", mark: "fail" },
  unknown: { word: "Unknown", mark: "wait" },
};
const OPERATORS: Record<RuleComparisonOp, string> = { ">": "Over", ">=": "At least", "<": "Under", "<=": "At most" };
const NO_DATA: Record<RuleNoDataPolicy, string> = {
  unspecified: "Not said",
  mark_unknown: "Call it unknown",
  reset_to_normal: "Call it fine",
  keep_last_state: "Keep the last state",
};

const times = (n: number) => (n === 1 ? "once" : `${n} times`);

/** How often the trial fires, and how that compares with the rule as it is. */
function drySentence(receipt: RuleDryRunReceipt, baseline: RuleDryRunReceipt | null, over?: string): string {
  const fires = receipt.totalFiringEpisodes;
  const difference = baseline ? fires - baseline.totalFiringEpisodes : 0;
  const compared = !baseline || difference === 0 ? "" : `, ${Math.abs(difference)} ${difference > 0 ? "more" : "fewer"} than now`;
  return `${fires ? `It would have fired ${times(fires)}` : "It would not have fired"}${over ? ` over ${over}` : ""}${compared}. Nothing is sent.`;
}

const overlaps = (a: RuleDryRunEpisode, b: RuleDryRunEpisode) => a.startMs < b.endExclusiveMs && b.startMs < a.endExclusiveMs;

/** The reading furthest past the limit in a stretch of the trial. */
function furthest(receipt: RuleDryRunReceipt, episode: RuleDryRunEpisode): number | null {
  const values = receipt.steps.flatMap((s) => (s.value !== null && s.timestampMs >= episode.startMs && s.timestampMs < episode.endExclusiveMs ? [s.value] : []));
  if (!values.length) return null;
  return receipt.spec.operator.startsWith(">") ? Math.max(...values) : Math.min(...values);
}

function Lane({ name, receipt, quiet }: { name: string; receipt: RuleDryRunReceipt; quiet?: boolean }) {
  const from = receipt.steps[0]!.timestampMs;
  const to = Math.max(from + 1, receipt.steps.at(-1)!.timestampMs);
  const share = (at: number) => ((Math.min(at, to) - from) / (to - from)) * 100;
  return (
    <div className={styles.lane} data-quiet={quiet || undefined}>
      <b>{name}</b>
      <span role="img" aria-label={`${name}: fires ${times(receipt.totalFiringEpisodes)}`}>
        {receipt.firingEpisodes.map((episode) => (
          <i key={episode.startMs} style={{ left: `${share(episode.startMs)}%`, width: `${share(episode.endExclusiveMs) - share(episode.startMs)}%` }} />
        ))}
      </span>
    </div>
  );
}

export function RuleDryRunView({ initialSpec, observations, baselineSpec, over, example, actions, pickers, onSave }: RuleDryRunViewProps) {
  const [spec, setSpec] = useState<RuleDryRunSpec>(initialSpec);
  const [chosen, setChosen] = useState<number | null>(null);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState("");
  const [problem, setProblem] = useState("");
  const change = (part: Partial<RuleDryRunSpec>) => {
    setSaved("");
    setSpec((current) => ({ ...current, ...part }));
  };

  const receipt = useMemo(() => evaluateHistoricalRuleDryRun(spec, observations), [spec, observations]);
  const baseline = useMemo(
    () => (baselineSpec ? evaluateHistoricalRuleDryRun(baselineSpec, observations) : null),
    [baselineSpec, observations],
  );
  const difference = useMemo(() => (baseline ? compareRuleDryRunRevisions(baseline, receipt) : null), [baseline, receipt]);

  const { unit } = receipt.spec;
  const firings = receipt.firingEpisodes;
  const firing = firings.find((episode) => episode.startMs === chosen) ?? firings[0];
  const now = receipt.steps.at(-1)!.timestampMs;
  const missing = receipt.steps.filter((step) => step.obsStatus !== "observed").length;
  const firingMinutes = firings.reduce((sum, episode) => sum + episode.durationSeconds, 0) * 1000;
  const farWord = spec.operator.startsWith(">") ? "Highest" : "Lowest";
  const before = firing && receipt.pendingEpisodes.find((episode) => episode.endExclusiveMs === firing.startMs);
  const twin = firing && baseline?.firingEpisodes.find((episode) => overlaps(episode, firing));
  const draftDiffers = spec.operator !== initialSpec.operator || spec.threshold !== initialSpec.threshold || spec.holdSeconds !== initialSpec.holdSeconds;

  async function save() {
    if (!onSave) return;
    setSaving(true);
    setProblem("");
    try {
      await onSave(spec);
      setSaved("The rule is saved with these settings.");
    } catch (error) {
      setProblem(`The rule was not saved.${error instanceof Error && error.message ? ` ${error.message}` : ""}`);
    } finally {
      setSaving(false);
    }
  }

  return (
    <section aria-label="Historical rule dry run" data-run-mode={receipt.runMode}>
      <PageHead
        title="Try a rule on the past"
        say={<span data-testid="transition-summary">{drySentence(receipt, baseline, over)}</span>}
        actions={
          <>
            {actions}
            {onSave ? (
              <GammaButton variant="primary" disabled={!draftDiffers} loading={saving} onClick={() => void save()}>Save this rule</GammaButton>
            ) : null}
          </>
        }
      />
      {example ? <MadeUp onClose={example}>The readings are made up around the limit, one a minute. No source was asked.</MadeUp> : null}
      {saved ? <p className={styles.note} role="status">{saved}</p> : null}
      {problem ? <p className={styles.problem} role="alert">{problem}</p> : null}
      <PageBody>
        <div className={styles.top}>
          <div className={styles.count}>
            <b>{firings.length}</b>
            <span>{firings.length === 1 ? "firing" : "firings"}</span>
            <small>{firings.length ? `Firing for ${durationWords(firingMinutes)} in all` : `${spec.metricLabel} stays within the limit, or not past it for long enough`}</small>
          </div>
          <div className={styles.drawing}>
            <SignalLine
              readings={receipt.steps}
              limit={spec.threshold}
              savedLimit={baselineSpec?.threshold}
              operator={spec.operator}
              unit={unit}
              height={210}
              label={`${spec.metricLabel}, against the limit`}
            />
            <Lane name={baseline ? "New rule" : "The rule"} receipt={receipt} />
            {baseline ? <Lane name="Rule now" receipt={baseline} quiet /> : null}
          </div>
        </div>
        {pickers}
        <Columns widths="minmax(0, 1fr) minmax(0, 1.15fr) minmax(0, 1fr)">
          <Section title={baseline ? "The new rule" : "The rule"} aria-label="Rule definition">
            <dl className={styles.settings}>
              <div>
                <dt>Fires when it is</dt>
                <dd>
                  <select aria-label="Rule operator" value={spec.operator} onChange={(e) => change({ operator: e.target.value as RuleComparisonOp })}>
                    {Object.entries(OPERATORS).map(([value, word]) => <option key={value} value={value}>{word}</option>)}
                  </select>
                </dd>
              </div>
              <div>
                <dt>This limit{unit ? `, in ${unit}` : ""}</dt>
                <dd>
                  <input type="number" step="any" aria-label="Threshold" value={spec.threshold} onChange={(e) => change({ threshold: Number(e.target.value) })} />
                </dd>
              </div>
              <div>
                <dt>For this many seconds</dt>
                <dd>
                  <input type="number" min={0} step={30} aria-label="Hold seconds" value={spec.holdSeconds} onChange={(e) => change({ holdSeconds: Math.max(0, Number(e.target.value)) })} />
                </dd>
              </div>
              <div>
                <dt>Checked every, in seconds</dt>
                <dd>
                  <input type="number" min={1} step={10} aria-label="Cadence seconds" value={spec.cadenceSeconds} onChange={(e) => change({ cadenceSeconds: Math.max(1, Number(e.target.value)) })} />
                </dd>
              </div>
              <div>
                <dt>With no data</dt>
                <dd>
                  <select aria-label="No-data policy" value={spec.noDataPolicy ?? "unspecified"} onChange={(e) => change({ noDataPolicy: e.target.value as RuleNoDataPolicy })}>
                    {Object.entries(NO_DATA).map(([value, word]) => <option key={value} value={value}>{word}</option>)}
                  </select>
                </dd>
              </div>
            </dl>
            <p className={styles.note}>
              {missing ? `${missing} of ${receipt.steps.length} readings are missing.` : `All ${receipt.steps.length} readings are there.`} The saved rule keeps
              only the limit and how long to wait.
            </p>
          </Section>

          <TabbedSection
            label="Dry run result"
            tabs={[
              {
                id: "firings",
                label: "Firings",
                count: firings.length,
                content: firings.length ? (
                  <ol className={styles.firings}>
                    {firings.map((episode, index) => {
                      const far = furthest(receipt, episode);
                      const ongoing = episode.endExclusiveMs > now;
                      return (
                        <li key={episode.startMs}>
                          <button type="button" aria-pressed={episode === firing} onClick={() => setChosen(episode.startMs)}>
                            <i aria-hidden="true">{index + 1}</i>
                            <span>
                              <b>{clock(episode.startMs, now)}{ongoing ? ", still firing" : ""}</b>
                              <small>{durationWords(episode.durationSeconds * 1000)}{far === null ? "" : `, ${farWord.toLowerCase()} ${withUnit(far, unit)}`}</small>
                            </span>
                          </button>
                          {baseline ? <span>{baseline.firingEpisodes.some((other) => overlaps(other, episode)) ? "Also now" : "New"}</span> : null}
                        </li>
                      );
                    })}
                  </ol>
                ) : (
                  <p className={styles.note}>It never stayed past the limit for long enough.</p>
                ),
              },
              {
                id: "checks",
                label: "Each check",
                count: receipt.steps.length,
                content: (
                  <div className={styles.scroll}>
                    <PlainTable label="Evaluated observations">
                      <thead>
                        <tr>
                          <th scope="col">Time</th>
                          <th scope="col" data-num>Reading</th>
                          <th scope="col" data-num>Past it for</th>
                          <th scope="col">State</th>
                        </tr>
                      </thead>
                      <tbody>
                        {receipt.steps.map((step) => (
                          <tr key={step.timestampMs}>
                            <th scope="row">{clock(step.timestampMs, now)}</th>
                            <td data-num>{step.obsStatus === "observed" && step.value !== null ? withUnit(step.value, unit) : step.obsStatus.replace("_", " ")}</td>
                            <td data-num>{step.predicate === null ? "Unknown" : step.predicate ? `${Math.round(step.holdElapsedMs / 1000)} s` : "Not past it"}</td>
                            <td><StateMark kind={STATES[step.state].mark}>{STATES[step.state].word}</StateMark></td>
                          </tr>
                        ))}
                      </tbody>
                    </PlainTable>
                  </div>
                ),
              },
              ...(difference
                ? [{
                    id: "differs",
                    label: "What differs",
                    count: difference.changedSteps.length,
                    content: difference.changedSteps.length ? (
                      <div className={styles.scroll}>
                        <PlainTable label="Checks that come out differently">
                          <thead>
                            <tr><th scope="col">Time</th><th scope="col">Rule now</th><th scope="col">New rule</th></tr>
                          </thead>
                          <tbody>
                            {difference.changedSteps.map((step) => (
                              <tr key={step.timestampMs}>
                                <th scope="row">{clock(step.timestampMs, now)}</th>
                                <td><StateMark kind={STATES[step.baselineState].mark}>{STATES[step.baselineState].word}</StateMark></td>
                                <td><StateMark kind={STATES[step.candidateState].mark}>{STATES[step.candidateState].word}</StateMark></td>
                              </tr>
                            ))}
                          </tbody>
                        </PlainTable>
                      </div>
                    ) : (
                      <p className={styles.note}>Every check comes out as it does now. Change the limit or the wait to see a difference.</p>
                    ),
                  }]
                : []),
            ]}
          />

          <TabbedSection
            label="Dry run receipt"
            tabs={[
              {
                id: "firing",
                label: firing ? `Firing ${firings.indexOf(firing) + 1}` : "Firing",
                content: firing ? (
                  <div data-testid="firing-episode-details">
                    <Facts
                      items={[
                        { label: "Fires", value: `${clock(firing.startMs, now)} to ${firing.endExclusiveMs > now ? "now" : clock(firing.endExclusiveMs, now)}` },
                        { label: "In UTC", value: `${formatRuleTimeUTC(firing.startMs)} to ${formatRuleTimeUTC(firing.endExclusiveMs)}` },
                        { label: "Why", value: `${OPERATORS[spec.operator]} ${withUnit(spec.threshold, unit)} for ${durationWords(spec.holdSeconds * 1000)}` },
                        { label: "First past it", value: before ? clock(before.startMs, now) : clock(firing.startMs, now) },
                        { label: farWord, value: furthest(receipt, firing) === null ? "Not known" : withUnit(furthest(receipt, firing)!, unit) },
                        { label: "Lasts", value: durationWords(firing.durationSeconds * 1000) },
                        ...(baseline ? [{ label: "The rule now", value: twin ? `Fires at ${clock(twin.startMs, now)}` : "Would not fire" }] : []),
                      ]}
                    />
                  </div>
                ) : (
                  <p className={styles.note}>There is no firing to look at.</p>
                ),
              },
              {
                id: "receipt",
                label: "Receipt",
                content: (
                  <div data-testid="dryrun-receipt">
                    <Facts
                      items={[
                        { label: "Kind", value: "A trial. It reads and changes nothing" },
                        { label: "Worked out by", value: `${receipt.engine}@${receipt.engineVersion}` },
                        { label: "Other engines", value: "May count differently" },
                        { label: "Rule", value: receipt.spec.ruleRevision },
                        { label: "Query", value: receipt.spec.queryRevision },
                        { label: "Readings", value: receipt.spec.inputIdentity },
                        { label: "Warms up for", value: `${receipt.spec.warmupSeconds} s` },
                        { label: "Recovers after", value: `${receipt.spec.recoverySeconds} s` },
                        { label: "Starts as", value: STATES[receipt.spec.initialState].word },
                        { label: "With no data", value: NO_DATA[receipt.spec.noDataPolicy] },
                      ]}
                    />
                  </div>
                ),
              },
            ]}
          />
        </Columns>
      </PageBody>
    </section>
  );
}
