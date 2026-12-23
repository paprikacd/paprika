import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { InsightsClient } from "./client";
import type { ExplorerSeed } from "./saved-query-context";
import {
  preferredProvider,
  type Dashboard,
  type Provider,
  type QueryResult,
  type SavedQuery,
  type SavedQueryEntry,
} from "./schema";
import { resolveSavedQueryTemplate } from "./saved-queries";
import { fingerprint, fromQuery, message, newQuery, readDraft, type Draft, type ParameterDraft } from "./explorer-draft";
import { summarizeExplorerResult } from "./explorer-result-summary";
import { buildSourceCompatibilityReport, detectMetricName, type PrometheusMetricInfo } from "./source-compatibility";
import { assertProviderQueryTemplate } from "./provider-query-template";
import { dashboardRange, type TimeRangeChoice } from "./time-range";
import type { FetchTrace } from "./trace-fetcher";
import { useConfirmation } from "./gamma/confirmation";
import { DEFAULT_TARGET_POINTS, queryStep } from "./query-step";

/** The last answer, with the question and the window it was asked for. */
export interface ExecutedQuery {
  key: string;
  query: SavedQuery;
  result: QueryResult;
  start: number;
  end: number;
  /** Seconds between points, as asked. */
  step: number;
  at: Date;
}

export interface ExplorerProps {
  client: InsightsClient;
  providers: Provider[];
  queries: SavedQueryEntry[];
  onQueriesChange: (entries: SavedQueryEntry[]) => void;
  onUse: (query: SavedQuery) => void;
  onClose: () => void;
  initialProviderId?: string;
  initialSeed?: ExplorerSeed;
  active?: boolean;
  onDirtyChange?: (dirty: boolean) => void;
}

/** What Explore holds: the question being written, its saved copy, and the last answer. */
export function useExplorer({
  client,
  providers,
  queries,
  onQueriesChange,
  onUse,
  initialProviderId,
  initialSeed,
  active = true,
  onDirtyChange,
}: ExplorerProps) {
  const [draft, setDraft] = useState<Draft>(() => {
    const base = newQuery(
      providers.find((provider) => provider.id === (initialSeed?.providerId ?? initialProviderId)) ??
        preferredProvider(providers, () => true),
    );
    return fromQuery(initialSeed ? { ...base, kind: initialSeed.kind, query: initialSeed.query } : base);
  });
  const [baseline, setBaseline] = useState(() => fingerprint(draft));
  const [persisted, setPersisted] = useState<SavedQueryEntry>();
  const [detailsTab, setDetailsTab] = useState("overview");
  const [testValues, setTestValues] = useState<Record<string, string>>({});
  const [time, setTime] = useState<Dashboard>(() => ({
    schemaVersion: 1,
    id: "explore",
    title: "Explore",
    timeRange: "1h",
    refreshInterval: 0,
    widgets: [],
    // A seeded search covers the chart's brushed range, so its traces are the ones the chart region names.
    ...(initialSeed ? { customTimeRange: { from: new Date(initialSeed.start).toISOString(), to: new Date(initialSeed.end).toISOString() } } : {}),
  }));
  const [view, setView] = useState<string>("timeseries");
  const [queryValid, setQueryValid] = useState(true);
  const [busy, setBusy] = useState(false);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState("");
  const [saveRecovery, setSaveRecovery] = useState(false);
  const [notice, setNotice] = useState("");
  const [runError, setRunError] = useState<{ key: string; message: string }>();
  const [runNotice, setRunNotice] = useState("");
  const [executed, setExecuted] = useState<ExecutedQuery>();
  const [executedMetricInfo, setExecutedMetricInfo] = useState<{
    key: string;
    info: PrometheusMetricInfo;
  }>();
  const controller = useRef<AbortController | null>(null);
  const copyAttempt = useRef<{ key: string; id: string } | null>(null);
  const alive = useRef(true);
  const currentQueries = useRef(queries);
  useEffect(() => {
    currentQueries.current = queries;
  }, [queries]);
  const confirmation = useConfirmation();
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
      controller.current?.abort();
    };
  }, []);
  useEffect(() => {
    if (!active) {
      controller.current?.abort();
    }
  }, [active]);
  if (!active && running) setRunning(false);
  const dirty = fingerprint(draft) !== baseline;
  useEffect(() => { onDirtyChange?.(dirty) }, [dirty, onDirtyChange]);
  const remoteEntry =
    persisted && queries.find((query) => query.id === persisted.id);
  useEffect(() => {
    // A same-content rewrite may change the server's byte-level ETag. A clean
    // editor can adopt that revision without resetting test values or results.
    if (dirty || busy || !persisted || !remoteEntry || persisted.etag === remoteEntry.etag ||
      fingerprint({ ...persisted, etag: undefined }) !== fingerprint({ ...remoteEntry, etag: undefined })) return;
    let active = true;
    queueMicrotask(() => { if (active) setPersisted(remoteEntry); });
    return () => { active = false; };
  }, [dirty, busy, persisted, remoteEntry]);
  const remoteChanged =
    !!persisted &&
    (!remoteEntry || fingerprint(remoteEntry) !== fingerprint(persisted));
  const provider = providers.find((item) => item.id === draft.query.providerId);
  const library = queries.filter(
    (query) => query.providerId === draft.query.providerId,
  );
  const executionKey = fingerprint([
    draft.query.providerId,
    draft.query.kind,
    draft.query.query,
    draft.parameters,
    testValues,
    time.timeRange,
    time.customTimeRange,
  ]);
  const stale = !!executed && executed.key !== executionKey;
  // Errors describe the exact inputs that were run. Editing a test value or
  // time range must not leave a previous request's failure on the new draft.
  const activeRunError = runError?.key === executionKey ? runError.message : "";
  const resultSummary = useMemo(() => executed ? summarizeExplorerResult(executed.query.kind, executed.result) : undefined, [executed]);
  useEffect(() => {
    if (!executed || executed.query.kind !== "metrics") return;
    const prov = providers.find((item) => item.id === executed.query.providerId);
    if (prov?.type !== "prometheus") return;
    const metric = detectMetricName(executed.query.query, executed.result);
    if (!metric) return;
    const abort = new AbortController();
    const key = executed.key;
    client
      .metadata(executed.query.providerId, { kind: "metric_metadata", metric }, abort.signal)
      .then((res) => {
        if (!abort.signal.aborted && res?.metricInfo) {
          setExecutedMetricInfo({ key, info: res.metricInfo });
        }
      })
      .catch(() => {
        /* Metadata enrichment is best-effort and never blocks query previews. */
      });
    return () => {
      abort.abort();
    };
  }, [client, executed, providers]);
  const compatibilityReport = useMemo(() => {
    if (!executed) return undefined;
    const prov = providers.find((item) => item.id === executed.query.providerId);
    return buildSourceCompatibilityReport({
      providerId: executed.query.providerId,
      providerKind: prov?.type ?? "unknown",
      dataKind: executed.query.kind,
      query: executed.query.query,
      result: executed.result,
      metricInfo: executedMetricInfo?.key === executed.key ? executedMetricInfo.info : undefined,
    });
  }, [executed, executedMetricInfo, providers]);
  // A trace found by the search is read whole from the same source and window.
  const fetchTrace = useCallback<FetchTrace>((traceId, signal) => {
    if (!executed) return Promise.reject(new Error("Run the search first."));
    const { query, start, end, step } = executed;
    return client.query({ providerId: query.providerId, kind: "traces", query: query.query, start, end, step, traceId }, signal);
  }, [client, executed]);
  function cancel() {
    setRunNotice("");
    setRunError(undefined);
    controller.current?.abort();
    controller.current = null;
    setRunning(false);
  }
  function cancelByHand() {
    cancel();
    setRunNotice(executed ? "Query cancelled. Showing the previous successful result below." : "Query cancelled.");
  }
  function change(next: Draft) {
    cancel();
    setDraft(next);
    setRunError(undefined);
    setError("");
    setSaveRecovery(false);
    setNotice("");
  }
  function updateQuery(patch: Partial<SavedQuery>) {
    if (patch.kind && patch.kind !== draft.query.kind) setView(patch.kind === "records" ? "record-table" : "timeseries");
    change({ ...draft, query: { ...draft.query, ...patch } });
  }
  function updateParameter(index: number, patch: Partial<ParameterDraft>) {
    change({
      ...draft,
      parameters: draft.parameters.map((parameter, item) =>
        item === index ? { ...parameter, ...patch } : parameter,
      ),
    });
  }
  async function mayLeave() {
    return (
      !dirty ||
      (await confirmation.ask({
        title: "Discard query changes?",
        description:
          "Your unsaved query changes will be lost. Saved queries will remain unchanged.",
        action: "Discard changes",
      }))
    );
  }
  function load(query: SavedQuery, entry?: SavedQueryEntry) {
    cancel();
    setDetailsTab("overview");
    setView(query.kind === "records" ? "record-table" : "timeseries");
    const next = fromQuery(query);
    setDraft(next);
    setBaseline(fingerprint(next));
    setPersisted(entry);
    setTestValues({});
    setError("");
    setSaveRecovery(false);
    setNotice("");
    setRunError(undefined);
    setExecuted(undefined);
  }
  async function select(id: string) {
    if (id === persisted?.id) return;
    const query = queries.find((item) => item.id === id);
    if (!query || busy || !(await mayLeave()) || !alive.current) return;
    const document = { ...query };
    delete document.etag;
    load(document, query);
  }
  function publish(entry: SavedQueryEntry) {
    const next = [
      ...currentQueries.current.filter((query) => query.id !== entry.id),
      entry,
    ].sort((a, b) => a.name.localeCompare(b.name));
    currentQueries.current = next;
    onQueriesChange(next);
  }
  async function save(copy = false) {
    if (busy || !queryValid) return;
    setSaveRecovery(false);
    let query: SavedQuery;
    try {
      query = readDraft(draft);
      assertProviderQueryTemplate(provider?.type, query.query);
    } catch (error) {
      setError(message(error));
      return;
    }
    if (copy) {
      const key = fingerprint(query);
      if (copyAttempt.current?.key !== key)
        copyAttempt.current = { key, id: `query-${crypto.randomUUID()}` };
      query = {
        ...query,
        id: copyAttempt.current.id,
        name: `${query.name.slice(0, 113)} (copy)`,
      };
    }
    setBusy(true);
    setError("");
    setNotice("");
    try {
      let etag: string | undefined;
      try {
        etag = await client.saveSavedQuery(
          query,
          copy ? undefined : persisted?.etag,
        );
      } catch (saveError) {
        // A response may be lost after the server commits. Recover only an exact
        // document match; a different remote version remains a visible conflict.
        let confirmed:
          Awaited<ReturnType<InsightsClient["getSavedQuery"]>> | undefined;
        try {
          confirmed = await client.getSavedQuery(query.id);
        } catch {
          /* Keep the original error. */
        }
        if (!confirmed || fingerprint(confirmed.query) !== fingerprint(query))
          throw saveError;
        etag = confirmed.etag;
      }
      if (!alive.current) return;
      const entry = { ...query, etag };
      publish(entry);
      const next = fromQuery(query);
      setDraft(next);
      setBaseline(fingerprint(next));
      setPersisted(entry);
      setNotice(
        copy
          ? "Saved a separate copy."
          : "Query saved.",
      );
    } catch (error) {
      if (alive.current) { setError(message(error)); setSaveRecovery(true); }
    } finally {
      if (alive.current) setBusy(false);
    }
  }
  async function reload() {
    if (!persisted || busy || !(await mayLeave()) || !alive.current) return;
    setBusy(true);
    setError("");
    setSaveRecovery(false);
    setNotice("");
    try {
      const latest = await client.getSavedQuery(persisted.id);
      if (alive.current) {
        const entry = { ...latest.query, etag: latest.etag };
        publish(entry);
        load(latest.query, entry);
        setNotice("Loaded the latest saved version.");
      }
    } catch (error) {
      if (alive.current) setError(message(error));
    } finally {
      if (alive.current) setBusy(false);
    }
  }
  async function remove() {
    if (
      !persisted ||
      busy ||
      !(await confirmation.ask({
        title: `Delete “${persisted.name}”?`,
        description:
          "Saved dashboards must stop using this query before it can be deleted. Remove or replace their references first. Deletion cannot be undone.",
        action: "Delete saved query",
      })) ||
      !alive.current
    )
      return;
    setBusy(true);
    setError("");
    setSaveRecovery(false);
    setNotice("");
    try {
      await client.removeSavedQuery(persisted.id, persisted.etag);
      if (alive.current) {
        const next = currentQueries.current.filter(
          (query) => query.id !== persisted.id,
        );
        currentQueries.current = next;
        onQueriesChange(next);
        load(newQuery(provider));
        setNotice("Saved query deleted.");
      }
    } catch (error) {
      if (alive.current) setError(message(error));
    } finally {
      if (alive.current) setBusy(false);
    }
  }
  async function run() {
    if (!active || !queryValid) return;
    cancel();
    setRunError(undefined);
    let request: AbortController | undefined;
    try {
      // Names are required to save, but an ad-hoc query can run before naming it.
      const query = readDraft({
        ...draft,
        query: {
          ...draft.query,
          name: draft.query.name.trim() || "Untitled query",
        },
      });
      if (!provider?.capabilities.includes(query.kind))
        throw new Error(
          "Choose an available data source that supports this query.",
        );
      assertProviderQueryTemplate(provider?.type, query.query);
      const values = Object.fromEntries(
        (query.parameters ?? [])
          .filter((parameter) => Object.hasOwn(testValues, parameter.name))
          .map((parameter) => [parameter.name, testValues[parameter.name]]),
      );
      const resolved = {
        ...query,
        query: resolveSavedQueryTemplate(query, values),
      };
      const range = dashboardRange(
        time,
        Math.floor(new Date().getTime() / 1000),
      );
      const step = queryStep(range.end - range.start, DEFAULT_TARGET_POINTS, provider?.minStepSeconds);
      request = new AbortController();
      controller.current = request;
      setRunning(true);
      const result = await client.query(
        {
          providerId: query.providerId,
          kind: query.kind,
          query: resolved.query,
          ...range,
          step,
        },
        request.signal,
      );
      if (!request.signal.aborted && alive.current)
        setExecuted({ key: executionKey, query: resolved, result, ...range, step, at: new Date() });
    } catch (error) {
      if (alive.current && !request?.signal.aborted)
        setRunError({ key: executionKey, message: message(error) });
    } finally {
      if (alive.current && (!request || controller.current === request))
        setRunning(false);
    }
  }
  async function startOver() {
    if ((await mayLeave()) && alive.current) load(newQuery(provider));
  }
  async function chooseProvider(id: string) {
    if (id === draft.query.providerId) return;
    if ((await mayLeave()) && alive.current) load(newQuery(providers.find((item) => item.id === id)));
  }
  function setTestValue(name: string, value: string | undefined) {
    cancel();
    setTestValues(value === undefined
      ? Object.fromEntries(Object.entries(testValues).filter(([key]) => key !== name))
      : { ...testValues, [name]: value });
  }
  function addParameter() {
    change({ ...draft, parameters: [...draft.parameters, { name: "", label: "", type: "string", hasDefault: false, defaultText: "" }] });
  }
  function removeParameter(index: number) {
    change({ ...draft, parameters: draft.parameters.filter((_, item) => item !== index) });
  }
  function use() {
    if (!persisted) return;
    setSaveRecovery(false);
    setNotice("");
    try {
      const document = { ...persisted };
      delete document.etag;
      onUse(document);
    } catch (error) {
      setError(message(error));
    }
  }
  return {
    draft, provider, library, persisted, dirty, remoteChanged, busy, queryValid, setQueryValid,
    updateQuery, updateParameter, addParameter, removeParameter, startOver, chooseProvider, select,
    detailsTab, setDetailsTab, testValues, setTestValue,
    time, setTime: (next: TimeRangeChoice) => { cancel(); setTime({ ...time, ...next }); },
    view, setView,
    running, run, cancel, cancelByHand, runNotice, activeRunError, executed, stale, resultSummary, compatibilityReport, fetchTrace,
    save, reload, remove, use, error, saveRecovery, notice,
    confirmation,
  };
}
