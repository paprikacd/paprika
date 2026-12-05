import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { TraceList } from "./renderers/trace-list";
import { EmbeddedWidgetProvider } from "./widget-presentation";

type Prefetch = (load: () => Promise<unknown>, connection?: { saveData?: boolean }) => () => void;
const prefetch = vi.hoisted(() => vi.fn<Prefetch>(() => () => undefined));
vi.mock("./idle-prefetch", async (original) => ({ ...(await original<typeof import("./idle-prefetch")>()), prefetchModuleWhenIdle: prefetch }));

afterEach(() => {
  cleanup();
  prefetch.mockClear();
});

const trace = { traceId: "a".repeat(32), service: "api", operation: "GET /orders", durationMs: 12, startTime: 1000, status: "ok" };
const widget = { title: "Traces" };

describe("trace detail prefetch", () => {
  it("warms the trace dialog and waterfall chunks when the list has a trace that can be opened", async () => {
    render(<TraceList widget={widget} traces={[trace]} />);
    expect(prefetch).toHaveBeenCalledTimes(1);
    const [load] = prefetch.mock.calls[0];
    const modules = (await load()) as [{ TraceDialog: unknown }, { TraceWaterfall: unknown }];
    expect(modules[0].TraceDialog).toBeTypeOf("function");
    expect(modules[1].TraceWaterfall).toBeTypeOf("function");
  });

  it("prefetches nothing for an empty list or for ids the dialog cannot open", () => {
    render(<TraceList widget={widget} traces={[]} emptyState={<p>No traces</p>} />);
    render(<TraceList widget={widget} traces={[{ ...trace, traceId: "not-a-trace" }]} />);
    expect(prefetch).not.toHaveBeenCalled();
  });

  it("prefetches nothing inside an embedded preview, which never opens the dialog", () => {
    render(<EmbeddedWidgetProvider><TraceList widget={widget} traces={[trace]} /></EmbeddedWidgetProvider>);
    expect(prefetch).not.toHaveBeenCalled();
  });

  it("asks once per list, not on every rerender", () => {
    const { rerender } = render(<TraceList widget={widget} traces={[trace]} />);
    rerender(<TraceList widget={widget} traces={[{ ...trace }]} />);
    expect(prefetch).toHaveBeenCalledTimes(1);
  });
});
