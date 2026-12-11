import { afterEach, describe, expect, it, vi } from "vitest";
import { createInsightsClient } from "./client";
import { decodeOpenCostRecordFrame, evaluateCostAllocationLedger } from "./cost-allocation";
import { createGatewayProfileFetcher, decodePyroscopeRecordFrame } from "./profile-source";
import { providerQueryLanguage } from "./query-editor-language";
import type { Provider, RecordFrame } from "./schema";
import { providerTypeLabel } from "./source-identity";

describe("Observability Gateway Insights adapters", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("exposes labels and query languages for shared Pyroscope and OpenCost gateway providers", () => {
    expect(providerTypeLabel("pyroscope")).toBe("Pyroscope");
    expect(providerTypeLabel("opencost")).toBe("OpenCost");

    const pyroscope: Provider = {
      id: "observe:obs/pyroscope",
      name: "Cluster Pyroscope",
      type: "pyroscope",
      source: "observability",
      transport: "mcp",
      capabilities: ["records"],
    };
    const opencost: Provider = {
      id: "observe:obs/opencost",
      name: "Cluster OpenCost",
      type: "opencost",
      source: "observability",
      transport: "mcp",
      capabilities: ["records"],
    };
    expect(providerQueryLanguage(pyroscope, "records")).toBe("promql");
    expect(providerQueryLanguage(opencost, "records")).toBe("json");
  });

  it("decodes gateway Pyroscope RecordFrames and fetches live control/canary profile pairs", async () => {
    const controlFrame: RecordFrame = {
      columns: [
        { key: "call_path", type: "string" },
        { key: "frame", type: "string" },
        { key: "raw_address", type: "string" },
        { key: "exclusive_samples", type: "number" },
        { key: "sample_rate_hz", type: "number" },
        { key: "profile_type", type: "string" },
        { key: "unit", type: "string" },
        { key: "build_id", type: "string" },
        { key: "symbol_status", type: "string" },
        { key: "partial", type: "boolean" },
        { key: "duration_seconds", type: "number" },
      ],
      rows: [
        ["Request;Decode", "Decode", "", 120, 100, "cpu", "samples", "sha-ctrl", "symbolized", false, 300],
        ["Request;Encode", "Encode", "0x4012ab", 80, 100, "cpu", "samples", "sha-ctrl", "partial_symbols", false, 300],
      ],
    };
    const canaryFrame: RecordFrame = {
      ...controlFrame,
      rows: [
        ["Request;Decode", "Decode", "", 240, 100, "cpu", "samples", "sha-can", "symbolized", false, 300],
      ],
      truncated: true,
    };

    const decoded = decodePyroscopeRecordFrame(controlFrame, {
      id: "ctrl",
      role: "control",
      label: "Control",
      sourceLabel: "Pyroscope",
      durationSeconds: 300,
    });
    expect(decoded.sourceKind).toBe("live");
    expect(decoded.sampleWeightMs).toBe(10);
    expect(decoded.buildId).toBe("sha-ctrl");
    expect(decoded.stacks).toHaveLength(2);
    expect(decoded.stacks[1].rawAddress).toBe("0x4012ab");

    const query = vi
      .fn()
      .mockResolvedValueOnce({ records: controlFrame })
      .mockResolvedValueOnce({ records: canaryFrame });
    const fetcher = createGatewayProfileFetcher({ query });
    const pair = await fetcher(
      {
        providerId: "observe:obs/pyroscope",
        service: "checkout",
        environment: "prod",
        controlSelector: 'process_cpu:cpu:nanoseconds:cpu:nanoseconds{version="v1"}',
        canarySelector: 'process_cpu:cpu:nanoseconds:cpu:nanoseconds{version="v2"}',
        rangeStartIso: "2026-12-11T00:00:00Z",
        rangeEndIso: "2026-12-11T00:05:00Z",
      },
      new AbortController().signal,
    );

    expect(query).toHaveBeenCalledTimes(2);
    expect(query.mock.calls[0][0]).toMatchObject({
      providerId: "observe:obs/pyroscope",
      kind: "records",
      query: 'process_cpu:cpu:nanoseconds:cpu:nanoseconds{version="v1"}',
    });
    expect(pair.control.stacks[0].exclusiveSamples).toBe(120);
    expect(pair.canary.stacks[0].exclusiveSamples).toBe(240);
    expect(pair.canary.partial).toBe(true);
  });

  it("decodes gateway OpenCost RecordFrames keeping idle/unallocated spend separate", () => {
    const frame: RecordFrame = {
      columns: [
        { key: "cohort", type: "string" },
        { key: "category", type: "string" },
        { key: "amount", type: "number" },
        { key: "currency", type: "string" },
        { key: "interval_hours", type: "number" },
        { key: "basis", type: "string" },
        { key: "allocation_rule", type: "string" },
      ],
      rows: [
        ["control", "Compute", 76, "AUD", 24, "list_price_allocation", "OpenCost CPU+RAM"],
        ["canary", "Compute", 84, "AUD", 24, "list_price_allocation", "OpenCost CPU+RAM"],
        ["unallocated", "Compute", 20, "AUD", 24, "list_price_allocation", "OpenCost CPU+RAM"],
        ["__idle__", "Database", 16, "AUD", 24, "list_price_allocation", "OpenCost PV"],
        ["control", "Database", 26, "AUD", 24, "list_price_allocation", "OpenCost PV"],
        ["canary", "Database", 30, "AUD", 24, "list_price_allocation", "OpenCost PV"],
      ],
    };

    const decoded = decodeOpenCostRecordFrame(frame);
    expect(decoded.currency).toBe("AUD");
    expect(decoded.currencySymbol).toBe("A$");
    expect(decoded.intervalHours).toBe(24);
    expect(decoded.rows).toHaveLength(2);

    const ledger = evaluateCostAllocationLedger({
      ...decoded,
      windowLabel: "24 hours · AUD · List price allocation",
      outcomes: {
        controlAttempts: 100_000,
        canaryAttempts: 100_000,
        controlCompletions: 99_600,
        canaryCompletions: 93_800,
        retries: 0,
        windowCompatible: true,
      },
    });
    expect(ledger.reconciles).toBe(true);
    expect(ledger.totals.control).toBe(102);
    expect(ledger.totals.canary).toBe(114);
    expect(ledger.totals.unallocated).toBe(36);
    expect(ledger.unallocatedIncludedInCohortRatios).toBe(false);
  });

  it("calls gateway metric_metadata and read-only workbench HTTP routes through InsightsClient", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("/metadata?")) {
        return new Response(
          JSON.stringify({
            values: [],
            metricInfo: { metric: "http_request_duration_seconds_bucket", type: "histogram", unit: "seconds" },
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.endsWith("/related-logs")) {
        return new Response(
          JSON.stringify({
            records: {
              columns: [
                { key: "timestamp", type: "timestamp" },
                { key: "severity", type: "string" },
                { key: "message", type: "string" },
              ],
              rows: [["2026-12-11T00:00:00Z", "error", "upstream timeout"]],
            },
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.endsWith("/rule-dryrun")) {
        return new Response(
          JSON.stringify({ receipt: { engine: "paprika-rule-dryrun", totalFiringEpisodes: 1, steps: [], pendingEpisodes: [], firingEpisodes: [] } }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.endsWith("/synthetic-journeys/summarize")) {
        return new Response(
          JSON.stringify({ summary: { trafficClass: "test_traffic", executedRuns: 1, passedRuns: 1, failedRuns: 0, locations: [] }, validatedRuns: [] }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.endsWith("/cost-allocation/evaluate")) {
        return new Response(
          JSON.stringify({ currency: "AUD", intervalHours: 24, basis: "list_price_allocation", rows: [], controlTotal: 120, canaryTotal: 132, unallocatedTotal: 48, grandTotal: 300, reconciles: true, unallocatedIncludedInCohortRatios: false, per1000Attempts: { available: true }, per1000Completions: { available: true } }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response("not found", { status: 404 });
    });
    vi.stubGlobal("fetch", fetchMock);

    const client = createInsightsClient("/api/insights", () => "tok-123");
    const meta = await client.metadata("observe:obs/prom", {
      kind: "metric_metadata",
      metric: "http_request_duration_seconds_bucket",
    });
    expect(meta.metricInfo?.type).toBe("histogram");
    expect(meta.metricInfo?.unit).toBe("seconds");

    const logs = await client.relatedLogs!({
      providerId: "obs/loki",
      traceId: "4bf92f3577b34da6a3ce929d0e0e4736",
      mode: "trace_id",
      startMs: 1_700_000_000_000,
      endMs: 1_700_000_300_000,
    });
    expect(logs.records?.rows).toHaveLength(1);

    const dryrun = await client.evaluateRuleDryRun!({
      spec: {
        ruleRevision: "v1",
        queryRevision: "q1",
        inputIdentity: "id1",
        metricLabel: "error_rate",
        unit: "%",
        operator: ">",
        threshold: 2,
        cadenceSeconds: 60,
        holdSeconds: 120,
        warmupSeconds: 0,
        recoverySeconds: 0,
        initialState: "normal",
        noDataPolicy: "keep_last_state",
      },
      observations: [],
    });
    expect(dryrun.receipt.totalFiringEpisodes).toBe(1);

    const journeys = await client.summarizeSyntheticJourneys!({ runs: [] });
    expect(journeys.summary.executedRuns).toBe(1);

    const cost = await client.evaluateCostAllocation!({
      currency: "AUD",
      intervalHours: 24,
      basis: "list_price_allocation",
      rows: [],
      outcomes: {
        controlAttempts: 100_000,
        canaryAttempts: 100_000,
        controlCompletions: 99_600,
        canaryCompletions: 93_800,
        retries: 0,
        windowCompatible: true,
      },
    });
    expect(cost.grandTotal).toBe(300);
    expect(cost.reconciles).toBe(true);
  });
});
