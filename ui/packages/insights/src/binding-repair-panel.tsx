"use client";

import { GammaButton } from "./gamma/button";
import type {
  BindingRepairAnalysis,
  BindingRepairCandidate,
  BindingRoleDiagnosis,
  SaveConflictReconciliation,
} from "./binding-repair";
import "./lazy-style-boundary.css?binding-repair-panel";
import styles from "./binding-repair-panel.module.css";

export interface BindingRepairRailProps {
  analysis: BindingRepairAnalysis;
  lastValidPreviewRetained?: boolean;
  onAcceptCandidate: (role: BindingRoleDiagnosis, candidate: BindingRepairCandidate) => void;
}

/**
 * Consolidated panel binding repair rail inside the existing widget editor workbench (F05 / #219).
 * Advertises ONLY executable conversions supported by the canonical owner and retains the last valid preview
 * while blocking Apply on invalid bindings.
 */
export function BindingRepairRail({
  analysis,
  lastValidPreviewRetained = true,
  onAcceptCandidate,
}: BindingRepairRailProps) {
  if (analysis.invalidRoles.length === 0) return null;

  return (
    <section
      className={styles.panel}
      role="region"
      aria-label="Panel binding repair"
      data-binding-repair-rail=""
    >
      <div className={styles.header}>
        <h4 className={styles.title}>Panel binding repair</h4>
        <span className={styles.statePill} data-state="invalid">
          Invalid draft · Apply blocked
        </span>
      </div>

      {lastValidPreviewRetained && (
        <p className={styles.notice} data-last-valid-preview="retained">
          Last valid preview remains visible. Apply updates this session only after every required role is valid; Save persists a new revision.
        </p>
      )}

      {analysis.invalidRoles.map((role) => (
        <div key={role.roleKey} className={styles.roleCard} data-repair-role={role.roleKey}>
          <div className={styles.roleHead}>
            <strong>{role.roleLabel}</strong>
            <span className={styles.mono}>
              Expected: {role.expectedField || "(unset)"}
              {role.expectedUnit ? ` (${role.expectedUnit})` : ""}
            </span>
          </div>
          <p className={styles.notice}>{role.message}</p>

          {role.candidates.length === 0 ? (
            <p className={styles.notice}>No compatible candidate fields found in the returned result.</p>
          ) : (
            <div className={styles.candidateList}>
              {role.candidates.map((candidate) => (
                <div
                  key={candidate.columnKey}
                  className={styles.candidateCard}
                  data-repair-candidate={candidate.columnKey}
                  data-executable={candidate.executable ? "true" : "false"}
                >
                  <div className={styles.candidateHead}>
                    <div>
                      <strong className={styles.mono}>{candidate.columnKey}</strong>{" "}
                      <span className={styles.notice}>
                        ({candidate.columnType}
                        {candidate.sourceUnit ? `, ${candidate.sourceUnit}` : ""})
                      </span>
                      {candidate.conversion && (
                        <>
                          {" "}
                          <span className={styles.statePill} data-state="ready">
                            Conversion {candidate.conversion.label}
                          </span>
                        </>
                      )}
                    </div>
                    <GammaButton
                      size="sm"
                      variant={candidate.executable ? "primary" : "ghost"}
                      disabled={!candidate.executable}
                      onClick={() => onAcceptCandidate(role, candidate)}
                    >
                      {candidate.executable
                        ? candidate.conversion
                          ? `Repair with ${candidate.conversion.label}`
                          : `Map to ${candidate.columnKey}`
                        : "Unresolved (conversion unsupported)"}
                    </GammaButton>
                  </div>

                  <p className={styles.notice}>{candidate.reason}</p>

                  {candidate.previewSamples.length > 0 && (
                    <table className={styles.previewTable} aria-label={`Conversion preview for ${candidate.columnKey}`}>
                      <thead>
                        <tr>
                          <th scope="col">Source</th>
                          <th scope="col">{candidate.columnKey}</th>
                          <th scope="col">
                            Proposed {role.expectedField || role.roleKey}
                            {candidate.conversion ? ` (${candidate.conversion.label})` : ""}
                          </th>
                        </tr>
                      </thead>
                      <tbody>
                        {candidate.previewSamples.map((sample, idx) => (
                          <tr key={`${sample.sourceLabel}-${idx}`}>
                            <td>{sample.sourceLabel}</td>
                            <td>
                              {sample.sourceValue !== null
                                ? `${sample.sourceValue} ${sample.sourceUnit}`
                                : "—"}
                            </td>
                            <td>
                              {sample.convertedValue !== null
                                ? `${sample.convertedValue} ${sample.resultUnit}`
                                : "Unresolved"}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  )}
                </div>
              ))}
            </div>
          )}
        </div>
      ))}
    </section>
  );
}

export interface SaveConflictPanelProps {
  reconciliation: SaveConflictReconciliation;
  saving?: boolean;
  onReconcileAndSave: () => void;
  onDiscardToApplied: () => void;
}

/**
 * Explicit save-conflict reconciliation surface (r7 -> r8 -> r9) retaining local binding repairs
 * while preserving newer remote metadata and offering Discard to restore the applied session.
 */
export function SaveConflictReconciliationPanel({
  reconciliation,
  saving = false,
  onReconcileAndSave,
  onDiscardToApplied,
}: SaveConflictPanelProps) {
  return (
    <section
      className={styles.conflictCard}
      role="alert"
      aria-label="Save conflict reconciliation"
      data-save-conflict-panel=""
    >
      <div className={styles.header}>
        <h4 className={styles.title}>
          Save conflict: revision r{reconciliation.baseRevision} → r{reconciliation.remoteRevision}
        </h4>
        <span className={styles.statePill}>Explicit reconciliation required</span>
      </div>
      <p className={styles.notice}>
        Another revision (r{reconciliation.remoteRevision}) was saved after your draft opened. Reconciling preserves the newer remote metadata while retaining your local binding repair so it can be saved as r{reconciliation.nextRevision}.
      </p>
      <ul>
        {reconciliation.changes.map((item, idx) => (
          <li key={`${item.area}-${item.widgetId ?? idx}`}>
            {item.remoteChange && <span>{item.remoteChange}. </span>}
            {item.localChange && <span>{item.localChange}.</span>}
          </li>
        ))}
      </ul>
      <div className={styles.conflictActions}>
        <GammaButton
          size="sm"
          variant="primary"
          disabled={saving}
          onClick={onReconcileAndSave}
        >
          Reconcile and save as r{reconciliation.nextRevision}
        </GammaButton>
        <GammaButton
          size="sm"
          variant="secondary"
          disabled={saving}
          onClick={onDiscardToApplied}
        >
          Discard to applied session
        </GammaButton>
      </div>
    </section>
  );
}
