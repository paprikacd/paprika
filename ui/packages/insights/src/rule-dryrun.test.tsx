import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import {
  RULE_DRY_RUN_ENGINE,
  RULE_DRY_RUN_ENGINE_VERSION,
  compareRuleDryRunRevisions,
  createF11RuleDryRunFixture,
  evaluateHistoricalRuleDryRun,
} from "./rule-dryrun";
import { RuleDryRunView } from "./rule-dryrun-view";

afterEach(cleanup);

describe("RuleDryRunView (#227 F11)", () => {
  it("evaluates the exact F11 fixture (Pending [09:01, 09:03), Firing [09:03, 09:04), 1 firing episode) and persists engine metadata", () => {
    const { spec, observations } = createF11RuleDryRunFixture();
    const receipt = evaluateHistoricalRuleDryRun(spec, observations);

    expect(receipt.engine).toBe(RULE_DRY_RUN_ENGINE);
    expect(receipt.engineVersion).toBe(RULE_DRY_RUN_ENGINE_VERSION);
    expect(receipt.runMode).toBe("simulated");
    expect(receipt.externalEngineParityClaim).toBe(false);
    expect(receipt.totalFiringEpisodes).toBe(1);
    expect(receipt.steps.map((s) => s.state)).toEqual([
      "normal",
      "pending",
      "pending",
      "firing",
      "normal",
      "normal",
    ]);

    render(<RuleDryRunView initialSpec={spec} observations={observations} />);

    expect(screen.getByTestId("transition-summary")).toHaveTextContent("It would have fired once. Nothing is sent.");
    expect(screen.getByTestId("firing-episode-details")).toHaveTextContent("09:03 to 09:04");
    expect(screen.getByTestId("firing-episode-details")).toHaveTextContent("1.4%");
    fireEvent.click(screen.getByRole("button", { name: "Receipt" }));
    expect(screen.getByTestId("dryrun-receipt")).toHaveTextContent("A trial. It reads and changes nothing");
    expect(screen.getByTestId("dryrun-receipt")).toHaveTextContent(
      `${RULE_DRY_RUN_ENGINE}@${RULE_DRY_RUN_ENGINE_VERSION}`,
    );
    // Strictly simulated: no policy enable / notification dispatch controls exist
    expect(screen.queryByRole("button", { name: /enable policy/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /send notification/i })).toBeNull();
  });

  it("blocks implied firing across unknown 09:02 sample, requires elapsed hold duration, and compares candidate rule revisions", () => {
    const { spec, observations } = createF11RuleDryRunFixture();

    // Unknown/missing 09:02 sample cannot imply firing at 09:03 when no-data policy is unspecified
    const withGap = observations.map((obs, idx) =>
      idx === 2 ? { ...obs, value: null, status: "missing" as const } : obs,
    );
    const gapReceipt = evaluateHistoricalRuleDryRun(spec, withGap);
    expect(gapReceipt.steps[2]!.state).toBe("unknown");
    expect(gapReceipt.steps[3]!.state).toBe("pending");
    expect(gapReceipt.totalFiringEpisodes).toBe(0);

    // Two positive samples 60s apart never prove 120s elapsed hold
    const twoPositive = evaluateHistoricalRuleDryRun(spec, observations.slice(0, 3));
    expect(twoPositive.steps[2]!.state).toBe("pending");
    expect(twoPositive.totalFiringEpisodes).toBe(0);

    // Candidate revision comparison over unchanged observations
    const candidateSpec = { ...spec, ruleRevision: "rule-rev-2", holdSeconds: 60 };
    const r1 = evaluateHistoricalRuleDryRun(spec, observations);
    const r2 = evaluateHistoricalRuleDryRun(candidateSpec, observations);
    const diff = compareRuleDryRunRevisions(r1, r2);
    expect(diff.changedSteps).toHaveLength(1);
    expect(diff.changedSteps[0]!.baselineState).toBe("pending");
    expect(diff.changedSteps[0]!.candidateState).toBe("firing");

    // Interactive candidate edit in UI
    render(
      <RuleDryRunView initialSpec={spec} baselineSpec={spec} observations={observations} />,
    );
    fireEvent.change(screen.getByLabelText("Hold seconds"), { target: { value: "60" } });
    fireEvent.click(screen.getByRole("button", { name: /What differs/ }));
    const changes = screen.getByRole("table", { name: "Checks that come out differently" });
    expect(within(changes).getAllByRole("rowheader")).toHaveLength(1);
    expect(changes).toHaveTextContent("Over, waitingFiring");
  });
});
