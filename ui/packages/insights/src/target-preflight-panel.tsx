"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { GammaButton } from "./gamma/button";
import type { Dashboard, Provider, SavedQuery } from "./schema";
import {
  isPreflightReceiptCurrent,
  PREFLIGHT_MAX_SERIES,
  PREFLIGHT_SAMPLE_WINDOW_MINUTES,
  preflightBindingFingerprint,
  runTargetPreflight,
  type PreflightItemReceipt,
  type PreflightOverallStatus,
  type PreflightSampleFetcher,
  type TargetPreflightReceipt,
} from "./target-preflight";
import "./lazy-style-boundary.css?target-preflight-panel";
import styles from "./target-preflight-panel.module.css";

function statusLabel(status: PreflightOverallStatus): string {
  switch (status) {
    case "ready":
      return "Ready";
    case "field_and_unit_review":
      return "Field and unit review";
    case "denied":
      return "Denied";
    case "invalid":
      return "Invalid document";
    case "error":
      return "Error";
  }
}

export interface TargetPreflightPanelProps {
  dashboard: Dashboard;
  providers: readonly Provider[];
  providerMapping: Record<string, string>;
  savedQueries?: readonly SavedQuery[];
  authorizationScope?: string;
  fetcher: PreflightSampleFetcher;
  /** Called when all unresolved items are resolved or explicitly excluded and user clicks Create draft. */
  onCreateDraft?: (options: { excludedTargetIds: string[] }) => void;
}

/**
 * Target-environment preflight workbench for portable dashboard imports (F17 / #232).
 * Keeps static validity, provider authorization, and bounded sample compatibility separate,
 * covers tooltip queries and annotations, invalidates receipts on scope/mapping changes,
 * and blocks silent omission of unresolved items.
 */
export function TargetPreflightPanel({
  dashboard,
  providers,
  providerMapping,
  savedQueries,
  authorizationScope,
  fetcher,
  onCreateDraft,
}: TargetPreflightPanelProps) {
  const currentFingerprint = useMemo(
    () =>
      preflightBindingFingerprint({
        dashboard,
        providerMapping,
        authorizationScope,
        savedQueries,
      }),
    [dashboard, providerMapping, authorizationScope, savedQueries],
  );

  const [receipt, setReceipt] = useState<TargetPreflightReceipt | null>(null);
  const [running, setRunning] = useState(false);
  const [runError, setRunError] = useState<string | null>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [excludedIds, setExcludedIds] = useState<string[]>([]);
  const controllerRef = useRef<AbortController | null>(null);

  useEffect(() => {
    return () => {
      controllerRef.current?.abort();
      controllerRef.current = null;
    };
  }, []);

  const isCurrent = isPreflightReceiptCurrent(receipt, currentFingerprint);
  const stale = receipt !== null && !isCurrent;

  const cancelPreflight = useCallback(() => {
    controllerRef.current?.abort();
    controllerRef.current = null;
    setRunning(false);
  }, []);

  const runPreflight = useCallback(() => {
    controllerRef.current?.abort();
    const controller = new AbortController();
    controllerRef.current = controller;
    setRunning(true);
    setRunError(null);
    setExcludedIds([]);

    runTargetPreflight({
      dashboard,
      providers,
      providerMapping,
      savedQueries,
      authorizationScope,
      fetcher,
      signal: controller.signal,
    }).then(
      (nextReceipt) => {
        if (controller.signal.aborted) return;
        controllerRef.current = null;
        setRunning(false);
        setReceipt(nextReceipt);
        const firstAttention = nextReceipt.items.find((i) => i.status !== "ready");
        setSelectedId(firstAttention?.targetId ?? nextReceipt.items[0]?.targetId ?? null);
      },
      (err) => {
        if (controller.signal.aborted) return;
        controllerRef.current = null;
        setRunning(false);
        setRunError(err instanceof Error ? err.message : "Target preflight failed.");
      },
    );
  }, [dashboard, providers, providerMapping, savedQueries, authorizationScope, fetcher]);

  const activeItems = receipt?.items ?? [];
  const selectedItem: PreflightItemReceipt | null =
    (selectedId ? activeItems.find((i) => i.targetId === selectedId) : null) ??
    activeItems[0] ??
    null;

  const unresolvedItems = activeItems.filter(
    (item) => item.status !== "ready" && !excludedIds.includes(item.targetId),
  );
  const canCreateDraft = isCurrent && unresolvedItems.length === 0;

  const toggleExclude = (targetId: string) => {
    setExcludedIds((prev) =>
      prev.includes(targetId) ? prev.filter((id) => id !== targetId) : [...prev, targetId],
    );
  };

  return (
    <section
      className={styles.root}
      role="region"
      aria-label="Target environment preflight"
      data-target-preflight-panel=""
    >
      <div className={styles.toolbar}>
        <div className={styles.summary}>
          {receipt ? (
            <>
              <span>{receipt.readyCount} ready</span>
              <span>·</span>
              <span>
                {receipt.attentionCount}{" "}
                {receipt.attentionCount === 1 ? "requires attention" : "require attention"}
              </span>
            </>
          ) : (
            <span>
              Bounded sample ready ({PREFLIGHT_SAMPLE_WINDOW_MINUTES} minutes, max{" "}
              {PREFLIGHT_MAX_SERIES} series)
            </span>
          )}
        </div>
        <div className={styles.actions}>
          {running ? (
            <GammaButton size="sm" variant="secondary" onClick={cancelPreflight}>
              Cancel preflight
            </GammaButton>
          ) : (
            <GammaButton size="sm" variant="primary" onClick={runPreflight}>
              Run bounded preflight
            </GammaButton>
          )}
          {onCreateDraft && (
            <GammaButton
              size="sm"
              variant="secondary"
              disabled={!canCreateDraft}
              onClick={() => onCreateDraft({ excludedTargetIds: excludedIds })}
            >
              Create draft
            </GammaButton>
          )}
        </div>
      </div>

      {stale && (
        <div className={styles.staleBanner} role="status" data-preflight-stale="true">
          Preflight receipt invalidated because target mapping, identity, authorization, or queries changed. Run bounded preflight again before creating a draft.
        </div>
      )}

      {runError && (
        <div className={styles.staleBanner} role="alert">
          {runError}
        </div>
      )}

      {receipt && (
        <div className={styles.grid}>
          <div className={styles.card}>
            <h4 className={styles.cardTitle}>
              Targets ({receipt.items.length})
            </h4>
            <div className={styles.tableWrap}>
              <table className={styles.table} aria-label="Target readiness ledger">
                <thead>
                  <tr>
                    <th scope="col">Target</th>
                    <th scope="col">Type</th>
                    <th scope="col">Expected</th>
                    <th scope="col">Returned</th>
                    <th scope="col">Status</th>
                  </tr>
                </thead>
                <tbody>
                  {receipt.items.map((item) => {
                    const isSelected = selectedItem?.targetId === item.targetId;
                    const isExcluded = excludedIds.includes(item.targetId);
                    return (
                      <tr
                        key={item.targetId}
                        className={styles.row}
                        data-preflight-row={item.targetId}
                        data-preflight-status={item.status}
                        data-selected={isSelected ? "true" : "false"}
                      >
                        <td>
                          <button
                            type="button"
                            className={styles.rowButton}
                            aria-pressed={isSelected}
                            onClick={() => setSelectedId(item.targetId)}
                          >
                            {item.name}
                          </button>
                        </td>
                        <td>{item.displayType}</td>
                        <td className={styles.mono}>{item.expectedField ?? "—"}</td>
                        <td className={styles.mono}>{item.returnedField ?? "—"}</td>
                        <td>
                          <span className={styles.statusText} data-status={item.status}>
                            {isExcluded ? "Reviewed exclusion" : statusLabel(item.status)}
                          </span>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </div>

          {selectedItem && (
            <aside
              className={styles.card}
              role="region"
              aria-label={`Preflight detail: ${selectedItem.name}`}
              data-preflight-inspector={selectedItem.targetId}
            >
              <h4 className={styles.cardTitle}>{selectedItem.name}</h4>
              <dl className={styles.kvList}>
                <dt>Static validity</dt>
                <dd>{selectedItem.staticValidity}</dd>
                <dt>Authorization</dt>
                <dd>{selectedItem.authorization}</dd>
                <dt>Sample check</dt>
                <dd>{selectedItem.sampledCompatibility}</dd>
                <dt>Expected</dt>
                <dd>{selectedItem.expectedField ?? "—"}</dd>
                <dt>Returned</dt>
                <dd>{selectedItem.returnedField ?? "—"}</dd>
                <dt>Sample bounds</dt>
                <dd>
                  {receipt.sampleWindowMinutes} minutes · max {receipt.maxSeries} series
                </dd>
                {selectedItem.conversion && (
                  <>
                    <dt>Conversion</dt>
                    <dd>{selectedItem.conversion.label}</dd>
                  </>
                )}
              </dl>
              <p className={styles.muted}>{selectedItem.message}</p>
              {selectedItem.status !== "ready" && (
                <div>
                  <GammaButton
                    size="sm"
                    variant="secondary"
                    aria-pressed={excludedIds.includes(selectedItem.targetId)}
                    onClick={() => toggleExclude(selectedItem.targetId)}
                  >
                    {excludedIds.includes(selectedItem.targetId)
                      ? "Undo explicit exclusion"
                      : "Exclude item from draft"}
                  </GammaButton>
                </div>
              )}
            </aside>
          )}
        </div>
      )}
    </section>
  );
}
