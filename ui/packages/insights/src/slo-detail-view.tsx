"use client";

import { useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { durationWords } from "./alerts/alert-words";
import { NO_DATA } from "./benign-states";
import { resolveDashboardTimeZone } from "./dashboard-time-zone";
import { GammaButton } from "./gamma/button";
import { Facts, LineState, PageBody, PageHead, Section, useLineEntry } from "./page/page";
import { Columns, PlainTable, StateMark, TabbedSection, type MarkKind } from "./page/parts";
import { useWidgetQuery, type QueryFetcher, type WidgetRange } from "./query";
import type { Dashboard, Provider, Widget } from "./schema";
import { compileSloQuery, evaluateSlo, evaluationTimestamp, validateSloConfig, type SloBurn, type SloConfig, type SloGroup, type SloReason, type SloState } from "./slo";
import {
  sloBurnPoints,
  sloBurnQuery,
  sloBurnSpan,
  sloLastsSeconds,
  sloSpendQuery,
  sloSpendSteps,
  sloSpendUnit,
  type SloBurnPoint,
  type SloRangeQuery,
  type SloSpendStep,
} from "./slo-history";
import type { ObservationWindow } from "./time-window";
import "./lazy-style-boundary.css?slo-detail-view";
import styles from "./slo-detail-view.module.css";

export interface SloDetailViewProps {
  dashboard: Pick<Dashboard, "title" | "timeZone">;
  /** The objective's own widget: the page reads what its card reads, and no more is stored. */
  widget: Widget;
  provider?: Pick<Provider, "name" | "minStepSeconds">;
  fetcher: QueryFetcher;
  /** The dashboard's window. Its end is the moment the objective is evaluated at. */
  range: Pick<WidgetRange, "start" | "end">;
  /** False while the sources are still loading. */
  ready?: boolean;
  onClose: () => void;
  /** Absent when this dashboard cannot be edited here. */
  onEdit?: () => void;
  onOpenWindow?: (window: ObservationWindow) => void;
}

/** The words the card uses for the same states. */
const STATES: Record<SloState, { word: string; mark: MarkKind }> = {
  meeting: { word: "Meeting", mark: "ok" },
  at_risk: { word: "At risk", mark: "warn" },
  breaching: { word: "Breaching", mark: "fail" },
  unknown: { word: NO_DATA, mark: "wait" },
};
const REASONS: Record<SloReason, string> = {
  budget_exhausted: "nothing is left to spend",
  fast_burn: "it burns fast enough to page",
  slow_burn: "it burns faster than the period can carry",
  no_traffic: "there were no requests",
  no_data: "the source has no reading",
  incomplete: "the source cut the answer short",
};
const PERIODS: Record<SloConfig["period"], string> = { "1d": "1 day", "7d": "7 days", "28d": "28 days", "30d": "30 days" };
const WINDOWS: Record<string, string> = { "5m": "5 min", "30m": "30 min", "1h": "1 hour", "2h": "2 hours", "6h": "6 hours", "1d": "1 day", "3d": "3 days" };
/** A step that spends this many times its even share stands out. */
const COSTLY = 2;
const COSTLIEST = 6;

const COUNT = new Intl.NumberFormat("en", { maximumFractionDigits: 0 });
const count = (value: number) => (value > 0 && value < 1 ? "under 1" : COUNT.format(value));
const rounded = (value: number, digits: number) => value.toLocaleString("en", { maximumFractionDigits: digits });
/** A share of the allowance. A little is never shown as none, and an almost full one never as full. */
function share(value: number): string {
  const size = Math.abs(value);
  if (size > 0 && size < 0.1) return `${value < 0 ? "-" : ""}<0.1%`;
  if (value > 99.9 && value < 100) return ">99.9%";
  return `${rounded(value, size < 10 ? 1 : 0)}%`;
}
/** Availability keeps the digits that tell it from its goal, and only a clean period reads 100%. */
function good(value: number, objective: number): string {
  const digits = Math.max(2, (String(objective).split(".")[1]?.length ?? 0) + 2);
  const text = rounded(value, digits);
  return `${value < 100 && Number(text) >= 100 ? rounded(value, 6) : text}%`;
}
const times = (value: number) => `${rounded(value, value < 10 ? 1 : 0)}x`;

/** "1 request in 1,000 may fail", or the share when it is no whole number of requests. */
function allowanceWords(config: SloConfig): string {
  const every = 100 / (100 - config.objective);
  const whole = Math.round(every);
  return Math.abs(every - whole) < 1e-6 * every ? `1 request in ${COUNT.format(whole)} may fail` : `${rounded(100 - config.objective, 4)}% of requests may fail`;
}

function lastsWords(seconds: number): string {
  return seconds < 2 * 86400 ? durationWords(seconds * 1000) : `${Math.round(seconds / 86400)} days`;
}

/** How things stand, in one sentence or two. A pace is named only as the pace it was read at. */
function standing(config: SloConfig, group: SloGroup): string {
  const allowed = `${allowanceWords(config)} over ${PERIODS[config.period]}.`;
  const left = group.budgetRemaining;
  if (left === null) return `${allowed} How much is left is not known: ${group.reasons.map((reason) => REASONS[reason]).join(", ")}.`;
  if (left <= 0) return `${allowed} ${left === 0 ? "All of that is spent." : `All of that is spent, and ${share(-left)} more.`}`;
  const steady = [...group.burn].reverse().find((entry) => entry.longBurn !== null && entry.longBurn > 0);
  const lasts = steady ? sloLastsSeconds(config, left, steady.longBurn) : null;
  const pace = steady && lasts !== null && steady.longBurn! >= 1 ? ` At the pace of the last ${WINDOWS[steady.long] ?? steady.long} it lasts about ${lastsWords(lasts)}.` : "";
  return `${allowed} ${share(left)} of that is left.${pace}`;
}

function groupWords(group: SloGroup, config: SloConfig): string {
  return config.groupBy ? group.labels[config.groupBy] ?? `(no ${config.groupBy})` : "";
}

function useClock(timeZone: string | undefined) {
  return useMemo(() => {
    const zone = resolveDashboardTimeZone(timeZone);
    const day = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", timeZone: zone });
    const time = new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone: zone });
    return { zone, day: (ms: number) => day.format(ms), time: (ms: number) => time.format(ms), both: (ms: number) => `${day.format(ms)}, ${time.format(ms)}` };
  }, [timeZone]);
}
type Clock = ReturnType<typeof useClock>;

/** Runs one read-only range query on the objective's source. Nothing is asked until there is something to ask. */
function useRange(widget: Widget, options: { fetcher: QueryFetcher; ask: SloRangeQuery | null }) {
  const { ask, fetcher } = options;
  const reading = useMemo<Widget>(
    () => ({ id: `${widget.id}:over-time`, title: widget.title, type: "timeseries", providerId: widget.providerId, query: ask?.query ?? "", unit: "", layout: widget.layout }) as Widget,
    [widget.id, widget.title, widget.providerId, widget.layout, ask?.query],
  );
  return useWidgetQuery(reading, { fetcher, start: ask?.start ?? 0, end: ask?.end ?? 0, step: ask?.step ?? 60, enabled: ask !== null });
}

const WIDTH = 1000;
const HEIGHT = 300;
const TOP = 12;

/**
 * The allowance falling over the period, with what each step cost under it. A step is picked with a press or the arrow
 * keys. The console's line arrives where the allowance is whole.
 */
function SpendDrawing({ steps, costly, chosen, onChoose, clock, daily }: {
  steps: readonly SloSpendStep[];
  costly: (step: SloSpendStep) => boolean;
  chosen: number;
  onChoose: (index: number) => void;
  clock: Clock;
  daily: boolean;
}) {
  const entry = useRef<HTMLSpanElement>(null);
  const strip = useRef<HTMLDivElement>(null);
  useLineEntry(entry);
  // The drawing goes below zero for an overspent goal, but never so far that the rest of it is lost.
  const low = Math.max(-100, Math.min(0, ...steps.map((step) => step.left)));
  const y = (left: number) => TOP + ((100 - Math.max(low, left)) / (100 - low)) * (HEIGHT - TOP);
  const wide = WIDTH / steps.length;
  const x = (index: number) => index * wide;
  let line = `M0 ${y(100).toFixed(1)}`;
  let steep = "";
  let unread = "";
  steps.forEach((step, index) => {
    const from = y(index ? steps[index - 1]!.left : 100).toFixed(1);
    const to = y(step.left).toFixed(1);
    const reach = `${x(index + 1).toFixed(1)} ${to}`;
    if (step.cost === null) {
      unread += `M${x(index).toFixed(1)} ${from}L${reach}`;
      line += `M${reach}`;
    } else {
      line += `L${reach}`;
      if (costly(step)) steep += `M${x(index).toFixed(1)} ${from}L${reach}`;
    }
  });
  const most = Math.max(...steps.map((step) => step.cost ?? 0), 1e-9);
  const name = (step: SloSpendStep) => (daily ? clock.day(step.endMs) : clock.time(step.endMs));
  const last = steps.at(-1)!;
  const label = `The allowance falls from 100% to ${share(last.left)} between ${clock.both(steps[0]!.startMs)} and ${clock.both(last.endMs)}`;
  const move = (event: KeyboardEvent) => {
    const to = { ArrowLeft: chosen - 1, ArrowRight: chosen + 1, Home: 0, End: steps.length - 1 }[event.key];
    if (to === undefined || !steps[to]) return;
    event.preventDefault();
    onChoose(to);
    strip.current?.querySelectorAll<HTMLButtonElement>("button")[to]?.focus();
  };
  const ticks = [0, 0.25, 0.5, 0.75, 1].map((at) => Math.round(at * (steps.length - 1)));
  return (
    <div className={styles.drawing}>
      <div className={styles.plot}>
        <span ref={entry} className={styles.entry} style={{ top: TOP }} aria-hidden="true" data-line-entry />
        <svg viewBox={`0 0 ${WIDTH} ${HEIGHT}`} preserveAspectRatio="none" role="img" aria-label={label}>
          {[50, 25].map((at) => <path key={at} className={styles.guide} d={`M0 ${y(at)}H${WIDTH}`} vectorEffect="non-scaling-stroke" />)}
          <path className={styles.floor} d={`M0 ${y(0)}H${WIDTH}`} vectorEffect="non-scaling-stroke" />
          <path className={styles.unread} d={unread} vectorEffect="non-scaling-stroke" />
          <path className={styles.line} d={line} vectorEffect="non-scaling-stroke" />
          <path className={styles.steep} d={steep} vectorEffect="non-scaling-stroke" />
        </svg>
        <span className={styles.guideWord} style={{ top: y(50) }}>Half left</span>
        <span className={styles.guideWord} style={{ top: y(25) }}>A quarter left</span>
        <i className={styles.now} style={{ top: y(last.left) }} aria-hidden="true" />
        <div ref={strip} className={styles.steps} role="group" aria-label={daily ? "Days" : "Hours"} onKeyDown={move}>
          {steps.map((step, index) => (
            <button
              key={step.endMs}
              type="button"
              tabIndex={index === chosen ? 0 : -1}
              aria-pressed={index === chosen}
              aria-label={`${daily ? "The day" : "The hour"} to ${clock.both(step.endMs)}, ${step.cost === null ? "no reading" : `${share(step.cost)} of the allowance`}`}
              data-costly={costly(step) || undefined}
              onClick={() => onChoose(index)}
            >
              <i style={{ height: `${step.cost === null ? 0 : Math.max(2, (step.cost / most) * 40)}px` }} />
            </button>
          ))}
        </div>
      </div>
      <div className={styles.times} aria-hidden="true">
        {ticks.map((index, at) => <span key={at}>{name(steps[index]!)}</span>)}
      </div>
    </div>
  );
}

/** A path through the points. A point without a reading breaks it. */
function pathOf(points: readonly SloBurnPoint[], key: "long" | "short", top: number): string {
  let open = false;
  return points.map((point, index) => {
    const value = point[key];
    if (value === null) {
      open = false;
      return "";
    }
    const at = `${((index / Math.max(1, points.length - 1)) * 400).toFixed(1)} ${(80 - (value / top) * 78).toFixed(1)}`;
    const drawn = `${open ? "L" : "M"}${at}`;
    // A reading on its own still shows, as a dot of the line's own width.
    const alone = !open && (points[index + 1]?.[key] ?? null) === null;
    open = true;
    return alone ? `${drawn}h0.1` : drawn;
  }).join("");
}

function BurnPairs({ burn, chosen, onChoose }: { burn: readonly SloBurn[]; chosen: SloBurn; onChoose: (long: string) => void }) {
  return (
    <div className={styles.pairs} role="group" aria-label="Burn windows">
      {burn.map((entry) => {
        const most = Math.max(entry.factor * 1.3, entry.longBurn ?? 0, entry.shortBurn ?? 0);
        const width = (value: number | null) => `${((value ?? 0) / most) * 100}%`;
        const read = (value: number | null) => (value === null ? "no reading" : times(value));
        const unread = entry.longBurn === null || entry.shortBurn === null;
        return (
          <button key={entry.long} type="button" aria-pressed={entry.long === chosen.long} onClick={() => onChoose(entry.long)}>
            <b>{WINDOWS[entry.long]} and {WINDOWS[entry.short]}</b>
            <span className={styles.gauge} aria-hidden="true">
              <i style={{ width: width(entry.longBurn) }} />
              <i style={{ width: width(entry.shortBurn) }} />
              <u style={{ left: `${(entry.factor / most) * 100}%` }} />
            </span>
            <span className={styles.rate}>{read(entry.longBurn)}, {read(entry.shortBurn)}</span>
            <StateMark kind={entry.firing ? (entry.severity === "critical" ? "fail" : "warn") : unread ? "wait" : "ok"}>
              {entry.firing ? "Over" : unread ? "Not known" : `Under ${times(entry.factor)}`}
            </StateMark>
          </button>
        );
      })}
    </div>
  );
}

/** Why a pair does or does not count as over: both of its windows have to be. */
function pairWords(entry: SloBurn): string {
  const what = entry.severity === "critical" ? "Fast enough to breach the goal." : "A warning.";
  if (entry.longBurn === null || entry.shortBurn === null) return `${what} One of its windows has no reading.`;
  const long = entry.longBurn >= entry.factor;
  const short = entry.shortBurn >= entry.factor;
  if (long && short) return `${what} Both windows are over ${times(entry.factor)}.`;
  if (!long && !short) return `${what} Both windows are under ${times(entry.factor)}.`;
  return `${what} The last ${WINDOWS[long ? entry.long : entry.short]} passed ${times(entry.factor)}, the last ${WINDOWS[long ? entry.short : entry.long]} did not.`;
}

function CopyQuery({ query }: { query: string }) {
  const [note, setNote] = useState("");
  return (
    <>
      <GammaButton
        size="sm"
        variant="quiet"
        onClick={() => void navigator.clipboard.writeText(query).then(() => setNote("Copied."), () => setNote("The browser did not allow copying."))}
      >
        Copy the query
      </GammaButton>
      <span role="status" className={styles.note}>{note}</span>
    </>
  );
}

/** One objective in full: what may fail, how much of that is left, which days spent it, and how fast it burns now. */
export function SloDetailView(props: SloDetailViewProps) {
  const { widget, onClose, onEdit } = props;
  const config = validateSloConfig(widget.config) === undefined ? (widget.config as SloConfig) : undefined;
  if (!config) {
    return (
      <section aria-label="Objective">
        <PageHead title={widget.title} line={false} actions={<GammaButton size="sm" variant="quiet" onClick={onClose}>Open the dashboard</GammaButton>} />
        <LineState kind="failed" title="This objective cannot be read" entry actions={onEdit ? <GammaButton onClick={onEdit}>Edit the goal</GammaButton> : null}>
          Its settings are not a valid objective.
        </LineState>
      </section>
    );
  }
  return <Objective {...props} config={config} />;
}

function Objective({ dashboard, widget, provider, fetcher, range, ready = true, onClose, onEdit, onOpenWindow, config }: SloDetailViewProps & { config: SloConfig }) {
  const clock = useClock(dashboard.timeZone);
  const { data, loading, error, refresh } = useWidgetQuery(widget, { fetcher, start: range.start, end: range.end, step: 60, enabled: ready });
  // The page lists every group the answer holds, where the card lists only what fits it.
  const evaluation = useMemo(() => (data ? evaluateSlo({ ...config, maxRows: Number.MAX_SAFE_INTEGER }, data) : undefined), [config, data]);
  const groups = evaluation?.groups ?? [];
  const [groupName, setGroupName] = useState<string | null>(null);
  const group = groups.find((entry) => groupWords(entry, config) === groupName) ?? groups[0];
  // Everything is read at the moment the objective was evaluated, so the days add up to what the card says.
  const evaluatedAt = data ? evaluationTimestamp(data) : undefined;
  const end = evaluatedAt === undefined ? null : evaluatedAt / 1000;

  const daily = sloSpendUnit(config).window === "1d";
  const spendAsk = useMemo(() => (end === null ? null : sloSpendQuery(config, end)), [config, end]);
  const spend = useRange(widget, { fetcher, ask: spendAsk });
  const steps = useMemo(
    () => (group && end !== null && spend.data && group.allowed ? sloSpendSteps(config, spend.data, group, end) : []),
    [config, spend.data, group, end],
  );
  const read = steps.filter((step) => step.cost !== null);
  const even = steps.length ? 100 / steps.length : 0;
  const costly = (step: SloSpendStep) => step.cost !== null && step.cost > even * COSTLY;
  const spenders = steps.map((step, index) => ({ step, index })).filter(({ step }) => (step.cost ?? 0) > 0).sort((a, b) => b.step.cost! - a.step.cost!);
  const [picked, setPicked] = useState<number | null>(null);
  const chosen = picked !== null && steps[picked] ? picked : spenders[0]?.index ?? steps.length - 1;
  const step = steps[chosen];

  const [pairName, setPairName] = useState<string | null>(null);
  const burn = group?.burn ?? [];
  const pair = burn.find((entry) => entry.long === pairName) ?? burn.find((entry) => entry.firing) ?? burn[0];
  const long = pair?.long;
  const short = pair?.short;
  const burnAsk = useMemo(() => (end === null || !long || !short ? null : sloBurnQuery(config, { long, short }, end)), [config, end, long, short]);
  const burnRead = useRange(widget, { fetcher, ask: burnAsk });
  const points = useMemo(
    () => (group && end !== null && burnRead.data && long && short ? sloBurnPoints(config, burnRead.data, group, { long, short }, end) : []),
    [config, burnRead.data, group, end, long, short],
  );
  const burnTop = Math.max((pair?.factor ?? 1) * 1.15, ...points.flatMap((point) => [point.long ?? 0, point.short ?? 0]));
  const drawn = points.some((point) => point.long !== null || point.short !== null);

  const head = (say?: ReactNode) => (
    <PageHead
      title={<>{widget.title}{group && config.groupBy ? <span className={styles.group}> {groupWords(group, config)}</span> : null}</>}
      line={false}
      say={say}
      actions={
        <>
          <GammaButton size="sm" variant="quiet" onClick={onClose}>Open the dashboard</GammaButton>
          {onEdit ? <GammaButton size="sm" variant="secondary" onClick={onEdit}>Edit the goal</GammaButton> : null}
        </>
      }
    />
  );

  if (!group) {
    return (
      <section aria-label={widget.title} data-testid="slo-detail">
        {head()}
        {error ? (
          <LineState kind="failed" title="The source did not answer" entry actions={<GammaButton onClick={refresh}>Try again</GammaButton>}>{error}</LineState>
        ) : loading || !ready ? (
          <LineState kind="loading" title="Reading the objective" entry />
        ) : (
          <LineState kind="unknown" title="There is no reading" entry actions={<GammaButton onClick={refresh}>Read again</GammaButton>}>
            {provider?.name ?? "The source"} has no series for these requests in the last {PERIODS[config.period]}.
          </LineState>
        )}
      </section>
    );
  }

  const state = STATES[group.state];
  const left = group.budgetRemaining;
  const unit = daily ? "day" : "hour";
  const spentIn = (entry: SloSpendStep) => `${clock.both(entry.startMs)} to ${clock.both(entry.endMs)}`;

  return (
    <section aria-label={widget.title} data-testid="slo-detail" data-slo-state={group.state}>
      {head(<span data-testid="slo-standing">{standing(config, group)}</span>)}
      <PageBody>
        <div className={styles.top}>
          {steps.length && read.length ? (
            <SpendDrawing steps={steps} costly={costly} chosen={chosen} onChoose={setPicked} clock={clock} daily={daily} />
          ) : (
            <LineState
              entry
              kind={spend.error ? "failed" : spend.loading ? "loading" : "unknown"}
              title={spend.error ? `The ${unit}s could not be read` : spend.loading ? `Reading each ${unit}` : `There is no reading for any ${unit}`}
              actions={spend.error ? <GammaButton onClick={spend.refresh}>Try again</GammaButton> : null}
            >
              {spend.error}
            </LineState>
          )}
          <div className={styles.count}>
            <b data-testid="slo-left">{left === null ? "?" : share(left <= 0 ? -left : left)}</b>
            <span>{left === null ? "not known" : left < 0 ? "overspent" : "left to spend"}</span>
            {group.availability !== null && group.total !== null ? (
              <small>{good(group.availability, config.objective)} of {count(group.total)} requests were good. The goal is {config.objective}%.</small>
            ) : null}
          </div>
        </div>
        {step ? (
          <div className={styles.chosen} aria-live="polite">
            <p>
              <b>{spentIn(step)}.</b>{" "}
              {step.cost === null
                ? "The source has no reading for it."
                : `${step.availability === null ? "No requests" : `${good(step.availability, config.objective)} good`}, ${count(step.bad!)} failed, ${share(step.cost)} of the allowance.`}
            </p>
            {onOpenWindow ? (
              <GammaButton size="sm" variant="quiet" onClick={() => onOpenWindow({ start: step.startMs, end: step.endMs })}>Open the dashboard at this {unit}</GammaButton>
            ) : null}
          </div>
        ) : null}

        <Columns widths="minmax(0, 5fr) minmax(0, 4.4fr) minmax(0, 4fr)" className={styles.columns}>
          <Section title="How fast it burns" aria-label="How fast it burns" meta={burn.length ? `${burn.filter((entry) => entry.firing).length} of ${burn.length} over` : undefined}>
            {pair ? (
              <>
                <BurnPairs burn={burn} chosen={pair} onChoose={setPairName} />
                {drawn ? (
                  <figure className={styles.burn}>
                    <figcaption>
                      <b>{sloBurnSpan(pair).words}</b>
                      <span><i data-key="long" />{WINDOWS[pair.long]}</span>
                      <span><i data-key="short" />{WINDOWS[pair.short]}</span>
                      <span><i data-key="limit" />over at {times(pair.factor)}</span>
                    </figcaption>
                    <svg viewBox="0 0 400 80" preserveAspectRatio="none" role="img" aria-label={`Burn over the ${sloBurnSpan(pair).words.toLowerCase()}`}>
                      <path className={styles.floor} d="M0 79.5H400" vectorEffect="non-scaling-stroke" />
                      <path className={styles.limit} d={`M0 ${(80 - (pair.factor / burnTop) * 78).toFixed(1)}H400`} vectorEffect="non-scaling-stroke" />
                      <path className={styles.short} d={pathOf(points, "short", burnTop)} vectorEffect="non-scaling-stroke" />
                      <path className={styles.long} d={pathOf(points, "long", burnTop)} vectorEffect="non-scaling-stroke" />
                    </svg>
                  </figure>
                ) : (
                  <p className={styles.note} role="status">{burnRead.error ? `Its burn over time could not be read. ${burnRead.error}` : burnRead.loading ? "Reading its burn over time" : "There is no reading of its burn over time."}</p>
                )}
                <p className={styles.note}>{pairWords(pair)} At 1x the allowance lasts exactly {PERIODS[config.period]}.</p>
              </>
            ) : (
              <p className={styles.note}>{config.burnAlerts === "none" ? "This objective does not watch its burn." : "The period is too short to watch its burn."}</p>
            )}
          </Section>

          <TabbedSection
            label="What spent it"
            tabs={[
              {
                id: "spent",
                label: "What spent it",
                content: spenders.length ? (
                  <>
                    <PlainTable label={`The ${unit}s that spent the most`}>
                      <thead><tr><th scope="col">The {unit} to</th><th scope="col" data-num>Failed</th><th scope="col" data-num>Of the allowance</th></tr></thead>
                      <tbody>
                        {spenders.slice(0, COSTLIEST).map(({ step: entry, index }) => (
                          <tr key={entry.endMs} data-chosen={index === chosen || undefined}>
                            <th scope="row"><button type="button" aria-pressed={index === chosen} onClick={() => setPicked(index)}>{clock.both(entry.endMs)}</button></th>
                            <td data-num>{count(entry.bad!)}</td>
                            <td data-num data-costly={costly(entry) || undefined}>{share(entry.cost!)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </PlainTable>
                    <p className={styles.note}>
                      An even pace spends {share(even)} a {unit}. Red marks over twice that.
                      {read.length < steps.length ? ` ${steps.length - read.length} of ${steps.length} ${unit}s have no reading.` : ""}
                    </p>
                  </>
                ) : (
                  <p className={styles.note}>{read.length ? "Nothing failed in this period." : "There is nothing to show until the source answers."}</p>
                ),
              },
              ...(config.groupBy
                ? [{
                    id: "groups",
                    label: `By ${config.groupBy}`,
                    count: groups.length,
                    content: (
                      <>
                        <PlainTable label={`Each ${config.groupBy}`}>
                          <thead><tr><th scope="col">{config.groupBy}</th><th scope="col">State</th><th scope="col" data-num>Left</th></tr></thead>
                          <tbody>
                            {groups.map((entry) => (
                              <tr key={groupWords(entry, config)} data-chosen={entry === group || undefined}>
                                <th scope="row"><button type="button" aria-pressed={entry === group} onClick={() => { setGroupName(groupWords(entry, config)); setPicked(null); }}>{groupWords(entry, config)}</button></th>
                                <td><StateMark kind={STATES[entry.state].mark}>{STATES[entry.state].word}</StateMark></td>
                                <td data-num>{entry.budgetRemaining === null ? "Not known" : share(entry.budgetRemaining)}</td>
                              </tr>
                            ))}
                          </tbody>
                        </PlainTable>
                        {evaluation?.reasons.includes("incomplete") ? <p className={styles.note}>The source cut the answer short, so there may be more.</p> : null}
                      </>
                    ),
                  }]
                : []),
            ]}
          />

          <Section title="How it is counted" aria-label="How it is counted">
            <Facts
              items={[
                { label: "State", value: <StateMark kind={state.mark}>{state.word}{group.reasons.length ? `, ${group.reasons.map((reason) => REASONS[reason]).join(", ")}` : ""}</StateMark> },
                { label: "Goal", value: `${config.objective}% over ${PERIODS[config.period]}` },
                { label: "Failed", value: group.bad === null || group.allowed === null ? "Not known" : `${count(group.bad)} of ${count(group.allowed)} allowed` },
                { label: "Read from", value: `${provider?.name ?? "Its source"}, at ${clock.both(evaluatedAt!)}` },
                { label: "Times in", value: clock.zone },
              ]}
            />
            <dl className={styles.selectors}>
              <div><dt>All requests</dt><dd><code>{config.total}</code></dd></div>
              <div><dt>{config.bad === undefined ? "Good ones" : "Failed ones"}</dt><dd><code>{config.bad ?? config.good}</code></dd></div>
            </dl>
            <div className={styles.acts}><CopyQuery query={compileSloQuery(config)} /></div>
          </Section>
        </Columns>
      </PageBody>
    </section>
  );
}
