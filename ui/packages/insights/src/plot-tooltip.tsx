"use client";

import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { Filter } from "lucide-react";
import type {
  ChartPoint,
  ChartRenderContext,
  ChartTooltipExtension,
  ChartValue,
} from "@tanstack/charts";
import { MetricDetails } from "./metric-tooltip-content";
import { ObservationDrilldowns } from "./observation-drilldowns";
import { ObservationTooltip } from "./observation-tooltip";
import { installTooltipPointerTracking } from "./tooltip-pointer";
import { useTooltipDismiss } from "./tooltip-dismiss";
import { isRestoringTooltipFocus, tooltipFocusOwner } from "./tooltip-focus";
import { useDockedInspectionActions, type DockedObservation, type DockedProvenance } from "./docked-inspector";
import { readTooltipPlacement } from "./tooltip-position";
import { TooltipSubWidget } from "./tooltip-widgets";
import { exactMetric, formatMetric, seriesName, type Point, type Series } from "./chart-data";
import type { Widget } from "./schema";
import styles from "./chart-styles.module.css";
import { useChartCursorPublisher } from "./chart-cursor";
import { GammaButton } from "./gamma/button";
import type { DrilldownContext } from "./drilldown";
import { NO_DATA } from "./benign-states";
import { useWidgetDrilldown, WidgetDrilldownProvider } from "./widget-drilldown";
import { metricContext, selectionContextReason } from "./widget-context";
import { useAppliedFilter } from "./selection-state";
import { seriesIdentity } from "./series-colors";

export interface PlotDatum extends Point {
  seriesIndex: number;
}
type PlotPoint = ChartPoint<PlotDatum>;
interface PlotScene {
  svg: SVGSVGElement;
  width: number;
  height: number;
  points: readonly PlotPoint[];
  clear: () => void;
}
interface ActivePoint {
  point: PlotPoint;
  anchor: SVGSVGElement;
  pinned: boolean;
  revision: unknown;
  configRevision: unknown;
  seriesIdentity: string;
  peers: PlotPoint[];
}

function coincidentPoints(points: readonly PlotPoint[], selected: PlotPoint, series: Series[]) {
  const peers = new Map<number, PlotPoint>();
  const ambiguous = new Set<number>();
  for (const candidate of points) {
    const datum = candidate.datum;
    if (datum.seriesIndex !== selected.datum.seriesIndex &&
        datum.timestamp === selected.datum.timestamp &&
        typeof datum.value === "number" && Number.isFinite(datum.value) &&
        series[datum.seriesIndex]) {
      if (peers.has(datum.seriesIndex)) {
        peers.delete(datum.seriesIndex);
        ambiguous.add(datum.seriesIndex);
      } else if (!ambiguous.has(datum.seriesIndex)) {
        peers.set(datum.seriesIndex, candidate);
      }
    }
  }
  return [...peers.values()];
}

/** TanStack owns hit testing/navigation; this adapter only presents its exact datum. */
export function usePlotTooltip(
  widget: Widget,
  series: Series[],
  enabled: boolean,
  onContextChange?: (context: DrilldownContext) => void,
  // Use the host's plotted-series labels so inspection and its legend agree.
  displayLabels?: readonly string[],
  // A deliberate filter of the dashboard by the pinned series. Only the pinned tooltip's action calls it.
  onActivate?: (context: DrilldownContext) => void,
  // Extra lines for the pinned observation, such as its baseline band. Rendered after the value.
  describe?: (seriesIndex: number, timestamp: number) => ReactNode,
  // Optional host-docked inspection metadata & exact-data handoff (#258).
  dockOptions?: {
    onOpenExactData?: (timestamp: number) => void;
    provenance?: DockedProvenance;
  },
) {
  const id = useId();
  useEffect(() => enabled ? installTooltipPointerTracking() : undefined, [enabled]);
  const cursor = useChartCursorPublisher();
  const dock = useDockedInspectionActions();
  const isApplied = useAppliedFilter();
  const openDrilldown = useWidgetDrilldown();
  const configRevision = useMemo(
    () => ({ view: widget.options?.tooltipView, unit: widget.unit, color: widget.color, seriesColors: widget.options?.seriesColors, options: widget.options, title: widget.title }),
    [widget.options, widget.title, widget.unit, widget.color],
  );
  const revision = useMemo(
    () => ({ series, configRevision }),
    [series, configRevision],
  );
  const scene = useRef<PlotScene | null>(null);
  const armedRevision = useRef<unknown>(null);
  const placement = useMemo(() => readTooltipPlacement(widget.options), [widget.options]);
  const [active, setActive] = useState<ActivePoint | null>(null);
  const [showAllPeers, setShowAllPeers] = useState(false);
  const interaction = useRef({ panel: false, focused: false });
  // True while the pointer is over the plot. TanStack also moves its focus on hover, which must not change a bar's context.
  const pointerOver = useRef(false);
  // The hover grace is shared with every other owner; a pinned observation is never hidden by it.
  const hover = useTooltipDismiss({
    onDismiss: () => setActive((current) => (current?.pinned ? current : null)),
    pinned: active?.revision === revision && !!active.pinned,
    revision,
    enabled,
    engaged: () => interaction.current.panel || interaction.current.focused,
  });
  const dismiss = useCallback(() => {
    hover.cancel();
    interaction.current.panel = false;
    setActive(null);
    scene.current?.clear();
  }, [hover]);
  const dismissHover = useCallback(() => {
    hover.cancel();
    setActive((current) => {
      if (!current || current.pinned) return current;
      scene.current?.clear();
      return null;
    });
  }, [hover]);
  useEffect(() => {
    // A pinned observation belongs to its exact result/configuration, never a refresh.
    scene.current?.clear();
  }, [revision, enabled]);
  const onRender = useCallback(
    <T extends PlotDatum, X extends ChartValue, Y extends ChartValue>(
      context: ChartRenderContext<T, X, Y>,
    ) => {
      scene.current = {
        svg: context.svg,
        width: context.scene.width,
        height: context.scene.height,
        points: context.scene.points,
        clear: () => context.interaction.setControlledFocus(null),
      };
    },
    [],
  );
  const onFocusChange = useCallback(
    (point: PlotPoint | null) => {
      // Focus returned to the chart after a dismissal must not reopen the inspector it closed.
      if (isRestoringTooltipFocus() || !enabled || armedRevision.current !== revision) return;
      if (!point) {
        hover.schedule();
        return;
      }
      const anchor = scene.current?.svg;
      const entry = series[point.datum.seriesIndex];
      if (!anchor || !entry) return;
      // Keyboard focus on a bar sets only the drilldown context, as a table row does. Activation is a separate step in onSelect.
      if (widget.type === "bar" && !pointerOver.current) onContextChange?.(metricContext(entry, point.datum.seriesIndex));
      hover.cancel();
      const peers = widget.type === "timeseries" ? coincidentPoints(scene.current?.points ?? [], point, series) : [];
      setActive((current) => ({
        point,
        anchor,
        pinned: current?.revision === revision && current.pinned,
        revision,
        configRevision,
        seriesIdentity: seriesIdentity(entry),
        peers,
      }));
    },
    [enabled, series, revision, configRevision, hover, widget.type, onContextChange],
  );
  const onSelect = useCallback(
    (point: PlotPoint | null) => {
      // A bar is a discrete mark: its click or Enter sets its drilldown context, filters the dashboard and pins it, as records-bar does.
      // This runs with the tooltip off too, so a bar filters the dashboard whenever the widget can.
      if (widget.type === "bar" && point && series[point.datum.seriesIndex]) {
        const context = metricContext(series[point.datum.seriesIndex], point.datum.seriesIndex);
        onContextChange?.(context);
        onActivate?.(context);
      }
      if (!enabled) return;
      if (!point || (active?.pinned && (active.revision === revision || (!widget.options?.tooltipView && active.configRevision === configRevision)))) {
        dismiss();
        return;
      }
      const anchor = scene.current?.svg;
      const entry = series[point.datum.seriesIndex];
      if (!anchor || !entry) return;
      hover.cancel();
      setActive({
        point,
        anchor,
        pinned: true,
        revision,
        configRevision,
        seriesIdentity: seriesIdentity(entry),
        peers: widget.type === "timeseries" ? coincidentPoints(scene.current?.points ?? [], point, series) : [],
      });
    },
    [enabled, active, revision, configRevision, series, dismiss, hover, widget.type, widget.options?.tooltipView, onActivate, onContextChange],
  );
  // Reconcile a pinned observation across data refreshes, reordering, and filtering by stable series identity + timestamp
  // when no child tooltipView query requires invalidation. Disappearing series or timestamps clear cleanly.
  const current = useMemo<ActivePoint | null>(() => {
    if (!enabled || !active) return null;
    if (active.revision === revision) return active;
    if (!active.pinned || widget.options?.tooltipView || active.configRevision !== configRevision) return null;
    const matchedIndex = series.findIndex((candidate) => seriesIdentity(candidate) === active.seriesIdentity);
    if (matchedIndex < 0) return null;
    const ts = active.point.datum.timestamp;
    const matchedSample = series[matchedIndex].points.find((sample) => sample.timestamp === ts);
    if (!matchedSample || typeof matchedSample.value !== "number" || !Number.isFinite(matchedSample.value)) return null;
    const reconciledPoint: PlotPoint = {
      ...active.point,
      datum: { timestamp: ts, value: matchedSample.value, seriesIndex: matchedIndex },
    };
    const reconciledPeers: PlotPoint[] = widget.type === "timeseries"
      ? series.flatMap((peerSeries, peerIndex) => {
          if (peerIndex === matchedIndex) return [];
          const peerSample = peerSeries.points.find((sample) => sample.timestamp === ts);
          if (!peerSample || typeof peerSample.value !== "number" || !Number.isFinite(peerSample.value)) return [];
          return [{
            ...reconciledPoint,
            key: `reconciled-${peerIndex}-${ts}`,
            datum: { timestamp: ts, value: peerSample.value, seriesIndex: peerIndex },
          }];
        })
      : [];
    return {
      ...active,
      point: reconciledPoint,
      peers: reconciledPeers,
    };
  }, [enabled, active, revision, configRevision, series, widget.type, widget.options?.tooltipView]);
  const selectedTimestamp = current?.point.datum.timestamp;
  const pinned = current?.pinned ?? false;
  useEffect(() => {
    if (widget.type !== "timeseries") return;
    if (selectedTimestamp !== undefined) cursor.publish(widget.id, selectedTimestamp, pinned);
    else cursor.clear(widget.id);
    return () => cursor.clear(widget.id);
  }, [cursor, widget.id, widget.type, selectedTimestamp, pinned]);
  const anchorRect = useCallback(() => {
    if (!current) return new DOMRect();
    const chart = scene.current;
    const point =
      chart?.points.find((candidate) => candidate.key === current.point.key) ??
      current.point;
    const box = current.anchor.getBoundingClientRect();
    const x =
      box.left + (point.x * box.width) / Math.max(1, chart?.width ?? box.width);
    const y =
      box.top +
      (point.y * box.height) / Math.max(1, chart?.height ?? box.height);
    return new DOMRect(x - 3, y - 3, 6, 6);
  }, [current]);
  // The public tooltip extension preserves native click/Enter pinning and teaches
  // the chart that our external portal is inside its interaction boundary.
  const extension = useMemo<ChartTooltipExtension>(
    () => ({
      id: "paprika-observation",
      __chartExtensionType: "tooltip",
      __chartTooltipHost: "dom",
      create: ({ container }) => ({
        update() {},
        paint() {},
        hide() {},
        destroy() {},
        contains: (target) =>
          target instanceof Node &&
          !!container.ownerDocument.getElementById(id)?.contains(target),
      }),
    }),
    [id],
  );
  useEffect(() => {
    if (!current) return;
    const anchor = current.anchor;
    const previous = anchor.getAttribute("aria-describedby");
    anchor.setAttribute(
      "aria-describedby",
      [previous, id].filter(Boolean).join(" "),
    );
    return () => {
      if (previous) anchor.setAttribute("aria-describedby", previous);
      else anchor.removeAttribute("aria-describedby");
    };
  }, [current, id]);
  const entry = current ? series[current.point.datum.seriesIndex] : undefined;
  const selectedSeriesLabel = current && widget.type === "timeseries" && displayLabels && displayLabels.length > 1
    ? displayLabels[current.point.datum.seriesIndex]
    : undefined;
  const point = useMemo(
    () => (current ? { timestamp: current.point.datum.timestamp, value: current.point.datum.value } : undefined),
    [current],
  );
  // Only compare plotted observations with exactly the same timestamp; do not
  // interpolate or substitute the latest value from a different series.
  const peersAtTime = useMemo(
    () =>
      [...(current?.peers ?? [])].sort(
        (a, b) => (b.datum.value ?? -Infinity) - (a.datum.value ?? -Infinity),
      ),
    [current?.peers],
  );
  // Compute active series window average and share among coincident series for instant analytical context.
  const observationStats = useMemo(() => {
    if (!entry || !point || typeof point.value !== "number" || !Number.isFinite(point.value)) return undefined;
    let sum = 0;
    let count = 0;
    for (const sample of entry.points) {
      if (typeof sample.value === "number" && Number.isFinite(sample.value)) {
        sum += sample.value;
        count += 1;
      }
    }
    const avg = count > 1 ? sum / count : undefined;
    const deltaPct = avg !== undefined && Math.abs(avg) > 1e-9 ? ((point.value - avg) / Math.abs(avg)) * 100 : undefined;
    const peerSum = peersAtTime.reduce((acc, p) => acc + (typeof p.datum.value === "number" && p.datum.value > 0 ? p.datum.value : 0), 0);
    const total = point.value > 0 ? point.value + peerSum : peerSum;
    const sharePct = peersAtTime.length > 0 && point.value >= 0 && total > 0 ? (point.value / total) * 100 : undefined;
    return { avg, deltaPct, sharePct, total };
  }, [entry, point, peersAtTime]);
  // The action names its series and sets only that series' bindings, so its context carries no timestamp.
  const filterAction = current && entry && onActivate && !!widget.selectionBindings?.length
    ? (() => {
        const seriesIndex = current.point.datum.seriesIndex;
        const context = metricContext(entry, seriesIndex);
        return {
          context,
          name: displayLabels?.[seriesIndex] ?? seriesName(entry, seriesIndex),
          reason: selectionContextReason(widget.selectionBindings, context),
          applied: isApplied(context),
        };
      })()
    : undefined;
  const hasInteractiveActions = !!filterAction || (!!widget.drilldowns?.length && (!!openDrilldown || !!onContextChange));

  // Ordered valid samples for the currently selected series, enabling Previous / Next stepping in the docked inspector.
  const orderedSamples = useMemo(() => {
    if (!entry) return [];
    return entry.points
      .filter((s) => typeof s.value === "number" && Number.isFinite(s.value))
      .toSorted((a, b) => a.timestamp - b.timestamp);
  }, [entry]);
  const currentSampleIndex = useMemo(() => {
    if (!point) return -1;
    return orderedSamples.findIndex((s) => s.timestamp === point.timestamp);
  }, [orderedSamples, point]);
  const canStepPrev = currentSampleIndex > 0;
  const canStepNext = currentSampleIndex >= 0 && currentSampleIndex < orderedSamples.length - 1;
  const stepObservation = useCallback(
    (delta: -1 | 1) => {
      if (!current || !entry || currentSampleIndex < 0) return;
      const targetSample = orderedSamples[currentSampleIndex + delta];
      if (!targetSample || typeof targetSample.value !== "number") return;
      const seriesIdx = current.point.datum.seriesIndex;
      const nextTs = targetSample.timestamp;
      const nextPoint: PlotPoint = {
        ...current.point,
        key: `stepped-${seriesIdx}-${nextTs}`,
        datum: { timestamp: nextTs, value: targetSample.value, seriesIndex: seriesIdx },
      };
      const nextPeers: PlotPoint[] = widget.type === "timeseries"
        ? series.flatMap((peerSeries, peerIdx) => {
            if (peerIdx === seriesIdx) return [];
            const match = peerSeries.points.find((s) => s.timestamp === nextTs);
            if (!match || typeof match.value !== "number" || !Number.isFinite(match.value)) return [];
            return [{
              ...nextPoint,
              key: `stepped-peer-${peerIdx}-${nextTs}`,
              datum: { timestamp: nextTs, value: match.value, seriesIndex: peerIdx },
            }];
          })
        : [];
      setActive({
        ...current,
        point: nextPoint,
        peers: nextPeers,
      });
    },
    [current, entry, currentSampleIndex, orderedSamples, series, widget.type],
  );

  // Publish pinned observations to the host-owned docked inspector when mounted inside DashboardCanvas (#258).
  const wasDockedRef = useRef(false);
  const clearLocalOnly = useCallback(() => {
    hover.cancel();
    interaction.current.panel = false;
    setActive(null);
    scene.current?.clear();
  }, [hover]);
  const openExactDataCallback = dockOptions?.onOpenExactData;
  const dockProvenance = dockOptions?.provenance;

  useEffect(() => {
    if (!dock) return;
    if (current?.pinned && entry && point) {
      const seriesIdx = current.point.datum.seriesIndex;
      const label = displayLabels?.[seriesIdx] ?? seriesName(entry, seriesIdx);
      const displayUnit = widget.options?.tooltipShowUnit === false ? "" : widget.unit;
      const decimals = widget.options?.tooltipDecimals ?? widget.options?.decimals;
      const observed = typeof point.value === "number" && Number.isFinite(point.value);
      const formattedValue = observed
        ? formatMetric(point.value!, displayUnit, false, decimals)
        : NO_DATA;
      const exactVal = observed ? exactMetric(point.value!, displayUnit) : NO_DATA;

      const dockedActions = (
        <>
          {filterAction && (
            <div className={styles.tooltipActions}>
              {filterAction.applied
                ? <GammaButton size="sm" variant="secondary" disabled aria-current="true" data-filter-active="">
                    <Filter size={12} aria-hidden="true" /> Filtered by {filterAction.name}
                  </GammaButton>
                : <GammaButton size="sm" variant="secondary" disabled={!!filterAction.reason} onClick={() => onActivate?.(filterAction.context)}>
                    <Filter size={12} aria-hidden="true" /> Filter by {filterAction.name}
                  </GammaButton>}
              {filterAction.reason && <span className={styles.plotTooltipCaption}>{filterAction.reason}</span>}
            </div>
          )}
          {!!widget.drilldowns?.length && (openDrilldown || onContextChange) && (
            <WidgetDrilldownProvider open={openDrilldown}>
              <ObservationDrilldowns
                widget={widget}
                context={{
                  series: seriesName(entry, seriesIdx),
                  labels: entry.labels,
                  value: point.value,
                  timestamp: point.timestamp,
                }}
              />
            </WidgetDrilldownProvider>
          )}
        </>
      );

      const extraNodes = (
        <>
          {describe?.(seriesIdx, point.timestamp)}
          {widget.options?.tooltipView && (
            <TooltipSubWidget
              view={widget.options.tooltipView}
              series={entry}
              seriesIndex={seriesIdx}
              point={point}
              unit={widget.unit}
              color={current.point.color || widget.color}
            />
          )}
        </>
      );

      const observation: DockedObservation = {
        widgetId: widget.id,
        widgetTitle: widget.title,
        seriesIdentity: current.seriesIdentity,
        seriesLabel: label,
        timestamp: point.timestamp,
        value: observed ? point.value : null,
        formattedValue,
        exactValue: exactVal,
        unit: widget.unit,
        color: current.point.color || widget.color,
        availability: observed ? "observed" : "missing",
        provenance: dockProvenance,
        peers: widget.type === "timeseries"
          ? peersAtTime.map((candidate) => {
              const peer = series[candidate.datum.seriesIndex];
              const peerName = displayLabels?.[candidate.datum.seriesIndex] ?? seriesName(peer, candidate.datum.seriesIndex);
              return {
                seriesIdentity: seriesIdentity(peer),
                label: peerName,
                formattedValue: formatMetric(candidate.datum.value!, displayUnit, false, decimals),
                exactValue: exactMetric(candidate.datum.value!, displayUnit),
                color: candidate.color,
              };
            })
          : undefined,
        opener: tooltipFocusOwner(current.anchor),
        actions: hasInteractiveActions ? dockedActions : undefined,
        extra: (describe || widget.options?.tooltipView) ? extraNodes : undefined,
        canStepPrev,
        canStepNext,
        onStep: orderedSamples.length > 1 ? stepObservation : undefined,
        onOpenExactData: openExactDataCallback ? () => openExactDataCallback(point.timestamp) : undefined,
        onDismiss: clearLocalOnly,
      };
      wasDockedRef.current = true;
      dock.pin(observation);
      return;
    }

    if (wasDockedRef.current) {
      wasDockedRef.current = false;
      if (active?.pinned && !current) {
        dock.reconcile(widget.id, null);
      } else {
        dock.clearWidget(widget.id, "superseded");
      }
    }
  }, [
    dock,
    current,
    active,
    entry,
    point,
    widget,
    series,
    displayLabels,
    peersAtTime,
    filterAction,
    hasInteractiveActions,
    onActivate,
    openDrilldown,
    onContextChange,
    describe,
    canStepPrev,
    canStepNext,
    orderedSamples.length,
    stepObservation,
    openExactDataCallback,
    dockProvenance,
    clearLocalOnly,
  ]);

  useEffect(() => {
    return () => {
      if (wasDockedRef.current) {
        wasDockedRef.current = false;
        dock?.clearWidget(widget.id, "superseded");
      }
    };
  }, [dock, widget.id]);

  return {
    extension,
    onRender,
    onFocusChange,
    onSelect,
    dismissHover,
    // Pointer input (move, down) and keyboard input (key down) both arm the tooltip; only the pointer kind marks hover.
    onInteract: (event?: { type?: string }) => {
      armedRevision.current = revision;
      pointerOver.current = !event?.type?.startsWith("key");
    },
    onPointerLeave: () => {
      pointerOver.current = false;
    },
    onFocus: () => {
      armedRevision.current = revision;
      interaction.current.focused = true;
      hover.cancel();
    },
    onBlur: () => {
      interaction.current.focused = false;
      hover.schedule();
    },
    panel:
      current && entry && point && !(dock && current.pinned) ? (
        <ObservationTooltip
          id={id}
          anchor={current.anchor}
          anchorRect={anchorRect}
          preferSide
          avoidWidget
          pinned={current.pinned}
          options={placement}
          onDismiss={dismiss}
          onEnter={() => {
            interaction.current.panel = true;
            hover.cancel();
          }}
          onLeave={() => {
            interaction.current.panel = false;
            hover.schedule();
          }}
        >
          <div
            data-observation-value={
              point.value === null ? "missing" : String(point.value)
            }
            data-observation-timestamp={String(point.timestamp)}
            data-observation-series={entry.name}
          >
            <MetricDetails widget={widget} series={entry} index={current.point.datum.seriesIndex} point={point} unit={widget.unit} decimals={widget.options?.decimals} description={selectedSeriesLabel ? `Selected series · ${selectedSeriesLabel}` : "Selected observation"} color={current.point.color || widget.color} timestampFirst>
              {observationStats && (observationStats.deltaPct !== undefined || observationStats.sharePct !== undefined) && (
                <div className={styles.tooltipContextRow}>
                  {observationStats.deltaPct !== undefined && (
                    <span className={styles.tooltipContextStat} data-delta-sign={observationStats.deltaPct >= 0 ? "up" : "down"}>
                      {observationStats.deltaPct >= 0 ? "+" : ""}{observationStats.deltaPct.toFixed(1)}% vs avg
                    </span>
                  )}
                  {observationStats.sharePct !== undefined && (
                    <span className={styles.tooltipContextStat}>
                      {observationStats.sharePct.toFixed(1)}% share
                    </span>
                  )}
                </div>
              )}
            </MetricDetails>
            {describe?.(current.point.datum.seriesIndex, current.point.datum.timestamp)}
            {widget.type === "timeseries" && peersAtTime.length > 0 && <div className={styles.plotTooltipValues}>
              <span className={styles.plotTooltipCaption}>Coincident series ({peersAtTime.length})</span>
              <ul>{(showAllPeers ? peersAtTime : peersAtTime.slice(0, 5)).map(candidate => {
                const peer = series[candidate.datum.seriesIndex];
                const name = seriesName(peer, candidate.datum.seriesIndex);
                const share = observationStats && observationStats.total > 0 && typeof candidate.datum.value === "number" && candidate.datum.value >= 0
                  ? Math.min(100, (candidate.datum.value / observationStats.total) * 100)
                  : undefined;
                return <li key={candidate.datum.seriesIndex} data-peer-series={name} data-peer-value={candidate.datum.value} data-peer-timestamp={candidate.datum.timestamp}>
                  <i aria-hidden="true" style={{ background: candidate.color }} />
                  <details className={styles.tooltipSource}><summary>{displayLabels?.[candidate.datum.seriesIndex] ?? name}</summary><span className={styles.tooltipSourceIdentity}>{name}</span></details>
                  <strong title={`Exact value ${exactMetric(candidate.datum.value!, widget.options?.tooltipShowUnit === false ? "" : widget.unit)}`}>{formatMetric(candidate.datum.value!, widget.options?.tooltipShowUnit === false ? "" : widget.unit, false, widget.options?.tooltipDecimals ?? widget.options?.decimals)}</strong>
                  {share !== undefined && <span className={styles.peerShareTrack} aria-hidden="true"><span style={{ width: `${Math.max(4, share)}%`, background: candidate.color }} /></span>}
                </li>;
              })}</ul>
              {peersAtTime.length > 5 && <button type="button" className={styles.plotTooltipExpand} aria-expanded={showAllPeers} onClick={() => setShowAllPeers(value => !value)}>
                {showAllPeers ? "Show fewer plotted series" : `Show ${peersAtTime.length - 5} more plotted series`}
              </button>}
            </div>}
            {!current.pinned && hasInteractiveActions && (
              <div className={styles.tooltipActionPreview}>
                <Filter size={11} aria-hidden="true" />
                <span>
                  Pin to {filterAction ? `filter by ${filterAction.name}` : ""}{filterAction && widget.drilldowns?.length ? " or " : ""}{widget.drilldowns?.length ? `open ${widget.drilldowns[0].title}` : ""}
                </span>
              </div>
            )}
            {current.pinned && filterAction && <div className={styles.tooltipActions}>
              {filterAction.applied
                ? <GammaButton size="sm" variant="secondary" disabled aria-current="true" data-filter-active="">
                    <Filter size={12} aria-hidden="true" /> Filtered by {filterAction.name}
                  </GammaButton>
                : <GammaButton size="sm" variant="secondary" disabled={!!filterAction.reason} onClick={() => onActivate?.(filterAction.context)}>
                    <Filter size={12} aria-hidden="true" /> Filter by {filterAction.name}
                  </GammaButton>}
              {filterAction.reason && <span className={styles.plotTooltipCaption}>{filterAction.reason}</span>}
            </div>}
            {current.pinned && !!widget.drilldowns?.length && (openDrilldown || onContextChange) && (
              <ObservationDrilldowns widget={widget} context={{ series: seriesName(entry, current.point.datum.seriesIndex), labels: entry.labels, value: point.value, timestamp: point.timestamp }} />
            )}
            {widget.options?.tooltipView && <TooltipSubWidget
              view={widget.options.tooltipView}
              series={entry}
              seriesIndex={current.point.datum.seriesIndex}
              point={point}
              unit={widget.unit}
              color={current.point.color || widget.color}
            />}
          </div>
        </ObservationTooltip>
      ) : null,
  };
}
