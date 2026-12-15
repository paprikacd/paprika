"use client";

import { useState } from "react";
import { normalizeTimeWindow, sameTimeWindow, timeWindowStep, type ChartTimeWindow } from "./windows";

/* ---------- Displayed window ---------- */

export interface ChartWindowState {
  /** The window the chart draws: the full extent unless a zoom is committed for this revision. */
  window: ChartTimeWindow;
  /** The extent the chart can zoom into. */
  full: ChartTimeWindow;
  zoomed: boolean;
  canUndo: boolean;
  /** Whether the extent is wide enough to zoom into at all. */
  enabled: boolean;
  minimumSpan: number;
  /** Keyboard step for a handle: one percent of the extent, never below the minimum span. */
  step: number;
  /** Commits a zoom. Returns false when the window is unchanged, or narrower than the minimum span. */
  commit: (candidate: ChartTimeWindow) => boolean;
  reset: () => void;
  undo: () => void;
}

interface WindowHistoryState {
  revision: unknown;
  start: number | null;
  end: number | null;
  /** Null shows the full extent. */
  window: ChartTimeWindow | null;
  history: ChartTimeWindow[];
}

/**
 * A chart-local window over immutable observations. A new revision or extent starts from the full view, so an old
 * zoom never applies to new data. Undo keeps twelve steps.
 */
export function useChartTimeWindow(extent: ChartTimeWindow | null, revision: unknown, minimumSpan: number): ChartWindowState {
  const start = extent?.start ?? null;
  const end = extent?.end ?? null;
  const full: ChartTimeWindow = extent ?? { start: 0, end: 1 };
  const belongsHere = (previous: WindowHistoryState) => Object.is(previous.revision, revision) && previous.start === start && previous.end === end;
  const fresh = (): WindowHistoryState => ({ revision, start, end, window: null, history: [] });
  const [state, setState] = useState<WindowHistoryState>(fresh);
  const live = belongsHere(state) ? state : fresh();
  const current = live.window ?? full;
  const commit = (candidate: ChartTimeWindow) => {
    if (!extent) return false;
    const accepted = normalizeTimeWindow(candidate, extent, minimumSpan);
    if (!accepted || sameTimeWindow(accepted, current)) return false;
    setState((previous) => {
      const base = belongsHere(previous) ? previous : fresh();
      return { revision, start, end, window: accepted, history: [...base.history, base.window ?? full].slice(-12) };
    });
    return true;
  };
  const reset = () => {
    if (extent) setState(fresh());
  };
  const undo = () => setState((previous) => {
    if (!belongsHere(previous) || previous.history.length === 0) return previous;
    return { ...previous, window: previous.history[previous.history.length - 1], history: previous.history.slice(0, -1) };
  });
  return {
    window: current,
    full,
    zoomed: !sameTimeWindow(current, full),
    canUndo: live.history.length > 0,
    enabled: !!extent && extent.end - extent.start > minimumSpan,
    minimumSpan,
    step: timeWindowStep(full, minimumSpan),
    commit,
    reset,
    undo,
  };
}
