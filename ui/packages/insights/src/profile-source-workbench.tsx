"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { RefreshCw, X } from "lucide-react";
import { GammaButton } from "./gamma/button";
import type { ProfileCaptureInput } from "./profile-comparison";
import { ProfileComparisonView } from "./profile-comparison-view";
import {
  profileRequestKey,
  type LiveProfileFetcher,
  type LiveProfilePairRequest,
  type LiveSourceState,
} from "./profile-source";
import styles from "./profile-comparison-view.module.css";

export interface ProfileSourceWorkbenchProps {
  /** Authorized host-owned live profile fetcher; omit when no live profiling provider is configured. */
  liveFetcher?: LiveProfileFetcher;
  liveRequest?: LiveProfilePairRequest;
  /** Optional imported capture pair kept strictly distinct from live profiling. */
  importedPair?: { control: ProfileCaptureInput; canary: ProfileCaptureInput };
  initialMode?: "live" | "imported";
}

export function ProfileSourceWorkbench({
  liveFetcher,
  liveRequest,
  importedPair,
  initialMode = liveFetcher && liveRequest ? "live" : "imported",
}: ProfileSourceWorkbenchProps) {
  const [sourceMode, setSourceMode] = useState<"live" | "imported">(initialMode);
  const [liveState, setLiveState] = useState<LiveSourceState>({
    status: "idle",
    pair: null,
    error: null,
    requestKey: null,
  });

  const seqRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);

  const cancelInFlight = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
  }, []);

  useEffect(() => () => cancelInFlight(), [cancelInFlight]);

  const runLiveQuery = useCallback(
    async (req: LiveProfilePairRequest) => {
      if (!liveFetcher) {
        setLiveState({
          status: "unavailable",
          pair: null,
          error: "No authorized live profiling provider is configured.",
          requestKey: profileRequestKey(req),
        });
        return;
      }

      cancelInFlight();
      const controller = new AbortController();
      abortRef.current = controller;
      const mySeq = ++seqRef.current;
      const key = profileRequestKey(req);

      setLiveState((prev) => ({
        status: "loading",
        pair: prev.pair,
        error: null,
        requestKey: key,
      }));

      try {
        const res = await liveFetcher(req, controller.signal);
        if (controller.signal.aborted || mySeq !== seqRef.current) return;
        setLiveState({
          status: "ready",
          pair: res,
          error: null,
          requestKey: key,
        });
      } catch (err) {
        if (controller.signal.aborted || mySeq !== seqRef.current) return;
        const message =
          err instanceof Error && err.message
            ? err.message
            : "Authorized live profile fetch failed.";
        setLiveState((prev) =>
          prev.pair
            ? {
                status: "stale_error",
                pair: prev.pair,
                error: message,
                requestKey: key,
              }
            : {
                status: "unavailable",
                pair: null,
                error: message,
                requestKey: key,
              },
        );
      }
    },
    [liveFetcher, cancelInFlight],
  );

  return (
    <div className={styles.workbench} data-active-source-mode={sourceMode}>
      <div className={styles.headerRow}>
        <div className={styles.metricToggle} role="group" aria-label="Profile source mode">
          <GammaButton
            size="sm"
            variant={sourceMode === "live" ? "primary" : "quiet"}
            aria-pressed={sourceMode === "live"}
            onClick={() => setSourceMode("live")}
          >
            Authorized live source
          </GammaButton>
          <GammaButton
            size="sm"
            variant={sourceMode === "imported" ? "primary" : "quiet"}
            aria-pressed={sourceMode === "imported"}
            disabled={!importedPair}
            onClick={() => setSourceMode("imported")}
          >
            Imported captures
          </GammaButton>
        </div>

        {sourceMode === "live" && liveRequest && (
          <div className={styles.metricToggle}>
            <GammaButton
              size="sm"
              variant="primary"
              disabled={!liveFetcher}
              onClick={() => void runLiveQuery(liveRequest)}
            >
              <RefreshCw size={13} aria-hidden="true" />
              <span>Fetch live comparison</span>
            </GammaButton>
            {liveState.status === "loading" && (
              <GammaButton
                size="sm"
                variant="quiet"
                onClick={() => {
                  cancelInFlight();
                  setLiveState((prev) =>
                    prev.pair
                      ? {
                          status: "stale_error",
                          pair: prev.pair,
                          error: "Live profile query cancelled; showing prior scoped capture.",
                          requestKey: prev.requestKey,
                        }
                      : {
                          status: "idle",
                          pair: null,
                          error: null,
                          requestKey: null,
                        },
                  );
                }}
              >
                <X size={13} aria-hidden="true" />
                <span>Cancel</span>
              </GammaButton>
            )}
          </div>
        )}
      </div>

      {sourceMode === "imported" && importedPair ? (
        <ProfileComparisonView control={importedPair.control} canary={importedPair.canary} />
      ) : sourceMode === "live" ? (
        liveState.pair ? (
          <ProfileComparisonView
            control={liveState.pair.control}
            canary={liveState.pair.canary}
            liveSourceStatus={
              liveState.status === "stale_error"
                ? {
                    state: "stale_error",
                    message: `Live query failed (${liveState.error}). Showing prior scoped capture (stale).`,
                  }
                : { state: liveState.status }
            }
          />
        ) : (
          <section className={styles.card} aria-label="Live profiling source state">
            <h3 className={styles.cardTitle}>Authorized live profile source</h3>
            {liveState.status === "unavailable" ? (
              <div
                role="alert"
                className={`${styles.issueBanner} ${styles.issueBannerBlocking}`}
                data-testid="live-unavailable-alert"
              >
                Live profile source unavailable: {liveState.error}
              </div>
            ) : liveState.status === "loading" ? (
              <p className={styles.notice} role="status">
                Fetching bounded control and canary captures from authorized provider…
              </p>
            ) : (
              <p className={styles.notice}>
                {liveFetcher
                  ? "Select Fetch live comparison to run a bounded authorized profile query."
                  : "No live profiling source is configured. Switch to Imported captures to inspect saved profile fixtures."}
              </p>
            )}
          </section>
        )
      ) : null}
    </div>
  );
}
