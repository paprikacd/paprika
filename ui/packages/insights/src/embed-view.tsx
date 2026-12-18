"use client";

import { useEffect, useMemo, useState, type ReactNode } from "react";
import type { InsightsClient } from "./client";
import { DashboardCanvas } from "./canvas";
import { readDashboardLink, serialiseDashboardView, viewedDashboard } from "./dashboard-view";
import {
  interpolateQuery,
  resolveApplicationLink,
  resolveDashboardVariables,
  resolveLinkView,
  type DashboardNavigation,
  type DrilldownContext,
  type VariableValues,
} from "./drilldown";
import { ensureEmbeddedWidgetDrilldowns, resolveContextualDrilldown } from "./embed-drilldown";
import type { EmbedRequest } from "./embed-request";
import { useInsightsTheme } from "./insights-theme";
import { HostLink, hostLinksNavigate, useHostBridge, type InsightsHostBridge } from "./platform/host-bridge";
import { assertProviderQueryTemplate } from "./provider-query-template";
import { createQueryScheduler, createResolvedQueryFetcher } from "./query";
import { SavedQueryLibraryProvider } from "./saved-query-context";
import { resolveSavedQueryReference } from "./saved-queries";
import { isApplicationLink, type Dashboard, type Provider, type QueryRequest, type SavedQueryEntry, type WidgetLink } from "./schema";
import { alignedDashboardEnd, dashboardRange } from "./time-range";
import { WorkspaceOperationsProvider } from "./workspace-events-context";
import { resolveApplicationsForDashboard, type ApplicationRef } from "./application-matching";
import gammaTheme from "./gamma/gamma-theme.module.css";
import styles from "./insights.module.css";

type Loaded = { dashboard: Dashboard; providers: Provider[]; queries: SavedQueryEntry[] };

const NO_OP = () => {};
const keepPreview = (preview: ReactNode) => preview;

/** The link's view, or why the link cannot show a widget. Reads the address once, when the frame opens. */
function readView(bridge: InsightsHostBridge): { view: DashboardNavigation; rejected: ReturnType<typeof readDashboardLink>["rejected"] } | { error: string } {
  try {
    const link = readDashboardLink(bridge);
    return link.navigation ? { view: link.navigation, rejected: link.rejected } : { error: "This widget link names no dashboard." };
  } catch (error) {
    return { error: error instanceof Error ? error.message : "This widget link is not valid." };
  }
}

/**
 * The Insights page in embed mode: one widget of a saved dashboard, read-only, filling the frame. It takes the link's
 * dashboard, variables, time range and refresh, keeps auto refresh, and offers no editing, drilldowns or selections.
 * Its one link opens the whole dashboard in the top window, or, embedded, goes to the host's onNavigate.
 */
export function EmbedView({
  client,
  embed,
  enableDrilldowns = false,
}: {
  client: InsightsClient;
  embed: EmbedRequest;
  enableDrilldowns?: boolean;
}) {
  const bridge = useHostBridge();
  const [link] = useState(() => readView(bridge));
  const view = "view" in link ? link.view : undefined;
  const [result, setResult] = useState<{ loaded?: Loaded; error?: string }>({});
  const { resolvedTheme } = useInsightsTheme();
  const [end, setEnd] = useState(() => Math.floor(Date.now() / 1000));

  useEffect(() => {
    if (!view || !embed.widgetId) return;
    const controller = new AbortController();
    (async () => {
      try {
        const { dashboard } = await client.get(view.dashboardId, controller.signal);
        const widget = dashboard.widgets.find((item) => item.id === embed.widgetId);
        const providers = await client.providers(controller.signal);
        const queries = widget?.queryRef ? await client.listSavedQueries(controller.signal) : [];
        if (!controller.signal.aborted) setResult({ loaded: { dashboard, providers, queries } });
      } catch (failure) {
        if (!controller.signal.aborted)
          setResult({ error: failure instanceof Error ? failure.message : "Could not load this widget." });
      }
    })();
    return () => controller.abort();
  }, [client, view, embed.widgetId]);

  const loaded = result.loaded;
  // The view as the dashboard can use it: undeclared or malformed link values are dropped, as on the full page.
  const shown = useMemo(() => {
    if (!loaded || !view) return undefined;
    const { state } = resolveLinkView(loaded.dashboard, view, "rejected" in link ? link.rejected : []);
    const dashboard = viewedDashboard(loaded.dashboard, state);
    let values: VariableValues;
    try {
      values = resolveDashboardVariables(dashboard, state.variables);
    } catch {
      values = resolveDashboardVariables(dashboard);
    }
    return { dashboard, state, values };
  }, [loaded, view, link]);

  const fetcher = useMemo(() => {
    if (!loaded || !shown) return undefined;
    const scheduler = createQueryScheduler((request: QueryRequest, signal: AbortSignal) =>
      client.query(request, signal, { replayCapacity: false }),
    );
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
  }, [client, loaded, shown]);

  // Auto refresh as on the full page: a fixed window does not move, and a hidden frame waits until it is shown.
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

  const fullHref = useMemo(() => {
    if (!view) return undefined;
    try {
      return serialiseDashboardView(shown?.state ?? view, { bridge });
    } catch {
      return undefined;
    }
  }, [view, shown, bridge]);
  const widget = loaded?.dashboard.widgets.find((item) => item.id === embed.widgetId);
  const tile = useMemo(() => {
    if (!widget) return undefined;
    if (!enableDrilldowns || !loaded) {
      return { ...widget, drilldowns: undefined, selectionBindings: undefined };
    }
    return {
      ...widget,
      drilldowns: ensureEmbeddedWidgetDrilldowns(widget, loaded.dashboard),
      selectionBindings: undefined,
    };
  }, [widget, enableDrilldowns, loaded]);
  const board = useMemo<Dashboard | undefined>(() => shown && tile && { ...shown.dashboard, widgets: [tile] }, [shown, tile]);

  const activeEnd = shown ? alignedDashboardEnd(shown.dashboard, end) : end;
  const activeRange = useMemo(
    () => (shown ? dashboardRange(shown.dashboard, activeEnd) : undefined),
    [shown, activeEnd],
  );

  const handleDrilldown = useMemo(() => {
    if (!enableDrilldowns || !loaded || !shown) return undefined;
    return async (link: WidgetLink, context: DrilldownContext) => {
      if (isApplicationLink(link)) {
        try {
          const ref = resolveApplicationLink(link, context);
          bridge.onEvent?.({ type: "open-application", payload: { ...ref }, timestamp: Date.now() });
        } catch {
          // Ignore unresolvable application links inside embedded preview
        }
        return;
      }
      try {
        const target =
          link.dashboardId === loaded.dashboard.id
            ? loaded.dashboard
            : (await client.get(link.dashboardId)).dashboard;
        const next = resolveContextualDrilldown(link, context, target, shown.values, activeRange);
        const href = serialiseDashboardView(next, { bridge });
        if (bridge.onNavigate) {
          bridge.onNavigate(href);
          bridge.onEvent?.({ type: "navigate", payload: { href }, timestamp: Date.now() });
        } else if (typeof window !== "undefined") {
          window.location.assign(href);
        }
      } catch {
        // Fallback: open the parent dashboard scoped to current variables
        if (fullHref && bridge.onNavigate) {
          bridge.onNavigate(fullHref);
        }
      }
    };
  }, [enableDrilldowns, loaded, shown, client, activeRange, bridge, fullHref]);
  const [seededApps, setSeededApps] = useState<readonly ApplicationRef[]>([]);
  useEffect(() => {
    if (!shown) return;
    let active = true;
    void import("./application-unification").then((mod) => {
      if (active) setSeededApps(mod.createSeededPaprikaApplications());
    });
    return () => {
      active = false;
    };
  }, [shown]);
  const coveredApplications = useMemo(() => {
    if (!shown || seededApps.length === 0) return undefined;
    const matched = resolveApplicationsForDashboard(shown.dashboard, seededApps, shown.values);
    const nameVar = Object.entries(shown.dashboard.covers?.variables ?? {}).find(
      ([, target]) => target === "name",
    )?.[0];
    const activeVal = nameVar ? shown.values[nameVar] : undefined;
    const activeName =
      typeof activeVal === "string"
        ? activeVal
        : Array.isArray(activeVal)
          ? activeVal[0]
          : undefined;
    if (activeName) {
      const exact = matched.filter((app) => app.name.toLowerCase() === activeName.toLowerCase());
      if (exact.length > 0) return exact;
    }
    return matched;
  }, [shown, seededApps]);

  let notice = "";
  if ("error" in link) notice = link.error;
  else if (!embed.widgetId) notice = "This widget link is not valid.";
  else if (result.error) notice = result.error;
  else if (loaded && !widget) notice = "This widget is no longer on the dashboard.";

  return (
    <div
      className={`${styles.root} ${gammaTheme.scope} flex-col overflow-hidden`}
      data-insights-theme={embed.theme ?? resolvedTheme}
      data-insights-embed=""
      // The tile's surface, not the dashboard page's, so the link line under the tile reads as part of the host's card.
      // Framed by a page it fills the frame; embedded in a host's element (memory routing) it fills that element.
      style={{ height: bridge.routing === "memory" ? "100%" : "100dvh", minHeight: 0, background: "var(--gamma-bg)" }}
    >
      <main className="flex min-h-0 flex-1 flex-col [&_[data-testid=dashboard-canvas]]:h-full">
        {notice ? (
          <p role="alert" className="m-auto max-w-[40ch] px-4 text-center text-note" style={{ color: "var(--gamma-muted)" }}>{notice}</p>
        ) : !board || !tile || !fetcher || !loaded || !shown ? (
          <p role="status" className="m-auto text-note" style={{ color: "var(--gamma-muted)" }}>Loading widget…</p>
        ) : (
          <WorkspaceOperationsProvider client={client} dashboardId={board.id} coveredApplications={coveredApplications}>
            <SavedQueryLibraryProvider queries={loaded.queries} variables={shown.dashboard.variables ?? []} values={shown.values}>
              <DashboardCanvas
                dashboard={board}
                providers={loaded.providers}
                fetcher={fetcher}
                end={activeEnd}
                editing={false}
                onSelect={NO_OP}
                onLayout={NO_OP}
                onDrilldown={handleDrilldown}
                variables={shown.values}
                focus={{ widget: tile, render: keepPreview }}
              />
            </SavedQueryLibraryProvider>
          </WorkspaceOperationsProvider>
        )}
      </main>
      {fullHref && hostLinksNavigate(bridge) ? (
        <footer className="flex shrink-0 justify-end px-1 pt-1">
          {bridge.routing === "memory" ? (
            // Embedded, the host decides where the dashboard opens, through onNavigate. With no onNavigate there is
            // nowhere to open it, so there is no link: the embed never moves the host page.
            <HostLink href={fullHref} className="text-note underline underline-offset-2" style={{ color: "var(--gamma-muted)" }}>
              Open dashboard
            </HostLink>
          ) : (
            <a href={fullHref} target="_top" className="text-note underline underline-offset-2" style={{ color: "var(--gamma-muted)" }}>
              Open dashboard
            </a>
          )}
        </footer>
      ) : null}
    </div>
  );
}
