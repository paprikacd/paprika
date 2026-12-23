import { lazy, Suspense, useState } from "react";
import { WidgetVisualization } from "./charts";
import { isRecordView, recordPreviewFields, resultWidget } from "./explorer-draft";
import { ExplorerLines } from "./explorer-lines";
import { ExplorerRequests } from "./explorer-requests";
import { GammaSelect } from "./gamma/select";
import { LazyPanelBoundary } from "./lazy-panel";
import { Mark, Seg } from "./page/controls";
import type { SavedQuery } from "./schema";
import { limitFact } from "./truncation";
import { TraceFetcherProvider } from "./trace-fetcher";
import type { useExplorer } from "./use-explorer";
import "./lazy-style-boundary.css?explorer";
import styles from "./explorer.module.css";

const SourceCompatibilityWorkbench = lazy(() => import("./source-compatibility-workbench").then((module) => ({ default: module.SourceCompatibilityWorkbench })));

const METRIC_VIEWS = [
  { value: "timeseries", label: "Lines" },
  { value: "bar", label: "Bars" },
  { value: "stat", label: "One number" },
  { value: "table", label: "Table" },
  { value: "heatmap", label: "Status grid" },
];
const RECORD_VIEWS = [
  { value: "record-table", label: "Records table" },
  { value: "record-list", label: "Record cards" },
  { value: "record-treemap", label: "Treemap" },
  { value: "record-matrix", label: "Matrix" },
  { value: "records-line", label: "Record line chart" },
  { value: "records-bar", label: "Record bar chart" },
];

/** What came back, as it was asked. It stays while the question above changes, and says so. */
export function ExplorerAnswer({ explorer, onUse }: { explorer: ReturnType<typeof useExplorer>; onUse: (query: SavedQuery) => void }) {
  const { draft, view, setView, running, runNotice, activeRunError, executed, stale, resultSummary, compatibilityReport } = explorer;
  const [recordMappings, setRecordMappings] = useState<Record<string, Record<string, string>>>({});
  const fields = recordPreviewFields(view);
  const columns = executed?.result.records?.columns ?? [];
  const mapping = recordMappings[view] ?? {};
  const ready = fields.every((field) => columns.some((column) => column.key === mapping[field.key] && (!field.numeric || column.type === "number")));
  const config = Object.fromEntries(fields.map((field) => [field.key, field.key === "y" && view.startsWith("records-") ? [mapping[field.key]] : mapping[field.key]]));
  const widget = executed && resultWidget(executed.query, view, config);
  return (
    <section className={styles.answer} aria-label="Explore query results">
      <div className={styles.answerHead}>
        <h2>Answer</h2>
        {executed && resultSummary ? (
          <div role="status" aria-label="Result summary">
            <Mark kind={resultSummary.partial ? "warning" : "ok"}>{resultSummary.detail} returned</Mark>
            {resultSummary.partial ? <span>Partial provider response · data may be incomplete.</span> : null}
            {resultSummary.limited ? <span>{limitFact(executed.result)}</span> : null}
          </div>
        ) : null}
        {draft.query.kind === "metrics" ? (
          <Seg label="Explore result visualization" value={view} options={METRIC_VIEWS} onChange={setView} className={styles.views} />
        ) : draft.query.kind === "records" ? (
          <div className={styles.views}>
            <GammaSelect aria-label="Explore record visualization" size="sm" value={isRecordView(view) ? view : "record-table"} options={RECORD_VIEWS} onValueChange={setView} />
          </div>
        ) : null}
      </div>
      {runNotice ? <p role="status" className={styles.quiet}>{runNotice}</p> : null}
      {activeRunError ? (
        <p role="alert" className={styles.error}>{activeRunError}{executed && !stale && " Showing the previous successful result below."}</p>
      ) : null}
      {stale ? (
        <p role="status" className={styles.changed}>
          {activeRunError
            ? "Latest run failed. Showing the previous result for different inputs."
            : "Inputs changed. Showing the previous result; run the query to update it."}
        </p>
      ) : null}
      {executed && widget ? (
        <>
          {running ? <p className={styles.quiet}>Running query… Showing the previous successful result until it completes.</p> : null}
          {executed.query.kind === "records" && fields.length ? (
            <div className={styles.blanks} role="group" aria-label="Record preview columns">
              {fields.map((field) => (
                <div className={styles.blank} key={field.key}>
                  <span aria-hidden="true">{field.label}</span>
                  <GammaSelect
                    aria-label={`Preview ${field.label.toLowerCase()}`}
                    size="sm"
                    value={mapping[field.key] ?? ""}
                    options={[{ value: "", label: "Choose a column" }, ...columns.filter((column) => !field.numeric || column.type === "number").map((column) => ({ value: column.key, label: column.label || column.key }))]}
                    onValueChange={(value) => setRecordMappings((current) => ({ ...current, [view]: { ...current[view], [field.key]: value } }))}
                  />
                </div>
              ))}
            </div>
          ) : null}
          <TraceFetcherProvider fetchTrace={explorer.fetchTrace}>
            {executed.query.kind === "traces" ? <ExplorerRequests key={executed.key} executed={executed} /> : null}
            <div className={styles.view}>
              {executed.query.kind === "records" && !ready
                ? <p role="status" className={styles.quiet}>Choose the result columns to preview this visualization.</p>
                : <WidgetVisualization widget={widget} result={executed.result} />}
            </div>
          </TraceFetcherProvider>
          {executed.query.kind === "metrics" && view !== "table" ? <ExplorerLines key={executed.key} series={executed.result.series ?? []} widget={widget} /> : null}
          <details className={styles.fold}>
            <summary>Executed query</summary>
            <p className={styles.quiet}>
              {new Date(executed.start * 1000).toLocaleString()} to {new Date(executed.end * 1000).toLocaleString()}, one point every {executed.step.toLocaleString()} s
            </p>
            <pre>{executed.query.query}</pre>
          </details>
          {compatibilityReport ? (
            <details className={styles.fold}>
              <summary>Source &amp; visualization compatibility</summary>
              <LazyPanelBoundary label="Source compatibility">
                <Suspense fallback={<p role="status">Loading source compatibility…</p>}>
                  <SourceCompatibilityWorkbench report={compatibilityReport} query={executed.query} onUseInPanel={(handoff) => onUse(handoff.query)} />
                </Suspense>
              </LazyPanelBoundary>
            </details>
          ) : null}
        </>
      ) : (
        <div className={styles.waiting}>
          <h3>{running ? "Running query…" : activeRunError ? "Query failed" : "Ready when you are"}</h3>
          <p>
            {running
              ? "You can cancel this request while it runs."
              : activeRunError
                ? "Check the query and the values filled in, then run it again."
                : "Write a question on the line, then run it. The answer stands here."}
          </p>
        </div>
      )}
    </section>
  );
}
