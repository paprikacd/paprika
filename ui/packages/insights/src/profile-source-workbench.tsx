"use client";

import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { GammaButton } from "./gamma/button";
import { LineState, PageBody } from "./page/page";
import { Segments } from "./page/parts";
import type { ProfileCaptureInput } from "./profile-comparison";
import { ProfileComparisonView } from "./profile-comparison-view";
import {
  profileRequestKey,
  type LiveProfileFetcher,
  type LiveProfilePairRequest,
  type LiveSourceState,
} from "./profile-source";
import { BenchHead, Choices, type BenchFrame } from "./workbenches/bench";
import "./lazy-style-boundary.css?profile-source-workbench";
import styles from "./profile-source-workbench.module.css";

export interface ProfileSourceWorkbenchProps {
  /** Authorized host-owned live profile fetcher; omit when no live profiling provider is configured. */
  liveFetcher?: LiveProfileFetcher;
  liveRequest?: LiveProfilePairRequest;
  /** Optional imported capture pair kept strictly distinct from live profiling. */
  importedPair?: { control: ProfileCaptureInput; canary: ProfileCaptureInput };
  initialMode?: "live" | "imported";
  frame?: BenchFrame;
  /** What to compare, shown as the last section. */
  settings?: ReactNode;
}

export function ProfileSourceWorkbench({
  liveFetcher,
  liveRequest,
  importedPair,
  initialMode = liveFetcher && liveRequest ? "live" : "imported",
  frame,
  settings,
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
          error: "No profile source is connected.",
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
            : "The source gave no reason.";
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

  const cancel = () => {
    cancelInFlight();
    setLiveState((prev) =>
      prev.pair
        ? { status: "stale_error", pair: prev.pair, error: "You stopped it.", requestKey: prev.requestKey }
        : { status: "idle", pair: null, error: null, requestKey: null },
    );
  };

  const loading = liveState.status === "loading";
  const controls =
    importedPair && liveFetcher ? (
      <Segments<"live" | "imported">
        label="Where the profiles come from"
        value={sourceMode}
        onChange={setSourceMode}
        options={[
          { value: "live", label: "Live" },
          { value: "imported", label: "Brought in" },
        ]}
      />
    ) : null;

  if (sourceMode === "imported" && importedPair) {
    return <ProfileComparisonView control={importedPair.control} canary={importedPair.canary} frame={frame} controls={controls} />;
  }

  const actions = liveRequest ? (
    <>
      {loading ? (
        <GammaButton variant="quiet" onClick={cancel}>
          Stop
        </GammaButton>
      ) : null}
      <GammaButton variant={liveState.pair ? "secondary" : "primary"} disabled={!liveFetcher} onClick={() => void runLiveQuery(liveRequest)}>
        Fetch the live profiles
      </GammaButton>
    </>
  ) : null;

  if (liveState.pair) {
    return (
      <ProfileComparisonView
        control={liveState.pair.control}
        canary={liveState.pair.canary}
        frame={frame}
        actions={actions}
        controls={controls}
        settings={settings}
        liveSourceStatus={
          liveState.status === "stale_error"
            ? { state: "stale_error", message: `The live profiles could not be read: ${liveState.error} This is the last result that could.` }
            : { state: liveState.status }
        }
      />
    );
  }

  return (
    <section aria-label="Two profiles compared">
      <BenchHead frame={frame} line={false} title="Where processor time goes" say="Nothing has been compared yet." actions={actions} />
      {controls ? <Choices>{controls}</Choices> : null}
      <div className={styles.waiting}>
        {liveState.status === "unavailable" ? (
          <div data-testid="live-unavailable-alert">
            <LineState entry kind="failed" title="The live profiles could not be read">
              {liveState.error}
            </LineState>
          </div>
        ) : loading ? (
          <LineState entry kind="loading" title="Reading both profiles" />
        ) : (
          <LineState entry kind="empty" title={liveFetcher ? "Fetch the profiles to see where time goes" : "No profile source is connected"}>
            {liveFetcher ? "Paprika reads the last 15 minutes of each side." : "Connect Pyroscope under Sources to compare profiles."}
          </LineState>
        )}
      </div>
      {settings ? <PageBody>{settings}</PageBody> : null}
    </section>
  );
}
