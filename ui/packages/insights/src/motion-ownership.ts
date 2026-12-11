"use client";

import { useEffect, useRef, useState } from "react";
import { prefersReducedMotion } from "./chart-entrance";

/**
 * Single-owner registry for animated properties across Insights surfaces.
 * Each property has exactly one runtime owner so competing animations never fight, and exact measured evidence
 * (numeric values, crosshairs, timestamps, controls) always updates immediately with zero animation delay.
 */
export const MOTION_PROPERTY_OWNERS = Object.freeze({
  chartPathEntrance: {
    owner: "chart-entrance",
    properties: ["stroke-dashoffset", "opacity"] as const,
    replaysOnRefresh: false,
  },
  dataSettleCue: {
    owner: "useDataPopulation",
    properties: ["opacity"] as const,
    replaysOnRefresh: false,
  },
  inspectorDockTransition: {
    owner: "useOwnedTransition",
    properties: ["transform", "opacity"] as const,
    replaysOnRefresh: false,
  },
  measuredEvidence: {
    owner: "immediate",
    properties: [] as const,
    replaysOnRefresh: false,
  },
  crosshairAndSelection: {
    owner: "immediate",
    properties: [] as const,
    replaysOnRefresh: false,
  },
});

export type TransitionPhase = "entering" | "entered" | "exiting" | "exited";

export interface OwnedTransitionState {
  /** Whether the surface should remain mounted in the DOM. */
  mounted: boolean;
  /** Deterministic transition phase driven by a single owner. */
  phase: TransitionPhase;
  /** True when reduced motion bypassed transition timers and jumped directly to final state. */
  reduced: boolean;
}

/**
 * Single-owner lifecycle transition hook for docked inspectors, sheets, and collapsible layout surfaces.
 * - Reduced motion reaches the exact same final layout synchronously with zero timers.
 * - Rapid open/close reversals cancel any pending timer before transitioning.
 * - Unmounting clears all timers so repeated mount/unmount leaves zero orphan animations.
 */
function isReducedMotion(): boolean {
  if (typeof document !== "undefined" && document.documentElement.dataset.motion === "reduced") return true;
  return prefersReducedMotion();
}

export function useOwnedTransition(
  open: boolean,
  options: { durationMs?: number } = {},
): OwnedTransitionState {
  const durationMs = options.durationMs ?? 160;
  const reduced = isReducedMotion();
  const [prevOpen, setPrevOpen] = useState(open);
  const [phase, setPhase] = useState<TransitionPhase>(() => (open ? "entered" : "exited"));
  const timerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const frameRef = useRef<number | undefined>(undefined);

  if (prevOpen !== open) {
    setPrevOpen(open);
    if (reduced || durationMs <= 0) {
      setPhase(open ? "entered" : "exited");
    } else if (open) {
      setPhase("entering");
    } else {
      setPhase((current) => (current === "exited" ? "exited" : "exiting"));
    }
  }

  useEffect(() => {
    const cancelPending = () => {
      if (timerRef.current !== undefined) {
        clearTimeout(timerRef.current);
        timerRef.current = undefined;
      }
      if (frameRef.current !== undefined) {
        cancelAnimationFrame(frameRef.current);
        frameRef.current = undefined;
      }
    };
    cancelPending();

    if (reduced || durationMs <= 0) return cancelPending;

    if (open && phase === "entering") {
      frameRef.current = requestAnimationFrame(() => {
        frameRef.current = undefined;
        setPhase("entered");
      });
    } else if (!open && phase === "exiting") {
      timerRef.current = setTimeout(() => {
        timerRef.current = undefined;
        setPhase("exited");
      }, durationMs);
    }

    return cancelPending;
  }, [open, phase, durationMs, reduced]);

  const effectivePhase: TransitionPhase = reduced || durationMs <= 0 ? (open ? "entered" : "exited") : phase;
  return {
    mounted: open || effectivePhase !== "exited",
    phase: effectivePhase,
    reduced,
  };
}
