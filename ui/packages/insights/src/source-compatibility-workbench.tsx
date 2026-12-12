"use client";

import { useMemo, useState } from "react";
import { GammaButton } from "./gamma/button";
import type { SavedQuery } from "./schema";
import {
  buildPanelHandoff,
  type PanelHandoffPayload,
  type SourceCompatibilityReport,
  type VisualizationCompatibilityEntry,
} from "./source-compatibility";
import "./lazy-style-boundary.css?source-compatibility-workbench"
import styles from "./source-compatibility-workbench.module.css";

function provenanceLabel(p: "provider_fact" | "user_assertion" | "inference"): string {
  switch (p) {
    case "provider_fact":
      return "Observed";
    case "user_assertion":
      return "User asserted";
    case "inference":
      return "Inferred";
  }
}

function statusLabel(s: VisualizationCompatibilityEntry["status"]): string {
  switch (s) {
    case "compatible":
      return "Compatible";
    case "needs_mapping":
      return "Needs mapping";
    case "needs_derived_query":
      return "Requires derived query";
    case "unavailable":
      return "Unavailable";
  }
}

export interface SourceCompatibilityWorkbenchProps {
  report: SourceCompatibilityReport;
  query: SavedQuery;
  /** Transfers canonical source/query and valid bindings to the panel editor without saving a dashboard. */
  onUseInPanel?: (handoff: PanelHandoffPayload) => void;
}

/**
 * Explore source & visualization compatibility workbench (F04 / #220).
 * Keeps bounded-sample series counts distinct from unknown global cardinality,
 * distinguishes provider facts vs inference, and explains visualization mismatches.
 */
export function SourceCompatibilityWorkbench({
  report,
  query,
  onUseInPanel,
}: SourceCompatibilityWorkbenchProps) {
  const scopeKey = `${report.providerId}|${report.metricName ?? ""}|${report.dataKind}`;
  const [selectedState, setSelectedState] = useState<{ scopeKey: string; fieldName: string } | null>(null);

  const selectedField = useMemo(() => {
    if (selectedState && selectedState.scopeKey === scopeKey) {
      const hit = report.fields.find((f) => f.name === selectedState.fieldName);
      if (hit) return hit;
    }
    return report.fields[0] ?? null;
  }, [selectedState, scopeKey, report.fields]);

  return (
    <section
      className={styles.root}
      role="region"
      aria-label="Source and visualization compatibility"
      data-source-compatibility-workbench=""
    >
      <div className={styles.grid}>
        <div className={styles.stack}>
          <div className={styles.card}>
            <div className={styles.cardHeader}>
              <h3 className={styles.cardTitle}>Metric &amp; schema</h3>
              <span className={styles.muted}>
                {report.representation} ({provenanceLabel(report.representationProvenance)})
              </span>
            </div>
            <dl className={styles.kvList}>
              <dt>Provider</dt>
              <dd>{report.providerKind} ({report.providerId})</dd>
              {report.metricName && (
                <>
                  <dt>Metric</dt>
                  <dd>{report.metricName}</dd>
                </>
              )}
              <dt>Source unit</dt>
              <dd>
                {report.sourceUnit} ({provenanceLabel(report.sourceUnitProvenance)})
              </dd>
            </dl>

            <div className={styles.tableWrap}>
              <table className={styles.table} aria-label="Discovered source fields">
                <thead>
                  <tr>
                    <th scope="col">Field</th>
                    <th scope="col">Type</th>
                    <th scope="col">Unit</th>
                    <th scope="col">Grain role</th>
                  </tr>
                </thead>
                <tbody>
                  {report.fields.map((field) => {
                    const isSelected = selectedField?.name === field.name;
                    return (
                      <tr
                        key={field.name}
                        className={styles.fieldRow}
                        data-field-row={field.name}
                        data-selected={isSelected ? "true" : "false"}
                      >
                        <td>
                          <button
                            type="button"
                            className={styles.fieldButton}
                            aria-pressed={isSelected}
                            onClick={() => setSelectedState({ scopeKey, fieldName: field.name })}
                          >
                            {field.name}
                          </button>
                        </td>
                        <td className={styles.mono}>{field.sourceType}</td>
                        <td className={styles.mono}>{field.unit}</td>
                        <td>{field.grainRoleLabel}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </div>

          <div className={styles.card} data-sample-observations-card="">
            <div className={styles.cardHeader}>
              <h3 className={styles.cardTitle}>
                Sample observations ({report.inspectedSeries} {report.inspectedSeries === 1 ? "series" : "series"} · {report.inspectionScope})
              </h3>
              <span className={styles.muted} data-global-cardinality="unknown">
                Global cardinality: Unknown
              </span>
            </div>
            <p className={styles.muted}>
              Bounded sample of inspected observations, not a complete inventory.{report.truncated ? " Response was truncated by source bounds." : ""}
            </p>
            {report.sampleRows.length > 0 && (
              <div className={styles.tableWrap}>
                <table className={styles.table} aria-label="Sample observations">
                  <thead>
                    <tr>
                      {report.fields.map((f) => (
                        <th key={f.name} scope="col">
                          {f.name}
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {report.sampleRows.map((row, idx) => (
                      <tr key={idx}>
                        {report.fields.map((f) => (
                          <td key={f.name} className={styles.mono}>
                            {row[f.name] ?? "—"}
                          </td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </div>

        <div className={styles.stack}>
          {selectedField && (
            <aside
              className={styles.card}
              role="region"
              aria-label={`Selected field inspector: ${selectedField.name}`}
              data-selected-field-inspector={selectedField.name}
            >
              <h3 className={styles.cardTitle}>Selected field: {selectedField.name}</h3>
              <dl className={styles.kvList}>
                <dt>Role</dt>
                <dd>{selectedField.grainRoleLabel}</dd>
                <dt>Type</dt>
                <dd>{selectedField.sourceType}</dd>
                <dt>Unit</dt>
                <dd>
                  {selectedField.unit} ({provenanceLabel(selectedField.unitProvenance)})
                </dd>
                <dt>Meaning</dt>
                <dd>{selectedField.meaning}</dd>
              </dl>
            </aside>
          )}

          <div className={styles.card} role="region" aria-label="Visualization prerequisites">
            <h3 className={styles.cardTitle}>Visualization prerequisites</h3>
            <div className={styles.vizList}>
              {report.compatibility.map((entry) => (
                <div
                  key={entry.id}
                  className={styles.vizItem}
                  data-compat-view={entry.id}
                  data-compat-status={entry.status}
                >
                  <div className={styles.vizHead}>
                    <strong>{entry.label}</strong>
                    <span className={styles.badge} data-status={entry.status}>
                      {statusLabel(entry.status)}
                    </span>
                  </div>
                  {entry.reasons.map((reason, idx) => (
                    <span key={idx} className={styles.muted}>
                      {reason}
                    </span>
                  ))}
                  {entry.derivedQueryHint && (
                    <pre className={styles.codeHint}>{entry.derivedQueryHint}</pre>
                  )}
                  {onUseInPanel && entry.status !== "unavailable" && (
                    <div>
                      <GammaButton
                        size="sm"
                        variant={entry.status === "compatible" ? "primary" : "secondary"}
                        onClick={() =>
                          onUseInPanel(buildPanelHandoff(query, entry, report.sourceUnit))
                        }
                      >
                        {entry.status === "needs_derived_query"
                          ? "Use derived query in panel"
                          : "Use in panel"}
                      </GammaButton>
                    </div>
                  )}
                </div>
              ))}
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
