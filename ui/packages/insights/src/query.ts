"use client";

import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  widgetKind,
  type QueryRequest,
  type QueryResult,
  type Widget,
} from "./schema";
import { jitter, REPLAY_DELAY_CAP_MS } from "./replay-timing";
import { parseSloConfig } from "./slo-config";
import { compileSloQuery, sloStep, sloSummaryPluginId } from "./slo";
import {
  createQueryDiagnosticLedger,
  diagnosticFailure,
  diagnosticResult,
  resultCounts,
  type QueryDiagnosticStore,
  type QueryExecutionReceipt,
} from "./query-diagnostics";

// InsightsQueryError (client.ts) carries the machine code of a failed query. It
// is read by shape so this module does not import the client and its generated
// protobuf modules: the widget lab type-checks query.ts without them.
function queryErrorCodeOf(error: unknown): string | null {
  if (!(error instanceof Error) || error.name !== "InsightsQueryError") return null;
  const code = (error as { code?: unknown }).code;
  return typeof code === "string" ? code : null;
}

/**
 * Which queue a call waits in. Interactive calls (a widget the viewer is looking
 * at) start before background calls (prefetch and warm-up work).
 */
export type QueryPriority = "interactive" | "background";

export interface QueryCallOptions {
  /** Defaults to "interactive". */
  priority?: QueryPriority;
  /** Set by the series store. Copied onto the receipt of the execution this call starts. */
  receipt?: { reuse: "tail"; reusedPoints: number };
}

/** The transport a scheduler runs. */
export type QuerySource = (request: QueryRequest, signal: AbortSignal) => Promise<QueryResult>;

/** What the series cache holds and has refused. A fetcher that keeps no cache has none to report. */
export interface QueryCacheStats { identities: number; samples: number; bytes: number; mismatches: number; unmergeable: number }

export type QueryFetcher = ((
  request: QueryRequest,
  signal: AbortSignal,
  options?: QueryCallOptions,
) => Promise<QueryResult>) & {
  /**
   * Stable identity of the resolved query: what it asks for once bindings and variables apply, with binding errors
   * included. The time window (start, end, step) is not part of it: a window moves a series, it does not change it.
   */
  requestIdentity?: (request: QueryRequest) => string;
  /** Changes when the underlying provider/scheduler is invalidated. */
  requestRevision?: QueryFetcher;
  /** Passive, bounded execution history owned by the authenticated scheduler. */
  diagnostics?: QueryDiagnosticStore;
  /** Adds a receipt for an answer that made no request. A scheduler provides it. */
  record?: (request: QueryRequest, data: QueryResult, reusedPoints: number) => void;
  /** What the series cache holds and has refused. A series store provides it. */
  cacheStats?: () => QueryCacheStats;
};

/** The request without its window. Requests that differ only in start, end or step are one series. */
function withoutWindow(request: QueryRequest): Partial<QueryRequest> {
  const series: Partial<QueryRequest> = { ...request };
  delete series.start;
  delete series.end;
  delete series.step;
  return series;
}

/** Keep query resolution authoritative while allowing unrelated variable
 * changes to retain an unchanged result and its interaction state. */
export function createResolvedQueryFetcher(scheduler: QueryFetcher, resolve: (request: QueryRequest) => QueryRequest): QueryFetcher {
  const fetcher: QueryFetcher = async (request, signal, options) => scheduler(resolve(request), signal, options);
  fetcher.requestRevision = scheduler;
  fetcher.diagnostics = scheduler.diagnostics;
  fetcher.cacheStats = scheduler.cacheStats;
  // The record names the resolved request, as the receipts of executions do.
  const record = scheduler.record;
  if (record) fetcher.record = (request, data, reusedPoints) => record(resolve(request), data, reusedPoints);
  fetcher.requestIdentity = request => {
    try { return JSON.stringify(["resolved", withoutWindow(resolve(request))]); }
    catch (error) { return JSON.stringify(["error", error instanceof Error ? error.message : "Invalid query"]); }
  };
  return fetcher;
}

/** Exact request ownership, shared by primary observations and recorded events. */
export function queryIdentity(request: QueryRequest, fetcher: QueryFetcher) {
  const resolved = fetcher.requestIdentity?.(request);
  const revision = fetcher.requestIdentity ? fetcher.requestRevision ?? fetcher : fetcher;
  const key = JSON.stringify([
    request.providerId, request.query, request.kind, request.start, request.end,
    request.step, request.queryRef, request.traceId, resolved,
  ]);
  return { key, resolved, revision };
}

interface QuerySubscriber {
  resolve: (data: QueryResult) => void;
  reject: (reason: unknown) => void;
  signal: AbortSignal;
  abort: () => void;
}

interface PendingQuery {
  key: string;
  receiptId: string;
  queuedAtMs: number;
  startedAtMs?: number;
  finished: boolean;
  request: QueryRequest;
  controller: AbortController;
  subscribers: Set<QuerySubscriber>;
  /** Interactive entries start before background ones. A joining interactive call upgrades a queued entry. */
  priority: QueryPriority;
  /** Capacity refusals replayed so far, and the backoff they have cost. */
  attempts: number;
  capacityWaitMs: number;
  /** Set while the entry backs off after a refusal. It stays pending, so identical widgets still share it. */
  waiting: boolean;
  retryTimer?: ReturnType<typeof setTimeout>;
}

export interface QuerySchedulerOptions {
  concurrency?: number;
  cacheTTL?: number;
  cacheSize?: number;
  /** Recent execution receipts retained in memory (1..200, default 100). */
  diagnosticsLimit?: number;
  /** Capacity refusals replayed per query before the error settles (default 3). */
  capacityReplays?: number;
  /** Longest total backoff a query may spend on capacity refusals (default 30 s). */
  maxCapacityWaitMs?: number;
}

/** The Retry-After and gateway limit scope of an admission 429 from the query route, or undefined for any other error. */
function capacityRefusal(error: unknown): { retryAfter: string | null; limitScope?: string } | undefined {
  if (!error || typeof error !== "object" || (error as { status?: unknown }).status !== 429) return undefined;
  const { retryAfter, limitScope } = error as { retryAfter?: string | null; limitScope?: string };
  return { retryAfter: retryAfter ?? null, limitScope };
}

/**
 * The hold key for a refusal. Only a refusal that names the provider scope holds
 * just its own provider. Every other refusal holds the whole board: an edge,
 * budget, queue or principal limit applies to every provider, and so does
 * Insights' own query pool, which names no scope. A missing or unrecognised scope
 * (an older gateway) is treated the same way, so it never narrows a hold.
 */
const BOARD_HOLD = "*";
function holdKeyFor(providerId: string, limitScope: string | undefined): string {
  return limitScope === "provider" ? providerId : BOARD_HOLD;
}

/**
 * The backoff for a refusal, before jitter: the server's Retry-After, or the
 * exponential default. Undefined when it exceeds the replay cap, so the error
 * settles rather than the query waiting longer than the browser will replay.
 */
function capacityBackoffMs(retryAfter: string | null, attempt: number): number | undefined {
  let delay = 1000 * 2 ** attempt;
  const header = retryAfter?.trim();
  if (header) {
    const requested = /^\d+$/.test(header) ? Number(header) * 1000 :
      /^[A-Za-z]{3}, /.test(header) ? Date.parse(header) - Date.now() : NaN;
    if (!Number.isNaN(requested)) delay = Math.max(100, requested);
  }
  return delay <= REPLAY_DELAY_CAP_MS ? delay : undefined;
}

/**
 * Create one scheduler per authenticated Insights session. Identical widget
 * queries share a bounded request; cancellation detaches only that subscriber.
 * Credentials must never share a scheduler across different user sessions.
 */
export function createQueryScheduler(
  source: QuerySource,
  options: QuerySchedulerOptions = {},
): QueryFetcher {
  const concurrency = Math.max(
    1,
    Math.min(16, Math.floor(options.concurrency ?? 4)),
  );
  const cacheTTL = Math.max(0, options.cacheTTL ?? 5_000);
  const cacheSize = Math.max(
    0,
    Math.min(100, Math.floor(options.cacheSize ?? 100)),
  );
  const capacityReplays = Math.max(0, Math.floor(options.capacityReplays ?? 3));
  const maxCapacityWaitMs = Math.max(0, options.maxCapacityWaitMs ?? 30_000);
  const pending = new Map<string, PendingQuery>();
  const queue: PendingQuery[] = [];
  const cache = new Map<string, { data: QueryResult; expires: number; executionId: string }>();
  const diagnostics = createQueryDiagnosticLedger(options.diagnosticsLimit);
  /** Per provider, the Date.now() time until which its queued entries wait after a refusal. */
  const providerHolds = new Map<string, number>();
  let holdTimer: ReturnType<typeof setTimeout> | undefined;
  let active = 0;

  const aborted = () =>
    new DOMException("The query was cancelled.", "AbortError");

  function finish(entry: PendingQuery, outcome: Partial<QueryExecutionReceipt>) {
    // A provider that ignores AbortSignal must not turn a cancelled receipt
    // back into a success when it eventually settles.
    if (entry.finished) return;
    entry.finished = true;
    const finishedAtMs = performance.now();
    diagnostics.update(entry.receiptId, {
      ...outcome,
      finishedAtMs,
      queueMs: Math.max(0, (entry.startedAtMs ?? finishedAtMs) - entry.queuedAtMs),
      requestMs: entry.startedAtMs === undefined ? 0 : Math.max(0, finishedAtMs - entry.startedAtMs),
      totalMs: Math.max(0, finishedAtMs - entry.queuedAtMs),
    });
  }

  function settle(entry: PendingQuery, outcome: { data: QueryResult } | { error: unknown }) {
    clearRetryTimer(entry);
    // Remove before resolving callers: a caller may immediately retry an error
    // before the running request's finally handler releases its slot.
    if (pending.get(entry.key) === entry) pending.delete(entry.key);
    finish(entry, "error" in outcome ? diagnosticFailure(outcome.error) : diagnosticResult(outcome.data));
    for (const subscriber of entry.subscribers) {
      subscriber.signal.removeEventListener("abort", subscriber.abort);
      if ("error" in outcome) subscriber.reject(outcome.error);
      else subscriber.resolve(outcome.data);
    }
    entry.subscribers.clear();
  }

  function clearRetryTimer(entry: PendingQuery) {
    if (entry.retryTimer !== undefined) clearTimeout(entry.retryTimer);
    entry.retryTimer = undefined;
    entry.waiting = false;
  }

  /**
   * A capacity refusal releases the entry's execution slot at once and re-queues
   * it, at the front, after the jittered backoff. The timer then calls drain. Returns
   * false when the refusal must settle instead (not a 429, out of replays or time,
   * or no caller still waits).
   */
  function requeueCapacity(entry: PendingQuery, error: unknown): boolean {
    const refusal = capacityRefusal(error);
    if (!refusal || entry.finished || entry.controller.signal.aborted || !entry.subscribers.size) return false;
    if (entry.attempts >= capacityReplays) return false;
    const backoff = capacityBackoffMs(refusal.retryAfter, entry.attempts);
    if (backoff === undefined) return false;
    const delay = jitter(backoff);
    if (entry.capacityWaitMs + delay > maxCapacityWaitMs) return false;
    entry.attempts++;
    entry.capacityWaitMs += delay;
    entry.waiting = true;
    // A provider-scoped refusal holds that provider's queued entries; any other refusal holds the board.
    const holdKey = holdKeyFor(entry.request.providerId, refusal.limitScope);
    providerHolds.set(holdKey, Math.max(providerHolds.get(holdKey) ?? 0, Date.now() + delay));
    diagnostics.update(entry.receiptId, { state: "queued", attempts: entry.attempts, capacityWaitMs: entry.capacityWaitMs });
    entry.retryTimer = setTimeout(() => {
      entry.retryTimer = undefined;
      entry.waiting = false;
      if (entry.finished || entry.controller.signal.aborted || !entry.subscribers.size) return;
      queue.unshift(entry);
      drain();
    }, delay);
    return true;
  }

  /**
   * Starts queued entries while slots are free, skipping any whose provider is
   * holding after a refusal. The first startable interactive entry always goes
   * first. A background entry starts only when none is queued and at least one
   * slot stays free for interactive work (none is reserved at concurrency 1).
   * A timer re-drains when the earliest hold ends.
   */
  function drain() {
    let nextRelease = Infinity;
    const reserved = Math.min(1, concurrency - 1);
    while (active < concurrency) {
      const now = Date.now();
      let index = -1;
      let background = -1;
      for (let i = 0; i < queue.length; i++) {
        const until = Math.max(providerHolds.get(queue[i].request.providerId) ?? 0, providerHolds.get(BOARD_HOLD) ?? 0);
        if (until > now) {
          nextRelease = Math.min(nextRelease, until);
          continue;
        }
        if (queue[i].priority === "interactive") {
          index = i;
          break;
        }
        if (background < 0) background = i;
      }
      if (index < 0 && background >= 0 && active < concurrency - reserved) index = background;
      if (index < 0) break;
      const [entry] = queue.splice(index, 1);
      if (!entry.subscribers.size || entry.controller.signal.aborted) continue;
      active++;
      void Promise.resolve()
        .then(() => {
          if (entry.controller.signal.aborted) throw aborted();
          entry.startedAtMs = performance.now();
          diagnostics.update(entry.receiptId, {
            state: "running",
            startedAtMs: entry.startedAtMs,
            queueMs: Math.max(0, entry.startedAtMs - entry.queuedAtMs),
          });
          return source(entry.request, entry.controller.signal);
        })
        .then(
          (data) => {
            if (
              !entry.controller.signal.aborted &&
              entry.subscribers.size &&
              cacheTTL > 0 &&
              cacheSize > 0
            ) {
              cache.delete(entry.key);
              cache.set(entry.key, { data, expires: Date.now() + cacheTTL, executionId: entry.receiptId });
              while (cache.size > cacheSize)
                cache.delete(cache.keys().next().value!);
            }
            settle(entry, { data });
          },
          (error: unknown) => {
            if (!requeueCapacity(entry, error)) settle(entry, { error });
          },
        )
        .finally(() => {
          active--;
          // A backing-off entry stays pending, so identical widgets join it.
          if (!entry.waiting && pending.get(entry.key) === entry) pending.delete(entry.key);
          drain();
        });
    }
    if (holdTimer !== undefined) clearTimeout(holdTimer);
    holdTimer = undefined;
    if (nextRelease !== Infinity && queue.length) {
      holdTimer = setTimeout(() => {
        holdTimer = undefined;
        drain();
      }, Math.max(0, nextRelease - Date.now()));
    }
  }

  const schedule: QueryFetcher = (request, signal, callOptions) => {
    const queuedAtMs = performance.now();
    const priority: QueryPriority = callOptions?.priority ?? "interactive";
    if (signal.aborted) {
      const error = aborted();
      diagnostics.add(request, queuedAtMs, {
        ...diagnosticFailure(error),
        finishedAtMs: queuedAtMs,
        queueMs: 0,
        requestMs: 0,
        totalMs: 0,
        cancelledConsumers: 1,
      });
      return Promise.reject(error);
    }
    const key = JSON.stringify([
      request.providerId,
      request.kind,
      request.query,
      request.start,
      request.end,
      request.step,
      request.queryRef,
      request.traceId,
    ]);
    const cached = cache.get(key);
    if (cached && cached.expires > Date.now()) {
      // Move hits to the newest position, keeping the cache bounded by use.
      cache.delete(key);
      cache.set(key, cached);
      diagnostics.add(request, queuedAtMs, {
        ...diagnosticResult(cached.data),
        executionId: cached.executionId,
        reuse: "cache",
        finishedAtMs: queuedAtMs,
        queueMs: 0,
        requestMs: 0,
        totalMs: 0,
      });
      return Promise.resolve(cached.data);
    }
    cache.delete(key);
    let entry = pending.get(key);
    if (!entry) {
      // Only the call that starts the execution sets its receipt fields (a tail fetch, for example).
      const receipt = diagnostics.add(request, queuedAtMs, callOptions?.receipt ? { ...callOptions.receipt } : undefined);
      entry = {
        key,
        receiptId: receipt.id,
        queuedAtMs,
        finished: false,
        request: { ...request },
        controller: new AbortController(),
        subscribers: new Set(),
        priority,
        attempts: 0,
        capacityWaitMs: 0,
        waiting: false,
      };
      pending.set(key, entry);
      queue.push(entry);
    } else {
      // A joining interactive call raises a queued background entry. A background call never lowers one.
      if (priority === "interactive") entry.priority = "interactive";
      diagnostics.update(entry.receiptId, receipt => ({
        consumers: receipt.consumers + 1,
        sharedConsumers: receipt.sharedConsumers + 1,
      }));
    }
    const ownedEntry = entry;
    const promise = new Promise<QueryResult>((resolve, reject) => {
      const subscriber: QuerySubscriber = {
        resolve,
        reject,
        signal,
        abort: () => {
          ownedEntry.subscribers.delete(subscriber);
          signal.removeEventListener("abort", subscriber.abort);
          diagnostics.update(ownedEntry.receiptId, receipt => ({ cancelledConsumers: receipt.cancelledConsumers + 1 }));
          reject(aborted());
          if (!ownedEntry.subscribers.size) {
            clearRetryTimer(ownedEntry);
            finish(ownedEntry, diagnosticFailure(aborted()));
            ownedEntry.controller.abort();
            if (pending.get(key) === ownedEntry) pending.delete(key);
            const queuedIndex = queue.indexOf(ownedEntry);
            if (queuedIndex >= 0) queue.splice(queuedIndex, 1);
          }
        },
      };
      ownedEntry.subscribers.add(subscriber);
      signal.addEventListener("abort", subscriber.abort, { once: true });
    });
    drain();
    return promise;
  };
  /**
   * Adds a finished receipt for an answer that made no request, such as one the
   * series store assembled from data it already held. It has no browser timing.
   */
  const record = (request: QueryRequest, data: QueryResult, reusedPoints: number) => {
    const now = performance.now();
    const truncated = Boolean(data.truncated || data.records?.truncated);
    diagnostics.add(request, now, {
      reuse: "store",
      reusedPoints,
      state: truncated ? "partial" : "complete",
      counts: resultCounts(data),
      truncated,
      finishedAtMs: now,
      queueMs: 0,
      requestMs: 0,
      totalMs: 0,
    });
  };
  schedule.record = record;
  schedule.diagnostics = diagnostics.store;
  return schedule;
}

export interface WidgetQueryOptions {
  fetcher: QueryFetcher;
  /** Unix seconds, matching the Prometheus and Tempo query APIs. */
  start: number;
  end: number;
  step: number;
  /** Polling interval in milliseconds. Zero disables polling. */
  refreshInterval?: number;
  enabled?: boolean;
  /** Session-only reading pause: aborts in-flight fetches and freezes the displayed snapshot without mutating saved refreshInterval. */
  paused?: boolean;
  /** Coalesce live authoring changes without retaining a previous query’s data. */
  debounceMs?: number;
  /** Where the host keeps this widget's last outcome, so a remounted widget does not start from a placeholder. */
  retention?: QueryRetention;
  /** The scheduler class of this widget's requests. A prefetching tile uses "background". */
  priority?: QueryPriority;
}

/** A result that settled longer ago than this, while its request has not settled, is stale. */
export const STALE_AFTER_MS = 90_000;

/** When a result settled (Unix ms) and the window it answered (Unix seconds). */
export interface ShownResult {
  asOf: number;
  start: number;
  end: number;
}

/** Whether a shown result is older than STALE_AFTER_MS at this moment. */
function isOld(shown: ShownResult | undefined): boolean {
  // A result dated well ahead of the clock was saved under a fast clock; its age cannot be trusted, so it counts as old.
  return shown !== undefined && (Date.now() - shown.asOf > STALE_AFTER_MS || shown.asOf > Date.now() + 60_000);
}

/** The last outcome of one series, as a host keeps it between mounts. */
export interface RetainedQuery {
  series: string;
  /** Set only for a fetcher without an identity: the series then belongs to that fetcher instance. */
  unidentified?: QueryFetcher;
  result?: QueryResult;
  error?: string;
  errorCode?: string | null;
  /** Only a settled, exactly matching request may suppress a remount fetch. */
  request?: { key: string; revision: QueryFetcher; settledAt: number };
  /** When the kept result settled and the window it answered. It survives a revoked request. */
  shown?: ShownResult;
}

/** Session-owned observations survive presentation remounts, never a changed request or scheduler. */
export interface QueryRetention {
  read: () => RetainedQuery | undefined;
  write: (retained: RetainedQuery) => void;
}

interface QueryState {
  /** The request this outcome answers, and the series it belongs to. */
  key?: string;
  series?: string;
  unidentified?: QueryFetcher;
  fetcher?: QueryFetcher;
  data: QueryResult | undefined;
  loading: boolean;
  error: string | null;
  /** The machine code of a failed query, when Insights sent one; see InsightsQueryError in client.ts. */
  errorCode: string | null;
  /** The request whose outcome is in data or error, once that outcome has settled. A request still loading does not set it. */
  settled?: { key: string; fetcher?: QueryFetcher };
  /** The result on screen: when it settled and the window it answered. Absent when no result is shown. */
  shown?: ShownResult;
  /** Whether `shown` was more than STALE_AFTER_MS old when last judged: by the initial state, a request change, a load start, or a restore held back by a hidden document. */
  stale: boolean;
}

/** The window a widget's query is asked for. */
export interface WidgetRange {
  start: number;
  end: number;
  step: number;
}

/** An objective card, whose query is compiled from its settings. */
export const isSloWidget = (widget: Widget) => widget.type === "plugin" && widget.pluginId === sloSummaryPluginId;

/**
 * The request a widget sends. An slo-summary widget runs the PromQL compiled from its objective config, not the stored
 * query text, which is editor output. It uses one step that spans the range, so the query returns the window's start
 * and end points. A config that does not compile sends an empty query, which the query path treats as an empty state with
 * no request. A saved query reference is never sent with an SLO widget, because the provider has no saved-query form of it.
 */
export function effectiveWidgetRequest(widget: Widget, range: WidgetRange): QueryRequest {
  const { providerId, query, type, dataKind } = widget;
  const kind = widgetKind({ type, dataKind });
  if (isSloWidget(widget)) {
    let compiled = "";
    try {
      compiled = compileSloQuery(parseSloConfig(widget.config));
    } catch {
      compiled = "";
    }
    return { providerId, query: compiled, kind, start: range.start, end: range.end, step: sloStep(range.start, range.end) };
  }
  return { providerId, query, kind, start: range.start, end: range.end, step: range.step, ...(widget.queryRef ? { queryRef: widget.queryRef } : {}) };
}

/**
 * A widget owns only its current query. Moving, resizing, renaming or recoloring
 * it does not refetch data. In-flight requests and polling are cancelled when
 * the query changes or the widget leaves the canvas.
 */
export function useWidgetQuery(widget: Widget, options: WidgetQueryOptions) {
  const { providerId, type, dataKind } = widget;
  const referenceKey = widget.queryRef && !isSloWidget(widget) ? JSON.stringify(widget.queryRef) : "";
  const queryRef = useMemo(
    () =>
      referenceKey
        ? (JSON.parse(referenceKey) as NonNullable<Widget["queryRef"]>)
        : undefined,
    [referenceKey],
  );
  const {
    fetcher,
    start,
    end,
    step,
    refreshInterval = 0,
    enabled = true,
    paused = false,
    debounceMs = 0,
    retention,
    priority,
  } = options;
  const debounceRef = useRef(debounceMs);
  useEffect(() => { debounceRef.current = debounceMs; }, [debounceMs]);
  // Read at call time, so a change of priority alone does not start the query again.
  const priorityRef = useRef(priority);
  useLayoutEffect(() => { priorityRef.current = priority; }, [priority]);
  const kind = widgetKind({ type, dataKind });
  const request = effectiveWidgetRequest(widget, { start, end, step });
  const query = request.query;
  const executedStep = request.step;
  const { key, resolved: requestIdentity, revision: fetcherRevision } = queryIdentity(request, fetcher);
  // A series is what the widget asks for. Its window and step only move it through time, so they never start a new one.
  const series = JSON.stringify([widget.id, providerId, query, kind, referenceKey, requestIdentity ?? null]);
  // A fetcher without an identity may resolve differently after any change, so such a fetcher owns its series.
  const unidentified = fetcher.requestIdentity ? undefined : fetcher;
  const fetcherRef = useRef(fetcher);
  useLayoutEffect(() => { fetcherRef.current = fetcher; }, [fetcher]);
  const retentionRef = useRef(retention);
  useLayoutEffect(() => { retentionRef.current = retention; }, [retention]);
  const [state, setState] = useState<QueryState>(() => {
    const retained = retention?.read();
    const kept = retained && retained.series === series && retained.unidentified === unidentified ? retained : undefined;
    const completed = kept?.request;
    const current = completed?.key === key && completed.revision === fetcherRevision;
    const due = refreshInterval > 0 && (!completed || Date.now() >= completed.settledAt + Math.max(5_000, refreshInterval));
    // An exact match with no fetch due is settled, so its age does not matter. Otherwise the age is judged now.
    const settledHere = current && !due;
    return { key: completed?.key, fetcher: completed?.revision, series, unidentified, data: kept?.result, error: kept?.error ?? null, errorCode: kept?.errorCode ?? null, loading: enabled && (!current || due), settled: completed ? { key: completed.key, fetcher: completed.revision } : undefined, shown: kept?.shown, stale: !settledHere && isOld(kept?.shown) };
  });
  const runRef = useRef<(manual?: boolean) => void>(() => {});
  const previousRequest = useRef<
    { key: string; fetcher: QueryFetcher } | undefined
  >(undefined);

  useEffect(() => {
    let disposed = false;
    let generation = 0;
    let controller: AbortController | undefined;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const requestChanged =
      previousRequest.current?.key !== key ||
      previousRequest.current?.fetcher !== fetcherRevision;
    const mayRestore = previousRequest.current === undefined || !requestChanged;
    previousRequest.current = { key, fetcher: fetcherRevision };
    const clearTimer = () => {
      if (timer) clearTimeout(timer);
      timer = undefined;
    };

    if (paused) {
      // Session reading pause aborts any prior effect's controller (via cleanup) and skips all polling/fetches.
      runRef.current = () => {};
      return () => {
        disposed = true;
        controller?.abort();
        clearTimer();
      };
    }

    async function run(manual = false) {
      clearTimer();
      controller?.abort();
      const requestGeneration = ++generation;
      // An outcome is applied only to the request that asked for it, with the series it belongs to.
      const owner = { key, series, unidentified, fetcher: fetcherRevision };
      if (!queryRef && (!providerId || !query.trim())) {
        setState({ ...owner, data: undefined, loading: false, error: null, errorCode: null, settled: { key, fetcher: fetcherRevision }, shown: undefined, stale: false });
        return;
      }
      if (!enabled) {
        // Scrolling away pauses work without turning known observations into an
        // empty state. A different query is cleared by the identity check below.
        setState((previous) => ({ ...previous, loading: false }));
        return;
      }
      controller = new AbortController();
      const signal = controller.signal;
      // A cancelled explicit retry must remain unfinished on the next mount.
      // Keep its old display outcome, but revoke permission to reuse it as current.
      const retained = retentionRef.current?.read();
      if (retained?.request?.key === key && retained.request.revision === fetcherRevision)
        retentionRef.current?.write({ ...retained, request: undefined });
      // A manual retry clears the error, so the widget shows progress. An automatic refresh keeps the last outcome in
      // place and marks the frame busy instead, so a failing widget does not flash between error and placeholder.
      // A load in flight is not yet a settled answer, so the age of the shown result is judged now.
      setState((previous) => ({ ...previous, loading: true, error: manual ? null : previous.error, errorCode: manual ? null : previous.errorCode, stale: isOld(previous.shown) }));
      try {
        const callRequest = {
          providerId,
          query,
          kind,
          start,
          end,
          step: executedStep,
          ...(queryRef ? { queryRef } : {}),
        };
        // Only background calls pass a third argument, so interactive calls look exactly as they did before.
        const data = priorityRef.current === "background"
          ? await fetcherRef.current(callRequest, signal, { priority: "background" })
          : await fetcherRef.current(callRequest, signal);
        if (!disposed && !signal.aborted && generation === requestGeneration) {
          const settledAt = Date.now();
          const shown: ShownResult = { asOf: settledAt, start, end };
          setState({ ...owner, data, loading: false, error: null, errorCode: null, settled: { key, fetcher: fetcherRevision }, shown, stale: false });
          retentionRef.current?.write({ series, unidentified, result: data, request: { key, revision: fetcherRevision, settledAt }, shown });
        }
      } catch (error) {
        if (!disposed && !signal.aborted && generation === requestGeneration) {
          const message = error instanceof Error ? error.message : "The query could not be completed.";
          const errorCode = queryErrorCodeOf(error);
          setState({ ...owner, data: undefined, loading: false, error: message, errorCode, settled: { key, fetcher: fetcherRevision }, shown: undefined, stale: false });
          retentionRef.current?.write({ series, unidentified, error: message, errorCode, request: { key, revision: fetcherRevision, settledAt: Date.now() } });
        }
      } finally {
        if (
          !disposed &&
          !signal.aborted &&
          generation === requestGeneration &&
          refreshInterval > 0 &&
          !document.hidden
        ) {
          timer = setTimeout(run, Math.max(5_000, refreshInterval));
        }
      }
    }

    function onVisibilityChange() {
      clearTimer();
      if (!document.hidden && refreshInterval > 0) void run();
    }

    runRef.current = (manual = false) => {
      void run(manual);
    };
    // Defer the initial request so effect cleanup can cancel a StrictMode replay.
    queueMicrotask(() => {
      if (!disposed) {
        const retained = mayRestore ? retentionRef.current?.read() : undefined;
        if (enabled && retained?.series === series && retained.unidentified === unidentified &&
            retained.request?.key === key && retained.request.revision === fetcherRevision) {
          const remaining = retained.request.settledAt + Math.max(5_000, refreshInterval) - Date.now();
          if (refreshInterval === 0 || remaining > 0 || document.hidden) {
            // A poll that is due but held back (a hidden document) is not settled, so its age is judged.
            const overdue = refreshInterval > 0 && remaining <= 0;
            setState({ key, series, unidentified, fetcher: fetcherRevision, data: retained.result, error: retained.error ?? null, errorCode: retained.errorCode ?? null, loading: false, settled: { key, fetcher: fetcherRevision }, shown: retained.shown, stale: overdue && isOld(retained.shown) });
            // Resume the original poll deadline; opening/closing the editor must
            // neither refresh early nor postpone the next real refresh.
            if (refreshInterval > 0 && !document.hidden) timer = setTimeout(run, remaining);
            return;
          }
        }
        if (requestChanged) {
          // A host that kept another series' result for this one shows it, with its age judged now.
          const kept = retentionRef.current?.read();
          const keptForSeries = kept && kept.series === series && kept.unidentified === unidentified && kept.result ? kept : undefined;
          setState((previous) => {
            // The same series keeps its last outcome visible while it reloads. Another series starts empty.
            const sameSeries = previous.series === series && previous.unidentified === unidentified;
            // A state that already settled this request keeps its judgement; only an unsettled request is judged now.
            const settledHere = sameSeries && previous.settled?.key === key && previous.settled.fetcher === fetcherRevision;
            if (sameSeries) return {
              key,
              series,
              unidentified,
              fetcher: fetcherRevision,
              data: previous.data,
              error: previous.error,
              errorCode: previous.errorCode,
              loading: enabled,
              shown: previous.shown,
              stale: settledHere ? previous.stale : isOld(previous.shown),
            };
            return {
              key,
              series,
              unidentified,
              fetcher: fetcherRevision,
              data: keptForSeries?.result,
              error: null,
              errorCode: null,
              loading: enabled,
              shown: keptForSeries?.shown,
              stale: isOld(keptForSeries?.shown),
            };
          });
        }
        if (requestChanged && debounceRef.current > 0 && enabled)
          timer = setTimeout(run, debounceRef.current);
        else void run();
      }
    });
    document.addEventListener("visibilitychange", onVisibilityChange);
    return () => {
      disposed = true;
      controller?.abort();
      clearTimer();
      document.removeEventListener("visibilitychange", onVisibilityChange);
      runRef.current = () => {};
    };
  }, [
    providerId,
    query,
    kind,
    start,
    end,
    executedStep,
    refreshInterval,
    enabled,
    paused,
    fetcherRevision,
    referenceKey,
    key,
    queryRef,
    series,
    unidentified,
  ]);

  // Manual refresh (Retry, Refresh) starts progress; the outcome of the series stays visible while it reloads.
  const refresh = useCallback(() => runRef.current(true), []);
  const sameSeries = state.series === series && state.unidentified === unidentified;
  const current = sameSeries && state.key === key && state.fetcher === fetcherRevision;
  const shown = sameSeries ? state.shown : undefined;
  return {
    data: sameSeries ? state.data : undefined,
    loading: paused ? false : (current ? state.loading : enabled),
    error: sameSeries ? state.error : null,
    errorCode: sameSeries ? state.errorCode : null,
    /** Whether `data` and `error` answer the request just asked for, not an earlier window that is still on screen. */
    current: sameSeries && current,
    /** Whether `data` and `error` are the settled outcome of the request just asked for. A request that is still loading is not settled, even when an earlier outcome stays on screen. */
    settled: sameSeries && state.settled?.key === key && state.settled.fetcher === fetcherRevision,
    /** The result on screen settled more than STALE_AFTER_MS ago when its age was last judged, and no result has settled since. */
    stale: sameSeries && state.stale,
    /** When the result on screen settled, in Unix milliseconds. */
    asOf: shown?.asOf,
    /** The range start the result on screen answered, in Unix seconds. */
    shownStart: shown?.start,
    /** The range end the result on screen answered, in Unix seconds. */
    shownEnd: shown?.end,
    refresh,
  };
}
