"use client";

import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from "react";
import { Pause, Play } from "lucide-react";
import { GammaButton } from "./gamma/button";

export interface ReadingPauseState {
  /** Session-only reading pause: freezes the displayed snapshot without mutating saved refreshInterval or URL. */
  paused: boolean;
  /** Unix ms timestamp when the snapshot was frozen, or null while live. */
  frozenAt: number | null;
  pause: () => void;
  resume: () => void;
  toggle: () => void;
}

const NOOP_PAUSE: ReadingPauseState = {
  paused: false,
  frozenAt: null,
  pause: () => {},
  resume: () => {},
  toggle: () => {},
};

const ReadingPauseContext = createContext<ReadingPauseState>(NOOP_PAUSE);

/** Formats the visible frozen reading time in the dashboard timezone (HH:MM:SS TZ). */
export function formatFrozenTime(timestampMs: number, timeZone?: string): string {
  return new Intl.DateTimeFormat("en", {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
    timeZone,
    ...(timeZone ? { timeZoneName: "short" } : {}),
  }).format(new Date(timestampMs));
}

export function ReadingPauseProvider({
  paused,
  setPaused,
  onResume,
  children,
}: {
  paused: boolean;
  setPaused: (paused: boolean) => void;
  /** Triggered when resuming from pause to advance bounds and fetch a fresh reading pass. */
  onResume?: () => void;
  children: ReactNode;
}) {
  const [frozenAt, setFrozenAt] = useState<number | null>(() => (paused ? Date.now() : null));

  const pause = useCallback(() => {
    setFrozenAt((current) => current ?? Date.now());
    setPaused(true);
  }, [setPaused]);

  const resume = useCallback(() => {
    setFrozenAt(null);
    setPaused(false);
    onResume?.();
  }, [setPaused, onResume]);

  const toggle = useCallback(() => {
    if (paused) resume();
    else pause();
  }, [paused, pause, resume]);

  const value = useMemo<ReadingPauseState>(
    () => ({
      paused,
      frozenAt: paused ? frozenAt : null,
      pause,
      resume,
      toggle,
    }),
    [paused, frozenAt, pause, resume, toggle],
  );

  return <ReadingPauseContext.Provider value={value}>{children}</ReadingPauseContext.Provider>;
}

export function useReadingPause(): ReadingPauseState {
  return useContext(ReadingPauseContext);
}

/** Session-only Pause / Resume button for the dashboard toolbar (available on desktop and phone). */
export function ReadingPauseButton({ disabled = false, className }: { disabled?: boolean; className?: string }) {
  const { paused, toggle } = useReadingPause();
  return (
    <GammaButton
      size="sm"
      variant={paused ? "primary" : "quiet"}
      className={className}
      disabled={disabled}
      aria-pressed={paused}
      aria-label={paused ? "Resume live updates" : "Pause live updates"}
      title={paused ? "Resume live dashboard updates" : "Freeze displayed reading snapshot without changing saved refresh settings"}
      onClick={toggle}
    >
      {paused ? <Play size={13} aria-hidden="true" /> : <Pause size={13} aria-hidden="true" />}
      <span>{paused ? "Resume" : "Pause"}</span>
    </GammaButton>
  );
}
