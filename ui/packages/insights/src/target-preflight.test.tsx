// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { DashboardManager } from "./dashboard-manager";
import { serializeDashboardBundle } from "./workspace-transfer";
import type { Dashboard, Provider, QueryResult, SavedQuery } from "./schema";
import {
  extractPreflightTargets,
  isPreflightReceiptCurrent,
  PREFLIGHT_MAX_SERIES,
  PREFLIGHT_SAMPLE_WINDOW_MINUTES,
  preflightBindingFingerprint,
  runTargetPreflight,
  type PreflightSampleFetcher,
} from "./target-preflight";
import { TargetPreflightPanel } from "./target-preflight-panel";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const PROVIDERS: Provider[] = [
  { id: "prom-target", name: "Production Prometheus", type: "prometheus", capabilities: ["metrics"], managed: false },
  { id: "tempo-target", name: "Production Tempo", type: "tempo", capabilities: ["traces"], managed: false },
  { id: "cost-target", name: "Cost ledger", type: "postgresql", capabilities: ["records"], managed: false },
];

const SAVED_QUERIES: SavedQuery[] = [
  {
    schemaVersion: 1,
    id: "q-annotations",
    name: "Release annotations",
    providerId: "cost-src",
    kind: "records",
    query: "SELECT ts, label FROM releases",
  },
];

/** Exact F17 6-widget fixture (docs/design/feature-catalogue/fixtures/f17.json / #232) + tooltip & annotation coverage. */
const F17_DASHBOARD: Dashboard = {
  schemaVersion: 1,
  id: "service-import-f17",
  title: "Service operations import",
  description: "Portable dashboard bundle",
  timeRange: "1h",
  refreshInterval: 0,
  widgets: [
    {
      id: "w-req-vol",
      title: "Request volume",
      type: "timeseries",
      providerId: "prom-src",
      query: "request_count",
      unit: "req/s",
      layout: { x: 0, y: 0, w: 6, h: 4 },
    },
    {
      id: "w-err-ratio",
      title: "Error ratio",
      type: "timeseries",
      providerId: "prom-src",
      query: "error_ratio",
      unit: "%",
      layout: { x: 6, y: 0, w: 6, h: 4 },
    },
    {
      id: "w-lat-p95",
      title: "Latency p95",
      type: "timeseries",
      providerId: "prom-src",
      query: "latency_ms",
      unit: "ms",
      layout: { x: 0, y: 4, w: 6, h: 4 },
    },
    {
      id: "w-trace-list",
      title: "Trace list",
      type: "traces",
      providerId: "tempo-src",
      query: "{ resource.service.name = \"checkout-api\" }",
      unit: "",
      layout: { x: 6, y: 4, w: 6, h: 4 },
    },
    {
      id: "w-queue-dur",
      title: "Queue duration",
      type: "timeseries",
      providerId: "prom-src",
      query: "queue_ms",
      unit: "ms",
      layout: { x: 0, y: 8, w: 6, h: 4 },
    },
    {
      id: "w-cost",
      title: "Cost by service",
      type: "plugin",
      pluginId: "record-table",
      dataKind: "records",
      providerId: "cost-src",
      query: "SELECT service, cost_amount FROM allocation",
      unit: "AUD",
      layout: { x: 6, y: 8, w: 6, h: 4 },
    },
  ],
};

const MAPPING: Record<string, string> = {
  "prom-src": "prom-target",
  "tempo-src": "tempo-target",
  "cost-src": "cost-target",
};

function makeF17Fetcher(): ReturnType<typeof vi.fn<PreflightSampleFetcher>> {
  const t = Date.UTC(2026, 10, 11, 10, 0, 0);
  return vi.fn<PreflightSampleFetcher>(async (req) => {
    if (req.query.includes("cost_amount")) {
      throw Object.assign(new Error("403 Forbidden: cost allocation denied"), { status: 403 });
    }
    if (req.query === "queue_ms") {
      return {
        series: [
          {
            name: "queue_seconds",
            labels: { __name__: "queue_seconds", unit: "seconds" },
            points: [{ timestamp: t, value: 0.42 }],
          },
        ],
      } satisfies QueryResult;
    }
    if (req.kind === "traces") {
      return {
        traces: [{ traceId: "abc", service: "checkout-api", operation: "POST /checkout", durationMs: 120, startTime: t, status: "ok" }],
      };
    }
    return {
      series: [{ name: req.query, labels: { __name__: req.query }, points: [{ timestamp: t, value: 42 }] }],
    };
  });
}

describe("target environment preflight engine (#232 / F17)", () => {
  it("evaluates F17 6-widget fixture with separate static/auth/sample results, 5m/20-series bounds, and credential-free receipts", async () => {
    const fetcher = makeF17Fetcher();
    const controller = new AbortController();
    const receipt = await runTargetPreflight({
      dashboard: F17_DASHBOARD,
      providers: PROVIDERS,
      providerMapping: MAPPING,
      authorizationScope: "scope-sha-v1",
      fetcher,
      signal: controller.signal,
      nowMs: Date.UTC(2026, 10, 11, 10, 30, 0),
    });

    expect(receipt.sampleWindowMinutes).toBe(PREFLIGHT_SAMPLE_WINDOW_MINUTES);
    expect(receipt.maxSeries).toBe(PREFLIGHT_MAX_SERIES);
    expect(receipt.items).toHaveLength(6);
    expect(receipt.readyCount).toBe(4);
    expect(receipt.attentionCount).toBe(2);

    // Every dispatched query enforced 5m window and maxSeries=20.
    for (const [req] of fetcher.mock.calls) {
      expect(req.end - req.start).toBe(300);
      expect(req.maxSeries).toBe(20);
    }

    // Queue duration: static valid, auth allowed, sample needs supported s->ms conversion (not relabel).
    const queue = receipt.items.find((i) => i.name === "Queue duration")!;
    expect(queue.staticValidity).toBe("valid");
    expect(queue.authorization).toBe("allowed");
    expect(queue.sampledCompatibility).toBe("field_and_unit_review");
    expect(queue.expectedField).toBe("queue_ms");
    expect(queue.returnedField).toBe("queue_seconds");
    expect(queue.conversion?.factor).toBe(1000);

    // Cost by service: static valid, authorization denied, sample not_checked.
    const cost = receipt.items.find((i) => i.name === "Cost by service")!;
    expect(cost.staticValidity).toBe("valid");
    expect(cost.authorization).toBe("denied");
    expect(cost.sampledCompatibility).toBe("not_checked");
    expect(cost.status).toBe("denied");

    // Receipt JSON contains no credentials or bearer tokens.
    expect(JSON.stringify(receipt)).not.toMatch(/bearer|token|secret|password/i);

    // Changing mapping, authorizationScope, or query invalidates the receipt fingerprint.
    const sameFp = preflightBindingFingerprint({
      dashboard: F17_DASHBOARD,
      providerMapping: MAPPING,
      authorizationScope: "scope-sha-v1",
    });
    expect(isPreflightReceiptCurrent(receipt, sameFp)).toBe(true);

    const changedAuthFp = preflightBindingFingerprint({
      dashboard: F17_DASHBOARD,
      providerMapping: MAPPING,
      authorizationScope: "scope-sha-v2",
    });
    expect(isPreflightReceiptCurrent(receipt, changedAuthFp)).toBe(false);

    const changedMapFp = preflightBindingFingerprint({
      dashboard: F17_DASHBOARD,
      providerMapping: { ...MAPPING, "prom-src": "prom-other" },
      authorizationScope: "scope-sha-v1",
    });
    expect(isPreflightReceiptCurrent(receipt, changedMapFp)).toBe(false);
  });

  it("extracts tooltip sub-queries and dashboard/widget annotation sources alongside primary panels", () => {
    const enriched: Dashboard = {
      ...F17_DASHBOARD,
      annotationSource: { queryRef: { id: "q-annotations" }, timestampColumn: "ts", labelColumn: "label" },
      widgets: [
        {
          ...F17_DASHBOARD.widgets[0],
          options: {
            tooltipView: {
              type: "timeseries",
              source: { type: "query", providerId: "prom-src", query: "request_breakdown" },
            },
          },
        },
      ],
    };
    const targets = extractPreflightTargets(enriched, MAPPING, SAVED_QUERIES);
    expect(targets.map((t) => t.targetKind)).toEqual([
      "panel",
      "tooltip_query",
      "annotation_source",
    ]);
  });
});

describe("TargetPreflightPanel UI (#232 / F17)", () => {
  it("runs preflight only on explicit click, blocks Create draft until unresolved items are excluded/resolved, and invalidates stale receipt on mapping change", async () => {
    const fetcher = makeF17Fetcher();
    const onCreateDraft = vi.fn();

    const { rerender } = render(
      <TargetPreflightPanel
        dashboard={F17_DASHBOARD}
        providers={PROVIDERS}
        providerMapping={MAPPING}
        authorizationScope="scope-1"
        fetcher={fetcher}
        onCreateDraft={onCreateDraft}
      />,
    );

    // No query executed before user explicitly clicks Run bounded preflight.
    expect(fetcher).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Create draft" })).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: "Run bounded preflight" }));

    await waitFor(() => {
      expect(screen.getByText("4 ready")).toBeTruthy();
    });
    expect(screen.getByText("2 require attention")).toBeTruthy();

    // Queue duration is auto-selected first attention item; inspector shows queue_ms -> queue_seconds & x1000 conversion.
    const inspector = screen.getByRole("region", { name: "Preflight detail: Queue duration" });
    expect(within(inspector).getByText("queue_ms")).toBeTruthy();
    expect(within(inspector).getByText("queue_seconds")).toBeTruthy();
    expect(within(inspector).getByText("×1000 (s → ms)")).toBeTruthy();

    // Create draft remains disabled while 2 items are unresolved (no silent omission).
    expect(screen.getByRole("button", { name: "Create draft" })).toBeDisabled();

    // Explicitly exclude Queue duration and Cost by service -> Create draft enables!
    fireEvent.click(within(inspector).getByRole("button", { name: "Exclude item from draft" }));
    fireEvent.click(screen.getByRole("button", { name: "Cost by service" }));
    const costInspector = screen.getByRole("region", { name: "Preflight detail: Cost by service" });
    fireEvent.click(within(costInspector).getByRole("button", { name: "Exclude item from draft" }));

    const createBtn = screen.getByRole("button", { name: "Create draft" });
    expect(createBtn).toBeEnabled();
    fireEvent.click(createBtn);
    expect(onCreateDraft).toHaveBeenCalledWith({
      excludedTargetIds: ["panel:w-queue-dur", "panel:w-cost"],
    });

    // Changing provider mapping invalidates the receipt and re-disables Create draft.
    rerender(
      <TargetPreflightPanel
        dashboard={F17_DASHBOARD}
        providers={PROVIDERS}
        providerMapping={{ ...MAPPING, "prom-src": "prom-other" }}
        authorizationScope="scope-1"
        fetcher={fetcher}
        onCreateDraft={onCreateDraft}
      />,
    );
    expect(screen.getByText(/Preflight receipt invalidated/i)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Create draft" })).toBeDisabled();
  });

  it("forwards preflightFetcher through DashboardManager into PortableImportPanel (#232 runtime wiring)", async () => {
    const fetcher = vi.fn<PreflightSampleFetcher>().mockResolvedValue({
      series: [{ name: "up", labels: { __name__: "up" }, points: [{ timestamp: 1700000000, value: 1 }] }],
    });
    const bundleJson = serializeDashboardBundle(
      {
        dashboards: [
          {
            schemaVersion: 1,
            id: "incoming-preflight-board",
            title: "Incoming Preflight Board",
            timeRange: "1h",
            refreshInterval: 0,
            widgets: [
              {
                id: "w-up",
                title: "Service Up",
                type: "timeseries",
                providerId: "prom-target",
                query: "up",
                unit: "",
                layout: { x: 0, y: 0, w: 6, h: 4 },
              },
            ],
          },
        ],
        savedQueries: [],
      },
      "json",
    );

    render(
      <DashboardManager
        dashboard={F17_DASHBOARD}
        dashboards={[F17_DASHBOARD]}
        providers={PROVIDERS}
        busy={false}
        onApply={vi.fn()}
        onDetailsChange={vi.fn()}
        onDetailsEnd={vi.fn()}
        onDuplicate={vi.fn()}
        onDelete={vi.fn().mockResolvedValue(undefined)}
        onImportBundle={vi.fn().mockResolvedValue({ dashboards: [], savedQueries: [] })}
        preflightFetcher={fetcher}
        onClose={vi.fn()}
      />,
    );

    const textarea = screen.getByLabelText("Library import source");
    fireEvent.change(textarea, { target: { value: bundleJson } });
    fireEvent.click(screen.getByRole("button", { name: /Review import/i }));

    const disclosureBtn = await screen.findByText(/Target preflight for Incoming Preflight Board/i);
    fireEvent.click(disclosureBtn);
    const runBtn = await screen.findByRole("button", { name: "Run bounded preflight" });
    fireEvent.click(runBtn);

    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(1));
    expect(fetcher.mock.calls[0]![0].maxSeries).toBe(PREFLIGHT_MAX_SERIES);
  });
});
