import { useEffect, useMemo, useRef, useState } from "react";
import { FileUp, RefreshCw } from "lucide-react";
import type { Dashboard, DocumentFormat, Provider, SavedQuery } from "./schema";
import type { CheckReport } from "./gen/paprika/insights/v1/checks_pb";
import { ChecksList, hasErrors, type DocumentValidator } from "./checks-list";
import { dashboardAsSent } from "./layout-compaction";
import type {
  BundleImportRequest,
  BundleImportResult,
  BundleImportReview,
} from "./bundle-import";
import {
  MAX_LIBRARY_BYTES,
  parseDashboardBundle,
  remapDashboardProviders,
  providerSatisfies,
  requiredBundleProviders,
  selectBundleDashboards,
  type DashboardBundle,
  type ProviderRequirement,
} from "./workspace-transfer";
import {
  canKeepSavedQuery,
  remapImportBundle,
  requiredImportProviders,
  reviewDashboard,
  reviewSavedQuery,
  savedQueryCompatibility,
  type ImportAction,
  type ImportDiff,
  type ImportJSONValue,
} from "./import-review";
import { useSavedQueryLibrary } from "./saved-query-context";
import { GammaButton } from "./gamma/button";
import { GammaDisclosure } from "./gamma/disclosure";
import { GammaInput, GammaTextarea } from "./gamma/input";
import { GammaSelect } from "./gamma/select";
import { ProviderIcon } from "./source-identity";
import { TargetPreflightPanel } from "./target-preflight-panel";
import type { PreflightSampleFetcher } from "./target-preflight";
import "./lazy-style-boundary.css?portable-import-panel";
import styles from "./portable-import-panel.module.css";

export interface PortableImportProps {
  providers: Provider[];
  /** Source workload context supplied by the example gallery, not installed providers. */
  sourceProviders?: readonly { id: string; name: string; description?: string }[];
  onImportBundle?: (
    request: BundleImportRequest,
  ) => Promise<BundleImportResult>;
  onReviewBundle?: (bundle: DashboardBundle) => Promise<BundleImportReview>;
  onRefreshQueries?: () => Promise<void>;
  onBusyChange?: (busy: boolean) => void;
  initialDocument?: { source: string; format: DocumentFormat };
  /** Dry-run checks for each incoming dashboard, shown before the import is confirmed. */
  validateDocument?: DocumentValidator;
  /** Optional bounded sample fetcher enabling runtime target-environment preflight (#232). */
  preflightFetcher?: PreflightSampleFetcher;
}

type DashboardCheck =
  | { status: "done"; report: CheckReport; document: Dashboard }
  | { status: "failed"; message: string };
type CheckedDashboard = { key: string; check: DashboardCheck };
/** At most this many dry runs are in flight for one review. */
const CHECK_CONCURRENCY = 4;
interface CheckScheduler {
  validate: DocumentValidator;
  controller: AbortController;
  /** Document id to the text key queued or running for it. */
  wanted: Map<string, string>;
  queue: { id: string; key: string; incoming: Dashboard }[];
  running: number;
  record: (id: string, entry: CheckedDashboard) => void;
}
function pumpChecks(scheduler: CheckScheduler) {
  while (scheduler.running < CHECK_CONCURRENCY && scheduler.queue.length) {
    const job = scheduler.queue.shift()!;
    scheduler.running++;
    void Promise.resolve()
      .then(() => scheduler.validate(job.incoming, scheduler.controller.signal))
      .then(
        (report): DashboardCheck => ({ status: "done", report, document: job.incoming }),
        (error): DashboardCheck => ({
          status: "failed",
          message: error instanceof Error ? error.message : "Unknown error.",
        }),
      )
      .then((check) => {
        scheduler.running--;
        if (scheduler.controller.signal.aborted) return;
        if (scheduler.wanted.get(job.id) === job.key) scheduler.wanted.delete(job.id);
        scheduler.record(job.id, { key: job.key, check });
        pumpChecks(scheduler);
      });
  }
}

/** Widgets the canvas would move on save: the source overlaps or leaves gaps that the drawn layout closes. */
function movedWidgets(source: Dashboard, saved: Dashboard): number {
  return saved.widgets.filter((widget) => {
    const original = source.widgets.find((item) => item.id === widget.id);
    return !original || original.layout.x !== widget.layout.x || original.layout.y !== widget.layout.y ||
      original.layout.w !== widget.layout.w || original.layout.h !== widget.layout.h;
  }).length;
}
function initialMapping(bundle: DashboardBundle, providers: Provider[]) {
  const mapping: Record<string, string> = Object.create(null);
  for (const [id, kinds] of requiredBundleProviders(bundle))
    if (
      providers.some(
        (provider) =>
          provider.id === id &&
          [...kinds].every((kind) => providerSatisfies(provider, kind)),
      )
    )
      mapping[id] = id;
  return mapping;
}
function DiffValue({
  value,
  label,
}: {
  value: ImportJSONValue | undefined;
  label: string;
}) {
  const type =
    value === undefined
      ? "not present"
      : value === null
        ? "null"
        : Array.isArray(value)
          ? "array"
          : typeof value;
  return (
    <div className={styles.diffValue}>
      <span>
        {label} <small>{type}</small>
      </span>
      <pre tabIndex={0} aria-label={`${label} value`}>
        {value === undefined ? "Not present" : JSON.stringify(value, null, 2)}
      </pre>
    </div>
  );
}
function Comparison({ name, diff }: { name: string; diff: ImportDiff }) {
  return (
    <GammaDisclosure
      title={`Compare changes for ${name}`}
      meta={`${diff.totalChanges} change${diff.totalChanges === 1 ? "" : "s"}`}
    >
      {!diff.totalChanges ? (
        <p>The saved and incoming definitions are identical.</p>
      ) : (
        <ol className={styles.diff}>
          {diff.changes.map((change, index) => (
            <li key={`${change.path}-${index}`}>
              <strong>{change.path}</strong>
              <span className={styles.changeKind}>{change.kind}</span>
              <div className={styles.diffPair}>
                <DiffValue label="Current" value={change.before} />
                <DiffValue label="Incoming" value={change.after} />
              </div>
            </li>
          ))}
        </ol>
      )}
      {diff.truncated && (
        <p>
          Showing the first {diff.changes.length} of {diff.totalChanges}{" "}
          changes. Review the complete source document before replacing.
        </p>
      )}
    </GammaDisclosure>
  );
}
function prepare(source: string, format: DocumentFormat) {
  return {
    bundle: parseDashboardBundle(source, format),
    sessionId: crypto.randomUUID(),
  };
}
const copyLabel = "Create a copy";
function selectedAction(choices: Record<string, ImportAction>, id: string) {
  return Object.hasOwn(choices, id) ? choices[id] : undefined;
}
export function PortableImportPanel({
  providers,
  sourceProviders = [],
  onImportBundle,
  onReviewBundle,
  onRefreshQueries,
  onBusyChange,
  initialDocument,
  validateDocument,
  preflightFetcher,
}: PortableImportProps) {
  const library = useSavedQueryLibrary();
  const [initial] = useState(() => {
    if (!initialDocument) return {};
    try {
      return {
        review: prepare(initialDocument.source, initialDocument.format),
      };
    } catch (error) {
      return {
        error:
          error instanceof Error ? error.message : "Invalid dashboard bundle.",
      };
    }
  });
  const [source, setSource] = useState(initialDocument?.source ?? "");
  const [format, setFormat] = useState<DocumentFormat>(
    initialDocument?.format ?? "yaml",
  );
  const [review, setReview] = useState(initial.review);
  const [mapping, setMapping] = useState<Record<string, string>>(() =>
    initial.review
      ? initialMapping(initial.review.bundle, providers)
      : Object.create(null),
  );
  const [queryChoices, setQueryChoices] = useState<
    Record<string, ImportAction>
  >({});
  const [dashboardChoices, setDashboardChoices] = useState<
    Record<string, ImportAction>
  >({});
  const [lockedActions, setLockedActions] = useState<
    Record<string, ImportAction>
  >({});
  const [snapshot, setSnapshot] = useState<{
    sessionId: string;
    value?: BundleImportReview;
    error?: string;
  }>();
  const [error, setError] = useState(initial.error ?? "");
  const [message, setMessage] = useState("");
  const [importing, setImporting] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [attempted, setAttempted] = useState(false);
  const [remaining, setRemaining] = useState<string[]>();
  // Findings a rejected save carried, keyed by dashboard id. They show in that dashboard's row after an attempt.
  const [saveFindings, setSaveFindings] = useState<ReadonlyMap<string, CheckReport>>(() => new Map());
  // Each dashboard's answer is kept with the document text it checked, so only a changed document is checked again.
  const [checkResults, setCheckResults] = useState<Record<string, CheckedDashboard>>({});
  const checkResultsRef = useRef<Record<string, CheckedDashboard>>({});
  const checkScheduler = useRef<CheckScheduler | null>(null);
  useEffect(() => () => checkScheduler.current?.controller.abort(), []);
  const file = useRef<HTMLInputElement>(null);
  const generation = useRef(0);
  const reviewLoader = useRef(onReviewBundle);
  useEffect(() => {
    reviewLoader.current = onReviewBundle;
  }, [onReviewBundle]);
  useEffect(() => {
    if (!review || !reviewLoader.current) return;
    let active = true;
    reviewLoader.current(review.bundle).then(
      (value) => {
        if (active) setSnapshot({ sessionId: review.sessionId, value });
      },
      (error) => {
        if (active)
          setSnapshot({
            sessionId: review.sessionId,
            error:
              error instanceof Error
                ? error.message
                : "Could not load saved documents for comparison.",
          });
      },
    );
    return () => {
      active = false;
    };
  }, [review]);
  const loading =
    !!review && !!onReviewBundle && snapshot?.sessionId !== review.sessionId;
  const snapshotError =
    snapshot?.sessionId === review?.sessionId ? snapshot?.error : undefined;
  const current = useMemo<BundleImportReview>(
    () =>
      onReviewBundle
        ? ((snapshot?.sessionId === review?.sessionId
            ? snapshot?.value
            : undefined) ?? { dashboards: [], queries: [] })
        : {
            dashboards: [],
            queries: library.queries.map(({ etag, ...document }) => ({
              document,
              etag,
            })),
          },
    [onReviewBundle, snapshot, review, library.queries],
  );
  const pending = useMemo(
    () =>
      review?.bundle.dashboards.filter(
        (document) => !remaining || remaining.includes(document.id),
      ) ?? [],
    [review, remaining],
  );
  const activeBundle = useMemo(() => {
    const ids = pending
      .filter(
        (document) => selectedAction(dashboardChoices, document.id) !== "keep",
      )
      .map((document) => document.id);
    return review && ids.length
      ? selectBundleDashboards(review.bundle, ids)
      : undefined;
  }, [review, pending, dashboardChoices]);
  const queries = useMemo(
    () =>
      (activeBundle?.savedQueries ?? []).map((original) => {
        // Compare the incoming definition, even when Keep substitutes a different saved query.
        const incoming = {
          ...original,
          providerId: Object.hasOwn(mapping, original.providerId)
            ? mapping[original.providerId]
            : original.providerId,
        };
        const existing = current.queries.find(
          (item) => item.document.id === original.id,
        );
        const comparison = reviewSavedQuery(incoming, existing);
        const action =
          selectedAction(queryChoices, original.id) ??
          (comparison.status === "new"
            ? undefined
            : comparison.status === "identical"
              ? "keep"
              : "copy");
        const keep =
          existing && activeBundle
            ? canKeepSavedQuery(activeBundle, original.id, existing.document)
            : undefined;
        const replacement = existing
          ? savedQueryCompatibility(
              incoming,
              current.dashboards.map((item) => item.document),
              existing.document,
            )
          : undefined;
        const replaceReason = !onReviewBundle
          ? "Load an authoritative saved comparison to replace this query."
          : (comparison.replaceBlockedReason ??
            (replacement?.compatible ? undefined : replacement?.reason));
        const issue =
          action === "keep"
            ? !existing
              ? "This query is no longer available to keep. Refresh the comparison."
              : !keep?.compatible
                ? keep?.reason
                : undefined
            : action === "replace"
              ? replaceReason
              : undefined;
        return {
          original,
          incoming,
          existing,
          comparison,
          action,
          keep,
          replacement,
          replaceReason,
          issue,
        };
      }),
    [activeBundle, mapping, current, queryChoices, onReviewBundle],
  );
  const keptQueries = useMemo(
    () =>
      new Map<string, SavedQuery>(
        queries
          .filter((item) => item.action === "keep" && item.existing)
          .map((item) => [item.original.id, item.existing!.document]),
      ),
    [queries],
  );
  const requirements = useMemo(
    () =>
      activeBundle
        ? requiredImportProviders(activeBundle, new Set(keptQueries.keys()))
        : new Map<string, Set<ProviderRequirement>>(),
    [activeBundle, keptQueries],
  );
  const mapped = useMemo(() => {
    if (!activeBundle) return { ready: true };
    try {
      return {
        ready: true,
        bundle: remapImportBundle(
          activeBundle,
          mapping,
          providers,
          keptQueries,
        ),
      };
    } catch (error) {
      return {
        ready: false,
        error:
          error instanceof Error
            ? error.message
            : "Choose compatible data sources.",
      };
    }
  }, [activeBundle, mapping, providers, keptQueries]);
  const incomingDocs = useMemo(
    () =>
      (review?.bundle.dashboards ?? []).map((original) => {
        let incoming: Dashboard = original;
        try {
          incoming = remapDashboardProviders([original], mapping, providers)[0];
        } catch {
          /* Sources can be selected after choosing Keep. */
        }
        // The canvas draws a settled layout, so a source that overlaps or leaves gaps is stored at other positions.
        let moved = 0;
        try {
          moved = movedWidgets(incoming, dashboardAsSent(incoming));
        } catch {
          /* An invalid dashboard is reported by its checks. */
        }
        return { original, incoming, key: JSON.stringify(incoming), moved };
      }),
    [review, mapping, providers],
  );
  // Only what the import would save is checked: not Keep, and not a dashboard an earlier attempt completed.
  const checkTargets = useMemo(
    () =>
      validateDocument
        ? incomingDocs.filter(
            (item) =>
              selectedAction(dashboardChoices, item.original.id) !== "keep" &&
              !(remaining && !remaining.includes(item.original.id)),
          )
        : [],
    [incomingDocs, validateDocument, dashboardChoices, remaining],
  );
  useEffect(() => {
    if (!validateDocument) return;
    let scheduler = checkScheduler.current;
    if (!scheduler || scheduler.validate !== validateDocument || scheduler.controller.signal.aborted) {
      scheduler?.controller.abort();
      scheduler = {
        validate: validateDocument,
        controller: new AbortController(),
        wanted: new Map(),
        queue: [],
        running: 0,
        record: (id, entry) => {
          checkResultsRef.current = { ...checkResultsRef.current, [id]: entry };
          setCheckResults(checkResultsRef.current);
        },
      };
      checkScheduler.current = scheduler;
    }
    // Only a document whose text is new or changed is queued. Changing a Keep choice queues nothing it already has.
    for (const item of checkTargets) {
      const id = item.original.id;
      if (checkResultsRef.current[id]?.key === item.key || scheduler.wanted.get(id) === item.key) continue;
      scheduler.wanted.set(id, item.key);
      scheduler.queue.push({ id, key: item.key, incoming: item.incoming });
    }
    pumpChecks(scheduler);
  }, [checkTargets, validateDocument]);
  const checksPending = checkTargets.some(
    (item) => checkResults[item.original.id]?.key !== item.key,
  );
  const dashboards = useMemo(
    () =>
      incomingDocs.map(({ original, incoming, key, moved }) => {
        const existing = current.dashboards.find(
          (item) => item.document.id === original.id,
        );
        const comparison = reviewDashboard(incoming, existing);
        const action = selectedAction(dashboardChoices, original.id) ?? "copy";
        const complete = !!remaining && !remaining.includes(original.id);
        const entry = checkResults[original.id];
        const checked = entry?.key === key ? entry.check : undefined;
        // Name only the actions this dashboard can take: Keep needs an existing saved dashboard.
        const keepAvailable =
          !!existing && selectedAction(lockedActions, original.id) !== "copy";
        const checkIssue =
          !complete && action !== "keep" && checked?.status === "done" && hasErrors(checked.report)
            ? `Saving this dashboard would be rejected while its checks list errors. ${keepAvailable ? "Fix the source, or choose Keep existing." : "Fix the source before importing it."}`
            : undefined;
        const issue =
          (!complete && action === "keep" && !existing
            ? "This dashboard is no longer available to keep. Refresh the comparison."
            : !complete && action === "replace" && !comparison.canReplace
              ? comparison.replaceBlockedReason
              : undefined) ?? checkIssue;
        return { original, incoming, existing, comparison, action, complete, issue, checked, moved };
      }),
    [incomingDocs, current, dashboardChoices, remaining, checkResults, lockedActions],
  );
  const usesLibrary = !!activeBundle?.dashboards.some((document) =>
    document.widgets.some(
      (widget) =>
        widget.queryRef ||
        widget.options?.tooltipView?.source?.type === "saved",
    ),
  );
  const libraryUnavailable =
    !onReviewBundle && usesLibrary && (library.loading || !!library.error);
  const issues = [
    ...dashboards.map((item) => item.issue),
    ...queries.map((item) => item.issue),
  ].filter(Boolean);
  const blocked =
    !review ||
    !onImportBundle ||
    !mapped.ready ||
    !!libraryUnavailable ||
    loading ||
    !!snapshotError ||
    importing ||
    refreshing ||
    issues.length > 0 ||
    checksPending;
  const allCopies = pending.every(
    (document) =>
      (selectedAction(dashboardChoices, document.id) ?? "copy") === "copy",
  );

  function clearReview() {
    generation.current++;
    setReview(undefined);
    setRemaining(undefined);
    setSaveFindings(new Map());
    setAttempted(false);
    setQueryChoices({});
    setDashboardChoices({});
    setLockedActions({});
    setError("");
    setMessage("");
  }
  function preview(text = source, kind = format) {
    try {
      const next = prepare(text, kind);
      clearReview();
      setMapping(initialMapping(next.bundle, providers));
      setReview(next);
    } catch (error) {
      clearReview();
      setError(
        error instanceof Error ? error.message : "Invalid dashboard bundle.",
      );
    }
  }
  function clearReplacementChoices() {
    setQueryChoices((previous) =>
      Object.fromEntries(
        Object.entries(previous).filter(([, action]) => action !== "replace"),
      ),
    );
    setDashboardChoices((previous) =>
      Object.fromEntries(
        Object.entries(previous).map(([id, action]) => [
          id,
          action === "replace" ? "keep" : action,
        ]),
      ),
    );
  }
  async function refreshReview() {
    if (!review) return;
    const sessionId = review.sessionId;
    setRefreshing(true);
    setError("");
    try {
      if (onReviewBundle) {
        const value = await onReviewBundle(review.bundle);
        setSnapshot({ sessionId, value });
      } else await onRefreshQueries?.();
      clearReplacementChoices();
      setMessage(
        "Comparison refreshed. Choose Replace again if needed. Completed decisions and the retry session are kept.",
      );
    } catch (error) {
      setError(
        error instanceof Error
          ? error.message
          : "Could not refresh the comparison.",
      );
    } finally {
      setRefreshing(false);
    }
  }
  async function importBundle() {
    if (!review || !onImportBundle || blocked) return;
    const request: BundleImportRequest = {
      sessionId: review.sessionId,
      bundle: review.bundle,
      providerMapping: mapping,
      queryChoices: Object.fromEntries(
        queries
          .filter((item) => item.action)
          .map((item) => [item.original.id, item.action!]),
      ),
      dashboardChoices: Object.fromEntries(
        dashboards.map((item) => [item.original.id, item.action]),
      ),
      dashboardBaselines: Object.fromEntries(
        dashboards
          .filter((item) => item.comparison.baseline)
          .map((item) => [item.original.id, item.comparison.baseline!]),
      ),
      queryBaselines: Object.fromEntries(
        queries
          .filter((item) => item.comparison.baseline)
          .map((item) => [item.original.id, item.comparison.baseline!]),
      ),
    };
    setAttempted(true);
    setImporting(true);
    onBusyChange?.(true);
    setError("");
    setSaveFindings(new Map());
    try {
      const result = await onImportBundle(request);
      setMessage(
        `${result.totalAdded} dashboard decision${result.totalAdded === 1 ? "" : "s"} completed. This attempt: ${result.added} created, ${result.dashboardsKept} kept, ${result.dashboardsReplaced} replaced. Saved queries: ${result.queriesAdded} created, ${result.queriesReused} kept, ${result.queriesReplaced} replaced.`,
      );
      setRemaining(result.failed.map((document) => document.id));
      if (result.dashboardTargetsLocked)
        setLockedActions(request.dashboardChoices ?? {});
      if (result.errors.length) setError(result.errors.join("\n"));
      setSaveFindings(
        new Map(
          (result.errorDetails ?? []).flatMap((failure) =>
            failure.dashboardId && failure.checks ? [[failure.dashboardId, failure.checks] as const] : [],
          ),
        ),
      );
      if (result.complete) {
        setReview(undefined);
        setSource("");
        setAttempted(false);
      }
    } catch (error) {
      setError(
        error instanceof Error
          ? error.message
          : "Import failed. Your review is preserved; retry when the problem is resolved.",
      );
    } finally {
      setImporting(false);
      onBusyChange?.(false);
    }
  }
  return (
    <section className={styles.panel} aria-label="Portable dashboard import">
      <h3>Import dashboards</h3>
      <p>
        Review saved and incoming definitions. Keep what is here, replace a
        saved version, or create a copy with new links.
      </p>
      <fieldset disabled={importing || refreshing || loading}>
        <div className={styles.actions}>
          <GammaSelect
            aria-label="Library import format"
            disabled={importing || refreshing || loading || attempted}
            value={format}
            onValueChange={(value) => {
              clearReview();
              setFormat(value as DocumentFormat);
            }}
            options={[
              { value: "yaml", label: "YAML" },
              { value: "json", label: "JSON" },
            ]}
          />
          <GammaButton
            size="sm"
            variant="secondary"
            disabled={attempted}
            onClick={() => file.current?.click()}
          >
            <FileUp size={14} /> Choose file
          </GammaButton>
        </div>
        <GammaInput
          ref={file}
          type="file"
          hidden
          accept=".json,.yaml,.yml"
          aria-label="Choose dashboard bundle"
          onChange={async (event) => {
            const input = event.target,
              selected = input.files?.[0];
            input.value = "";
            if (!selected) return;
            clearReview();
            const token = ++generation.current;
            if (selected.size > MAX_LIBRARY_BYTES) {
              setError("Libraries must be smaller than 4 MiB.");
              return;
            }
            try {
              const text = await selected.text();
              if (token !== generation.current) return;
              const kind = selected.name.endsWith(".json") ? "json" : "yaml";
              setSource(text);
              setFormat(kind);
              preview(text, kind);
            } catch {
              if (token === generation.current)
                setError("Could not read the file. Choose it again.");
            }
          }}
        />
        <label>
          Dashboard or library document
          <GammaTextarea
            aria-label="Library import source"
            spellCheck={false}
            value={source}
            disabled={attempted}
            onChange={(event) => {
              clearReview();
              setSource(event.target.value);
            }}
            placeholder="Paste JSON or YAML…"
          />
        </label>
        <GammaButton
          size="sm"
          variant="secondary"
          disabled={!source.trim() || attempted}
          onClick={() => preview()}
        >
          Review import
        </GammaButton>
        {review && (
          <div className={styles.review} aria-label="Import review">
            <h4>
              {review.bundle.dashboards.length} dashboard
              {review.bundle.dashboards.length === 1 ? "" : "s"}
              {review.bundle.savedQueries &&
                ` · ${review.bundle.savedQueries.length} saved quer${review.bundle.savedQueries.length === 1 ? "y" : "ies"}`}
            </h4>
            {loading && (
              <p role="status">Loading saved versions for comparison…</p>
            )}
            <div aria-label="Dashboard review">
              {dashboards.map((item) => (
                <div className={styles.query} key={item.original.id}>
                  <h4>
                    <strong>{item.original.title}</strong>
                  </h4>
                  <code>{item.original.id}</code>
                  <p>
                    {item.original.folder || "Workspace root"} ·{" "}
                    {item.original.widgets.length} widget
                    {item.original.widgets.length === 1 ? "" : "s"}
                    {item.complete
                      ? " · Completed"
                      : item.comparison.status === "new"
                        ? " · New dashboard"
                        : item.comparison.status === "identical"
                          ? " · Identical saved version"
                          : " · Different saved version"}
                  </p>
                  <label>
                    Dashboard action
                    <GammaSelect
                      aria-label={`Import dashboard ${item.original.title}`}
                      value={item.action}
                      disabled={
                        item.complete || importing || refreshing || loading
                      }
                      onValueChange={(value) =>
                        setDashboardChoices((previous) => ({
                          ...previous,
                          [item.original.id]: value as ImportAction,
                        }))
                      }
                      options={[
                        {
                          value: "keep",
                          label: "Keep existing",
                          disabled:
                            !item.existing ||
                            selectedAction(lockedActions, item.original.id) ===
                              "copy",
                          description:
                            "Keep the saved dashboard and skip its incoming query dependencies.",
                        },
                        {
                          value: "replace",
                          label: "Replace existing",
                          disabled:
                            !item.comparison.canReplace ||
                            !onReviewBundle ||
                            selectedAction(lockedActions, item.original.id) ===
                              "copy",
                          description:
                            "Update the saved dashboard at its existing ID.",
                        },
                        {
                          value: "copy",
                          label: copyLabel,
                          disabled:
                            !!selectedAction(lockedActions, item.original.id) &&
                            selectedAction(lockedActions, item.original.id) !==
                              "copy",
                          description: "Create a dashboard with a new ID.",
                        },
                      ]}
                    />
                  </label>
                  {item.action === "replace" && (
                    <p className={styles.warning}>
                      Replaces this saved dashboard. Links to its ID will open
                      the incoming version.
                    </p>
                  )}
                  {item.issue && (
                    <p role="alert" className={styles.error}>
                      {item.issue}
                    </p>
                  )}
                  {item.action !== "keep" && item.moved > 0 && (
                    <p>
                      {item.moved === 1
                        ? "1 widget in this source is stored at a different position: the canvas closes an overlap or gap when it saves."
                        : `${item.moved} widgets in this source are stored at different positions: the canvas closes overlaps or gaps when it saves.`}
                    </p>
                  )}
                  {validateDocument && item.action !== "keep" && !item.complete && (
                    item.checked?.status === "done" ? (
                      <ChecksList
                        label={`Checks for ${item.original.title}`}
                        report={item.checked.report}
                        dashboard={item.checked.document}
                        headingLevel={5}
                      />
                    ) : item.checked?.status === "failed" ? (
                      <p role="status">
                        Could not check this dashboard: {item.checked.message}. Saving still validates it on the server.
                      </p>
                    ) : (
                      <p role="status">Checking this dashboard…</p>
                    )
                  )}
                  {saveFindings.get(item.original.id) && (
                    <ChecksList
                      label={`Save checks for ${item.original.title}`}
                      report={saveFindings.get(item.original.id)!}
                      dashboard={item.original}
                      headingLevel={5}
                    />
                  )}
                  {preflightFetcher && item.action !== "keep" && !item.complete && (
                    <GammaDisclosure title={`Target preflight for ${item.original.title}`}>
                      <TargetPreflightPanel
                        dashboard={item.original}
                        providers={providers}
                        providerMapping={mapping}
                        savedQueries={review.bundle.savedQueries}
                        fetcher={preflightFetcher}
                      />
                    </GammaDisclosure>
                  )}
                  {item.existing && !item.complete && (
                    <Comparison
                      name={item.original.title}
                      diff={item.comparison.diff}
                    />
                  )}
                </div>
              ))}
            </div>
            {[...requirements].map(([id, kinds]) => {
              const source = sourceProviders.find((provider) => provider.id === id);
              const name = source?.name ?? id;
              const descriptionId = source?.description
                ? `source-requirement-${id}`
                : undefined;
              return (
                <label key={id}>
                  Connect {name}
                  {source?.description && (
                    <small id={descriptionId}>{source.description}</small>
                  )}
                  <GammaSelect
                    aria-label={`Connect ${name}`}
                    aria-describedby={descriptionId}
                    disabled={importing || refreshing || loading}
                    value={mapping[id] ?? ""}
                    onValueChange={(value) => {
                      setMapping((previous) =>
                        Object.assign(Object.create(null), previous, {
                          [id]: value,
                        }),
                      );
                    }}
                    placeholder="Choose a data source"
                    searchable
                    options={providers
                      .filter((provider) =>
                        [...kinds].every((kind) =>
                          providerSatisfies(provider, kind),
                        ),
                      )
                      .map((provider) => ({
                        value: provider.id,
                        label: provider.name,
                        icon: <ProviderIcon type={provider.type} />,
                      }))}
                  />
                </label>
              );
            })}
            {!!queries.length && (
              <div className={styles.queries} aria-label="Saved query review">
                <h4>
                  {remaining
                    ? "Saved queries for remaining dashboards"
                    : "Saved queries"}
                </h4>
                {queries.map((item) => (
                  <div className={styles.query} key={item.original.id}>
                    <strong>{item.original.name}</strong>
                    <code>{item.original.id}</code>
                    <p>
                      {item.comparison.status === "new"
                        ? "New query. Its ID will be preserved unless you choose a copy."
                        : item.comparison.status === "identical"
                          ? "An identical query already exists in this workspace."
                          : "This ID belongs to a different query. Compare the definitions before choosing."}
                    </p>
                    <label>
                      Query action
                      <GammaSelect
                        aria-label={`Import query ${item.original.name}`}
                        disabled={importing || refreshing || loading}
                        value={item.action ?? "create"}
                        onValueChange={(value) =>
                          setQueryChoices((previous) => {
                            const next = { ...previous };
                            if (value === "create")
                              delete next[item.original.id];
                            else next[item.original.id] = value as ImportAction;
                            return next;
                          })
                        }
                        options={[
                          ...(item.comparison.status === "new"
                            ? [
                                {
                                  value: "create",
                                  label: "Create query",
                                  description:
                                    "Preserve the original query ID.",
                                },
                              ]
                            : []),
                          {
                            value: "keep",
                            label: "Keep existing",
                            disabled: !item.existing || !item.keep?.compatible,
                            description:
                              "Use the saved query without changing its definition.",
                          },
                          {
                            value: "replace",
                            label: "Replace existing",
                            disabled: !!item.replaceReason,
                            description:
                              "Update the query for every dashboard that uses it.",
                          },
                          {
                            value: "copy",
                            label: copyLabel,
                            description:
                              "Create a new ID; imported main-widget and tooltip links will point to that copy.",
                          },
                        ]}
                      />
                    </label>
                    {item.existing && !item.keep?.compatible && (
                      <p>Keep unavailable: {item.keep?.reason}</p>
                    )}
                    {item.existing && item.replaceReason && (
                      <p>Replace unavailable: {item.replaceReason}</p>
                    )}
                    {item.action === "replace" && (
                      <div
                        className={styles.warning}
                        role="note"
                        aria-label={`Replacement impact for ${item.original.name}`}
                      >
                        <strong>
                          Changes every dashboard using this query
                        </strong>
                        <p>
                          The existing query ID stays the same. This includes
                          dashboards outside this import.
                        </p>
                        {item.replacement?.affectedDashboardIds.length ? (
                          <ul>
                            {current.dashboards
                              .filter((saved) =>
                                item.replacement!.affectedDashboardIds.includes(
                                  saved.document.id,
                                ),
                              )
                              .map((saved) => (
                                <li key={saved.document.id}>
                                  {saved.document.title}
                                </li>
                              ))}
                          </ul>
                        ) : (
                          <p>No saved dashboards currently use this query.</p>
                        )}
                      </div>
                    )}
                    {item.issue && (
                      <p role="alert" className={styles.error}>
                        {item.issue}
                      </p>
                    )}
                    {item.existing && (
                      <Comparison
                        name={item.original.name}
                        diff={item.comparison.diff}
                      />
                    )}
                  </div>
                ))}
              </div>
            )}
            {activeBundle?.savedQueries === undefined && usesLibrary && (
              <p>
                Legacy document: saved query definitions are not included. Its
                links must resolve in this workspace.
              </p>
            )}
            {libraryUnavailable && (
              <p role="alert">
                {library.loading
                  ? "Loading the saved query library before import…"
                  : `Saved query library unavailable: ${library.error}`}
              </p>
            )}
            {snapshotError && (
              <p role="alert" className={styles.error}>
                {snapshotError}
              </p>
            )}
            {!mapped.ready && <p>{mapped.error}</p>}
            {attempted && (
              <p>
                Retry skips completed dashboards. Changes apply to remaining
                dashboards; completed decisions are kept. {pending.length}{" "}
                dashboard{pending.length === 1 ? "" : "s"} remaining.
                {Object.keys(lockedActions).length > 0 &&
                  " Dashboard copy destinations are fixed to preserve saved links. You can still change Keep to Replace, query choices, and data sources."}
              </p>
            )}
            <GammaButton
              size="sm"
              variant="primary"
              disabled={blocked}
              onClick={importBundle}
            >
              {importing
                ? "Importing…"
                : allCopies
                  ? `Import ${pending.length} as new`
                  : "Import with these choices"}
            </GammaButton>
            {(onReviewBundle || onRefreshQueries) && (
              <GammaButton
                size="sm"
                variant="secondary"
                disabled={importing || refreshing || loading}
                onClick={refreshReview}
              >
                <RefreshCw size={14} />
                {onReviewBundle
                  ? "Refresh comparison"
                  : "Refresh query library"}
              </GammaButton>
            )}
          </div>
        )}
        {attempted && (
          <GammaButton
            size="sm"
            variant="quiet"
            onClick={() => {
              clearReview();
              setSource("");
            }}
          >
            Review a different document
          </GammaButton>
        )}
      </fieldset>
      {message && <p role="status">{message}</p>}
      {error && (
        <p role="alert" className={styles.error}>
          {error}
        </p>
      )}
    </section>
  );
}
