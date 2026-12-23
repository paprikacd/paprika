/**
 * Interval-aware cost allocation and release unit economics model for #225 (F08).
 * 1:1 parity with internal/insights/cost_allocation.go.
 *
 * Guarantees:
 * - Separate bounded-interval allocation pool (e.g. 24-hour AUD) — NEVER stored in
 *   monthlyAmount or silently rescaled into a monthly figure.
 * - Rows and columns reconcile strictly (A$120 + A$132 + A$48 = A$300 across
 *   Compute A$180, Database A$72, Network A$30, Observability A$18).
 * - Unallocated balance (A$48) stays visible and is strictly excluded from both
 *   cohort unit-cost ratios.
 * - Distinguishes unique attempts vs completions (no silent retries conflation).
 * - Missing, zero, or window-incompatible denominators yield null ("Unavailable"),
 *   never 0, NaN, or Infinity.
 * - Inspection never silently reallocates unallocated cost or fabricates provider billing.
 */

import type { RecordFrame } from "./schema";

export type CostAllocationBasis =
  | "list_price_allocation"
  | "provider_billing"
  | "synthetic_allocation";

export type CostDenominatorMode = "attempts" | "completions";
export type CostColumnKey = "control" | "canary" | "unallocated";

export interface CostCategoryRowInput {
  category: string;
  control: number;
  canary: number;
  unallocated: number;
  allocationRule?: string;
  sourceRows?: readonly string[];
}

export interface CostOutcomePopulationsInput {
  controlAttempts: number | null;
  canaryAttempts: number | null;
  controlCompletions: number | null;
  canaryCompletions: number | null;
  retries: number;
  windowCompatible: boolean;
}

export interface CostAllocationLedgerInput {
  currency: string;
  currencySymbol: string;
  intervalHours: number;
  basis: CostAllocationBasis;
  windowLabel: string;
  rows: readonly CostCategoryRowInput[];
  outcomes: CostOutcomePopulationsInput;
}

export interface ReconciledCostRow extends CostCategoryRowInput {
  total: number;
}

export interface UnitCostComparison {
  available: boolean;
  controlPer1000: number | null;
  canaryPer1000: number | null;
  increasePercent: number | null;
  unavailableReason?: string;
}

export interface CostAllocationLedgerResult {
  currency: string;
  currencySymbol: string;
  intervalHours: number;
  basis: CostAllocationBasis;
  windowLabel: string;
  rows: ReconciledCostRow[];
  totals: {
    control: number;
    canary: number;
    unallocated: number;
    total: number;
  };
  reconciles: boolean;
  unallocatedIncludedInCohortRatios: false;
  outcomes: CostOutcomePopulationsInput;
  per1000Attempts: UnitCostComparison;
  per1000Completions: UnitCostComparison;
}

function roundTo(value: number, decimals: number): number {
  const factor = 10 ** decimals;
  return Math.round(value * factor) / factor;
}

function computeUnitComparison(
  controlCost: number,
  canaryCost: number,
  ctrlDenom: number | null,
  canDenom: number | null,
  windowCompatible: boolean,
  label: string,
): UnitCostComparison {
  if (!windowCompatible) {
    return {
      available: false,
      controlPer1000: null,
      canaryPer1000: null,
      increasePercent: null,
      unavailableReason: `Outcome population window is incompatible with the allocation interval (${label}).`,
    };
  }
  if (
    ctrlDenom === null ||
    canDenom === null ||
    !Number.isFinite(ctrlDenom) ||
    !Number.isFinite(canDenom) ||
    ctrlDenom <= 0 ||
    canDenom <= 0
  ) {
    return {
      available: false,
      controlPer1000: null,
      canaryPer1000: null,
      increasePercent: null,
      unavailableReason: `Missing or zero ${label} denominator; ratio is unavailable.`,
    };
  }
  const ctrlPer1000 = (controlCost / ctrlDenom) * 1000;
  const canPer1000 = (canaryCost / canDenom) * 1000;
  if (!Number.isFinite(ctrlPer1000) || !Number.isFinite(canPer1000) || ctrlPer1000 <= 0) {
    return {
      available: false,
      controlPer1000: null,
      canaryPer1000: null,
      increasePercent: null,
      unavailableReason: `Unable to compute finite unit cost for ${label}.`,
    };
  }
  const incPct = ((canPer1000 - ctrlPer1000) / ctrlPer1000) * 100;
  return {
    available: true,
    controlPer1000: roundTo(ctrlPer1000, 6),
    canaryPer1000: roundTo(canPer1000, 6),
    increasePercent: roundTo(incPct, 4),
  };
}

export function formatCurrencyWhole(amount: number, symbol: string): string {
  const digits = Number.isInteger(amount) ? 0 : 2;
  const rounded = amount.toLocaleString("en-US", { minimumFractionDigits: digits, maximumFractionDigits: digits });
  return `${symbol}${rounded}`;
}

/** One way to write every amount of a view: with cents where any of them has cents. */
export function moneyWriter(symbol: string, amounts: readonly number[]): (amount: number) => string {
  const digits = amounts.every((amount) => Number.isInteger(amount)) ? 0 : 2;
  return (amount) =>
    `${symbol}${amount.toLocaleString("en-US", { minimumFractionDigits: digits, maximumFractionDigits: digits })}`;
}

export function formatUnitCost(
  amount: number | null,
  symbol: string,
  decimals: 2 | 3 | 6 = 2,
): string {
  if (amount === null || !Number.isFinite(amount)) return "Unavailable";
  return `${symbol}${amount.toFixed(decimals)}`;
}

export function formatCostIncreasePct(pct: number | null, decimals = 1): string {
  if (pct === null || !Number.isFinite(pct)) return "Unavailable";
  const rounded = Number(pct.toFixed(decimals));
  const sign = rounded > 0 ? "+" : "";
  return `${sign}${rounded}%`;
}

export function evaluateCostAllocationLedger(
  input: CostAllocationLedgerInput,
): CostAllocationLedgerResult {
  let controlSum = 0;
  let canarySum = 0;
  let unallocatedSum = 0;
  let grandSum = 0;

  const rows: ReconciledCostRow[] = input.rows.map((row) => {
    const total = roundTo(row.control + row.canary + row.unallocated, 6);
    controlSum += row.control;
    canarySum += row.canary;
    unallocatedSum += row.unallocated;
    grandSum += total;
    return { ...row, total };
  });

  const totals = {
    control: roundTo(controlSum, 6),
    canary: roundTo(canarySum, 6),
    unallocated: roundTo(unallocatedSum, 6),
    total: roundTo(grandSum, 6),
  };
  const reconciles =
    Math.abs(totals.control + totals.canary + totals.unallocated - totals.total) <= 1e-4;

  // Unallocated spend is strictly excluded from cohort ratios.
  const per1000Attempts = computeUnitComparison(
    totals.control,
    totals.canary,
    input.outcomes.controlAttempts,
    input.outcomes.canaryAttempts,
    input.outcomes.windowCompatible,
    "attempts",
  );
  const per1000Completions = computeUnitComparison(
    totals.control,
    totals.canary,
    input.outcomes.controlCompletions,
    input.outcomes.canaryCompletions,
    input.outcomes.windowCompatible,
    "completions",
  );

  return {
    currency: input.currency,
    currencySymbol: input.currencySymbol,
    intervalHours: input.intervalHours,
    basis: input.basis,
    windowLabel: input.windowLabel,
    rows,
    totals,
    reconciles,
    unallocatedIncludedInCohortRatios: false,
    outcomes: input.outcomes,
    per1000Attempts,
    per1000Completions,
  };
}

/**
 * Exact canonical F08 fixture from docs/design/feature-catalogue/fixtures/f08.json:
 * 24-hour AUD allocation pool:
 * - Compute 76, 84, 20 = 180; Database 26, 30, 16 = 72;
 *   Network 12, 12, 6 = 30; Observability 6, 6, 6 = 18
 * - Totals: Control A$120, Canary A$132, Unallocated A$48, Grand Total A$300
 * - 100,000 unique attempts each (0 retries); completions 99,600 / 93,800
 * - Per 1,000 attempts: A$1.20 -> A$1.32 (+10%)
 * - Per 1,000 completions: A$1.204819 -> A$1.407249 (+16.8017%), display A$1.205 -> A$1.407 (+16.8%)
 */
export function createF08CostAllocationFixture(): CostAllocationLedgerInput {
  return {
    currency: "AUD",
    currencySymbol: "A$",
    intervalHours: 24,
    basis: "synthetic_allocation",
    windowLabel: "24 hours · AUD · Synthetic allocation",
    rows: [
      {
        category: "Compute",
        control: 76,
        canary: 84,
        unallocated: 20,
        allocationRule: "Pod CPU + memory request hours by release label; cluster idle kept unallocated",
        sourceRows: ["opencost:checkout-api-v2.8.0 (A$76)", "opencost:checkout-api-v2.8.1 (A$84)", "opencost:__idle__ (A$20)"],
      },
      {
        category: "Database",
        control: 26,
        canary: 30,
        unallocated: 16,
        allocationRule: "Tagged DB volume & query pool split; shared primary overhead unallocated",
        sourceRows: ["opencost:db-pool-v2.8.0 (A$26)", "opencost:db-pool-v2.8.1 (A$30)", "opencost:__unallocated__ (A$16)"],
      },
      {
        category: "Network",
        control: 12,
        canary: 12,
        unallocated: 6,
        allocationRule: "Cross-AZ & ingress bytes by target version; shared NAT unallocated",
        sourceRows: ["opencost:net-v2.8.0 (A$12)", "opencost:net-v2.8.1 (A$12)", "opencost:__unallocated__ (A$6)"],
      },
      {
        category: "Observability",
        control: 6,
        canary: 6,
        unallocated: 6,
        allocationRule: "Ingested telemetry samples per version; collector baseline unallocated",
        sourceRows: ["opencost:obs-v2.8.0 (A$6)", "opencost:obs-v2.8.1 (A$6)", "opencost:__unallocated__ (A$6)"],
      },
    ],
    outcomes: {
      controlAttempts: 100_000,
      canaryAttempts: 100_000,
      controlCompletions: 99_600,
      canaryCompletions: 93_800,
      retries: 0,
      windowCompatible: true,
    },
  };
}

export interface DecodedOpenCostFrame {
  currency: string;
  currencySymbol: string;
  intervalHours: number;
  basis: CostAllocationBasis;
  rows: CostCategoryRowInput[];
}

function currencySymbolFor(code: string): string {
  switch (code.toUpperCase()) {
    case "AUD": return "A$";
    case "EUR": return "€";
    case "GBP": return "£";
    default: return "$";
  }
}

/**
 * Decodes a RecordFrame returned by the Observability Gateway OpenCost
 * connector into cohort-reconciled category rows, keeping idle/unallocated
 * spend strictly separate from control and canary cohorts.
 */
export function decodeOpenCostRecordFrame(frame: RecordFrame): DecodedOpenCostFrame {
  const colIndex = new Map<string, number>();
  frame.columns.forEach((col, index) => colIndex.set(col.key, index));

  const strAt = (row: (string | number | boolean | null)[], key: string): string => {
    const idx = colIndex.get(key);
    if (idx === undefined) return "";
    const cell = row[idx];
    return typeof cell === "string" ? cell : "";
  };
  const numAt = (row: (string | number | boolean | null)[], key: string): number => {
    const idx = colIndex.get(key);
    if (idx === undefined) return 0;
    const cell = row[idx];
    return typeof cell === "number" && Number.isFinite(cell) ? cell : 0;
  };

  let currency = "USD";
  let intervalHours = 24;
  let basis: CostAllocationBasis = "list_price_allocation";
  const byCategory = new Map<string, CostCategoryRowInput>();
  const order: string[] = [];

  for (let i = 0; i < frame.rows.length; i++) {
    const row = frame.rows[i];
    if (i === 0) {
      const c = strAt(row, "currency").trim();
      if (c) currency = c.toUpperCase();
      const h = numAt(row, "interval_hours");
      if (h > 0) intervalHours = Math.round(h);
      const b = strAt(row, "basis").trim();
      if (b === "provider_billing" || b === "synthetic_allocation" || b === "list_price_allocation") {
        basis = b;
      }
    }
    const category = strAt(row, "category").trim();
    if (!category) continue;
    let entry = byCategory.get(category);
    if (!entry) {
      const rule = strAt(row, "allocation_rule").trim();
      entry = {
        category,
        control: 0,
        canary: 0,
        unallocated: 0,
        ...(rule ? { allocationRule: rule } : {}),
      };
      byCategory.set(category, entry);
      order.push(category);
    }
    const amount = numAt(row, "amount");
    const cohort = strAt(row, "cohort").trim().toLowerCase();
    if (cohort === "control") entry.control = roundTo(entry.control + amount, 6);
    else if (cohort === "canary") entry.canary = roundTo(entry.canary + amount, 6);
    else entry.unallocated = roundTo(entry.unallocated + amount, 6);
  }

  return {
    currency,
    currencySymbol: currencySymbolFor(currency),
    intervalHours,
    basis,
    rows: order.map((cat) => byCategory.get(cat)!),
  };
}
