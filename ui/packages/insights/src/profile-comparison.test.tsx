import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import {
  compareProfiles,
  createF07ProfileComparisonFixture,
} from "./profile-comparison";
import { ProfileComparisonView } from "./profile-comparison-view";

describe("ProfileComparisonView (#223 F07 imported)", () => {
  it("reconciles the exact F07 fixture (500→600 samples = 5→6s CPU = 5→6 ms/request, Decode +140% CPU vs +20 percentage points share)", () => {
    const { control, canary } = createF07ProfileComparisonFixture();
    const res = compareProfiles(control, canary);

    expect(res.compatible).toBe(true);
    expect(res.sourceKind).toBe("imported");
    // Inclusive parent "Request" is excluded from disjoint exclusive rows
    expect(res.inclusiveParentRows.map((r) => r.frameLabel)).toEqual(["Request"]);
    expect(res.exclusiveRows.map((r) => r.frameLabel)).toEqual([
      "Parse",
      "Decode",
      "Serialize",
      "Other",
    ]);

    // Exclusive rows sum strictly to totals without double counting Request or Decode children
    const sumCtrl = res.exclusiveRows.reduce((s, r) => s + r.controlExclusiveSamples, 0);
    const sumCan = res.exclusiveRows.reduce((s, r) => s + r.canaryExclusiveSamples, 0);
    expect(sumCtrl).toBe(500);
    expect(sumCan).toBe(600);
    expect(res.totals.controlCpuSeconds).toBe(5);
    expect(res.totals.canaryCpuSeconds).toBe(6);
    expect(res.totals.controlMsPerRequest).toBe(5);
    expect(res.totals.canaryMsPerRequest).toBe(6);
    expect(res.totals.perRequestChangePercent).toBe(20);

    const decode = res.exclusiveRows.find((r) => r.frameLabel === "Decode")!;
    expect(decode.controlCpuSeconds).toBe(1);
    expect(decode.canaryCpuSeconds).toBe(2.4);
    expect(decode.relativeCpuChangePercent).toBe(140);
    expect(decode.controlSharePercent).toBe(20);
    expect(decode.canarySharePercent).toBe(40);
    expect(decode.deltaSharePercentagePoints).toBe(20);
    // Decode inclusive includes its child Other (100+50=150 -> 240+60=300)
    expect(decode.controlInclusiveSamples).toBe(150);
    expect(decode.canaryInclusiveSamples).toBe(300);

    render(<ProfileComparisonView control={control} canary={canary} />);

    // Imported captures are explicitly labeled imported (not live)
    expect(screen.getByTestId("profile-source-badge")).toHaveTextContent(
      "Imported captures (not live)",
    );
    expect(screen.getByTestId("exclusive-totals-row")).toHaveTextContent("500 samples");
    expect(screen.getByTestId("exclusive-totals-row")).toHaveTextContent("600 samples");
    expect(screen.getByTestId("estimated-cpu-per-request")).toHaveTextContent("5 ms/request");
    expect(screen.getByTestId("estimated-cpu-per-request")).toHaveTextContent("6 ms/request");

    const inspector = screen.getByTestId("selected-frame-inspector");
    expect(within(inspector).getByText("+140%")).toBeInTheDocument();
    expect(within(inspector).getByText("+20 percentage points")).toBeInTheDocument();
    expect(screen.getByTestId("selected-call-path")).toHaveTextContent("Request → Decode");

    // Switching normalization mode updates stated measure cleanly
    fireEvent.click(screen.getByRole("button", { name: "Share" }));
    expect(screen.getByTestId("active-normalization-label")).toHaveTextContent(
      /Share of exclusive samples/i,
    );
  });

  it("blocks incompatible CPU vs allocation profiles and preserves unmatched stacks and raw unsymbolized frames", () => {
    const { control, canary } = createF07ProfileComparisonFixture();

    const blocked = compareProfiles(control, {
      ...canary,
      profileType: "alloc_space",
      unit: "bytes",
    });
    expect(blocked.compatible).toBe(false);
    expect(blocked.issues.some((i) => i.code === "profile_type_mismatch")).toBe(true);
    expect(blocked.issues.some((i) => i.code === "unit_mismatch")).toBe(true);

    // Unmatched stack + raw frame address + partial capture
    const partialRes = compareProfiles(control, {
      ...canary,
      partial: true,
      partialReason: "Canary capture truncated at 45s",
      symbolStatus: "partial_symbols",
      stacks: [
        ...canary.stacks,
        {
          stack: ["Request", "0x7f4a12c0"],
          exclusiveSamples: 25,
          rawAddress: "0x7f4a12c0",
        },
      ],
    });
    expect(partialRes.compatible).toBe(true);
    const rawRow = partialRes.exclusiveRows.find((r) => r.frameLabel === "0x7f4a12c0")!;
    expect(rawRow.unmatchedIn).toBe("control");
    expect(rawRow.rawAddress).toBe("0x7f4a12c0");
    expect(rawRow.canaryExclusiveSamples).toBe(25);
    expect(partialRes.issues.some((i) => i.code === "partial_capture")).toBe(true);
    expect(partialRes.issues.some((i) => i.code === "symbol_mismatch")).toBe(true);

    render(
      <ProfileComparisonView
        control={control}
        canary={{ ...canary, profileType: "alloc_space", unit: "bytes" }}
      />,
    );
    expect(screen.getByTestId("profile-issue-profile_type_mismatch")).toHaveTextContent(
      /CPU and allocation profiles cannot be numerically compared/i,
    );
  });
});
