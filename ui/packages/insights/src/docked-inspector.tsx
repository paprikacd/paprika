"use client";

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { ChevronLeft, ChevronRight, Table2, X } from "lucide-react";
import { useDashboardTimeZone } from "./dashboard-time-zone";
import { GammaButton } from "./gamma/button";
import { useOwnedTransition } from "./motion-ownership";
import { restoreTooltipFocus } from "./tooltip-focus";
import styles from "./docked-inspector.module.css";

export interface DockedPeer {
  seriesIdentity: string;
  label: string;
  formattedValue: string;
  exactValue: string;
  color?: string;
}

export interface DockedProvenance {
  source?: string;
  coverage?: string;
  scope?: string;
}

export interface DockedObservation {
  widgetId: string;
  widgetTitle: string;
  seriesIdentity: string;
  seriesLabel: string;
  timestamp: number;
  value: number | null;
  formattedValue: string;
  exactValue: string;
  unit: string;
  color?: string;
  availability: "observed" | "missing";
  provenance?: DockedProvenance;
  peers?: DockedPeer[];
  /** Trigger element to restore keyboard focus to on Clear or Escape. */
  opener?: HTMLElement | SVGElement | null;
  actions?: ReactNode;
  extra?: ReactNode;
  canStepPrev?: boolean;
  canStepNext?: boolean;
  onStep?: (delta: -1 | 1) => void;
  onOpenExactData?: () => void;
  onDismiss?: () => void;
}

export interface DockedClearedNotice {
  widgetId: string;
  widgetTitle: string;
  timestamp: number;
  reason: "refresh";
}

export type DockClearReason = "clear" | "escape" | "refresh" | "superseded";

export interface DockedInspectionActions {
  pin: (observation: DockedObservation) => void;
  reconcile: (widgetId: string, observation: DockedObservation | null) => void;
  clear: (reason?: DockClearReason) => void;
  clearWidget: (widgetId: string, reason?: DockClearReason) => void;
  dismissNotice: () => void;
}

export interface DockedInspectionState {
  pinned: DockedObservation | null;
  clearedNotice: DockedClearedNotice | null;
}

export type DockedInspectionHost = DockedInspectionState & DockedInspectionActions;

const DockedInspectionActionsContext = createContext<DockedInspectionActions | null>(null);
const DockedInspectionStateContext = createContext<DockedInspectionState | null>(null);

/** Stable action handles that do not re-render callers when pinned state updates. */
export function useDockedInspectionActions(): DockedInspectionActions | null {
  return useContext(DockedInspectionActionsContext);
}

/** Reactive host inspection state plus actions for inspector UI and tests. */
export function useDockedInspection(): DockedInspectionHost | null {
  const actions = useContext(DockedInspectionActionsContext);
  const state = useContext(DockedInspectionStateContext);
  return useMemo(
    () => (actions && state ? { ...state, ...actions } : null),
    [actions, state],
  );
}

function formatInspectorTimestamp(ms: number, timeZone: string): string {
  try {
    return new Intl.DateTimeFormat("en-GB", {
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
      hour12: false,
      timeZone,
      timeZoneName: "short",
    }).format(new Date(ms));
  } catch {
    return new Date(ms).toISOString();
  }
}

export function DockedInspectionProvider({
  scopeKey,
  disabled = false,
  children,
}: {
  scopeKey?: string;
  disabled?: boolean;
  children: ReactNode;
}) {
  const [pinnedEntry, setPinnedEntry] = useState<{
    scopeKey: string | undefined;
    value: DockedObservation;
  } | null>(null);
  const [clearedEntry, setClearedEntry] = useState<{
    scopeKey: string | undefined;
    value: DockedClearedNotice;
  } | null>(null);
  const pinned = pinnedEntry && pinnedEntry.scopeKey === scopeKey ? pinnedEntry.value : null;
  const clearedNotice =
    clearedEntry && clearedEntry.scopeKey === scopeKey ? clearedEntry.value : null;
  const pinnedRef = useRef<DockedObservation | null>(null);
  const scopeKeyRef = useRef<string | undefined>(scopeKey);

  useEffect(() => {
    pinnedRef.current = pinned;
    scopeKeyRef.current = scopeKey;
  }, [pinned, scopeKey]);

  const pin = useCallback((observation: DockedObservation) => {
    const previous = pinnedRef.current;
    if (previous && previous.widgetId !== observation.widgetId) {
      previous.onDismiss?.();
    }
    pinnedRef.current = observation;
    setPinnedEntry({ scopeKey: scopeKeyRef.current, value: observation });
    setClearedEntry(null);
  }, []);

  const clear = useCallback((reason: DockClearReason = "clear") => {
    const previous = pinnedRef.current;
    if (!previous) return;
    pinnedRef.current = null;
    setPinnedEntry(null);
    previous.onDismiss?.();
    if (reason === "refresh") {
      setClearedEntry({
        scopeKey: scopeKeyRef.current,
        value: {
          widgetId: previous.widgetId,
          widgetTitle: previous.widgetTitle,
          timestamp: previous.timestamp,
          reason: "refresh",
        },
      });
    } else if (reason === "clear" || reason === "escape") {
      setClearedEntry(null);
      if (previous.opener && previous.opener.isConnected) {
        restoreTooltipFocus(previous.opener);
      }
    }
  }, []);

  const clearWidget = useCallback((widgetId: string, reason: DockClearReason = "superseded") => {
    if (pinnedRef.current?.widgetId === widgetId) {
      clear(reason);
    }
  }, [clear]);

  const reconcile = useCallback((widgetId: string, observation: DockedObservation | null) => {
    const current = pinnedRef.current;
    if (!current || current.widgetId !== widgetId) return;
    if (observation) {
      pinnedRef.current = observation;
      setPinnedEntry({ scopeKey: scopeKeyRef.current, value: observation });
    } else {
      clear("refresh");
    }
  }, [clear]);

  const dismissNotice = useCallback(() => {
    setClearedEntry(null);
  }, []);

  const actions = useMemo<DockedInspectionActions>(
    () => ({ pin, reconcile, clear, clearWidget, dismissNotice }),
    [pin, reconcile, clear, clearWidget, dismissNotice],
  );

  const state = useMemo<DockedInspectionState>(
    () => ({ pinned, clearedNotice }),
    [pinned, clearedNotice],
  );

  useEffect(() => {
    if (disabled) {
      clear("superseded");
    }
  }, [disabled, clear]);

  return (
    <DockedInspectionActionsContext.Provider value={disabled ? null : actions}>
      <DockedInspectionStateContext.Provider value={disabled ? null : state}>
        {children}
      </DockedInspectionStateContext.Provider>
    </DockedInspectionActionsContext.Provider>
  );
}

/**
 * Host-owned shell pairing the dashboard canvas with the docked desktop inspector
 * (or narrow-screen stacked inspection region at < 768px / stacked canvas mode).
 */
export function DockedCanvasLayout({
  narrow,
  disabled = false,
  children,
}: {
  narrow: boolean;
  disabled?: boolean;
  children: ReactNode;
}) {
  const dock = useDockedInspection();
  const hasPanel = !disabled && !!dock?.pinned;
  const hasNotice = !disabled && !dock?.pinned && !!dock?.clearedNotice;
  const layout = narrow ? "narrow" : "desktop";

  return (
    <div
      className={styles.shell}
      data-dock-shell=""
      data-dock-disabled={disabled ? "true" : undefined}
      data-dock-open={hasPanel ? "true" : "false"}
      data-dock-layout={layout}
    >
      <div className={styles.canvasColumn}>
        {hasNotice && dock?.clearedNotice && (
          <DockedClearedBanner
            notice={dock.clearedNotice}
            onDismiss={dock.dismissNotice}
          />
        )}
        {children}
      </div>
      {hasPanel && <DockedInspectorPanel narrow={narrow} />}
    </div>
  );
}

function DockedClearedBanner({
  notice,
  onDismiss,
}: {
  notice: DockedClearedNotice;
  onDismiss: () => void;
}) {
  const timeZone = useDashboardTimeZone();
  return (
    <div
      role="status"
      aria-live="polite"
      className={styles.clearedNotice}
      data-selection-cleared-notice={notice.reason}
    >
      <span>
        Selection cleared after refresh ({notice.widgetTitle} ·{" "}
        {formatInspectorTimestamp(notice.timestamp, timeZone)}).
      </span>
      <GammaButton size="sm" variant="ghost" onClick={onDismiss}>
        Dismiss
      </GammaButton>
    </div>
  );
}

export function DockedInspectorPanel({ narrow }: { narrow: boolean }) {
  const dock = useDockedInspection();
  const timeZone = useDashboardTimeZone();
  const pinned = dock?.pinned ?? null;
  const { mounted, phase } = useOwnedTransition(Boolean(pinned), { durationMs: 160 });

  // Escape dismisses the docked inspector and restores focus to the triggering chart element.
  useEffect(() => {
    if (!pinned || !dock) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      // Do not intercept Escape when an open modal dialog sits above the canvas.
      if (document.querySelector("dialog[open]")) return;
      event.preventDefault();
      dock.clear("escape");
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [pinned, dock]);

  if (!mounted || !pinned || !dock) return null;

  const formattedTime = formatInspectorTimestamp(pinned.timestamp, timeZone);

  return (
    <aside
      role="region"
      aria-label={`Pinned observation inspector: ${pinned.widgetTitle}`}
      className={styles.panel}
      data-docked-inspector=""
      data-dock-layout={narrow ? "narrow" : "desktop"}
      data-transition-phase={phase}
      data-observation-series={pinned.seriesIdentity}
      data-observation-timestamp={`${pinned.timestamp}`}
      data-observation-value={pinned.value === null ? "missing" : `${pinned.value}`}
    >
      <div className={styles.header}>
        <div className={styles.headerMeta}>
          <span className={styles.eyebrow}>Selected observation</span>
          <h3 className={styles.timestamp}>
            <time dateTime={new Date(pinned.timestamp).toISOString()}>
              {formattedTime}
            </time>
          </h3>
          <span className={styles.widgetName}>{pinned.widgetTitle}</span>
        </div>
        <GammaButton
          size="sm"
          variant="ghost"
          aria-label="Close inspector"
          onClick={() => dock.clear("clear")}
        >
          <X size={14} aria-hidden="true" />
          Close
        </GammaButton>
      </div>

      <div className={styles.primary}>
        <div className={styles.seriesRow}>
          <span className={styles.seriesIdentity}>
            <span
              className={styles.swatch}
              style={pinned.color ? { background: pinned.color } : undefined}
              aria-hidden="true"
            />
            {pinned.seriesLabel}
          </span>
          <span
            className={styles.availability}
            data-availability={pinned.availability}
          >
            {pinned.availability === "observed" ? "Observed" : "Missing"}
          </span>
        </div>
        <div className={styles.value} data-docked-formatted-value="">
          {pinned.formattedValue}
        </div>
        {pinned.exactValue && pinned.exactValue !== pinned.formattedValue && (
          <div className={styles.exactValue} data-docked-exact-value="">
            Exact: {pinned.exactValue}
          </div>
        )}
      </div>

      {pinned.provenance &&
        (pinned.provenance.source ||
          pinned.provenance.coverage ||
          pinned.provenance.scope) && (
          <div className={styles.provenance} data-docked-provenance="">
            {pinned.provenance.coverage && (
              <span>{pinned.provenance.coverage}</span>
            )}
            {pinned.provenance.scope && <span>{pinned.provenance.scope}</span>}
            {pinned.provenance.source && (
              <span>Source: {pinned.provenance.source}</span>
            )}
          </div>
        )}

      {pinned.peers && pinned.peers.length > 0 && (
        <div className={styles.peers}>
          <span className={styles.peersTitle}>
            Aligned series ({pinned.peers.length})
          </span>
          <ul className={styles.peersList}>
            {pinned.peers.map((peer) => (
              <li
                key={peer.seriesIdentity}
                className={styles.peerItem}
                data-docked-peer={peer.seriesIdentity}
              >
                <span className={styles.peerName}>
                  <span
                    className={styles.swatch}
                    style={peer.color ? { background: peer.color } : undefined}
                    aria-hidden="true"
                  />
                  {peer.label}
                </span>
                <span className={styles.peerValue} title={peer.exactValue}>
                  {peer.formattedValue}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}

      {pinned.onStep && (
        <div className={styles.stepRow}>
          <GammaButton
            size="sm"
            variant="secondary"
            disabled={!pinned.canStepPrev}
            onClick={() => pinned.onStep?.(-1)}
          >
            <ChevronLeft size={14} aria-hidden="true" />
            Previous
          </GammaButton>
          <GammaButton
            size="sm"
            variant="secondary"
            disabled={!pinned.canStepNext}
            onClick={() => pinned.onStep?.(1)}
          >
            Next
            <ChevronRight size={14} aria-hidden="true" />
          </GammaButton>
        </div>
      )}

      <div className={styles.actionRow}>
        {pinned.onOpenExactData && (
          <GammaButton
            size="sm"
            variant="secondary"
            onClick={pinned.onOpenExactData}
          >
            <Table2 size={13} aria-hidden="true" />
            Exact data
          </GammaButton>
        )}
        {pinned.actions}
        <GammaButton
          size="sm"
          variant="ghost"
          onClick={() => dock.clear("clear")}
        >
          Clear selection
        </GammaButton>
      </div>

      {pinned.extra && <div className={styles.extra}>{pinned.extra}</div>}
    </aside>
  );
}
