"use client";

import { lazy, Suspense, useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import type { InsightsClient } from "../client";
import { DashboardCanvas } from "../canvas";
import { readDashboardLink, serialiseDashboardView, viewedDashboard, type ViewAction } from "../dashboard-view";
import {
  interpolateQuery,
  resolveApplicationLink,
  resolveDashboardVariables,
  resolveDrilldown,
  resolveLinkView,
  resolveSelectionBindings,
  type DashboardNavigation,
  type DrilldownContext,
  type RejectedLinkPart,
  type VariableValues,
} from "../drilldown";
import { resolveContextualDrilldown } from "../embed-drilldown";
import { EmbedView } from "../embed-view";
import { InsightsThemeLock, useInsightsTheme } from "../insights-theme";
import { HostBridgeProvider, bridgeBasePath, useHostBridge, type InsightsHostBridge } from "../platform/host-bridge";
import { assertProviderQueryTemplate } from "../provider-query-template";
import { createQueryScheduler, createResolvedQueryFetcher } from "../query";
import { SavedQueryLibraryProvider } from "../saved-query-context";
import { resolveSavedQueryReference } from "../saved-queries";
import { customTimeRangeSchema, isApplicationLink, type Dashboard, type Provider, type QueryRequest, type SavedQueryEntry, type Widget, type WidgetLink } from "../schema";
import { renderDashboardToolbar } from "../shell/dashboard-toolbar";
import { alignedDashboardEnd, dashboardRange, type TimeRangeChoice } from "../time-range";
import { usePhoneShell } from "../use-mobile-navigation";
import { clientVariableValueScope, sourceQueryStep, type VariableValueLoaders } from "../variable-options";
import { WorkspaceOperationsProvider } from "../workspace-events-context";
import { createSeededPaprikaApplications, resolveApplicationsForDashboard } from "../application-unification";
import gammaTheme from "../gamma/gamma-theme.module.css";
import styles from "../insights.module.css";

// The chart browser loads on its own, so a dashboard embed does not carry it.
const ChartBrowser = lazy(() => import("../chart-browser/chart-browser").then((module) => ({ default: module.ChartBrowser })));

/**
 * What the embed shows. It is a read-only viewer: a saved dashboard with its time range, variables and refresh
 * controls, one widget of it, or the chart browser. There is no editor, document editor, Build with AI, saved-query
 * authoring, history or manage panel, and none of their modules are imported here.
 */
export type InsightsEmbedProps = {
  client: InsightsClient;
  /** Navigation and lifecycle hooks. Its routing is always "memory": the embed never writes the host's address. */
  hostBridge?: InsightsHostBridge;
  /** "light" (the default) or "dark". The host page's own theme and prefers-color-scheme never change it. */
  theme?: "light" | "dark";
} & (
  | { view: "dashboard"; dashboardId: string; initialView?: string }
  | { view: "widget"; dashboardId: string; widgetId: string; initialView?: string; enableDrilldowns?: boolean }
  | { view: "charts" }
);

type Loaded = { dashboard: Dashboard; providers: Provider[]; queries: SavedQueryEntry[] };

const NO_OP = () => {};
// Host events carry the time they happened; they are sent from event handlers, never during render.
const eventTime = () => Date.now();

export function InsightsViewer(props: InsightsEmbedProps) {
  const theme = props.theme ?? "light";
  const { client, view } = props;
  const dashboardId = props.view === "charts" ? undefined : props.dashboardId;
  const widgetId = props.view === "widget" ? props.widgetId : undefined;
  const initialView = props.view === "charts" ? undefined : props.initialView;
  // The host's bridge with memory routing and the view to open with. Its identity changes only when what it carries
  // does, so a parent's render does not reset the view below.
  const { hostBridge } = props;
  const bridge = useMemo<InsightsHostBridge>(() => {
    const host = hostBridge ?? {};
    if (dashboardId === undefined) return { ...host, routing: "memory", initialView: host.initialView ?? "" };
    const search = new URLSearchParams(initialView ?? "");
    search.set("dashboard", dashboardId);
    return { ...host, routing: "memory", initialView: `?${search}` };
  }, [hostBridge, dashboardId, initialView]);
  let content: ReactNode;
  if (view === "charts") {
    const base = bridgeBasePath(bridge);
    content = (
      <Suspense fallback={<p role="status" className="p-10 text-sm">Opening chart types…</p>}>
        <ChartBrowser dashboardsHref={base} exampleHref={(id) => `${base}?example=1&dashboard=${encodeURIComponent(id)}`} />
      </Suspense>
    );
  } else if (view === "widget" && widgetId !== undefined) {
    const enableDrilldowns = props.view === "widget" ? props.enableDrilldowns : false;
    content = <EmbedView key={`${dashboardId}:${widgetId}:${initialView ?? ""}`} client={client} embed={{ widgetId, theme }} enableDrilldowns={enableDrilldowns} />;
  } else {
    content = <DashboardViewer key={`${dashboardId}:${initialView ?? ""}`} client={client} />;
  }
  return (
    <HostBridgeProvider bridge={bridge}>
      <InsightsThemeLock theme={theme}>{content}</InsightsThemeLock>
    </HostBridgeProvider>
  );
}

/** The link the viewer opens with, or why it cannot. Read once, from the memory bridge's initialView. */
function openingView(bridge: InsightsHostBridge): { view: DashboardNavigation; rejected: RejectedLinkPart[]; error: string } {
  const fallback = new URLSearchParams(bridge.initialView ?? "").get("dashboard") ?? "";
  try {
    const link = readDashboardLink(bridge);
    return link.navigation
      ? { view: link.navigation, rejected: link.rejected, error: "" }
      : { view: { dashboardId: fallback }, rejected: [], error: "This embed names no dashboard." };
  } catch (error) {
    return { view: { dashboardId: fallback }, rejected: [], error: error instanceof Error ? error.message : "This embed's view is not valid." };
  }
}

/**
 * A saved dashboard, read-only: the toolbar's time range, variables and refresh controls over the canvas. The view
 * (variables, time range, selection, brush) stays in memory. A drilldown goes out through the bridge's onNavigate
 * when the host gives one, and otherwise opens in place.
 */
function DashboardViewer({ client }: { client: InsightsClient }) {
  const bridge = useHostBridge();
  const { resolvedTheme } = useInsightsTheme();
  const phoneShell = usePhoneShell();
  const [opening] = useState(() => openingView(bridge));
  const [view, setView] = useState<DashboardNavigation>(opening.view);
  const [rejected, setRejected] = useState<RejectedLinkPart[]>(opening.rejected);
  const [error, setError] = useState(opening.error);
  const [result, setResult] = useState<{ id: string; loaded?: Loaded; error?: string }>();
  const [end, setEnd] = useState(() => Math.floor(Date.now() / 1000));
  const [queryRevision, setQueryRevision] = useState(0);
  const [, setLibraryRevision] = useState(0);
  const [, setRefreshedAt] = useState(0);

  useEffect(() => {
    if (!view.dashboardId) return;
    const controller = new AbortController();
    (async () => {
      try {
        const [{ dashboard }, providers, queries] = await Promise.all([
          client.get(view.dashboardId, controller.signal),
          client.providers(controller.signal),
          client.listSavedQueries(controller.signal),
        ]);
        if (!controller.signal.aborted) setResult({ id: view.dashboardId, loaded: { dashboard, providers, queries } });
      } catch (failure) {
        if (!controller.signal.aborted)
          setResult({ id: view.dashboardId, error: failure instanceof Error ? failure.message : "Could not load this dashboard." });
      }
    })();
    return () => controller.abort();
  }, [client, view.dashboardId]);

  const loaded = result?.id === view.dashboardId ? result.loaded : undefined;
  // The view as the dashboard can use it: undeclared or malformed values are dropped, as on the full page.
  const shown = useMemo(() => {
    if (!loaded) return undefined;
    const { state } = resolveLinkView(loaded.dashboard, view, rejected);
    const dashboard = viewedDashboard(loaded.dashboard, state);
    let values: VariableValues;
    try {
      values = resolveDashboardVariables(dashboard, state.variables);
    } catch {
      values = resolveDashboardVariables(dashboard);
    }
    return { dashboard, state, values };
  }, [loaded, view, rejected]);

  const scheduler = useMemo(() => {
    void queryRevision;
    return createQueryScheduler((request: QueryRequest, signal: AbortSignal) => client.query(request, signal));
  }, [client, queryRevision]);
  const fetcher = useMemo(() => {
    if (!loaded || !shown) return undefined;
    return createResolvedQueryFetcher(scheduler, (request: QueryRequest) => {
      const { queryRef, ...resolved } = request;
      if (queryRef) {
        const authored = loaded.queries.find((query) => query.id === queryRef.id);
        if (authored) assertProviderQueryTemplate(loaded.providers.find((provider) => provider.id === authored.providerId)?.type, authored.query);
        return { ...resolved, ...resolveSavedQueryReference(queryRef, loaded.queries, shown.values, request.kind) };
      }
      assertProviderQueryTemplate(loaded.providers.find((provider) => provider.id === request.providerId)?.type, request.query);
      return { ...resolved, query: interpolateQuery(request.query, shown.values) };
    });
  }, [loaded, shown, scheduler]);
  const variableLoaders = useMemo<VariableValueLoaders | undefined>(() => {
    if (!loaded) return undefined;
    return {
      // Keyed by the client: values one embed's client loaded never serve another client's embed.
      scope: clientVariableValueScope(client),
      metadata: async (request, signal) => {
        const response = await client.metadata(request.providerId, { kind: "values", label: request.label, selector: request.selector, start: request.start, end: request.end }, signal);
        return { values: response.values, truncated: response.truncated };
      },
      query: (request, signal) => {
        const saved = loaded.queries.find((query) => query.id === request.queryRef.id);
        if (!saved) throw new Error(`Saved query “${request.queryRef.id}” is unavailable.`);
        const definition = resolveSavedQueryReference(request.queryRef, loaded.queries, request.variables, saved.kind);
        const minStepSeconds = loaded.providers.find((provider) => provider.id === definition.providerId)?.minStepSeconds;
        return scheduler({ ...definition, start: request.start, end: request.end, step: sourceQueryStep(request.start, request.end, minStepSeconds) }, signal);
      },
    };
  }, [client, loaded, scheduler]);

  // Auto refresh as on the full page: a fixed window does not move, and a hidden page waits until it is shown.
  const refresh = shown?.dashboard.customTimeRange ? 0 : shown?.dashboard.refreshInterval ?? 0;
  useEffect(() => {
    if (!refresh) return;
    const advance = () => { if (!document.hidden) setEnd(Math.floor(Date.now() / 1000)); };
    const timer = setInterval(advance, refresh * 1000);
    document.addEventListener("visibilitychange", advance);
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", advance);
    };
  }, [refresh]);

  // Every view change is checked as a link would be, then kept in memory. The host hears of it through onEvent.
  const apply = useCallback((next: DashboardNavigation, action: ViewAction) => {
    const href = serialiseDashboardView(next, { bridge });
    setView(next);
    setRejected([]);
    setError("");
    bridge.onEvent?.({ type: "dashboard-change", payload: { action, href }, timestamp: eventTime() });
  }, [bridge]);
  const attempt = useCallback((fallback: string, step: () => void): boolean => {
    try {
      step();
      return true;
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : fallback);
      return false;
    }
  }, []);

  const dashboard = loaded?.dashboard;
  const current = shown?.state ?? view;
  const advanceEnd = useCallback(() => setEnd(Math.floor(Date.now() / 1000)), []);
  const changeViewRange = (choice: TimeRangeChoice) => attempt("Could not change the time range", () => {
    apply(choice.customTimeRange
      ? { ...current, range: undefined, customTimeRange: choice.customTimeRange }
      : { ...current, range: choice.timeRange, customTimeRange: undefined }, "range");
    advanceEnd();
  });
  const resetViewRange = () => { attempt("Could not reset the time range", () => apply({ ...current, range: undefined, customTimeRange: undefined }, "range")); advanceEnd(); };
  const changeViewRefresh = (next: Dashboard["refreshInterval"]) => { attempt("Could not change auto refresh", () => apply({ ...current, refresh: next }, "refresh")); };
  const applyDashboardVariables = (values: VariableValues | undefined) => {
    if (!dashboard) return;
    attempt("Invalid variable values", () => apply({ ...current, variables: resolveDashboardVariables(dashboard, values) }, "variables"));
  };
  const onSelection = (widget: Widget, context: DrilldownContext) => {
    if (!dashboard || !shown) return;
    attempt("Could not apply selection", () =>
      apply({ ...current, variables: resolveSelectionBindings(widget.selectionBindings ?? [], context, dashboard, shown.values) }, "selection"));
  };
  const onTimeRange = (window: { start: number; end: number }) => {
    const parsed = customTimeRangeSchema.safeParse({ from: new Date(window.start).toISOString(), to: new Date(window.end).toISOString() });
    if (!parsed.success) {
      setError("Choose an increasing time range of at most 31 days.");
      return;
    }
    attempt("Could not select this time range", () => apply({ ...current, variables: shown?.values, range: undefined, customTimeRange: parsed.data }, "brush"));
  };
  const range = shown ? dashboardRange(shown.dashboard, alignedDashboardEnd(shown.dashboard, end)) : undefined;
  const onDrilldown = async (link: WidgetLink, context: DrilldownContext) => {
    if (isApplicationLink(link)) {
      try {
        const ref = resolveApplicationLink(link, context);
        bridge.onEvent?.({ type: "open-application", payload: { ...ref }, timestamp: eventTime() });
        if (!bridge.onEvent) setError("Application pages open from the Paprika console.");
      } catch (cause) {
        setError(cause instanceof Error ? cause.message : "Could not open the application");
      }
      return;
    }
    try {
      const target = dashboard && link.dashboardId === dashboard.id ? dashboard : (await client.get(link.dashboardId)).dashboard;
      const next = resolveContextualDrilldown(link, context, target, shown?.values, range);
      const href = serialiseDashboardView(next, { bridge });
      if (bridge.onNavigate) {
        // The host decides where a drilldown goes. The embed never writes the host's address.
        bridge.onNavigate(href);
        bridge.onEvent?.({ type: "navigate", payload: { href }, timestamp: eventTime() });
      } else apply(next, "navigate");
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Could not open drilldown");
    }
  };

  const coveredApplications = useMemo(() => {
    if (!shown) return undefined;
    return resolveApplicationsForDashboard(shown.dashboard, createSeededPaprikaApplications(), shown.values);
  }, [shown]);

  const failure = result?.id === view.dashboardId ? result.error : undefined;
  return (
    <div
      className={`${styles.root} ${gammaTheme.scope} flex-col`}
      data-insights-theme={resolvedTheme}
      data-insights-viewer=""
      data-phone-shell={phoneShell || undefined}
      style={{ height: "100%", minHeight: 0, overflow: "auto" }}
    >
      {failure ? (
        <p role="alert" className="m-auto max-w-[40ch] px-4 text-center text-note" style={{ color: "var(--gamma-muted)" }}>{failure}</p>
      ) : !dashboard || !shown || !fetcher || !range || !variableLoaders ? (
        <p role="status" className="m-auto text-note" style={{ color: "var(--gamma-muted)" }}>Loading dashboard…</p>
      ) : (
        <WorkspaceOperationsProvider client={client} dashboardId={dashboard.id} coveredApplications={coveredApplications}>
          <div className={styles.workspace} data-density="standard">
            <header className={styles.pageHeader}>
              <div className={styles.heading}>
                <div className={styles.headingRow}><h1>{dashboard.title}</h1></div>
              </div>
            </header>
            {renderDashboardToolbar(
              advanceEnd, false, applyDashboardVariables, false, false, changeViewRange, changeViewRefresh, dashboard, NO_OP, false,
              false, false, "", NO_OP, null, phoneShell, range, NO_OP, resetViewRange, NO_OP, setLibraryRevision, setQueryRevision,
              setRefreshedAt, NO_OP, NO_OP, variableLoaders, shown.values, shown.dashboard, false, true,
            )}
            {error ? <p role="alert" className="mx-4 mt-2 text-note" style={{ color: "var(--gamma-danger)" }}>{error}</p> : null}
            <main className={styles.canvasArea}>
              <SavedQueryLibraryProvider queries={loaded.queries} variables={shown.dashboard.variables ?? []} values={shown.values}>
                <DashboardCanvas
                  dashboard={shown.dashboard}
                  providers={loaded.providers}
                  fetcher={fetcher}
                  tooltipFetcher={scheduler}
                  end={alignedDashboardEnd(shown.dashboard, end)}
                  editing={false}
                  onSelect={NO_OP}
                  onLayout={NO_OP}
                  onDrilldown={onDrilldown}
                  onSelection={onSelection}
                  onTimeRange={onTimeRange}
                  variables={shown.values}
                />
              </SavedQueryLibraryProvider>
            </main>
          </div>
        </WorkspaceOperationsProvider>
      )}
    </div>
  );
}
