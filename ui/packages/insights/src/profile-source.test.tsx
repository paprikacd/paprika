import { describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { createF07ProfileComparisonFixture } from "./profile-comparison";
import type { LiveProfileFetcher, LiveProfilePairRequest, LiveProfilePairResponse } from "./profile-source";
import { ProfileSourceWorkbench } from "./profile-source-workbench";

function makeLivePair(suffix: string, decodeCanarySamples: number): LiveProfilePairResponse {
  const base = createF07ProfileComparisonFixture();
  return {
    control: {
      ...base.control,
      id: `live-ctrl-${suffix}`,
      sourceKind: "live",
      sourceLabel: "Pyroscope (pyroscope-prod)",
    },
    canary: {
      ...base.canary,
      id: `live-can-${suffix}`,
      sourceKind: "live",
      sourceLabel: "Pyroscope (pyroscope-prod)",
      stacks: base.canary.stacks.map((s) =>
        s.stack[s.stack.length - 1] === "Decode"
          ? { ...s, exclusiveSamples: decodeCanarySamples }
          : s,
      ),
    },
  };
}

const baseReq: LiveProfilePairRequest = {
  providerId: "pyroscope-prod",
  service: "checkout-api",
  environment: "production",
  controlSelector: 'process_cpu{version="v2.8.0"}',
  canarySelector: 'process_cpu{version="v2.8.1"}',
  rangeStartIso: "2026-11-11T09:41:00Z",
  rangeEndIso: "2026-11-11T09:42:00Z",
};

describe("ProfileSourceWorkbench (#224 F07 live)", () => {
  it("reproduces canonical F07 accounting from authorized live captures and preserves prior scoped results as stale on subsequent failure", async () => {
    const imported = createF07ProfileComparisonFixture();
    let callCount = 0;
    const fetcher: LiveProfileFetcher = vi.fn(async () => {
      callCount += 1;
      if (callCount === 1) return makeLivePair("first", 240);
      throw new Error("profile backend refused credentials");
    });

    render(
      <ProfileSourceWorkbench
        liveFetcher={fetcher}
        liveRequest={baseReq}
        importedPair={imported}
        initialMode="live"
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "Fetch the live profiles" }));

    await waitFor(() => {
      expect(screen.getByTestId("profile-source-badge")).toHaveTextContent("Read from the live source");
    });
    expect(screen.getByTestId("exclusive-totals-row")).toHaveTextContent("500 samples");
    expect(screen.getByTestId("exclusive-totals-row")).toHaveTextContent("600 samples");

    // Second live fetch fails -> prior scoped result stays visible AND explicitly flagged stale_error
    fireEvent.click(screen.getByRole("button", { name: "Fetch the live profiles" }));
    await waitFor(() => {
      expect(screen.getByTestId("live-source-status-banner")).toHaveTextContent(
        /profile backend refused credentials.*last result that could/i,
      );
    });
    expect(screen.getByTestId("exclusive-totals-row")).toHaveTextContent("600 samples");

    // Switching to Imported captures explicitly separates imported fixtures from live source
    fireEvent.click(screen.getByRole("button", { name: "Brought in" }));
    expect(screen.getByTestId("profile-source-badge")).toHaveTextContent(
      "Brought in, not live",
    );
  });

  it("cancels superseded live queries so an older response cannot overwrite a newer selection", async () => {
    const resolvers: Array<(res: LiveProfilePairResponse) => void> = [];
    const signals: AbortSignal[] = [];

    const fetcher: LiveProfileFetcher = vi.fn(
      (_req, signal) =>
        new Promise<LiveProfilePairResponse>((resolve) => {
          signals.push(signal);
          resolvers.push(resolve);
        }),
    );

    const { rerender } = render(
      <ProfileSourceWorkbench liveFetcher={fetcher} liveRequest={baseReq} initialMode="live" />,
    );

    // Fire first request (canary Decode = 240 -> total 600)
    fireEvent.click(screen.getByRole("button", { name: "Fetch the live profiles" }));
    expect(signals).toHaveLength(1);
    expect(signals[0]!.aborted).toBe(false);

    // Change scope & fire second request (canary Decode = 340 -> total 700)
    rerender(
      <ProfileSourceWorkbench
        liveFetcher={fetcher}
        liveRequest={{ ...baseReq, canarySelector: 'process_cpu{version="v2.8.2"}' }}
        initialMode="live"
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Fetch the live profiles" }));

    // First signal MUST be aborted immediately
    expect(signals[0]!.aborted).toBe(true);
    expect(signals[1]!.aborted).toBe(false);

    // Resolve newer request first, then resolve stale request -> stale MUST NOT overwrite newer (700)
    await act(async () => {
      resolvers[1]!(makeLivePair("second", 340));
    });
    await waitFor(() => {
      expect(screen.getByTestId("exclusive-totals-row")).toHaveTextContent("700 samples");
    });

    await act(async () => {
      resolvers[0]!(makeLivePair("first", 240));
    });
    expect(screen.getByTestId("exclusive-totals-row")).toHaveTextContent("700 samples");
  });
});
