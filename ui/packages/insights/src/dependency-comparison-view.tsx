"use client";

import { useId, useMemo, useRef, useState } from "react";
import { Search, Table2 } from "lucide-react";
import { GammaButton } from "./gamma/button";
import {
  compareDependencyWindows,
  type ComparedDependencyEdge,
  type DependencyComparisonInput,
  type EdgeChangeStatus,
  type PositionedDependencyNode,
} from "./dependency-comparison";
import styles from "./dependency-comparison-view.module.css";

export interface DependencyComparisonViewProps {
  input: DependencyComparisonInput;
}

const NODE_W = 92;
const NODE_H = 28;

function statusDisplayLabel(status: EdgeChangeStatus): string {
  switch (status) {
    case "persisting":
      return "Persisting";
    case "changed":
      return "Changed";
    case "newly_observed":
      return "Newly observed";
    case "no_longer_observed":
      return "No longer observed";
  }
}

function WindowGraph({
  side,
  title,
  width,
  height,
  nodes,
  edges,
  highlightedNodeIds,
  selectedEdgeKey,
  onSelectEdge,
}: {
  side: "before" | "after";
  title: string;
  width: number;
  height: number;
  nodes: readonly PositionedDependencyNode[];
  edges: readonly ComparedDependencyEdge[];
  highlightedNodeIds: ReadonlySet<string>;
  selectedEdgeKey: string | null;
  onSelectEdge: (edgeKey: string) => void;
}) {
  const arrowId = useId().replace(/:/g, "");
  const nodeById = useMemo(() => new Map(nodes.map((n) => [n.canonicalId, n])), [nodes]);
  const visibleEdges = edges.filter((e) => (side === "before" ? e.presentBefore : e.presentAfter));
  const visibleNodes = nodes.filter((n) => (side === "before" ? n.presentBefore : n.presentAfter));

  return (
    <section className={styles.card} aria-label={`${side === "before" ? "Before" : "After"} graph ${title}`}>
      <div className={styles.cardHeader}>
        <h3 className={styles.cardTitle}>
          {side === "before" ? "Before" : "After"}: {title}
        </h3>
        <span className={styles.cardMeta}>{visibleEdges.length} edges</span>
      </div>
      <svg
        className={styles.graphSvg}
        viewBox={`0 0 ${width} ${height}`}
        data-testid={`dependency-graph-${side}`}
        role="img"
        aria-label={`${side === "before" ? "Before" : "After"} dependency graph for ${title}, ${visibleEdges.length} observed edges`}
      >
        <defs>
          <marker
            id={arrowId}
            viewBox="0 0 8 8"
            refX="7"
            refY="4"
            markerWidth="6"
            markerHeight="6"
            orient="auto-start-reverse"
          >
            <path d="M0,1 L7,4 L0,7 z" fill="var(--gamma-muted)" />
          </marker>
        </defs>

        {visibleEdges.map((edge) => {
          const src = nodeById.get(edge.sourceId);
          const tgt = nodeById.get(edge.targetId);
          if (!src || !tgt) return null;
          const isSelected = edge.canonicalKey === selectedEdgeKey;
          const stroke =
            edge.status === "newly_observed"
              ? "var(--gamma-status-warning, #b45309)"
              : edge.status === "no_longer_observed"
                ? "var(--gamma-status-critical, #b91c1c)"
                : "var(--gamma-muted)";
          return (
            <line
              key={`${side}-${edge.canonicalKey}`}
              data-edge={edge.canonicalKey}
              x1={src.x}
              y1={src.y + NODE_H / 2}
              x2={tgt.x}
              y2={tgt.y - NODE_H / 2}
              stroke={stroke}
              strokeWidth={isSelected ? 2.4 : 1.5}
              strokeDasharray={edge.status === "no_longer_observed" ? "4 3" : undefined}
              markerEnd={`url(#${arrowId})`}
              style={{ cursor: "pointer" }}
              onClick={() => onSelectEdge(edge.canonicalKey)}
            />
          );
        })}

        {visibleNodes.map((node) => {
          const highlighted = highlightedNodeIds.has(node.canonicalId);
          return (
            <g
              key={`${side}-${node.canonicalId}`}
              data-node={node.canonicalId}
              data-x={node.x}
              data-y={node.y}
              transform={`translate(${node.x - NODE_W / 2}, ${node.y - NODE_H / 2})`}
            >
              <rect
                width={NODE_W}
                height={NODE_H}
                rx={5}
                fill={
                  highlighted
                    ? "var(--gamma-accent-soft, color-mix(in srgb, var(--gamma-accent) 16%, var(--gamma-surface)))"
                    : "var(--gamma-surface)"
                }
                stroke={highlighted ? "var(--gamma-accent, #2563eb)" : "var(--gamma-border)"}
                strokeWidth={highlighted ? 1.5 : 1}
              />
              <text
                x={NODE_W / 2}
                y={NODE_H / 2 + 4}
                textAnchor="middle"
                fontSize="11"
                fontWeight={highlighted ? "700" : "500"}
                fill="var(--gamma-ink)"
              >
                {node.identity.service}
              </text>
            </g>
          );
        })}
      </svg>
    </section>
  );
}

export function DependencyComparisonView({ input }: DependencyComparisonViewProps) {
  const result = useMemo(() => compareDependencyWindows(input), [input]);
  const [selectedEdgeKey, setSelectedEdgeKey] = useState<string | null>(
    () =>
      result.defaultPath?.edges[0]?.canonicalKey ??
      result.edges.find((e) => e.status === "newly_observed")?.canonicalKey ??
      result.edges[0]?.canonicalKey ??
      null,
  );
  const edgeTableRef = useRef<HTMLElement | null>(null);
  const pathInspectorRef = useRef<HTMLElement | null>(null);

  const selectedEdge =
    result.edges.find((e) => e.canonicalKey === selectedEdgeKey) ?? result.edges[0] ?? null;

  const highlightedNodeIds = useMemo(() => {
    const ids = new Set<string>();
    if (result.defaultPath) {
      for (const id of result.defaultPath.nodeIds) ids.add(id);
    }
    if (selectedEdge) {
      ids.add(selectedEdge.sourceId);
      ids.add(selectedEdge.targetId);
    }
    return ids;
  }, [result.defaultPath, selectedEdge]);

  return (
    <section
      className={styles.workbench}
      aria-label="Observed dependency changes"
      data-window-eligible={result.windowEligible ? "true" : "false"}
    >
      <header className={styles.headerRow}>
        <h2 className={styles.title}>Observed dependency changes</h2>
        <div className={styles.headerActions}>
          <GammaButton
            size="sm"
            variant="primary"
            onClick={() => pathInspectorRef.current?.focus()}
          >
            <Search size={13} aria-hidden="true" />
            <span>Inspect path</span>
          </GammaButton>
          <GammaButton
            size="sm"
            variant="quiet"
            onClick={() => edgeTableRef.current?.focus()}
          >
            <Table2 size={13} aria-hidden="true" />
            <span>Open edge table</span>
          </GammaButton>
        </div>
      </header>

      <div className={styles.summaryStrip} data-testid="dependency-ledger-counts">
        <span className={styles.summaryHeading}>Edge ledger (observed)</span>
        <div className={styles.summaryStat}>
          <span className={styles.summaryCount} data-testid="count-before">{result.counts.before}</span>
          <span className={styles.summaryLabel}>Before</span>
        </div>
        <div className={styles.summaryStat}>
          <span className={styles.summaryCount} data-testid="count-after">{result.counts.after}</span>
          <span className={styles.summaryLabel}>After</span>
        </div>
        <div className={styles.summaryStat}>
          <span className={styles.summaryCount} data-testid="count-persisting">{result.counts.persisting}</span>
          <span className={styles.summaryLabel}>Persisting</span>
        </div>
        {result.counts.changed > 0 && (
          <div className={styles.summaryStat}>
            <span className={styles.summaryCount} data-testid="count-changed">{result.counts.changed}</span>
            <span className={styles.summaryLabel}>Changed</span>
          </div>
        )}
        <div className={styles.summaryStat}>
          <span className={styles.summaryCount} data-testid="count-newly-observed">
            {result.counts.newlyObserved}
          </span>
          <span className={styles.summaryLabel}>Newly observed</span>
        </div>
        <div className={styles.summaryStat}>
          <span className={styles.summaryCount} data-testid="count-no-longer-observed">
            {result.counts.noLongerObserved}
          </span>
          <span className={styles.summaryLabel}>No longer observed</span>
        </div>
      </div>

      {(result.limits.collapsedNodes > 0 || result.limits.collapsedEdges > 0) && (
        <div className={styles.limitBanner} role="status" data-testid="graph-limit-disclosure">
          Graph bounded to {result.limits.maxNodes} nodes and {result.limits.maxEdges} edges:{" "}
          {result.limits.collapsedNodes} collapsed nodes, {result.limits.collapsedEdges} collapsed edges.
        </div>
      )}

      <div className={styles.layoutGrid}>
        <div className={styles.mainColumn}>
          <div className={styles.graphsGrid}>
            <WindowGraph
              side="before"
              title={result.beforeWindow.label}
              width={result.canvas.width}
              height={result.canvas.height}
              nodes={result.nodes}
              edges={result.edges}
              highlightedNodeIds={highlightedNodeIds}
              selectedEdgeKey={selectedEdge?.canonicalKey ?? null}
              onSelectEdge={setSelectedEdgeKey}
            />
            <WindowGraph
              side="after"
              title={result.afterWindow.label}
              width={result.canvas.width}
              height={result.canvas.height}
              nodes={result.nodes}
              edges={result.edges}
              highlightedNodeIds={highlightedNodeIds}
              selectedEdgeKey={selectedEdge?.canonicalKey ?? null}
              onSelectEdge={setSelectedEdgeKey}
            />
          </div>

          <section
            ref={edgeTableRef}
            tabIndex={-1}
            className={styles.card}
            aria-label="Edge ledger table"
          >
            <h3 className={styles.cardTitle}>Edge ledger (observed)</h3>
            <div className={styles.tableWrap}>
              <table className={styles.table}>
                <thead>
                  <tr>
                    <th scope="col">Edge</th>
                    <th scope="col">Environment / Provider</th>
                    <th scope="col">Before</th>
                    <th scope="col">After</th>
                    <th scope="col">Change</th>
                    <th scope="col">Metric delta</th>
                    <th scope="col">Status</th>
                  </tr>
                </thead>
                <tbody>
                  {result.edges.map((edge) => {
                    const isSelected = edge.canonicalKey === selectedEdge?.canonicalKey;
                    const metricText =
                      edge.metricDelta === null
                        ? "—"
                        : edge.metricDelta.compatible
                          ? `${edge.metricDelta.delta! > 0 ? "+" : ""}${edge.metricDelta.delta} ${edge.metricDelta.unit}`
                          : "Incompatible";
                    return (
                      <tr
                        key={edge.canonicalKey}
                        className={styles.edgeRow}
                        data-selected={isSelected ? "true" : "false"}
                      >
                        <td>
                          <button
                            type="button"
                            className={styles.edgeSelectBtn}
                            aria-pressed={isSelected}
                            onClick={() => setSelectedEdgeKey(edge.canonicalKey)}
                          >
                            {edge.source.service} → {edge.target.service}
                          </button>
                        </td>
                        <td>
                          {edge.source.environment} · {edge.source.provider}
                        </td>
                        <td>{edge.presentBefore ? "Yes" : "No"}</td>
                        <td>{edge.presentAfter ? "Yes" : "No"}</td>
                        <td>{edge.changeSymbol}</td>
                        <td>{metricText}</td>
                        <td>
                          <span className={styles.statusLabel} data-status={edge.status}>
                            {statusDisplayLabel(edge.status)}
                          </span>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </section>
        </div>

        <aside
          ref={pathInspectorRef}
          tabIndex={-1}
          role="region"
          aria-label="Path evidence inspector"
          className={styles.railColumn}
        >
          <section className={styles.card}>
            <h3 className={styles.cardTitle}>Path evidence</h3>
            {result.defaultPath ? (
              <>
                <div className={styles.pathChain} data-testid="selected-path-chain">
                  {result.defaultPath.labels.map((label, idx) => (
                    <span key={`${label}-${idx}`} style={{ display: "inline-flex", alignItems: "center", gap: 6 }}>
                      {idx > 0 && <span aria-hidden="true">→</span>}
                      <span className={styles.pathNode}>{label}</span>
                    </span>
                  ))}
                </div>
                <dl className={styles.kvList}>
                  <dt>Path</dt>
                  <dd>{result.defaultPath.labels.join(" → ")}</dd>
                  <dt>Before</dt>
                  <dd>{result.defaultPath.observedBefore ? "Observed" : "Not observed"}</dd>
                  <dt>After</dt>
                  <dd>{result.defaultPath.observedAfter ? "Observed" : "Not observed"}</dd>
                  <dt>Status</dt>
                  <dd>
                    {result.defaultPath.summaryStatus === "mixed"
                      ? "Mixed"
                      : statusDisplayLabel(result.defaultPath.summaryStatus)}
                  </dd>
                </dl>
                {result.defaultPath.relatedNoLongerObserved.length > 0 && (
                  <div data-testid="related-no-longer-observed">
                    <h4 className={styles.cardTitle} style={{ marginBottom: 4 }}>
                      Related edge
                    </h4>
                    {result.defaultPath.relatedNoLongerObserved.map((rel) => (
                      <div key={rel.canonicalKey}>
                        <code>
                          {rel.source.service} → {rel.target.service}
                        </code>{" "}
                        ·{" "}
                        <span className={styles.statusLabel} data-status={rel.status}>
                          No longer observed
                        </span>
                      </div>
                    ))}
                  </div>
                )}
              </>
            ) : selectedEdge ? (
              <dl className={styles.kvList}>
                <dt>Edge</dt>
                <dd>
                  {selectedEdge.source.service} → {selectedEdge.target.service}
                </dd>
                <dt>Source ID</dt>
                <dd>{selectedEdge.sourceId}</dd>
                <dt>Target ID</dt>
                <dd>{selectedEdge.targetId}</dd>
                <dt>Status</dt>
                <dd>{statusDisplayLabel(selectedEdge.status)}</dd>
              </dl>
            ) : null}

            <p className={styles.notice}>
              No longer observed means the edge was not observed in the after window. This does not
              establish deletion or zero traffic.
            </p>
          </section>

          <section className={styles.card} aria-label="Window provenance and eligibility">
            <h3 className={styles.cardTitle}>Window coverage &amp; provenance</h3>
            <dl className={styles.kvList}>
              <dt>Before</dt>
              <dd>{result.beforeWindow.label}</dd>
              <dt>After</dt>
              <dd>{result.afterWindow.label}</dd>
              <dt>Sampling</dt>
              <dd>
                {result.beforeWindow.samplingPolicy ?? "Unspecified"} /{" "}
                {result.afterWindow.samplingPolicy ?? "Unspecified"}
              </dd>
              <dt>Pairing failures</dt>
              <dd>
                {result.beforeWindow.pairingFailures ?? 0} before ·{" "}
                {result.afterWindow.pairingFailures ?? 0} after
              </dd>
              <dt>Eligibility</dt>
              <dd>{result.windowEligible ? "Comparable windows" : "Review provenance warnings"}</dd>
            </dl>
            {result.eligibilityNotes.map((note, idx) => (
              <p key={idx} className={styles.notice}>
                {note}
              </p>
            ))}
            <p className={styles.notice}>
              This is a supplied-record view of observed dependency changes for the shown windows.
              An observation window does not establish the exact first-observation time.
            </p>
          </section>
        </aside>
      </div>
    </section>
  );
}
